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

	// Enabled returns whether a chart is enabled for the cluster, given its
	// deployed revision
	Enabled func(chart HelmChart, deployedRevision Release) (ChartEnabledState, error)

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

	// ReleaseState returns the deployed and newest revisions of a chart's release
	ReleaseState func(chart HelmChart) (ReleaseState, error)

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
	errs := []error{}
	for _, chart := range input.Charts {
		plan, err := planChartInstall(ctx, input, chart, loadChart)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if plan != nil {
			plans = append(plans, *plan)
		}
	}

	satisfied := []ChartInstallPlan{}
	for _, plan := range plans {
		if err := checkChartRequirements(input, plan.Chart, plans); err != nil {
			errs = append(errs, err)
			continue
		}
		satisfied = append(satisfied, plan)
	}

	return satisfied, errors.Join(errs...)
}

// checkChartRequirements checks that every chart a planned chart requires is
// enabled, and is either deployed or planned in the same run
func checkChartRequirements(input PlanChartInstallsInput, chart HelmChart, plans []ChartInstallPlan) error {
	errs := []error{}
	for _, required := range chart.Requires {
		satisfied, err := chartRequirementSatisfied(input, required, plans)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !satisfied {
			errs = append(errs, fmt.Errorf("Chart %s requires chart %s, which is not enabled or will not be installed. Run 'scheduler-k3s:charts:enable %s', or 'scheduler-k3s:charts:disable %s'", chart.ReleaseName, required, required, chart.ReleaseName))
		}
	}
	return errors.Join(errs...)
}

// chartRequirementSatisfied reports whether a required chart is enabled and
// either deployed or in this run's plans
func chartRequirementSatisfied(input PlanChartInstallsInput, required string, plans []ChartInstallPlan) (bool, error) {
	var requiredChart *HelmChart
	for i := range input.Charts {
		if input.Charts[i].ReleaseName == required {
			requiredChart = &input.Charts[i]
			break
		}
	}
	if requiredChart == nil {
		return false, fmt.Errorf("Chart %s is required but is not a known chart", required)
	}

	state, err := input.ReleaseState(*requiredChart)
	if err != nil {
		return false, fmt.Errorf("Unable to get release state for %s: %w", required, err)
	}

	enabledState, err := input.Enabled(*requiredChart, state.Deployed)
	if err != nil {
		return false, err
	}
	if !enabledState.Enabled {
		return false, nil
	}

	if state.Deployed.Name != "" {
		return true, nil
	}

	for _, plan := range plans {
		if plan.Chart.ReleaseName == required {
			return true, nil
		}
	}
	return false, nil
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
		ForceChartNames:   input.ForceChartNames,
		ForceInstall:      input.ForceInstall,
		IngressClass:      input.IngressClass,
		InstalledRevision: deployed,
		LatestFailed:      state.LatestFailed(),
		Target:            target,
	}

	forced := input.ForceInstall || slices.Contains(input.ForceChartNames, chart.ReleaseName)
	if enabledState.Enabled && forced && !input.AllowDowngrade && deployed.Name != "" && target.Compatible() {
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
	if input.Log != nil {
		input.Log(chart, decision)
	}

	if decision.Err != nil {
		return nil, decision.Err
	}

	if !decision.Install {
		return nil, nil
	}

	if state.LatestPending() {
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

	errs := []error{}
	for _, hook := range hooks {
		if hook.Preflight == nil {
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
