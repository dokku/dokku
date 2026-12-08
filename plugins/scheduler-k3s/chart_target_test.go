package scheduler_k3s

import (
	"errors"
	"strings"
	"testing"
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
			"cert-manager":      "v1.13.3",
			"longhorn":          "1.5.3",
			"traefik":           "26.0.0",
			"ingress-nginx":     "",
			"keda":              "",
			"keda-add-ons-http": "0.12.2",
			"vector":            "0.51.0",
		},
		"v1.25.16+k3s4": {
			"cert-manager":      "v1.13.3",
			"longhorn":          "1.5.3",
			"traefik":           "26.0.0",
			"ingress-nginx":     "",
			"keda":              "2.11.2",
			"keda-add-ons-http": "0.12.2",
			"vector":            "0.51.0",
		},
		"v1.29.15+k3s1": {
			"cert-manager":      "v1.13.3",
			"longhorn":          "1.5.3",
			"traefik":           "26.0.0",
			"ingress-nginx":     "4.13.9",
			"keda":              "2.16.1",
			"keda-add-ons-http": "0.12.2",
			"vector":            "0.52.0",
		},
		"v1.30.14+k3s2": {
			"cert-manager":      "v1.13.3",
			"longhorn":          "1.5.3",
			"traefik":           "26.0.0",
			"ingress-nginx":     "4.14.5",
			"keda":              "2.17.3",
			"keda-add-ons-http": "0.12.2",
			"vector":            "0.52.0",
		},
		"v1.33.6+k3s1": {
			"cert-manager":      "v1.13.3",
			"longhorn":          "1.5.3",
			"traefik":           "26.0.0",
			"ingress-nginx":     "4.15.1",
			"keda":              "2.19.0",
			"keda-add-ons-http": "0.12.2",
			"vector":            "0.52.0",
		},
		"v1.36.7+k3s1": {
			"cert-manager":      "v1.13.3",
			"longhorn":          "1.5.3",
			"traefik":           "26.0.0",
			"ingress-nginx":     "4.15.1",
			"keda":              "2.19.0",
			"keda-add-ons-http": "0.12.2",
			"vector":            "0.52.0",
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

// planFixture builds a PlanChartInstallsInput backed by in-memory state
func planFixture(charts []HelmChart, clusterVersion string, installed map[string]Release, hookKubeVersions map[string]string) PlanChartInstallsInput {
	return PlanChartInstallsInput{
		Charts:         charts,
		ClusterVersion: clusterVersion,
		ChartKubeVersion: func(chart HelmChart, version string) (string, error) {
			value, ok := hookKubeVersions[chart.ReleaseName+"@"+version]
			if !ok {
				return "", errors.New("unexpected chart lookup " + chart.ReleaseName + "@" + version)
			}
			return value, nil
		},
		Enabled: func(chart HelmChart, installedRevision Release) (ChartEnabledState, error) {
			return resolveChartEnabled(chart, "", installedRevision.Name != "")
		},
		InstalledRevision: func(chart HelmChart) (Release, error) {
			return installed[chart.ReleaseName], nil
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

		plans, err := planChartInstalls(input)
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

		plans, err := planChartInstalls(input)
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

		plans, err := planChartInstalls(input)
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

		plans, err := planChartInstalls(input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(plans) != 1 || len(plans[0].Hooks) != 0 {
			t.Fatalf("expected a single plan without hooks, got %+v", plans)
		}
	})

	t.Run("installed revision errors are reported", func(t *testing.T) {
		input := planFixture([]HelmChart{stepped}, "v1.25.0", nil, nil)
		input.InstalledRevision = func(chart HelmChart) (Release, error) {
			return Release{}, errors.New("boom")
		}

		if _, err := planChartInstalls(input); err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("expected the revision error, got %v", err)
		}
	})

}
