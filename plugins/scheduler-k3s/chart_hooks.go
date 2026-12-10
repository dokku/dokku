package scheduler_k3s

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/Masterminds/semver/v3"
	"k8s.io/apimachinery/pkg/util/wait"
)

// ChartHookFunc is the signature for a function that runs around a helm chart
// upgrade. It receives the active Kubernetes client, the chart definition, and
// the helm release that was installed before the upgrade started.
type ChartHookFunc func(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error

// ChartValuesFunc transforms the helm values used for a single upgrade step.
// It receives a copy of the values, so it may modify and return them.
type ChartValuesFunc func(values map[string]interface{}) (map[string]interface{}, error)

// ChartHook attaches version-specific behaviour to a helm chart upgrade. A
// hook fires when the deployed release version is below TargetVersion and
// the chart's target version is at or above TargetVersion. Preflight runs
// while the chart is planned; PreUpgrade runs before the chart is upgraded to
// TargetVersion; PostUpgrade runs after that intermediate upgrade succeeds.
type ChartHook struct {
	// TargetVersion is the chart version the hook is attached to
	TargetVersion string

	// PreUpgrade runs before the upgrade to TargetVersion
	PreUpgrade ChartHookFunc

	// PostUpgrade runs after the upgrade to TargetVersion
	PostUpgrade ChartHookFunc

	// Preflight is a read-only check run while the chart is planned, before
	// any chart is changed
	Preflight ChartHookFunc

	// SkipIntermediateUpgrade is whether the chart is not upgraded to
	// TargetVersion itself. PreUpgrade then runs before the next upgrade and
	// PostUpgrade after it, which marks a version boundary without installing
	// the version at that boundary.
	SkipIntermediateUpgrade bool

	// Values transforms the helm values used for the upgrade to TargetVersion.
	// It is ignored when SkipIntermediateUpgrade is set.
	Values ChartValuesFunc
}

// ChartHooks is keyed by HelmChart.ReleaseName. selectChartHooks resorts
// entries by semver, so authoring order is informative rather than load-bearing.
var ChartHooks = map[string][]ChartHook{
	"cert-manager": certManagerStepHooks(),
	"keda-add-ons-http": {
		{
			TargetVersion: "0.12.2",
			PreUpgrade:    deleteKedaAddOnsHttpDeployments,
		},
	},
	"longhorn": longhornStepHooks(),
	"traefik": {
		{
			TargetVersion:           "28.0.0",
			PostUpgrade:             rewriteTraefikWildcardRoutes,
			SkipIntermediateUpgrade: true,
		},
	},
}

// selectChartHooks returns the hooks for releaseName whose TargetVersion is
// strictly greater than installedVersion and less than or equal to
// targetVersion, sorted ascending by TargetVersion. An empty installedVersion
// signals a fresh install and yields no hooks.
func selectChartHooks(releaseName, installedVersion, targetVersion string) ([]ChartHook, error) {
	if installedVersion == "" {
		return nil, nil
	}

	hooks, ok := ChartHooks[releaseName]
	if !ok || len(hooks) == 0 {
		return nil, nil
	}

	installed, err := semver.NewVersion(installedVersion)
	if err != nil {
		return nil, fmt.Errorf("Invalid installed version %q for chart %s: %w", installedVersion, releaseName, err)
	}

	target, err := semver.NewVersion(targetVersion)
	if err != nil {
		return nil, fmt.Errorf("Invalid target version %q for chart %s: %w", targetVersion, releaseName, err)
	}

	type indexedHook struct {
		version *semver.Version
		hook    ChartHook
	}

	selected := []indexedHook{}
	for _, hook := range hooks {
		hookVersion, err := semver.NewVersion(hook.TargetVersion)
		if err != nil {
			return nil, fmt.Errorf("Invalid hook TargetVersion %q for chart %s: %w", hook.TargetVersion, releaseName, err)
		}

		if hookVersion.Compare(installed) <= 0 {
			continue
		}
		if hookVersion.Compare(target) > 0 {
			continue
		}

		selected = append(selected, indexedHook{version: hookVersion, hook: hook})
	}

	sort.Slice(selected, func(i, j int) bool {
		return selected[i].version.LessThan(selected[j].version)
	})

	out := make([]ChartHook, 0, len(selected))
	for _, entry := range selected {
		out = append(out, entry.hook)
	}
	return out, nil
}

const (
	// deploymentsGoneInterval is how often deleted Deployments are checked for
	deploymentsGoneInterval = 2 * time.Second

	// deploymentsGoneTimeout is how long deleted Deployments may take to go
	deploymentsGoneTimeout = 5 * time.Minute
)

// deleteKedaAddOnsHttpDeployments removes the deployments managed by the
// keda-add-ons-http helm release so the chart can recreate them with the
// updated selectors introduced in 0.12.x. Selectors on Deployments are
// immutable, so a straight helm upgrade fails without this step. The
// Deployments are deleted with foreground propagation, so the hook waits
// until they are gone before helm recreates them.
func deleteKedaAddOnsHttpDeployments(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error {
	selector := "app.kubernetes.io/instance=keda-add-ons-http"
	if err := clientset.DeleteDeployment(ctx, DeleteDeploymentInput{
		Namespace:     chart.Namespace,
		LabelSelector: selector,
	}); err != nil {
		return err
	}

	return waitForDeploymentsGone(ctx, clientset, chart.Namespace, selector, deploymentsGoneInterval, deploymentsGoneTimeout)
}

// waitForDeploymentsGone polls until no Deployment in namespace matches
// selector, or the timeout passes
func waitForDeploymentsGone(ctx context.Context, clientset KubernetesClient, namespace string, selector string, interval time.Duration, timeout time.Duration) error {
	remaining := 0
	err := wait.PollUntilContextTimeout(ctx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		deployments, err := clientset.ListDeployments(ctx, ListDeploymentsInput{
			Namespace:     namespace,
			LabelSelector: selector,
		})
		if err != nil {
			return false, err
		}
		remaining = len(deployments)
		return remaining == 0, nil
	})
	if err != nil {
		return fmt.Errorf("Deployments matching %s in namespace %s were not removed, %d remaining: %w", selector, namespace, remaining, err)
	}
	return nil
}

// chartPendingHooksPropertyPrefix prefixes the global property listing the
// post-upgrade hooks of a release that have not yet succeeded
const chartPendingHooksPropertyPrefix = "chart-pending-hooks."

// chartPendingHooksProperty returns the global property name listing the
// pending post-upgrade hooks of a release
func chartPendingHooksProperty(releaseName string) string {
	return chartPendingHooksPropertyPrefix + releaseName
}

// PendingHookAction is what to do with a pending post-upgrade hook
type PendingHookAction string

const (
	// PendingHookReplay means the hook runs now
	PendingHookReplay PendingHookAction = "replay"

	// PendingHookHold means the hook is kept until the release reaches its version
	PendingHookHold PendingHookAction = "hold"

	// PendingHookDrop means the hook is removed without running
	PendingHookDrop PendingHookAction = "drop"
)

// PendingHookDecision is the action decided for a pending post-upgrade hook
type PendingHookDecision struct {
	// Action is what to do with the hook
	Action PendingHookAction

	// Hook is the registered hook, set when the action is replay
	Hook ChartHook

	// Reason explains why a hook is dropped
	Reason string

	// ReleaseName is the release the hook belongs to
	ReleaseName string

	// Version is the hook's target version, as recorded
	Version string
}

// pendingHookActions decides, for each pending post-upgrade hook of each
// release, whether it is replayed now, held until the deployed revision
// reaches its version, or dropped because no hook is registered for it or the
// release has no deployed revision. Decisions are returned sorted by release
// name, in recorded order within a release.
func pendingHookActions(entries map[string][]string, registered map[string][]ChartHook, deployed map[string]Release) []PendingHookDecision {
	releaseNames := make([]string, 0, len(entries))
	for releaseName := range entries {
		releaseNames = append(releaseNames, releaseName)
	}
	sort.Strings(releaseNames)

	decisions := []PendingHookDecision{}
	for _, releaseName := range releaseNames {
		revision := deployed[releaseName]
		for _, version := range entries[releaseName] {
			decision := PendingHookDecision{ReleaseName: releaseName, Version: version}
			hook, ok := findPostUpgradeHook(registered[releaseName], version)
			switch {
			case !ok:
				decision.Action = PendingHookDrop
				decision.Reason = "no post-upgrade hook is registered for this version"
			case revision.Name == "":
				decision.Action = PendingHookDrop
				decision.Reason = "the release has no deployed revision"
			default:
				comparison, err := compareChartVersions(revision.Version, version)
				if err != nil || comparison < 0 {
					decision.Action = PendingHookHold
				} else {
					decision.Action = PendingHookReplay
					decision.Hook = hook
				}
			}
			decisions = append(decisions, decision)
		}
	}
	return decisions
}

// pendingHookReleaseAction decides what happens to every pending post-upgrade
// hook of a release before each hook is considered on its own. The hooks of a
// chart named with --charts are dropped, so that a hook that keeps failing can
// be cleared. The hooks of a chart that is disabled, or that ingress-class
// does not select, are held, as dokku does not manage that release, unless
// every chart is forced, which drops them. An empty action leaves each hook to
// pendingHookActions, and the reason explains a hold or a drop.
func pendingHookReleaseAction(named bool, forceAll bool, enabled bool, selected bool) (PendingHookAction, string) {
	if named {
		return PendingHookDrop, "the chart is named with --charts"
	}

	reason := ""
	switch {
	case !enabled:
		reason = "the chart is disabled"
	case !selected:
		reason = "ingress-class does not select the chart"
	default:
		return "", ""
	}

	if forceAll {
		return PendingHookDrop, reason + " and every chart is forced"
	}
	return PendingHookHold, reason
}

// pendingHookReplayDue reports whether any pending post-upgrade hook of a
// release is replayed now, given its deployed revision
func pendingHookReplayDue(releaseName string, entries []string, registered map[string][]ChartHook, deployed Release) bool {
	decisions := pendingHookActions(
		map[string][]string{releaseName: entries},
		registered,
		map[string]Release{releaseName: deployed},
	)
	for _, decision := range decisions {
		if decision.Action == PendingHookReplay {
			return true
		}
	}
	return false
}

// findPostUpgradeHook returns the registered hook with a PostUpgrade func at version
func findPostUpgradeHook(hooks []ChartHook, version string) (ChartHook, bool) {
	for _, hook := range hooks {
		if hook.PostUpgrade == nil {
			continue
		}
		if hook.TargetVersion == version {
			return hook, true
		}
		if comparison, err := compareChartVersions(hook.TargetVersion, version); err == nil && comparison == 0 {
			return hook, true
		}
	}
	return ChartHook{}, false
}

// updatePendingHooks returns the pending hook entries left after a replay.
// An entry with a nil result succeeded or was dropped and is cleared; an entry
// whose replay failed or that was not processed is kept.
func updatePendingHooks(entries []string, results map[string]error) []string {
	remaining := []string{}
	for _, version := range entries {
		if err, ok := results[version]; ok && err == nil {
			continue
		}
		remaining = append(remaining, version)
	}
	return remaining
}

// addPendingHooks returns entries with each of versions appended once
func addPendingHooks(entries []string, versions []string) []string {
	out := append([]string{}, entries...)
	for _, version := range versions {
		if !slices.Contains(out, version) {
			out = append(out, version)
		}
	}
	return out
}
