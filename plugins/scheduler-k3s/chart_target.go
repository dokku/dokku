package scheduler_k3s

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Masterminds/semver/v3"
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

	// InstalledRevision is the release installed before the run
	InstalledRevision Release

	// Target is the chart version to install
	Target ChartTarget
}

// PlanChartInstallsInput is the input for the planChartInstalls function
type PlanChartInstallsInput struct {
	// Charts are the charts to consider, in install order
	Charts []HelmChart

	// ClusterVersion is the lowest Kubernetes version running in the cluster
	ClusterVersion string

	// ChartKubeVersion returns the kubeVersion a chart declares at a version
	ChartKubeVersion func(chart HelmChart, version string) (string, error)

	// Enabled returns whether a chart is enabled for the cluster
	Enabled func(chart HelmChart, installedRevision Release) (ChartEnabledState, error)

	// ForceChartNames is the list of release names to install regardless of state
	ForceChartNames []string

	// ForceInstall is whether every chart should be installed regardless of state
	ForceInstall bool

	// IngressClass is the ingress class configured for the cluster
	IngressClass string

	// InstalledRevision returns the release currently installed for a chart
	InstalledRevision func(chart HelmChart) (Release, error)

	// Log receives the decision made for each chart
	Log func(chart HelmChart, decision ChartInstallDecision)
}

// planChartInstalls decides, without changing the cluster, which charts to
// install and at which version. Every problem found is returned together so
// that a run never stops partway through because of a chart that cannot be
// installed.
func planChartInstalls(input PlanChartInstallsInput) ([]ChartInstallPlan, error) {
	plans := []ChartInstallPlan{}
	errs := []error{}
	for _, chart := range input.Charts {
		installedRevision, err := input.InstalledRevision(chart)
		if err != nil {
			errs = append(errs, fmt.Errorf("Unable to get installed revision for %s: %w", chart.ReleaseName, err))
			continue
		}

		enabledState, err := input.Enabled(chart, installedRevision)
		if err != nil {
			errs = append(errs, err)
			continue
		}

		target, err := resolveChartTarget(chart, input.ClusterVersion)
		if err != nil {
			errs = append(errs, err)
			continue
		}

		decision := chartInstallDecision(ChartInstallDecisionInput{
			Chart:             chart,
			Disabled:          !enabledState.Enabled,
			ForceChartNames:   input.ForceChartNames,
			ForceInstall:      input.ForceInstall,
			IngressClass:      input.IngressClass,
			InstalledRevision: installedRevision,
			Target:            target,
		})
		if input.Log != nil {
			input.Log(chart, decision)
		}

		if decision.Err != nil {
			errs = append(errs, decision.Err)
			continue
		}

		if !decision.Install {
			continue
		}

		hooks, err := selectChartHooks(chart.ReleaseName, installedRevision.Version, target.Version)
		if err != nil {
			errs = append(errs, err)
			continue
		}

		for _, hook := range hooks {
			if hook.SkipIntermediateUpgrade {
				continue
			}
			if comparison, err := compareChartVersions(hook.TargetVersion, target.Version); err == nil && comparison == 0 {
				continue
			}

			kubeVersion, err := input.ChartKubeVersion(chart, hook.TargetVersion)
			if err != nil {
				errs = append(errs, fmt.Errorf("Unable to read %s@%s: %w", chart.ReleaseName, hook.TargetVersion, err))
				continue
			}

			ok, err := kubeVersionSatisfied(kubeVersion, input.ClusterVersion)
			if err != nil {
				errs = append(errs, fmt.Errorf("Unable to check %s@%s: %w", chart.ReleaseName, hook.TargetVersion, err))
				continue
			}

			if !ok {
				errs = append(errs, fmt.Errorf("Chart %s must be upgraded through %s, which requires Kubernetes %s, but the cluster runs %s", chart.ReleaseName, hook.TargetVersion, kubeVersion, input.ClusterVersion))
			}
		}

		plans = append(plans, ChartInstallPlan{
			Chart:             chart,
			Hooks:             hooks,
			InstalledRevision: installedRevision,
			Target:            target,
		})
	}

	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}

	return plans, nil
}
