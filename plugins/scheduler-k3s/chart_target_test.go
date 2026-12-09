package scheduler_k3s

import (
	"context"
	"errors"
	"strings"
	"testing"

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
	cases := map[string]map[string]string{
		"v1.24.17+k3s1": {
			"cert-manager":      "",
			"longhorn":          "",
			"traefik":           "",
			"ingress-nginx":     "",
			"keda":              "",
			"keda-add-ons-http": "0.16.0",
			"vector":            "0.51.0",
		},
		"v1.25.16+k3s4": {
			"cert-manager":      "v1.16.5",
			"longhorn":          "1.12.2",
			"traefik":           "41.7.1",
			"ingress-nginx":     "",
			"keda":              "2.11.2",
			"keda-add-ons-http": "0.16.0",
			"vector":            "0.51.0",
		},
		"v1.29.15+k3s1": {
			"cert-manager":      "v1.18.6",
			"longhorn":          "1.12.2",
			"traefik":           "41.7.1",
			"ingress-nginx":     "4.13.9",
			"keda":              "2.16.1",
			"keda-add-ons-http": "0.16.0",
			"vector":            "0.58.0",
		},
		"v1.30.14+k3s2": {
			"cert-manager":      "v1.18.6",
			"longhorn":          "1.12.2",
			"traefik":           "43.1.0",
			"ingress-nginx":     "4.14.5",
			"keda":              "2.17.3",
			"keda-add-ons-http": "0.16.0",
			"vector":            "0.58.0",
		},
		"v1.33.6+k3s1": {
			"cert-manager":      "v1.21.3",
			"longhorn":          "1.12.2",
			"traefik":           "43.1.0",
			"ingress-nginx":     "4.15.1",
			"keda":              "2.20.2",
			"keda-add-ons-http": "0.16.0",
			"vector":            "0.63.0",
		},
		"v1.36.7+k3s1": {
			"cert-manager":      "v1.21.3",
			"longhorn":          "1.12.2",
			"traefik":           "43.1.0",
			"ingress-nginx":     "4.15.1",
			"keda":              "2.21.1",
			"keda-add-ons-http": "0.16.0",
			"vector":            "0.63.0",
		},
	}

	for clusterVersion, want := range cases {
		t.Run(clusterVersion, func(t *testing.T) {
			if len(want) != len(HelmCharts) {
				t.Fatalf("expected %d charts in the table, got %d", len(HelmCharts), len(want))
			}
			for _, chart := range HelmCharts {
				target, err := resolveChartTarget(chart, clusterVersion)
				if err != nil {
					t.Fatalf("unexpected error for %s: %v", chart.ReleaseName, err)
				}
				if target.Version != want[chart.ReleaseName] {
					t.Errorf("%s resolved to %q, want %q", chart.ReleaseName, target.Version, want[chart.ReleaseName])
				}
			}
		})
	}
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
		if !strings.Contains(err.Error(), "Chart dependent requires chart base") {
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
			if plans[0].ReplacesChart != nil {
				replaces = plans[0].ReplacesChart.ReleaseName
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
		if len(plans) != 1 || plans[0].ReplacesChart == nil || plans[0].ReplacesChart.ReleaseName != "traefik" {
			t.Fatalf("expected the ingress-nginx plan to replace traefik, got %+v", plans)
		}
	})
}
