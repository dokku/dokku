package scheduler_k3s

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"
	helmchart "helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/release"
)

// ChartTarget is the chart version selected for the cluster's Kubernetes version
type ChartTarget struct {
	// ClusterVersion is the lowest Kubernetes version running in the cluster
	ClusterVersion string

	// KubeVersion is the Kubernetes version range of the selected version
	KubeVersion string

	// LowestKubeVersion is the Kubernetes version range of the oldest known
	// chart version, used to explain why no version was selected
	LowestKubeVersion string

	// Version is the selected chart version, empty when no known version
	// supports the cluster's Kubernetes version
	Version string
}

// Compatible reports whether a chart version supports the cluster
func (t ChartTarget) Compatible() bool {
	return t.Version != ""
}

// chartVersions returns the pinned version of a chart followed by its fallbacks
func chartVersions(chart HelmChart) []HelmChartVersion {
	versions := []HelmChartVersion{{Version: chart.Version, KubeVersion: chart.KubeVersion}}
	return append(versions, chart.Fallbacks...)
}

// parseKubernetesVersion parses a Kubernetes version such as v1.36.7+k3s1,
// dropping the build metadata so that it does not affect range checks
func parseKubernetesVersion(version string) (*semver.Version, error) {
	parsed, err := semver.NewVersion(strings.TrimSpace(version))
	if err != nil {
		return nil, fmt.Errorf("Invalid Kubernetes version %q: %w", version, err)
	}

	withoutMetadata, err := parsed.SetMetadata("")
	if err != nil {
		return nil, fmt.Errorf("Invalid Kubernetes version %q: %w", version, err)
	}
	return &withoutMetadata, nil
}

// kubeVersionSatisfied reports whether clusterVersion is within constraint. An
// empty constraint is satisfied by every version, matching helm's handling of
// charts that do not declare a kubeVersion.
func kubeVersionSatisfied(constraint string, clusterVersion string) (bool, error) {
	if strings.TrimSpace(constraint) == "" {
		return true, nil
	}

	version, err := parseKubernetesVersion(clusterVersion)
	if err != nil {
		return false, err
	}

	parsedConstraint, err := semver.NewConstraint(constraint)
	if err != nil {
		return false, fmt.Errorf("Invalid Kubernetes version constraint %q: %w", constraint, err)
	}

	return parsedConstraint.Check(version), nil
}

// resolveChartTarget selects the newest known version of a chart whose
// Kubernetes version range includes clusterVersion
func resolveChartTarget(chart HelmChart, clusterVersion string) (ChartTarget, error) {
	target := ChartTarget{ClusterVersion: clusterVersion}
	for _, candidate := range chartVersions(chart) {
		target.LowestKubeVersion = candidate.KubeVersion
		ok, err := kubeVersionSatisfied(candidate.KubeVersion, clusterVersion)
		if err != nil {
			return ChartTarget{}, fmt.Errorf("Unable to check %s@%s: %w", chart.ReleaseName, candidate.Version, err)
		}

		if ok {
			target.KubeVersion = candidate.KubeVersion
			target.Version = candidate.Version
			return target, nil
		}
	}

	return target, nil
}

// compareChartVersions compares two chart versions by semver, treating a
// leading v as insignificant. It returns an error when either version is not
// valid semver.
func compareChartVersions(a string, b string) (int, error) {
	versionA, err := semver.NewVersion(a)
	if err != nil {
		return 0, fmt.Errorf("Invalid chart version %q: %w", a, err)
	}

	versionB, err := semver.NewVersion(b)
	if err != nil {
		return 0, fmt.Errorf("Invalid chart version %q: %w", b, err)
	}

	return versionA.Compare(versionB), nil
}

// ChartInstallPlan is a chart that preflight decided to install
type ChartInstallPlan struct {
	// Chart is the chart to install
	Chart HelmChart

	// Hooks are the upgrade hooks run on the way to the target version
	Hooks []ChartHook

	// InstalledRevision is the deployed release before the run, empty when
	// the release has no deployed revision
	InstalledRevision Release

	// PreflightAfterReplay is whether the hook preflights run after the
	// chart's pending post-upgrade hooks are replayed rather than while the
	// chart is planned, as a replay that has yet to run, such as a wait for
	// the chart to finish its own upgrade, would make them fail
	PreflightAfterReplay bool

	// ReplacesChart is the ingress chart not selected by ingress-class whose
	// release is uninstalled right before this chart is installed, when set
	ReplacesChart *HelmChart

	// Target is the chart version to install
	Target ChartTarget
}

// ingressChartPaths maps each ingress class to the chart that serves it
var ingressChartPaths = map[string]string{
	"nginx":   "ingress-nginx",
	"traefik": "traefik",
}

// otherIngressChart returns the ingress chart that ingressClass does not
// select, when chart is the ingress chart it does select
func otherIngressChart(chart HelmChart, ingressClass string, charts []HelmChart) (HelmChart, bool) {
	selected, ok := ingressChartPaths[ingressClass]
	if !ok || chart.ChartPath != selected {
		return HelmChart{}, false
	}

	for class, chartPath := range ingressChartPaths {
		if class == ingressClass {
			continue
		}
		for _, candidate := range charts {
			if candidate.ChartPath == chartPath {
				return candidate, true
			}
		}
	}
	return HelmChart{}, false
}

// PlanChartInstallsInput is the input for the planChartInstalls function
type PlanChartInstallsInput struct {
	// AllowDowngrade is whether a forced chart whose deployed version is newer
	// than the target is moved down to the target
	AllowDowngrade bool

	// Charts are the charts to consider, in install order
	Charts []HelmChart

	// Clientset is the Kubernetes client passed to read-only hook preflights
	Clientset KubernetesClient

	// ClusterVersion is the lowest Kubernetes version running in the cluster
	ClusterVersion string

	// DeferUnavailable is whether a chart that is enabled but not installed,
	// and has no version supporting ClusterVersion, is deferred rather than
	// reported as an error, along with every chart that requires it
	DeferUnavailable bool

	// Enabled returns whether a chart is enabled for the cluster, given its
	// deployed revision
	Enabled func(chart HelmChart, deployedRevision Release) (ChartEnabledState, error)

	// ExternalCluster is whether the cluster is not a dokku-managed k3s
	// cluster, which changes how errors say Kubernetes is upgraded
	ExternalCluster bool

	// ForceChartNames is the list of release names to install regardless of state
	ForceChartNames []string

	// ForceInstall is whether every chart should be installed regardless of state
	ForceInstall bool

	// IngressClass is the ingress class configured for the cluster
	IngressClass string

	// LoadChart returns a chart at a version without installing it
	LoadChart func(chart HelmChart, version string) (*helmchart.Chart, error)

	// Log receives the decision made for each chart
	Log func(chart HelmChart, decision ChartInstallDecision)

	// PendingHooks returns the pending post-upgrade hooks of a release, when set
	PendingHooks func(releaseName string) ([]string, error)

	// ReleaseState returns the deployed and newest revisions of a chart's release
	ReleaseState func(chart HelmChart) (ReleaseState, error)

	// SkipLiveChecks skips the checks that read the live cluster, the hook
	// preflights and the pending revision check, for release states that are
	// carried forward rather than real
	SkipLiveChecks bool

	// SkipPendingCheck skips the pending revision check of a chart to be
	// installed, and the warning for a skipped chart left pending, for
	// callers that already checked every enabled chart with
	// checkPendingReleases
	SkipPendingCheck bool

	// Values returns the helm values for a chart before any step transform,
	// when set
	Values func(chart HelmChart) (map[string]interface{}, error)
}

// planChartInstalls decides, without changing the cluster, which charts to
// install and at which version. Every problem found is returned together so
// that a run never stops partway through because of a chart that cannot be
// installed. The plans of charts without a problem are returned alongside the
// joined error.
func planChartInstalls(ctx context.Context, input PlanChartInstallsInput) ([]ChartInstallPlan, error) {
	loaded := map[string]*helmchart.Chart{}
	loadChart := func(chart HelmChart, version string) (*helmchart.Chart, error) {
		key := chart.ReleaseName + "@" + version
		if cached, ok := loaded[key]; ok {
			return cached, nil
		}

		chrt, err := input.LoadChart(chart, version)
		if err != nil {
			return nil, fmt.Errorf("Unable to read %s@%s: %w", chart.ReleaseName, version, err)
		}
		loaded[key] = chrt
		return chrt, nil
	}

	plans := []ChartInstallPlan{}
	deferred := map[string]bool{}
	failed := map[string]bool{}
	errs := []error{}
	for _, chart := range input.Charts {
		plan, err := planChartInstall(ctx, input, chart, loadChart)
		if errors.Is(err, errChartDeferred) {
			deferred[chart.ReleaseName] = true
			if err := warnDeferredIngressChart(input, chart); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if err != nil {
			failed[chart.ReleaseName] = true
			errs = append(errs, err)
			continue
		}
		if plan != nil {
			plans = append(plans, *plan)
		}
	}

	satisfied := []ChartInstallPlan{}
	for _, plan := range plans {
		if input.DeferUnavailable && requiresDeferredChart(plan.Chart, deferred) {
			if input.Log != nil {
				input.Log(plan.Chart, ChartInstallDecision{
					Reason: "Deferring chart: a chart it requires is deferred until the cluster is upgraded",
				})
			}
			continue
		}

		ok, err := checkChartRequirements(input, plan.Chart, plans, failed)
		if err != nil {
			errs = append(errs, err)
		}
		if !ok {
			continue
		}
		satisfied = append(satisfied, plan)
	}

	return satisfied, errors.Join(errs...)
}

// errChartDeferred is returned by planChartInstall for a chart deferred
// until the cluster runs a Kubernetes version it supports
var errChartDeferred = errors.New("chart deferred")

// requiresDeferredChart reports whether a chart requires a deferred chart
func requiresDeferredChart(chart HelmChart, deferred map[string]bool) bool {
	for _, required := range chart.Requires {
		if deferred[required] {
			return true
		}
	}
	return false
}

// warnDeferredIngressChart warns, through the input's Log, that the ingress
// chart not selected by ingress-class stays installed while the selected one
// is deferred
func warnDeferredIngressChart(input PlanChartInstallsInput, chart HelmChart) error {
	other, ok := otherIngressChart(chart, input.IngressClass, input.Charts)
	if !ok {
		return nil
	}

	state, err := input.ReleaseState(other)
	if err != nil {
		return fmt.Errorf("Unable to get release state for %s: %w", other.ReleaseName, err)
	}
	if state.Latest.Name == "" && state.Deployed.Name == "" {
		return nil
	}

	if input.Log != nil {
		input.Log(other, ChartInstallDecision{
			Reason:  fmt.Sprintf("Keeping chart installed, as ingress-class selects %s, which cannot be installed on Kubernetes %s. The switch completes once %s can be installed", chart.ReleaseName, input.ClusterVersion, chart.ReleaseName),
			Warning: true,
		})
	}
	return nil
}

// IngressReplacement is an ingress chart to uninstall because ingress-class
// selects the other ingress chart
type IngressReplacement struct {
	// Replaced is the ingress chart ingress-class does not select
	Replaced HelmChart

	// Selected is the ingress chart ingress-class selects
	Selected HelmChart
}

// unplannedIngressReplacement returns the ingress chart ingress-class does not
// select when its release exists while the selected ingress chart is enabled
// and already deployed, but has no plan in this run. A planned selected chart
// carries the replacement in its plan's ReplacesChart instead, and a selected
// chart that is not deployed, such as one deferred until the cluster is
// upgraded, keeps the other chart installed.
func unplannedIngressReplacement(input PlanChartInstallsInput, plans []ChartInstallPlan) (*IngressReplacement, error) {
	selectedPath, ok := ingressChartPaths[input.IngressClass]
	if !ok {
		return nil, nil
	}

	var selected *HelmChart
	for i := range input.Charts {
		if input.Charts[i].ChartPath == selectedPath {
			selected = &input.Charts[i]
			break
		}
	}
	if selected == nil {
		return nil, nil
	}

	for _, plan := range plans {
		if plan.Chart.ReleaseName == selected.ReleaseName {
			return nil, nil
		}
	}

	state, err := input.ReleaseState(*selected)
	if err != nil {
		return nil, fmt.Errorf("Unable to get release state for %s: %w", selected.ReleaseName, err)
	}
	if state.Deployed.Name == "" {
		return nil, nil
	}

	enabledState, err := input.Enabled(*selected, state.Deployed)
	if err != nil {
		return nil, err
	}
	if !enabledState.Enabled {
		return nil, nil
	}

	other, ok := otherIngressChart(*selected, input.IngressClass, input.Charts)
	if !ok {
		return nil, nil
	}

	otherState, err := input.ReleaseState(other)
	if err != nil {
		return nil, fmt.Errorf("Unable to get release state for %s: %w", other.ReleaseName, err)
	}
	if otherState.Latest.Name == "" {
		return nil, nil
	}

	return &IngressReplacement{Replaced: other, Selected: *selected}, nil
}

// checkChartRequirements checks that every chart a planned chart requires is
// enabled, and is either deployed or planned in the same run, returning
// whether they all are. An unsatisfied required chart whose own plan failed
// adds no error of its own, as its failure is already reported
func checkChartRequirements(input PlanChartInstallsInput, chart HelmChart, plans []ChartInstallPlan, failed map[string]bool) (bool, error) {
	ok := true
	errs := []error{}
	for _, required := range chart.Requires {
		status, err := chartRequirementStatus(input, required, plans)
		if err != nil {
			ok = false
			errs = append(errs, err)
			continue
		}
		if status != requirementSatisfied && failed[required] {
			ok = false
			continue
		}
		switch status {
		case requirementNotEnabled:
			ok = false
			errs = append(errs, fmt.Errorf("Chart %s requires chart %s, which is not enabled. Run 'scheduler-k3s:charts:enable %s', or 'scheduler-k3s:charts:disable %s'", chart.ReleaseName, required, required, chart.ReleaseName))
		case requirementNotInstalled:
			ok = false
			errs = append(errs, fmt.Errorf("Chart %s requires chart %s, which is enabled but is not deployed and will not be installed in this run. Resolve why %s is not installed, or run 'scheduler-k3s:charts:disable %s'", chart.ReleaseName, required, required, chart.ReleaseName))
		}
	}
	return ok, errors.Join(errs...)
}

// requirementStatus is the state of a chart that another chart requires
type requirementStatus int

const (
	// requirementSatisfied is a required chart that is enabled and either
	// deployed or planned in the same run
	requirementSatisfied requirementStatus = iota

	// requirementNotEnabled is a required chart that is not enabled
	requirementNotEnabled

	// requirementNotInstalled is a required chart that is enabled but neither
	// deployed nor planned in the same run
	requirementNotInstalled
)

// chartRequirementStatus returns whether a required chart is enabled and
// either deployed or in this run's plans
func chartRequirementStatus(input PlanChartInstallsInput, required string, plans []ChartInstallPlan) (requirementStatus, error) {
	var requiredChart *HelmChart
	for i := range input.Charts {
		if input.Charts[i].ReleaseName == required {
			requiredChart = &input.Charts[i]
			break
		}
	}
	if requiredChart == nil {
		return requirementNotEnabled, fmt.Errorf("Chart %s is required but is not a known chart", required)
	}

	state, err := input.ReleaseState(*requiredChart)
	if err != nil {
		return requirementNotEnabled, fmt.Errorf("Unable to get release state for %s: %w", required, err)
	}

	enabledState, err := input.Enabled(*requiredChart, state.Deployed)
	if err != nil {
		return requirementNotEnabled, err
	}
	if !enabledState.Enabled {
		return requirementNotEnabled, nil
	}

	if state.Deployed.Name != "" || state.Deployed.Deployed {
		return requirementSatisfied, nil
	}

	for _, plan := range plans {
		if plan.Chart.ReleaseName == required {
			return requirementSatisfied, nil
		}
	}
	return requirementNotInstalled, nil
}

// planChartInstall decides whether and how a single chart is installed,
// returning nil when the chart is skipped
func planChartInstall(ctx context.Context, input PlanChartInstallsInput, chart HelmChart, loadChart func(chart HelmChart, version string) (*helmchart.Chart, error)) (*ChartInstallPlan, error) {
	state, err := input.ReleaseState(chart)
	if err != nil {
		return nil, fmt.Errorf("Unable to get release state for %s: %w", chart.ReleaseName, err)
	}
	deployed := state.Deployed

	enabledState, err := input.Enabled(chart, deployed)
	if err != nil {
		return nil, err
	}

	target, err := resolveChartTarget(chart, input.ClusterVersion)
	if err != nil {
		return nil, err
	}

	decisionInput := ChartInstallDecisionInput{
		AllowDowngrade:    input.AllowDowngrade,
		Chart:             chart,
		Disabled:          !enabledState.Enabled,
		ExternalCluster:   input.ExternalCluster,
		ForceChartNames:   input.ForceChartNames,
		ForceInstall:      input.ForceInstall,
		IngressClass:      input.IngressClass,
		InstalledRevision: deployed,
		LatestFailed:      state.LatestFailed(),
		Target:            target,
	}

	forced := input.ForceInstall || slices.Contains(input.ForceChartNames, chart.ReleaseName)
	if enabledState.Enabled && chartSelectedByIngressClass(chart, input.IngressClass) && forced && !input.AllowDowngrade && deployed.Name != "" && target.Compatible() {
		if comparison, err := compareChartVersions(deployed.Version, target.Version); err == nil && comparison > 0 {
			chrt, err := loadChart(chart, deployed.Version)
			if err != nil {
				return nil, err
			}

			kubeVersion := chartKubeVersion(chrt)
			ok, err := kubeVersionSatisfied(kubeVersion, input.ClusterVersion)
			if err != nil {
				return nil, fmt.Errorf("Unable to check %s@%s: %w", chart.ReleaseName, deployed.Version, err)
			}
			decisionInput.InstalledKubeVersion = kubeVersion
			decisionInput.InstalledKubeVersionSatisfied = ok
		}
	}

	decision := chartInstallDecision(decisionInput)
	if decision.Err != nil && input.DeferUnavailable && enabledState.Enabled && !forced && deployed.Name == "" && !target.Compatible() {
		if input.Log != nil {
			input.Log(chart, ChartInstallDecision{
				Reason: fmt.Sprintf("Deferring chart: no version is compatible with Kubernetes %s, it is installed once the cluster is upgraded", input.ClusterVersion),
			})
		}
		logPendingReleaseSkipped(input, chart, state, enabledState.Enabled)
		return nil, errChartDeferred
	}

	if input.Log != nil {
		input.Log(chart, decision)
	}

	if decision.Err != nil {
		return nil, decision.Err
	}

	if !decision.Install {
		logPendingReleaseSkipped(input, chart, state, enabledState.Enabled)
		return nil, nil
	}

	if !input.SkipLiveChecks && !input.SkipPendingCheck && state.LatestPending() {
		return nil, errors.New(pendingReleaseHint(state.Latest))
	}

	if decision.Version != "" {
		target.Version = decision.Version
		target.KubeVersion = decisionInput.InstalledKubeVersion
	}

	hooks, err := selectChartHooks(chart.ReleaseName, deployed.Version, target.Version)
	if err != nil {
		return nil, err
	}

	plan := ChartInstallPlan{
		Chart:             chart,
		Hooks:             hooks,
		InstalledRevision: deployed,
		Target:            target,
	}

	if other, ok := otherIngressChart(chart, input.IngressClass, input.Charts); ok {
		otherState, err := input.ReleaseState(other)
		if err != nil {
			return nil, fmt.Errorf("Unable to get release state for %s: %w", other.ReleaseName, err)
		}
		if otherState.Latest.Name != "" {
			plan.ReplacesChart = &other
		}
	}

	if !input.SkipLiveChecks && input.PendingHooks != nil && !slices.Contains(input.ForceChartNames, chart.ReleaseName) {
		entries, err := input.PendingHooks(chart.ReleaseName)
		if err != nil {
			return nil, err
		}
		plan.PreflightAfterReplay = pendingHookReplayDue(chart.ReleaseName, entries, ChartHooks, deployed)
	}

	errs := []error{}
	for _, hook := range hooks {
		if hook.Preflight == nil || input.SkipLiveChecks || plan.PreflightAfterReplay {
			continue
		}
		if err := hook.Preflight(ctx, input.Clientset, chart, deployed); err != nil {
			errs = append(errs, fmt.Errorf("Preflight check for %s@%s failed: %w", chart.ReleaseName, hook.TargetVersion, err))
		}
	}

	values := map[string]interface{}{}
	if input.Values != nil {
		values, err = input.Values(chart)
		if err != nil {
			return nil, errors.Join(append(errs, err)...)
		}
	}

	for _, step := range chartUpgradeSteps(plan) {
		if err := checkChartUpgradeStep(chart, step, target, input.ClusterVersion, values, loadChart); err != nil {
			errs = append(errs, err)
		}
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	return &plan, nil
}

// checkChartUpgradeStep loads the chart a step installs and checks that it
// supports the cluster's Kubernetes version and that the step's values match
// the chart's schema, so that neither stops a run partway through
func checkChartUpgradeStep(chart HelmChart, step ChartUpgradeStep, target ChartTarget, clusterVersion string, values map[string]interface{}, loadChart func(chart HelmChart, version string) (*helmchart.Chart, error)) error {
	chrt, err := loadChart(chart, step.Version)
	if err != nil {
		return err
	}

	kubeVersion := chartKubeVersion(chrt)
	ok, err := kubeVersionSatisfied(kubeVersion, clusterVersion)
	if err != nil {
		return fmt.Errorf("Unable to check %s@%s: %w", chart.ReleaseName, step.Version, err)
	}

	if !ok {
		if isIntermediateStep(step.Version, target.Version) {
			return fmt.Errorf("Chart %s must be upgraded through %s, which requires Kubernetes %s, but the cluster runs %s", chart.ReleaseName, step.Version, kubeVersion, clusterVersion)
		}
		return fmt.Errorf("Chart %s@%s requires Kubernetes %s, but the cluster runs %s", chart.ReleaseName, step.Version, kubeVersion, clusterVersion)
	}

	stepValues, err := chartStepValues(chart, values, step)
	if err != nil {
		return fmt.Errorf("Error preparing values for %s@%s: %w", chart.ReleaseName, step.Version, err)
	}

	if err := validateChartValues(chrt, stepValues); err != nil {
		return fmt.Errorf("Values for %s@%s do not match the chart's schema: %w", chart.ReleaseName, step.Version, err)
	}

	return nil
}

// chartKubeVersion returns the kubeVersion a loaded chart declares
func chartKubeVersion(chrt *helmchart.Chart) string {
	if chrt == nil || chrt.Metadata == nil {
		return ""
	}
	return chrt.Metadata.KubeVersion
}

// validateChartValues coalesces values with the chart's defaults, as helm does
// when it installs the chart, and checks them against the chart's schema
func validateChartValues(chrt *helmchart.Chart, values map[string]interface{}) error {
	coalesced, err := chartutil.CoalesceValues(chrt, copyValues(values))
	if err != nil {
		return err
	}

	return chartutil.ValidateAgainstSchema(chrt, coalesced)
}

// checkPendingReleases returns an error for every enabled chart whose newest
// revision is left pending, whether or not the chart is installed at the
// current version, as any later step that installs it would fail
func checkPendingReleases(input PlanChartInstallsInput) error {
	errs := []error{}
	for _, chart := range input.Charts {
		state, err := input.ReleaseState(chart)
		if err != nil {
			errs = append(errs, fmt.Errorf("Unable to get release state for %s: %w", chart.ReleaseName, err))
			continue
		}
		if !state.LatestPending() || !chartSelectedByIngressClass(chart, input.IngressClass) {
			continue
		}

		enabledState, err := input.Enabled(chart, state.Deployed)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if enabledState.Enabled {
			errs = append(errs, errors.New(pendingReleaseHint(state.Latest)))
		}
	}
	return errors.Join(errs...)
}

// pendingReleaseSkipped reports whether a chart that this run does not
// install has a release whose newest revision is left pending while the
// chart is enabled and selected by ingress-class, so that a stuck release is
// surfaced even when it does not stop the run. It is false for callers that
// skip live or pending checks, as they report pending releases themselves.
func pendingReleaseSkipped(input PlanChartInstallsInput, chart HelmChart, state ReleaseState, enabled bool) bool {
	if input.SkipLiveChecks || input.SkipPendingCheck {
		return false
	}
	return enabled && state.LatestPending() && chartSelectedByIngressClass(chart, input.IngressClass)
}

// logPendingReleaseSkipped warns, through the input's Log, that a chart this
// run does not install has a release left pending, naming the command that
// clears it
func logPendingReleaseSkipped(input PlanChartInstallsInput, chart HelmChart, state ReleaseState, enabled bool) {
	if input.Log == nil || !pendingReleaseSkipped(input, chart, state, enabled) {
		return
	}
	input.Log(chart, ChartInstallDecision{
		Reason:  pendingReleaseHint(state.Latest),
		Warning: true,
	})
}

// planChartPath runs chart planning once per Kubernetes version a k3s
// upgrade passes through, from the lowest node version to the target, without
// changing the cluster. Each version starts from the release state the
// previous version's plans leave, so that a chart the path cannot carry from
// its installed version to the target is found before any node moves. A chart
// that is not installed and has no version supporting an intermediate version
// is deferred, and is only an error when the target cannot install it. Every
// enabled chart whose live release is left pending is an error once, at the
// first version, even when the path only installs it at a later version.
// Other checks that read the live cluster run only at the first version. Every
// error is prefixed with its Kubernetes version and all are returned together.
func planChartPath(ctx context.Context, base PlanChartInstallsInput, versions []string) error {
	carried := map[string]Release{}
	releaseState := base.ReleaseState
	errs := []error{}
	if len(versions) > 0 {
		if err := checkPendingReleases(base); err != nil {
			errs = append(errs, fmt.Errorf("Kubernetes %s: %w", versions[0], err))
		}
	}

	for i, version := range versions {
		input := base
		input.ClusterVersion = version
		input.DeferUnavailable = i < len(versions)-1
		input.SkipLiveChecks = i > 0
		input.SkipPendingCheck = true
		input.ReleaseState = func(chart HelmChart) (ReleaseState, error) {
			if carriedRelease, ok := carried[chart.ReleaseName]; ok {
				return ReleaseState{Deployed: carriedRelease, Latest: carriedRelease}, nil
			}
			return releaseState(chart)
		}

		plans, err := planChartInstalls(ctx, input)
		if err != nil {
			errs = append(errs, fmt.Errorf("Kubernetes %s: %w", version, err))
		}

		for _, plan := range plans {
			carried[plan.Chart.ReleaseName] = Release{
				Deployed:  true,
				Name:      plan.Chart.ReleaseName,
				Namespace: plan.Chart.Namespace,
				Status:    release.StatusDeployed,
				Version:   plan.Target.Version,
			}
		}
	}
	return errors.Join(errs...)
}
