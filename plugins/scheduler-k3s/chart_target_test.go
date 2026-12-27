package scheduler_k3s

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/Masterminds/semver/v3"
	helmchart "helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/release"
)

func TestKubeVersionSatisfied(t *testing.T) {
	cases := []struct {
		name           string
		constraint     string
		clusterVersion string
		want           bool
		wantErr        bool
	}{
		{name: "empty constraint is always satisfied", constraint: "", clusterVersion: "v1.20.0", want: true},
		{name: "at the minimum", constraint: ">=1.30.0-0", clusterVersion: "v1.30.0", want: true},
		{name: "above the minimum", constraint: ">=1.30.0-0", clusterVersion: "v1.36.7", want: true},
		{name: "below the minimum", constraint: ">=1.30.0-0", clusterVersion: "v1.29.15", want: false},
		{name: "k3s build metadata is ignored", constraint: ">=1.36.0-0", clusterVersion: "v1.36.7+k3s1", want: true},
		{name: "prerelease clusters satisfy -0 constraints", constraint: ">=1.30.0-0", clusterVersion: "v1.30.0-rc.1", want: true},
		{name: "chart style constraint", constraint: ">= 1.22.0-0", clusterVersion: "v1.21.3+k3s1", want: false},
		{name: "invalid cluster version", constraint: ">=1.30.0-0", clusterVersion: "not-a-version", wantErr: true},
		{name: "invalid constraint", constraint: ">=>1.30", clusterVersion: "v1.30.0", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := kubeVersionSatisfied(tc.constraint, tc.clusterVersion)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got %t", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("kubeVersionSatisfied(%q, %q) = %t, want %t", tc.constraint, tc.clusterVersion, got, tc.want)
			}
		})
	}
}

func TestResolveChartTarget(t *testing.T) {
	chart := HelmChart{
		ReleaseName: "example",
		Version:     "3.0.0",
		KubeVersion: ">=1.33.0-0",
		Fallbacks: []HelmChartVersion{
			{Version: "2.0.0", KubeVersion: ">=1.29.0-0"},
			{Version: "1.0.0", KubeVersion: ">=1.25.0-0"},
		},
	}

	cases := []struct {
		name           string
		clusterVersion string
		wantVersion    string
		wantCompatible bool
	}{
		{name: "pin selected on a new cluster", clusterVersion: "v1.36.7+k3s1", wantVersion: "3.0.0", wantCompatible: true},
		{name: "pin selected at its minimum", clusterVersion: "v1.33.0", wantVersion: "3.0.0", wantCompatible: true},
		{name: "first fallback selected", clusterVersion: "v1.32.4+k3s1", wantVersion: "2.0.0", wantCompatible: true},
		{name: "last fallback selected", clusterVersion: "v1.26.1", wantVersion: "1.0.0", wantCompatible: true},
		{name: "nothing selected below every minimum", clusterVersion: "v1.24.17+k3s1", wantVersion: "", wantCompatible: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target, err := resolveChartTarget(chart, tc.clusterVersion)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if target.Version != tc.wantVersion {
				t.Errorf("Version = %q, want %q", target.Version, tc.wantVersion)
			}
			if target.Compatible() != tc.wantCompatible {
				t.Errorf("Compatible() = %t, want %t", target.Compatible(), tc.wantCompatible)
			}
			if target.ClusterVersion != tc.clusterVersion {
				t.Errorf("ClusterVersion = %q, want %q", target.ClusterVersion, tc.clusterVersion)
			}
			if !tc.wantCompatible && target.LowestKubeVersion != ">=1.25.0-0" {
				t.Errorf("LowestKubeVersion = %q, want >=1.25.0-0", target.LowestKubeVersion)
			}
		})
	}
}

func TestResolveChartTargetForBundledCharts(t *testing.T) {
	clusterVersions := []string{
		"v1.24.17+k3s1",
		"v1.25.16+k3s4",
		"v1.29.15+k3s1",
		"v1.30.14+k3s2",
		"v1.32.6+k3s1",
		"v1.33.6+k3s1",
		"v1.36.7+k3s1",
		"v1.37.4+k3s1",
	}

	for _, clusterVersion := range clusterVersions {
		t.Run(clusterVersion, func(t *testing.T) {
			for _, chart := range HelmCharts {
				want := newestBundledChartVersion(t, chart, clusterVersion)
				target, err := resolveChartTarget(chart, clusterVersion)
				if err != nil {
					t.Fatalf("unexpected error for %s: %v", chart.ReleaseName, err)
				}
				if target.Version != want {
					t.Errorf("%s resolved to %q, want %q", chart.ReleaseName, target.Version, want)
				}
			}
		})
	}
}

// bundledKubeMinimum matches the minimum Kubernetes version of a bundled
// chart's kube_version constraint
var bundledKubeMinimum = regexp.MustCompile(`^>=\s*v?([0-9]+\.[0-9]+\.[0-9]+)`)

// newestBundledChartVersion returns the newest of a chart's version and
// fallbacks whose minimum Kubernetes version is at or below clusterVersion,
// or an empty string when none is
func newestBundledChartVersion(t *testing.T, chart HelmChart, clusterVersion string) string {
	t.Helper()
	cluster, err := parseKubernetesVersion(clusterVersion)
	if err != nil {
		t.Fatalf("invalid cluster version %q: %v", clusterVersion, err)
	}

	newest := ""
	for _, candidate := range chartVersions(chart) {
		match := bundledKubeMinimum.FindStringSubmatch(candidate.KubeVersion)
		if match == nil {
			t.Fatalf("%s@%s has kube_version %q without a minimum", chart.ReleaseName, candidate.Version, candidate.KubeVersion)
		}
		minimum, err := semver.NewVersion(match[1])
		if err != nil {
			t.Fatalf("%s@%s has an invalid kube_version minimum %q: %v", chart.ReleaseName, candidate.Version, match[1], err)
		}
		if minimum.GreaterThan(cluster) {
			continue
		}
		if newest == "" {
			newest = candidate.Version
			continue
		}
		comparison, err := compareChartVersions(candidate.Version, newest)
		if err != nil {
			t.Fatalf("unable to compare %s versions: %v", chart.ReleaseName, err)
		}
		if comparison > 0 {
			newest = candidate.Version
		}
	}
	return newest
}

func TestCompareChartVersions(t *testing.T) {
	cases := []struct {
		a, b    string
		want    int
		wantErr bool
	}{
		{a: "v1.13.3", b: "1.13.3", want: 0},
		{a: "1.14.7", b: "v1.13.3", want: 1},
		{a: "2.17.3", b: "2.21.1", want: -1},
		{a: "not-a-version", b: "1.0.0", wantErr: true},
	}

	for _, tc := range cases {
		got, err := compareChartVersions(tc.a, tc.b)
		if tc.wantErr {
			if err == nil {
				t.Errorf("compareChartVersions(%q, %q) expected an error", tc.a, tc.b)
			}
			continue
		}
		if err != nil {
			t.Errorf("compareChartVersions(%q, %q) unexpected error: %v", tc.a, tc.b, err)
			continue
		}
		if got != tc.want {
			t.Errorf("compareChartVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

// fixtureChart builds a minimal loaded chart declaring kubeVersion
func fixtureChart(name string, version string, kubeVersion string) *helmchart.Chart {
	return &helmchart.Chart{
		Metadata: &helmchart.Metadata{
			APIVersion:  helmchart.APIVersionV2,
			KubeVersion: kubeVersion,
			Name:        name,
			Version:     version,
		},
	}
}

// planFixture builds a PlanChartInstallsInput backed by in-memory state.
// Charts load with the kubeVersion in kubeVersions keyed by name@version,
// defaulting for the chart's pinned and fallback versions to the kubeVersion
// dependencies.json lists for them.
func planFixture(charts []HelmChart, clusterVersion string, installed map[string]Release, kubeVersions map[string]string) PlanChartInstallsInput {
	return PlanChartInstallsInput{
		Charts:         charts,
		ClusterVersion: clusterVersion,
		LoadChart: func(chart HelmChart, version string) (*helmchart.Chart, error) {
			if value, ok := kubeVersions[chart.ReleaseName+"@"+version]; ok {
				return fixtureChart(chart.ReleaseName, version, value), nil
			}
			for _, candidate := range chartVersions(chart) {
				if candidate.Version == version {
					return fixtureChart(chart.ReleaseName, version, candidate.KubeVersion), nil
				}
			}
			return nil, errors.New("unexpected chart lookup " + chart.ReleaseName + "@" + version)
		},
		Enabled: func(chart HelmChart, deployedRevision Release) (ChartEnabledState, error) {
			return resolveChartEnabled(chart, "", deployedRevision.Name != "")
		},
		ReleaseState: func(chart HelmChart) (ReleaseState, error) {
			revision := installed[chart.ReleaseName]
			return ReleaseState{Deployed: revision, Latest: revision}, nil
		},
	}
}

func TestPlanChartInstalls(t *testing.T) {
	previous := ChartHooks
	t.Cleanup(func() { ChartHooks = previous })

	ChartHooks = map[string][]ChartHook{
		"stepped": {makeHook("1.1.0"), makeHook("1.2.0")},
	}

	stepped := HelmChart{ReleaseName: "stepped", ChartPath: "stepped", Version: "1.2.0", KubeVersion: ">=1.25.0-0", DefaultEnabled: true}
	modern := HelmChart{ReleaseName: "modern", ChartPath: "modern", Version: "2.0.0", KubeVersion: ">=1.33.0-0", DefaultEnabled: true}
	optional := HelmChart{ReleaseName: "optional", ChartPath: "optional", Version: "1.0.0", DefaultEnabled: false}

	t.Run("plans every installable chart and its hooks", func(t *testing.T) {
		input := planFixture(
			[]HelmChart{stepped, modern, optional},
			"v1.36.7+k3s1",
			map[string]Release{"stepped": {Name: "stepped", Version: "1.0.0"}},
			map[string]string{"stepped@1.1.0": ">=1.21.0-0"},
		)

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 2 {
			t.Fatalf("expected 2 plans, got %d", len(plans))
		}
		if plans[0].Chart.ReleaseName != "stepped" || !equalStrings(versionsOf(plans[0].Hooks), []string{"1.1.0", "1.2.0"}) {
			t.Errorf("unexpected stepped plan: %+v", plans[0])
		}
		if plans[1].Chart.ReleaseName != "modern" || plans[1].Target.Version != "2.0.0" {
			t.Errorf("unexpected modern plan: %+v", plans[1])
		}
	})

	t.Run("collects every error before changing anything", func(t *testing.T) {
		input := planFixture(
			[]HelmChart{stepped, modern},
			"v1.30.0",
			map[string]Release{"stepped": {Name: "stepped", Version: "1.0.0"}},
			map[string]string{"stepped@1.1.0": ">=1.31.0-0"},
		)

		plans, err := planChartInstalls(context.Background(), input)
		if err == nil {
			t.Fatalf("expected an error, got plans %+v", plans)
		}
		if !strings.Contains(err.Error(), "Chart stepped must be upgraded through 1.1.0, which requires Kubernetes >=1.31.0-0") {
			t.Errorf("missing intermediate step error: %v", err)
		}
		if !strings.Contains(err.Error(), "Chart modern requires Kubernetes >=1.33.0-0, but the cluster runs v1.30.0") {
			t.Errorf("missing incompatible chart error: %v", err)
		}
	})

	t.Run("an installed chart with no compatible version is skipped", func(t *testing.T) {
		input := planFixture(
			[]HelmChart{modern},
			"v1.30.0",
			map[string]Release{"modern": {Name: "modern", Version: "1.0.0"}},
			nil,
		)

		decisions := []ChartInstallDecision{}
		input.Log = func(chart HelmChart, decision ChartInstallDecision) {
			decisions = append(decisions, decision)
		}

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 0 {
			t.Fatalf("expected no plans, got %+v", plans)
		}
		if len(decisions) != 1 || !decisions[0].Warning {
			t.Errorf("expected a single warning decision, got %+v", decisions)
		}
	})

	t.Run("a fresh install does not look up intermediate versions", func(t *testing.T) {
		input := planFixture([]HelmChart{stepped}, "v1.25.0", map[string]Release{}, nil)

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 1 || len(plans[0].Hooks) != 0 {
			t.Fatalf("expected a single plan without hooks, got %+v", plans)
		}
	})

	t.Run("release state errors are reported", func(t *testing.T) {
		input := planFixture([]HelmChart{stepped}, "v1.25.0", nil, nil)
		input.ReleaseState = func(chart HelmChart) (ReleaseState, error) {
			return ReleaseState{}, errors.New("boom")
		}

		if _, err := planChartInstalls(context.Background(), input); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("expected the revision error, got %v", err)
		}
	})

}

func TestPlanChartInstallsReturnsSuccessfulPlansWithErrors(t *testing.T) {
	good := HelmChart{ReleaseName: "good", ChartPath: "good", Version: "1.0.0", DefaultEnabled: true}
	bad := HelmChart{ReleaseName: "bad", ChartPath: "bad", Version: "2.0.0", KubeVersion: ">=1.33.0-0", DefaultEnabled: true}

	input := planFixture([]HelmChart{bad, good}, "v1.30.0", map[string]Release{}, nil)
	plans, err := planChartInstalls(context.Background(), input)
	if err == nil || !strings.Contains(err.Error(), "Chart bad requires Kubernetes >=1.33.0-0") {
		t.Fatalf("expected the incompatible chart error, got %v", err)
	}
	if len(plans) != 1 || plans[0].Chart.ReleaseName != "good" {
		t.Fatalf("expected the good chart to be planned, got %+v", plans)
	}
}

func TestPlanChartInstallsReleaseState(t *testing.T) {
	previous := ChartHooks
	t.Cleanup(func() { ChartHooks = previous })

	ChartHooks = map[string][]ChartHook{
		"stepped": {makeHook("1.1.0"), makeHook("1.2.0")},
	}
	stepped := HelmChart{ReleaseName: "stepped", ChartPath: "stepped", Namespace: "stepped", Version: "1.2.0", DefaultEnabled: true}
	kubeVersions := map[string]string{"stepped@1.1.0": ""}

	t.Run("a failed newest revision is reinstalled at the target with hooks from the deployed version", func(t *testing.T) {
		input := planFixture([]HelmChart{stepped}, "v1.30.0", nil, kubeVersions)
		input.ReleaseState = func(chart HelmChart) (ReleaseState, error) {
			return ReleaseState{
				Deployed: Release{Name: "stepped", Version: "1.0.0", Status: release.StatusDeployed},
				Latest:   Release{Name: "stepped", Version: "1.2.0", Status: release.StatusFailed},
			}, nil
		}

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 1 || plans[0].Target.Version != "1.2.0" || !equalStrings(versionsOf(plans[0].Hooks), []string{"1.1.0", "1.2.0"}) {
			t.Fatalf("unexpected plans: %+v", plans)
		}
	})

	t.Run("a failed newest revision at the target is reinstalled", func(t *testing.T) {
		input := planFixture([]HelmChart{stepped}, "v1.30.0", nil, kubeVersions)
		input.ReleaseState = func(chart HelmChart) (ReleaseState, error) {
			return ReleaseState{
				Deployed: Release{Name: "stepped", Version: "1.2.0", Status: release.StatusDeployed},
				Latest:   Release{Name: "stepped", Version: "1.2.0", Status: release.StatusFailed},
			}, nil
		}

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 1 || len(plans[0].Hooks) != 0 {
			t.Fatalf("expected a reinstall without hooks, got %+v", plans)
		}
	})

	t.Run("an uninstalling newest revision is a preflight error naming the uninstall command", func(t *testing.T) {
		input := planFixture([]HelmChart{stepped}, "v1.30.0", nil, kubeVersions)
		input.ReleaseState = func(chart HelmChart) (ReleaseState, error) {
			return ReleaseState{
				Latest: Release{Name: "stepped", Namespace: "stepped", Version: "1.2.0", Status: release.StatusUninstalling},
			}, nil
		}

		plans, err := planChartInstalls(context.Background(), input)
		if err == nil || !strings.Contains(err.Error(), "helm -n stepped uninstall stepped") {
			t.Fatalf("expected the uninstall hint, got %v", err)
		}
		if len(plans) != 0 {
			t.Fatalf("expected no plans, got %+v", plans)
		}
	})

	t.Run("a pending newest revision is a preflight error naming the rollback command", func(t *testing.T) {
		input := planFixture([]HelmChart{stepped}, "v1.30.0", nil, kubeVersions)
		input.ReleaseState = func(chart HelmChart) (ReleaseState, error) {
			return ReleaseState{
				Deployed: Release{Name: "stepped", Namespace: "stepped", Version: "1.0.0", Status: release.StatusDeployed},
				Latest:   Release{Name: "stepped", Namespace: "stepped", Version: "1.2.0", Status: release.StatusPendingUpgrade},
			}, nil
		}

		plans, err := planChartInstalls(context.Background(), input)
		if err == nil || !strings.Contains(err.Error(), "helm -n stepped rollback stepped") {
			t.Fatalf("expected the rollback hint, got %v", err)
		}
		if len(plans) != 0 {
			t.Fatalf("expected no plans, got %+v", plans)
		}
	})
}

func TestPlanChartInstallsValidatesSchema(t *testing.T) {
	schema := []byte(`{
  "$schema": "http://json-schema.org/draft-07/schema#",
  "type": "object",
  "required": ["replicas"],
  "properties": {"replicas": {"type": "integer"}}
}`)
	chart := HelmChart{ReleaseName: "schema", ChartPath: "schema", Version: "1.0.0", DefaultEnabled: true}
	loadChart := func(defaults map[string]interface{}) func(chart HelmChart, version string) (*helmchart.Chart, error) {
		return func(chart HelmChart, version string) (*helmchart.Chart, error) {
			loaded := fixtureChart(chart.ReleaseName, version, "")
			loaded.Schema = schema
			loaded.Values = defaults
			return loaded, nil
		}
	}

	t.Run("values that do not match the schema fail preflight", func(t *testing.T) {
		input := planFixture([]HelmChart{chart}, "v1.30.0", nil, nil)
		input.LoadChart = loadChart(map[string]interface{}{"replicas": 1})
		input.Values = func(chart HelmChart) (map[string]interface{}, error) {
			return map[string]interface{}{"replicas": "two"}, nil
		}

		_, err := planChartInstalls(context.Background(), input)
		if err == nil || !strings.Contains(err.Error(), "Values for schema@1.0.0 do not match the chart's schema") {
			t.Fatalf("expected a schema error, got %v", err)
		}
	})

	t.Run("a required field satisfied by the chart defaults passes", func(t *testing.T) {
		input := planFixture([]HelmChart{chart}, "v1.30.0", nil, nil)
		input.LoadChart = loadChart(map[string]interface{}{"replicas": 1})
		input.Values = func(chart HelmChart) (map[string]interface{}, error) {
			return map[string]interface{}{}, nil
		}

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 1 {
			t.Fatalf("expected a plan, got %+v", plans)
		}
	})
}

func TestPlanChartInstallsForcedNewerRelease(t *testing.T) {
	chart := HelmChart{
		ReleaseName:    "capped",
		ChartPath:      "capped",
		Version:        "3.0.0",
		KubeVersion:    ">=1.33.0-0",
		DefaultEnabled: true,
		Fallbacks:      []HelmChartVersion{{Version: "2.0.0", KubeVersion: ">=1.29.0-0"}},
	}
	installed := map[string]Release{"capped": {Name: "capped", Version: "3.0.0"}}

	t.Run("reinstalls at the deployed version when it supports the cluster", func(t *testing.T) {
		input := planFixture([]HelmChart{chart}, "v1.30.0", installed, map[string]string{"capped@3.0.0": ">=1.29.0-0"})
		input.ForceChartNames = []string{"capped"}

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 1 || plans[0].Target.Version != "3.0.0" {
			t.Fatalf("expected a reinstall at 3.0.0, got %+v", plans)
		}
	})

	t.Run("is a preflight error when the deployed version does not support the cluster", func(t *testing.T) {
		input := planFixture([]HelmChart{chart}, "v1.30.0", installed, nil)
		input.ForceChartNames = []string{"capped"}

		_, err := planChartInstalls(context.Background(), input)
		if err == nil || !strings.Contains(err.Error(), "--allow-downgrade") {
			t.Fatalf("expected the allow-downgrade hint, got %v", err)
		}
	})

	t.Run("moves down to the target with AllowDowngrade", func(t *testing.T) {
		input := planFixture([]HelmChart{chart}, "v1.30.0", installed, nil)
		input.ForceChartNames = []string{"capped"}
		input.AllowDowngrade = true

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 1 || plans[0].Target.Version != "2.0.0" {
			t.Fatalf("expected a downgrade to 2.0.0, got %+v", plans)
		}
	})
}

func TestPlanChartInstallsForcedUnselectedIngressChart(t *testing.T) {
	chart := HelmChart{
		ReleaseName:    "traefik",
		ChartPath:      "traefik",
		Version:        "3.0.0",
		KubeVersion:    ">=1.33.0-0",
		DefaultEnabled: true,
		Fallbacks:      []HelmChartVersion{{Version: "2.0.0", KubeVersion: ">=1.29.0-0"}},
	}
	installed := map[string]Release{"traefik": {Name: "traefik", Version: "3.0.0"}}

	input := planFixture([]HelmChart{chart}, "v1.30.0", installed, nil)
	input.ForceInstall = true
	input.IngressClass = "nginx"
	loads := 0
	input.LoadChart = func(chart HelmChart, version string) (*helmchart.Chart, error) {
		loads++
		return nil, errors.New("unexpected chart download " + chart.ReleaseName + "@" + version)
	}

	plans, err := planChartInstalls(context.Background(), input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(plans) != 0 {
		t.Errorf("expected the unselected ingress chart to be skipped, got %+v", plans)
	}
	if loads != 0 {
		t.Errorf("expected no chart download for the unselected ingress chart, got %d", loads)
	}
}

func TestPlanChartInstallsRunsHookPreflight(t *testing.T) {
	previous := ChartHooks
	t.Cleanup(func() { ChartHooks = previous })

	calls := 0
	ChartHooks = map[string][]ChartHook{
		"checked": {{
			TargetVersion: "1.1.0",
			Preflight: func(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error {
				calls++
				return errors.New("not ready")
			},
		}},
	}
	chart := HelmChart{ReleaseName: "checked", ChartPath: "checked", Version: "1.1.0", DefaultEnabled: true}
	input := planFixture([]HelmChart{chart}, "v1.30.0", map[string]Release{"checked": {Name: "checked", Version: "1.0.0"}}, nil)

	_, err := planChartInstalls(context.Background(), input)
	if err == nil || !strings.Contains(err.Error(), "not ready") {
		t.Fatalf("expected the preflight error, got %v", err)
	}
	if calls != 1 {
		t.Errorf("expected the preflight to run once, ran %d times", calls)
	}
}

func TestPlanChartInstallsRefusesUnknownInstalledVersion(t *testing.T) {
	previous := ChartHooks
	t.Cleanup(func() { ChartHooks = previous })

	calls := 0
	ChartHooks = map[string][]ChartHook{
		"hooked": {{
			TargetVersion: "1.1.0",
			Preflight: func(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error {
				calls++
				return nil
			},
			PreUpgrade: func(context.Context, KubernetesClient, HelmChart, Release) error { return nil },
		}},
	}
	chart := HelmChart{ReleaseName: "hooked", ChartPath: "hooked", Namespace: "hooked-system", Version: "1.1.0", DefaultEnabled: true}

	cases := []struct {
		name   string
		mutate func(input *PlanChartInstallsInput)
	}{
		{name: "unforced", mutate: func(input *PlanChartInstallsInput) {}},
		{name: "every chart forced", mutate: func(input *PlanChartInstallsInput) { input.ForceInstall = true }},
		{name: "named with --charts", mutate: func(input *PlanChartInstallsInput) { input.ForceChartNames = []string{"hooked"} }},
		{name: "named with --charts and --allow-downgrade", mutate: func(input *PlanChartInstallsInput) {
			input.ForceChartNames = []string{"hooked"}
			input.AllowDowngrade = true
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls = 0
			input := planFixture([]HelmChart{chart}, "v1.30.0", map[string]Release{"hooked": {Name: "hooked", Namespace: "hooked-system"}}, nil)
			tc.mutate(&input)

			plans, err := planChartInstalls(context.Background(), input)
			if err == nil || !strings.Contains(err.Error(), "Chart hooked is deployed as release hooked in namespace hooked-system, but its installed chart version is unknown") {
				t.Fatalf("expected the unknown version error, got %v", err)
			}
			if len(plans) != 0 {
				t.Errorf("expected no plans, got %+v", plans)
			}
			if calls != 0 {
				t.Errorf("expected no hook preflight, ran %d times", calls)
			}
		})
	}

	t.Run("an upgrade path reports it", func(t *testing.T) {
		input := planFixture([]HelmChart{chart}, "", map[string]Release{"hooked": {Name: "hooked", Namespace: "hooked-system"}}, nil)

		err := planChartPath(context.Background(), input, []string{"v1.30.0", "v1.31.0"})
		if err == nil || !strings.Contains(err.Error(), "Kubernetes v1.30.0: Chart hooked is deployed as release hooked in namespace hooked-system, but its installed chart version is unknown") {
			t.Fatalf("expected the unknown version error, got %v", err)
		}
	})

	t.Run("a known installed version is planned with its hooks", func(t *testing.T) {
		calls = 0
		input := planFixture([]HelmChart{chart}, "v1.30.0", map[string]Release{"hooked": {Name: "hooked", Namespace: "hooked-system", Version: "1.0.0"}}, nil)

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 1 || !equalStrings(versionsOf(plans[0].Hooks), []string{"1.1.0"}) {
			t.Fatalf("expected a single plan with the 1.1.0 hook, got %+v", plans)
		}
		if calls != 1 {
			t.Errorf("expected the hook preflight to run once, ran %d times", calls)
		}
	})

	t.Run("a chart that is not installed is planned without hooks", func(t *testing.T) {
		calls = 0
		input := planFixture([]HelmChart{chart}, "v1.30.0", map[string]Release{}, nil)

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 1 || len(plans[0].Hooks) != 0 {
			t.Fatalf("expected a single plan without hooks, got %+v", plans)
		}
	})
}

func TestPlanChartInstallsDefersPreflightUntilReplay(t *testing.T) {
	previous := ChartHooks
	t.Cleanup(func() { ChartHooks = previous })

	calls := 0
	noop := func(context.Context, KubernetesClient, HelmChart, Release) error { return nil }
	ChartHooks = map[string][]ChartHook{
		"checked": {
			{TargetVersion: "1.1.0", PostUpgrade: noop},
			{
				TargetVersion: "1.2.0",
				Preflight: func(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error {
					calls++
					return errors.New("not migrated")
				},
			},
		},
	}
	chart := HelmChart{ReleaseName: "checked", ChartPath: "checked", Version: "1.2.0", DefaultEnabled: true}
	newInput := func(pending []string) PlanChartInstallsInput {
		input := planFixture([]HelmChart{chart}, "v1.30.0", map[string]Release{"checked": {Name: "checked", Version: "1.1.0"}}, nil)
		input.PendingHooks = func(releaseName string) ([]string, error) {
			return pending, nil
		}
		return input
	}

	t.Run("a pending replay at the deployed version defers the preflight", func(t *testing.T) {
		calls = 0
		plans, err := planChartInstalls(context.Background(), newInput([]string{"1.1.0"}))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if calls != 0 {
			t.Errorf("expected no preflight while planning, ran %d times", calls)
		}
		if len(plans) != 1 || !plans[0].PreflightAfterReplay {
			t.Fatalf("expected a plan with its preflight after the replay, got %+v", plans)
		}

		err = runDeferredChartPreflights(context.Background(), KubernetesClient{}, plans)
		if err == nil || !strings.Contains(err.Error(), "not migrated") {
			t.Fatalf("expected the deferred preflight error, got %v", err)
		}
		if calls != 1 {
			t.Errorf("expected the deferred preflight to run once, ran %d times", calls)
		}
	})

	t.Run("a held pending hook above the deployed version keeps the preflight", func(t *testing.T) {
		calls = 0
		_, err := planChartInstalls(context.Background(), newInput([]string{"1.2.0"}))
		if err == nil || !strings.Contains(err.Error(), "not migrated") {
			t.Fatalf("expected the preflight error, got %v", err)
		}
	})

	t.Run("a chart named with --charts drops its hooks and keeps the preflight", func(t *testing.T) {
		calls = 0
		input := newInput([]string{"1.1.0"})
		input.ForceChartNames = []string{"checked"}
		_, err := planChartInstalls(context.Background(), input)
		if err == nil || !strings.Contains(err.Error(), "not migrated") {
			t.Fatalf("expected the preflight error, got %v", err)
		}
	})
}

func TestPlanChartInstallsRequirements(t *testing.T) {
	base := HelmChart{ReleaseName: "base", ChartPath: "base", Version: "1.0.0", DefaultEnabled: true}
	dependent := HelmChart{ReleaseName: "dependent", ChartPath: "dependent", Version: "1.0.0", DefaultEnabled: true, Requires: []string{"base"}}

	disabled := func(input PlanChartInstallsInput, releaseName string) PlanChartInstallsInput {
		input.Enabled = func(chart HelmChart, deployedRevision Release) (ChartEnabledState, error) {
			if chart.ReleaseName == releaseName {
				return ChartEnabledState{Enabled: false, Source: ChartEnabledSourceProperty}, nil
			}
			return resolveChartEnabled(chart, "", deployedRevision.Name != "")
		}
		return input
	}

	t.Run("a required chart planned in the same run satisfies the requirement", func(t *testing.T) {
		input := planFixture([]HelmChart{base, dependent}, "v1.36.7+k3s1", map[string]Release{}, nil)

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 2 {
			t.Fatalf("expected 2 plans, got %+v", plans)
		}
	})

	t.Run("a deployed required chart satisfies the requirement", func(t *testing.T) {
		input := planFixture(
			[]HelmChart{base, dependent},
			"v1.36.7+k3s1",
			map[string]Release{"base": {Name: "base", Version: "1.0.0"}},
			nil,
		)

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 1 || plans[0].Chart.ReleaseName != "dependent" {
			t.Fatalf("expected only the dependent plan, got %+v", plans)
		}
	})

	t.Run("a disabled required chart is unsatisfied even while deployed", func(t *testing.T) {
		input := disabled(planFixture(
			[]HelmChart{base, dependent},
			"v1.36.7+k3s1",
			map[string]Release{"base": {Name: "base", Version: "1.0.0"}},
			nil,
		), "base")

		plans, err := planChartInstalls(context.Background(), input)
		if err == nil {
			t.Fatalf("expected an error, got plans %+v", plans)
		}
		if !strings.Contains(err.Error(), "Chart dependent requires chart base, which is not enabled") {
			t.Errorf("unexpected error: %v", err)
		}
		if len(plans) != 0 {
			t.Errorf("expected no plans, got %+v", plans)
		}
	})

	t.Run("a dependent that is skipped is not checked", func(t *testing.T) {
		input := disabled(planFixture(
			[]HelmChart{base, dependent},
			"v1.36.7+k3s1",
			map[string]Release{"base": {Name: "base", Version: "1.0.0"}, "dependent": {Name: "dependent", Version: "1.0.0"}},
			nil,
		), "base")

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 0 {
			t.Errorf("expected no plans, got %+v", plans)
		}
	})

	t.Run("a required chart whose own plan failed adds no requirement error", func(t *testing.T) {
		unavailable := base
		unavailable.KubeVersion = ">=1.40.0-0"
		input := planFixture([]HelmChart{unavailable, dependent}, "v1.36.7+k3s1", map[string]Release{}, nil)

		plans, err := planChartInstalls(context.Background(), input)
		if err == nil || strings.Contains(err.Error(), "requires chart base") {
			t.Fatalf("expected only the error of base, got %v", err)
		}
		if len(plans) != 0 {
			t.Errorf("expected no plans, got %+v", plans)
		}
	})

	t.Run("an enabled required chart that is not installed in this run is named as such", func(t *testing.T) {
		input := planFixture([]HelmChart{base, dependent}, "v1.36.7+k3s1", map[string]Release{}, nil)

		ok, err := checkChartRequirements(input, dependent, nil, map[string]bool{})
		if ok || err == nil || !strings.Contains(err.Error(), "which is enabled but is not deployed and will not be installed in this run") || strings.Contains(err.Error(), "charts:enable") {
			t.Errorf("ok = %v, err = %v", ok, err)
		}
	})

	t.Run("an unknown required chart is an error", func(t *testing.T) {
		input := planFixture([]HelmChart{dependent}, "v1.36.7+k3s1", map[string]Release{}, nil)

		_, err := planChartInstalls(context.Background(), input)
		if err == nil || !strings.Contains(err.Error(), "Chart base is required but is not a known chart") {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestPlanChartInstallsDetectsOtherIngressRelease(t *testing.T) {
	traefik := HelmChart{ReleaseName: "traefik", ChartPath: "traefik", Version: "1.0.0", DefaultEnabled: true}
	nginx := HelmChart{ReleaseName: "ingress-nginx", ChartPath: "ingress-nginx", Version: "1.0.0", DefaultEnabled: true}

	cases := []struct {
		name         string
		ingressClass string
		installed    map[string]Release
		wantPlan     string
		wantReplaces string
	}{
		{
			name:         "switching to nginx replaces traefik",
			ingressClass: "nginx",
			installed:    map[string]Release{"traefik": {Name: "traefik", Version: "1.0.0"}},
			wantPlan:     "ingress-nginx",
			wantReplaces: "traefik",
		},
		{
			name:         "switching to traefik replaces ingress-nginx",
			ingressClass: "traefik",
			installed:    map[string]Release{"ingress-nginx": {Name: "ingress-nginx", Version: "1.0.0"}},
			wantPlan:     "traefik",
			wantReplaces: "ingress-nginx",
		},
		{
			name:         "nothing is replaced when the other controller is not installed",
			ingressClass: "traefik",
			installed:    map[string]Release{},
			wantPlan:     "traefik",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := planFixture([]HelmChart{traefik, nginx}, "v1.36.7+k3s1", tc.installed, nil)
			input.IngressClass = tc.ingressClass

			plans, err := planChartInstalls(context.Background(), input)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(plans) != 1 || plans[0].Chart.ReleaseName != tc.wantPlan {
				t.Fatalf("expected a single %s plan, got %+v", tc.wantPlan, plans)
			}

			replaces := ""
			if len(plans[0].ReplacesCharts) > 0 {
				replaces = plans[0].ReplacesCharts[0].ReleaseName
			}
			if replaces != tc.wantReplaces {
				t.Errorf("replaces = %q, want %q", replaces, tc.wantReplaces)
			}
		})
	}

	t.Run("a release left failed is replaced too", func(t *testing.T) {
		input := planFixture([]HelmChart{traefik, nginx}, "v1.36.7+k3s1", map[string]Release{}, nil)
		input.IngressClass = "nginx"
		input.ReleaseState = func(chart HelmChart) (ReleaseState, error) {
			if chart.ReleaseName == "traefik" {
				return ReleaseState{Latest: Release{Name: "traefik", Version: "1.0.0", Status: release.StatusFailed}}, nil
			}
			return ReleaseState{}, nil
		}

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 1 || len(plans[0].ReplacesCharts) != 1 || plans[0].ReplacesCharts[0].ReleaseName != "traefik" {
			t.Fatalf("expected the ingress-nginx plan to replace traefik, got %+v", plans)
		}
	})
}

func TestUnplannedIngressReplacement(t *testing.T) {
	traefik := HelmChart{ReleaseName: "traefik", ChartPath: "traefik", Version: "1.0.0", DefaultEnabled: true}
	nginx := HelmChart{ReleaseName: "ingress-nginx", ChartPath: "ingress-nginx", Version: "1.0.0", DefaultEnabled: true}
	nginxPlan := ChartInstallPlan{Chart: nginx}

	cases := []struct {
		name         string
		installed    map[string]Release
		plans        []ChartInstallPlan
		wantReplaced string
	}{
		{
			name: "the other chart is replaced when the selected chart is already at its target",
			installed: map[string]Release{
				"ingress-nginx": {Name: "ingress-nginx", Version: "1.0.0", Status: release.StatusDeployed},
				"traefik":       {Name: "traefik", Version: "1.0.0", Status: release.StatusDeployed},
			},
			wantReplaced: "traefik",
		},
		{
			name: "a planned selected chart replaces the other chart through its plan",
			installed: map[string]Release{
				"ingress-nginx": {Name: "ingress-nginx", Version: "0.9.0", Status: release.StatusDeployed},
				"traefik":       {Name: "traefik", Version: "1.0.0", Status: release.StatusDeployed},
			},
			plans: []ChartInstallPlan{nginxPlan},
		},
		{
			name:      "the other chart is kept while the selected chart is not deployed",
			installed: map[string]Release{"traefik": {Name: "traefik", Version: "1.0.0", Status: release.StatusDeployed}},
		},
		{
			name:      "nothing is replaced when the other chart is not installed",
			installed: map[string]Release{"ingress-nginx": {Name: "ingress-nginx", Version: "1.0.0", Status: release.StatusDeployed}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			input := planFixture([]HelmChart{traefik, nginx}, "v1.36.7+k3s1", tc.installed, nil)
			input.IngressClass = "nginx"

			replacement, err := unplannedIngressReplacement(input, tc.plans)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			replaced := ""
			if replacement != nil {
				replaced = replacement.Replaced[0].ReleaseName
				if replacement.Selected.ReleaseName != "ingress-nginx" {
					t.Errorf("selected = %q, want ingress-nginx", replacement.Selected.ReleaseName)
				}
			}
			if replaced != tc.wantReplaced {
				t.Errorf("replaced = %q, want %q", replaced, tc.wantReplaced)
			}
		})
	}

	t.Run("a disabled selected chart keeps the other chart", func(t *testing.T) {
		input := planFixture([]HelmChart{traefik, nginx}, "v1.36.7+k3s1", map[string]Release{
			"ingress-nginx": {Name: "ingress-nginx", Version: "1.0.0", Status: release.StatusDeployed},
			"traefik":       {Name: "traefik", Version: "1.0.0", Status: release.StatusDeployed},
		}, nil)
		input.IngressClass = "nginx"
		input.Enabled = func(chart HelmChart, deployedRevision Release) (ChartEnabledState, error) {
			return ChartEnabledState{Enabled: chart.ReleaseName != "ingress-nginx"}, nil
		}

		replacement, err := unplannedIngressReplacement(input, nil)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if replacement != nil {
			t.Errorf("expected no replacement, got %+v", replacement)
		}
	})
}

// decisionLog records the reasons logged for each chart
type decisionLog struct {
	reasons map[string][]string
}

// log records a decision
func (d *decisionLog) log(chart HelmChart, decision ChartInstallDecision) {
	if d.reasons == nil {
		d.reasons = map[string][]string{}
	}
	d.reasons[chart.ReleaseName] = append(d.reasons[chart.ReleaseName], decision.Reason)
}

func TestPlanChartPath(t *testing.T) {
	previous := ChartHooks
	t.Cleanup(func() { ChartHooks = previous })
	ChartHooks = map[string][]ChartHook{
		"stepped": {makeHook("1.1.0"), makeHook("1.2.0")},
	}

	follow := HelmChart{
		ReleaseName:    "follow",
		ChartPath:      "follow",
		Version:        "3.0.0",
		KubeVersion:    ">=1.36.0-0",
		DefaultEnabled: true,
		Fallbacks: []HelmChartVersion{
			{Version: "2.0.0", KubeVersion: ">=1.34.0-0"},
			{Version: "1.0.0", KubeVersion: ">=1.30.0-0"},
		},
	}

	t.Run("a chart follows its fallbacks across steps", func(t *testing.T) {
		input := planFixture([]HelmChart{follow}, "", map[string]Release{"follow": {Name: "follow", Version: "1.0.0"}}, nil)
		log := decisionLog{}
		input.Log = log.log

		if err := planChartPath(context.Background(), input, []string{"v1.33.5+k3s1", "v1.34.3+k3s1", "v1.35.1+k3s1", "v1.36.7+k3s1"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{
			"Skipping chart: already installed",
			"Installing chart due to version mismatch: 1.0.0 != 2.0.0",
			"Skipping chart: already installed",
			"Installing chart due to version mismatch: 2.0.0 != 3.0.0",
		}
		if !equalStrings(log.reasons["follow"], want) {
			t.Errorf("reasons = %v, want %v", log.reasons["follow"], want)
		}
	})

	t.Run("a chart blocked mid-path is an error prefixed with its version", func(t *testing.T) {
		stepped := HelmChart{
			ReleaseName:    "stepped",
			ChartPath:      "stepped",
			Version:        "1.2.0",
			KubeVersion:    ">=1.34.0-0",
			DefaultEnabled: true,
			Fallbacks:      []HelmChartVersion{{Version: "1.0.0", KubeVersion: ">=1.25.0-0"}},
		}
		input := planFixture(
			[]HelmChart{stepped},
			"",
			map[string]Release{"stepped": {Name: "stepped", Version: "1.0.0"}},
			map[string]string{"stepped@1.1.0": ">=1.25.0-0 <1.33.0-0"},
		)

		err := planChartPath(context.Background(), input, []string{"v1.32.1+k3s1", "v1.33.5+k3s1", "v1.34.3+k3s1"})
		if err == nil {
			t.Fatalf("expected an error")
		}
		if !strings.Contains(err.Error(), "Kubernetes v1.34.3+k3s1: Chart stepped must be upgraded through 1.1.0") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	fresh := HelmChart{ReleaseName: "fresh", ChartPath: "fresh", Version: "2.0.0", KubeVersion: ">=1.36.0-0", DefaultEnabled: true}

	t.Run("a chart installable only at the target is deferred until then", func(t *testing.T) {
		input := planFixture([]HelmChart{fresh}, "", map[string]Release{}, nil)
		log := decisionLog{}
		input.Log = log.log

		if err := planChartPath(context.Background(), input, []string{"v1.34.3+k3s1", "v1.35.1+k3s1", "v1.36.7+k3s1"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		reasons := log.reasons["fresh"]
		if len(reasons) != 3 || !strings.HasPrefix(reasons[0], "Deferring chart") || !strings.HasPrefix(reasons[1], "Deferring chart") || reasons[2] != "Installing missing chart at 2.0.0" {
			t.Errorf("reasons = %v", reasons)
		}
	})

	t.Run("a deferred chart the target cannot install is an error at the target only", func(t *testing.T) {
		input := planFixture([]HelmChart{fresh}, "", map[string]Release{}, nil)

		err := planChartPath(context.Background(), input, []string{"v1.34.3+k3s1", "v1.35.1+k3s1"})
		if err == nil {
			t.Fatalf("expected an error")
		}
		if strings.Contains(err.Error(), "Kubernetes v1.34.3+k3s1") || !strings.Contains(err.Error(), "Kubernetes v1.35.1+k3s1: Chart fresh requires Kubernetes >=1.36.0-0") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a skipped chart keeps its revision", func(t *testing.T) {
		old := HelmChart{ReleaseName: "old", ChartPath: "old", Version: "2.0.0", KubeVersion: ">=1.36.0-0", DefaultEnabled: true}
		input := planFixture([]HelmChart{old}, "", map[string]Release{"old": {Name: "old", Version: "1.0.0"}}, nil)
		log := decisionLog{}
		input.Log = log.log

		if err := planChartPath(context.Background(), input, []string{"v1.35.1+k3s1", "v1.36.7+k3s1"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		reasons := log.reasons["old"]
		if len(reasons) != 2 || !strings.HasPrefix(reasons[0], "Skipping chart: no version is compatible") || reasons[1] != "Installing chart due to version mismatch: 1.0.0 != 2.0.0" {
			t.Errorf("reasons = %v", reasons)
		}
	})

	t.Run("a pending release installed only at a later version is an error once", func(t *testing.T) {
		old := HelmChart{ReleaseName: "old", ChartPath: "old", Namespace: "old", Version: "2.0.0", KubeVersion: ">=1.36.0-0", DefaultEnabled: true}
		input := planFixture([]HelmChart{old}, "", nil, nil)
		input.ReleaseState = func(chart HelmChart) (ReleaseState, error) {
			return ReleaseState{
				Deployed: Release{Name: "old", Namespace: "old", Version: "1.0.0", Status: release.StatusDeployed},
				Latest:   Release{Name: "old", Namespace: "old", Version: "1.0.0", Status: release.StatusPendingUpgrade},
			}, nil
		}

		err := planChartPath(context.Background(), input, []string{"v1.35.1+k3s1", "v1.36.7+k3s1"})
		if err == nil {
			t.Fatalf("expected an error")
		}
		if !strings.Contains(err.Error(), "Kubernetes v1.35.1+k3s1: Release old in namespace old is pending-upgrade") {
			t.Errorf("unexpected error: %v", err)
		}
		if count := strings.Count(err.Error(), "helm -n old rollback old"); count != 1 {
			t.Errorf("expected the pending release once, got %d in %v", count, err)
		}
	})

	t.Run("a pending release of a disabled chart is not an error", func(t *testing.T) {
		old := HelmChart{ReleaseName: "old", ChartPath: "old", Namespace: "old", Version: "1.0.0"}
		input := planFixture([]HelmChart{old}, "", nil, nil)
		input.ReleaseState = func(chart HelmChart) (ReleaseState, error) {
			return ReleaseState{Latest: Release{Name: "old", Namespace: "old", Version: "1.0.0", Status: release.StatusPendingInstall}}, nil
		}

		if err := planChartPath(context.Background(), input, []string{"v1.35.1+k3s1", "v1.36.7+k3s1"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("errors at two versions are reported while other charts move forward", func(t *testing.T) {
		broken := HelmChart{
			ReleaseName:    "broken",
			ChartPath:      "broken",
			Version:        "2.0.0",
			KubeVersion:    ">=1.35.0-0",
			DefaultEnabled: true,
			Fallbacks:      []HelmChartVersion{{Version: "1.0.0", KubeVersion: ">=1.30.0-0"}},
		}
		input := planFixture([]HelmChart{broken, follow}, "", map[string]Release{"follow": {Name: "follow", Version: "1.0.0"}}, nil)
		load := input.LoadChart
		input.LoadChart = func(chart HelmChart, version string) (*helmchart.Chart, error) {
			if chart.ReleaseName == "broken" {
				return nil, errors.New("unreachable repository")
			}
			return load(chart, version)
		}
		log := decisionLog{}
		input.Log = log.log

		err := planChartPath(context.Background(), input, []string{"v1.34.3+k3s1", "v1.36.7+k3s1"})
		if err == nil {
			t.Fatalf("expected an error")
		}
		for _, want := range []string{"Kubernetes v1.34.3+k3s1: Unable to read broken@1.0.0", "Kubernetes v1.36.7+k3s1: Unable to read broken@2.0.0"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %v does not contain %q", err, want)
			}
		}
		want := []string{
			"Installing chart due to version mismatch: 1.0.0 != 2.0.0",
			"Installing chart due to version mismatch: 2.0.0 != 3.0.0",
		}
		if !equalStrings(log.reasons["follow"], want) {
			t.Errorf("follow reasons = %v, want %v", log.reasons["follow"], want)
		}
	})

	t.Run("carried-forward releases count as deployed", func(t *testing.T) {
		base := HelmChart{ReleaseName: "base", ChartPath: "base", Version: "1.0.0", DefaultEnabled: true}
		dependent := HelmChart{
			ReleaseName:    "dependent",
			ChartPath:      "dependent",
			Version:        "2.0.0",
			KubeVersion:    ">=1.36.0-0",
			DefaultEnabled: true,
			Requires:       []string{"base"},
			Fallbacks:      []HelmChartVersion{{Version: "1.0.0", KubeVersion: ">=1.30.0-0"}},
		}
		input := planFixture([]HelmChart{base, dependent}, "", map[string]Release{}, nil)
		deployedAtTarget := false
		input.Enabled = func(chart HelmChart, deployedRevision Release) (ChartEnabledState, error) {
			if chart.ReleaseName == "base" && deployedRevision.Deployed {
				deployedAtTarget = true
			}
			return resolveChartEnabled(chart, "", deployedRevision.Name != "")
		}

		if err := planChartPath(context.Background(), input, []string{"v1.34.3+k3s1", "v1.36.7+k3s1"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !deployedAtTarget {
			t.Errorf("the carried-forward base release was not marked deployed")
		}
	})

	t.Run("every planned chart version is in the cache", func(t *testing.T) {
		input := planFixture([]HelmChart{follow}, "", map[string]Release{"follow": {Name: "follow", Version: "1.0.0"}}, nil)
		cache := newChartCache()
		input.LoadChart = cachedChartLoader(cache, input.LoadChart)

		if err := planChartPath(context.Background(), input, []string{"v1.33.5+k3s1", "v1.34.3+k3s1", "v1.36.7+k3s1"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, version := range []string{"2.0.0", "3.0.0"} {
			if !cache.Has(follow, version) {
				t.Errorf("follow@%s is not cached", version)
			}
		}
	})
}

func TestChartCache(t *testing.T) {
	chart := HelmChart{ReleaseName: "cached", ChartPath: "cached", RepoURL: "https://example.com/charts"}
	calls := 0
	loader := func(chart HelmChart, version string) (*helmchart.Chart, error) {
		calls++
		return fixtureChart(chart.ReleaseName, version, ""), nil
	}

	cache := newChartCache()
	warnings := []string{}
	cache.warn = func(message string) {
		warnings = append(warnings, message)
	}
	load := cachedChartLoader(cache, loader)

	first, err := load(chart, "1.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 1 || len(warnings) != 0 {
		t.Fatalf("a miss before Freeze: calls = %d, warnings = %v", calls, warnings)
	}

	second, err := load(chart, "v1.0.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if second != first || calls != 1 {
		t.Errorf("a hit called the loader or returned another chart: calls = %d", calls)
	}

	cache.Freeze()
	if _, err := load(chart, "2.0.0"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if calls != 2 {
		t.Errorf("a miss after Freeze did not call the loader: calls = %d", calls)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "live chart plan differs from the preflight") {
		t.Errorf("warnings = %v", warnings)
	}

	if _, err := load(chart, "2.0.0"); err != nil || len(warnings) != 1 {
		t.Errorf("a hit after Freeze warned: %v %v", err, warnings)
	}
}

func TestRunChartCache(t *testing.T) {
	t.Run("without a cache, the chart planning loaded is installed without loading it again", func(t *testing.T) {
		chart := HelmChart{ReleaseName: "cached", ChartPath: "cached", RepoURL: "https://example.com/charts"}
		calls := 0
		loader := func(chart HelmChart, version string) (*helmchart.Chart, error) {
			calls++
			return fixtureChart(chart.ReleaseName, version, ""), nil
		}

		cache := runChartCache(nil)
		if cache != nil {
			cache.warn = func(message string) {
				t.Errorf("unexpected warning: %s", message)
			}
		}
		load := cachedChartLoader(cache, loader)

		planned, err := load(chart, "1.0.0")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		installed, err := load(chart, "1.0.0")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if calls != 1 || installed != planned {
			t.Errorf("install loaded the chart again: calls = %d", calls)
		}
	})

	t.Run("a cache that is set is used", func(t *testing.T) {
		cache := newChartCache()
		if runChartCache(cache) != cache {
			t.Errorf("runChartCache did not return the cache it was given")
		}
	})
}

func TestApplyChartCRDsUsesLoadedChart(t *testing.T) {
	chart := HelmChart{ReleaseName: "cached"}
	if err := applyChartCRDs(context.Background(), KubernetesClient{}, chart, "1.0.0", fixtureChart("cached", "1.0.0", "")); err != nil {
		t.Fatalf("applyChartCRDs did not use the loaded chart: %v", err)
	}
}

func TestPlanChartInstallsDeferUnavailable(t *testing.T) {
	t.Run("a deferred selected ingress chart keeps the other release with a warning", func(t *testing.T) {
		traefik := HelmChart{ReleaseName: "traefik", ChartPath: "traefik", Version: "1.0.0", DefaultEnabled: true}
		nginx := HelmChart{ReleaseName: "ingress-nginx", ChartPath: "ingress-nginx", Version: "1.0.0", KubeVersion: ">=1.40.0-0", DefaultEnabled: true}
		input := planFixture([]HelmChart{traefik, nginx}, "v1.36.7+k3s1", map[string]Release{"traefik": {Name: "traefik", Version: "1.0.0"}}, nil)
		input.IngressClass = "nginx"
		input.DeferUnavailable = true
		warnings := map[string]string{}
		input.Log = func(chart HelmChart, decision ChartInstallDecision) {
			if decision.Warning {
				warnings[chart.ReleaseName] = decision.Reason
			}
		}

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 0 {
			t.Fatalf("expected no plans, got %+v", plans)
		}
		if !strings.Contains(warnings["traefik"], "ingress-class selects ingress-nginx") {
			t.Errorf("warnings = %v", warnings)
		}
	})

	keda := HelmChart{ReleaseName: "keda", ChartPath: "keda", Version: "1.0.0", KubeVersion: ">=1.40.0-0", DefaultEnabled: true}
	addOns := HelmChart{ReleaseName: "keda-add-ons-http", ChartPath: "keda-add-ons-http", Version: "1.0.0", DefaultEnabled: true, Requires: []string{"keda"}}

	t.Run("a deferred required chart defers its dependents", func(t *testing.T) {
		input := planFixture([]HelmChart{keda, addOns}, "v1.36.7+k3s1", map[string]Release{}, nil)
		input.DeferUnavailable = true

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 0 {
			t.Errorf("expected no plans, got %+v", plans)
		}
	})

	t.Run("without DeferUnavailable the required chart is an error and its dependents are dropped", func(t *testing.T) {
		input := planFixture([]HelmChart{keda, addOns}, "v1.36.7+k3s1", map[string]Release{}, nil)

		plans, err := planChartInstalls(context.Background(), input)
		if err == nil {
			t.Fatalf("expected an error")
		}
		if len(plans) != 0 {
			t.Errorf("expected no plans, got %+v", plans)
		}
		if !strings.Contains(err.Error(), "Chart keda requires Kubernetes >=1.40.0-0") || strings.Contains(err.Error(), "Chart keda-add-ons-http requires chart keda") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("at the target of a path a deferred required chart is an error", func(t *testing.T) {
		input := planFixture([]HelmChart{keda, addOns}, "", map[string]Release{}, nil)

		err := planChartPath(context.Background(), input, []string{"v1.35.1+k3s1", "v1.36.7+k3s1"})
		if err == nil {
			t.Fatalf("expected an error")
		}
		if strings.Contains(err.Error(), "Kubernetes v1.35.1+k3s1") || !strings.Contains(err.Error(), "Kubernetes v1.36.7+k3s1: Chart keda requires Kubernetes") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestCheckPendingReleasesIngressClass(t *testing.T) {
	traefik := HelmChart{ReleaseName: "traefik", ChartPath: "traefik", Namespace: "traefik", Version: "1.0.0", DefaultEnabled: true}
	nginx := HelmChart{ReleaseName: "ingress-nginx", ChartPath: "ingress-nginx", Namespace: "ingress-nginx", Version: "1.0.0", DefaultEnabled: true}
	pending := func(chart HelmChart) (ReleaseState, error) {
		return ReleaseState{
			Deployed: Release{Name: chart.ReleaseName, Namespace: chart.Namespace, Version: "1.0.0", Status: release.StatusDeployed},
			Latest:   Release{Name: chart.ReleaseName, Namespace: chart.Namespace, Version: "1.0.0", Status: release.StatusPendingUpgrade},
		}, nil
	}

	t.Run("a pending release of the ingress chart ingress-class does not select is not reported", func(t *testing.T) {
		input := planFixture([]HelmChart{traefik}, "", nil, nil)
		input.IngressClass = "nginx"
		input.ReleaseState = pending

		if err := checkPendingReleases(input); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("a pending release of the selected ingress chart is reported", func(t *testing.T) {
		input := planFixture([]HelmChart{traefik, nginx}, "", nil, nil)
		input.IngressClass = "nginx"
		input.ReleaseState = pending

		err := checkPendingReleases(input)
		if err == nil || !strings.Contains(err.Error(), "helm -n ingress-nginx rollback ingress-nginx") {
			t.Fatalf("expected the ingress-nginx rollback hint, got %v", err)
		}
		if strings.Contains(err.Error(), "traefik") {
			t.Errorf("expected traefik not to be reported, got %v", err)
		}
	})
}

func TestPlanChartInstallsWarnsPendingSkipped(t *testing.T) {
	old := HelmChart{ReleaseName: "old", ChartPath: "old", Namespace: "old", Version: "2.0.0", KubeVersion: ">=1.36.0-0", DefaultEnabled: true}
	current := HelmChart{ReleaseName: "current", ChartPath: "current", Namespace: "current", Version: "1.0.0", DefaultEnabled: true}
	traefik := HelmChart{ReleaseName: "traefik", ChartPath: "traefik", Namespace: "traefik", Version: "1.0.0", DefaultEnabled: true}
	disabled := HelmChart{ReleaseName: "disabled", ChartPath: "disabled", Namespace: "disabled", Version: "1.0.0"}
	pending := func(chart HelmChart) (ReleaseState, error) {
		if chart.ReleaseName == "disabled" {
			return ReleaseState{Latest: Release{Name: "disabled", Namespace: "disabled", Version: "1.0.0", Status: release.StatusPendingInstall}}, nil
		}
		return ReleaseState{
			Deployed: Release{Name: chart.ReleaseName, Namespace: chart.Namespace, Version: "1.0.0", Status: release.StatusDeployed},
			Latest:   Release{Name: chart.ReleaseName, Namespace: chart.Namespace, Version: "1.0.0", Status: release.StatusPendingUpgrade},
		}, nil
	}
	warnings := func(log *[]string) func(chart HelmChart, decision ChartInstallDecision) {
		return func(chart HelmChart, decision ChartInstallDecision) {
			if decision.Warning && strings.Contains(decision.Reason, "left by an interrupted helm operation") {
				*log = append(*log, decision.Reason)
			}
		}
	}

	t.Run("an enabled skipped chart left pending is a warning, not an error", func(t *testing.T) {
		input := planFixture([]HelmChart{old, current, traefik, disabled}, "v1.35.1+k3s1", nil, nil)
		input.IngressClass = "nginx"
		input.ReleaseState = pending
		logged := []string{}
		input.Log = warnings(&logged)

		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 0 {
			t.Fatalf("expected no plans, got %+v", plans)
		}
		if len(logged) != 2 || !strings.Contains(logged[0], "helm -n old rollback old") || !strings.Contains(logged[1], "helm -n current rollback current") {
			t.Errorf("expected warnings for old and current only, got %v", logged)
		}
	})

	t.Run("a planned chart left pending is reported only as an error", func(t *testing.T) {
		input := planFixture([]HelmChart{old}, "v1.36.7+k3s1", nil, nil)
		input.ReleaseState = pending
		logged := []string{}
		input.Log = warnings(&logged)

		_, err := planChartInstalls(context.Background(), input)
		if err == nil || !strings.Contains(err.Error(), "helm -n old rollback old") {
			t.Fatalf("expected the rollback hint, got %v", err)
		}
		if len(logged) != 0 {
			t.Errorf("expected no warnings, got %v", logged)
		}
	})

	t.Run("callers that check pending releases themselves get no warning", func(t *testing.T) {
		input := planFixture([]HelmChart{old, current}, "v1.35.1+k3s1", nil, nil)
		input.ReleaseState = pending
		input.SkipPendingCheck = true
		logged := []string{}
		input.Log = warnings(&logged)

		if _, err := planChartInstalls(context.Background(), input); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(logged) != 0 {
			t.Errorf("expected no warnings, got %v", logged)
		}
	})
}
