package scheduler_k3s

import (
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/release"
)

func TestResolveChartEnabled(t *testing.T) {
	optional := HelmChart{ReleaseName: "longhorn", DefaultEnabled: false}
	required := HelmChart{ReleaseName: "cert-manager", DefaultEnabled: true}

	cases := []struct {
		name          string
		chart         HelmChart
		propertyValue string
		installed     bool
		wantEnabled   bool
		wantSource    ChartEnabledSource
		wantErr       bool
	}{
		{
			name:        "optional chart is disabled by default",
			chart:       optional,
			wantEnabled: false,
			wantSource:  ChartEnabledSourceDefault,
		},
		{
			name:        "required chart is enabled by default",
			chart:       required,
			wantEnabled: true,
			wantSource:  ChartEnabledSourceDefault,
		},
		{
			name:        "installed optional chart stays managed",
			chart:       optional,
			installed:   true,
			wantEnabled: true,
			wantSource:  ChartEnabledSourceInstalled,
		},
		{
			name:          "explicit enable wins over the default",
			chart:         optional,
			propertyValue: "true",
			wantEnabled:   true,
			wantSource:    ChartEnabledSourceProperty,
		},
		{
			name:          "explicit disable wins over an installed release",
			chart:         optional,
			propertyValue: "false",
			installed:     true,
			wantEnabled:   false,
			wantSource:    ChartEnabledSourceProperty,
		},
		{
			name:          "explicit disable wins over the default",
			chart:         required,
			propertyValue: "false",
			wantEnabled:   false,
			wantSource:    ChartEnabledSourceProperty,
		},
		{
			name:          "invalid property value is an error",
			chart:         optional,
			propertyValue: "sometimes",
			wantErr:       true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state, err := resolveChartEnabled(tc.chart, tc.propertyValue, tc.installed)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got %+v", state)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if state.Enabled != tc.wantEnabled {
				t.Errorf("Enabled = %t, want %t", state.Enabled, tc.wantEnabled)
			}
			if state.Source != tc.wantSource {
				t.Errorf("Source = %q, want %q", state.Source, tc.wantSource)
			}
		})
	}
}

func TestValidateChartToggle(t *testing.T) {
	cases := []struct {
		name      string
		chartName string
		wantErr   string
	}{
		{name: "missing chart name", chartName: "", wantErr: "Missing chart name"},
		{name: "unknown chart", chartName: "not-a-chart", wantErr: "Invalid chart name"},
		{name: "traefik is controlled by ingress-class", chartName: "traefik", wantErr: "ingress-class"},
		{name: "ingress-nginx is controlled by ingress-class", chartName: "ingress-nginx", wantErr: "ingress-class"},
		{name: "longhorn can be toggled", chartName: "longhorn"},
		{name: "cert-manager can be toggled", chartName: "cert-manager"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chart, err := validateChartToggle(tc.chartName)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if chart.ReleaseName != tc.chartName {
					t.Errorf("ReleaseName = %q, want %q", chart.ReleaseName, tc.chartName)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestOnlyLonghornIsDisabledByDefault(t *testing.T) {
	for _, chart := range HelmCharts {
		want := chart.ReleaseName != "longhorn"
		if chart.DefaultEnabled != want {
			t.Errorf("%s default_enabled = %t, want %t", chart.ReleaseName, chart.DefaultEnabled, want)
		}
	}
}

func TestFailedReleaseIsNotInstalled(t *testing.T) {
	chart := HelmChart{ReleaseName: "longhorn", DefaultEnabled: false}
	state := releaseStateFromRevisions([]Release{{Name: "longhorn", Revision: 1, Status: release.StatusFailed, Version: "1.12.2"}})

	enabled, err := resolveChartEnabled(chart, "", state.Deployed.Name != "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if enabled.Enabled || enabled.Source != ChartEnabledSourceDefault {
		t.Errorf("a release with only a failed revision must not count as installed, got %+v", enabled)
	}
}

func TestFailedRollbackReleaseStaysInstalled(t *testing.T) {
	chart := HelmChart{ReleaseName: "longhorn", DefaultEnabled: false}
	state := releaseStateFromRevisions([]Release{
		{Name: "longhorn", Revision: 1, Status: release.StatusSuperseded, Version: "1.11.2"},
		{Name: "longhorn", Revision: 2, Status: release.StatusFailed, Version: "1.12.2"},
		{Name: "longhorn", Revision: 3, Status: release.StatusFailed, Version: "1.11.2"},
	})

	enabled, err := resolveChartEnabled(chart, "", state.Deployed.Name != "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !enabled.Enabled || enabled.Source != ChartEnabledSourceInstalled {
		t.Errorf("a release whose rollback failed must stay installed, got %+v", enabled)
	}

	hooks, err := selectChartHooks("longhorn", state.Deployed.Version, "1.12.2")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(hooks) != 1 || hooks[0].TargetVersion != "1.12.2" {
		t.Errorf("expected the 1.12.2 step hook from the superseded revision, got %v", versionsOf(hooks))
	}
}

func TestChartReportEnabledState(t *testing.T) {
	traefik := HelmChart{ReleaseName: "traefik", ChartPath: "traefik", DefaultEnabled: true}
	nginx := HelmChart{ReleaseName: "ingress-nginx", ChartPath: "ingress-nginx", DefaultEnabled: true}
	keda := HelmChart{ReleaseName: "keda", ChartPath: "keda", DefaultEnabled: true}

	cases := []struct {
		name          string
		chart         HelmChart
		propertyValue string
		installed     bool
		ingressClass  string
		want          ChartEnabledState
		wantErr       bool
	}{
		{name: "traefik selected by traefik", chart: traefik, ingressClass: "traefik", want: ChartEnabledState{Enabled: true, Source: ChartEnabledSourceDefault}},
		{name: "traefik not selected by nginx", chart: traefik, installed: true, ingressClass: "nginx", want: ChartEnabledState{Enabled: false, Source: ChartEnabledSourceIngressClass}},
		{name: "ingress-nginx selected by nginx", chart: nginx, installed: true, ingressClass: "nginx", want: ChartEnabledState{Enabled: true, Source: ChartEnabledSourceInstalled}},
		{name: "ingress-nginx not selected by traefik", chart: nginx, ingressClass: "traefik", want: ChartEnabledState{Enabled: false, Source: ChartEnabledSourceIngressClass}},
		{name: "an unrecognised class leaves traefik as resolved", chart: traefik, ingressClass: "haproxy", want: ChartEnabledState{Enabled: true, Source: ChartEnabledSourceDefault}},
		{name: "an unrecognised class leaves ingress-nginx as resolved", chart: nginx, ingressClass: "haproxy", want: ChartEnabledState{Enabled: true, Source: ChartEnabledSourceDefault}},
		{name: "an ingress chart disabled by property stays disabled by property", chart: traefik, propertyValue: "false", ingressClass: "traefik", want: ChartEnabledState{Enabled: false, Source: ChartEnabledSourceProperty}},
		{name: "an ordinary chart ignores the class", chart: keda, ingressClass: "nginx", want: ChartEnabledState{Enabled: true, Source: ChartEnabledSourceDefault}},
		{name: "an invalid property value is an error", chart: traefik, propertyValue: "maybe", ingressClass: "nginx", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := chartReportEnabledState(tc.chart, tc.propertyValue, tc.installed, tc.ingressClass)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("chartReportEnabledState() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestChartDependents(t *testing.T) {
	charts := []HelmChart{
		{ReleaseName: "keda"},
		{ReleaseName: "keda-add-ons-http", Requires: []string{"keda"}},
		{ReleaseName: "vector"},
	}

	if got := chartDependents("keda", charts); len(got) != 1 || got[0] != "keda-add-ons-http" {
		t.Errorf("chartDependents(keda) = %v, want [keda-add-ons-http]", got)
	}
	if got := chartDependents("vector", charts); len(got) != 0 {
		t.Errorf("chartDependents(vector) = %v, want none", got)
	}
	if got := chartDependents("keda", HelmCharts); len(got) != 1 || got[0] != "keda-add-ons-http" {
		t.Errorf("chartDependents(keda) on the bundled charts = %v, want [keda-add-ons-http]", got)
	}
}

func TestChartSelectedByIngressClass(t *testing.T) {
	traefik := HelmChart{ReleaseName: "traefik", ChartPath: "traefik"}
	nginx := HelmChart{ReleaseName: "ingress-nginx", ChartPath: "ingress-nginx"}
	other := HelmChart{ReleaseName: "cert-manager", ChartPath: "cert-manager"}

	cases := []struct {
		name         string
		chart        HelmChart
		ingressClass string
		want         bool
	}{
		{name: "traefik under nginx", chart: traefik, ingressClass: "nginx", want: false},
		{name: "ingress-nginx under nginx", chart: nginx, ingressClass: "nginx", want: true},
		{name: "ingress-nginx under traefik", chart: nginx, ingressClass: "traefik", want: false},
		{name: "traefik under traefik", chart: traefik, ingressClass: "traefik", want: true},
		{name: "an ingress chart under an unknown class", chart: traefik, ingressClass: "", want: true},
		{name: "a non-ingress chart", chart: other, ingressClass: "nginx", want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := chartSelectedByIngressClass(tc.chart, tc.ingressClass); got != tc.want {
				t.Errorf("chartSelectedByIngressClass = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestChartReleaseStatusForReport(t *testing.T) {
	cases := []struct {
		name  string
		state ReleaseState
		want  string
	}{
		{name: "no release", state: ReleaseState{}, want: ""},
		{
			name: "deployed",
			state: ReleaseState{
				Deployed: Release{Name: "traefik", Status: release.StatusDeployed},
				Latest:   Release{Name: "traefik", Status: release.StatusDeployed},
			},
			want: "deployed",
		},
		{
			name: "the newest revision is pending over a deployed one",
			state: ReleaseState{
				Deployed: Release{Name: "traefik", Status: release.StatusDeployed},
				Latest:   Release{Name: "traefik", Status: release.StatusPendingUpgrade},
			},
			want: "pending-upgrade",
		},
		{
			name:  "failed without a deployed revision",
			state: ReleaseState{Latest: Release{Name: "traefik", Status: release.StatusFailed}},
			want:  "failed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := chartReleaseStatusForReport(tc.state); got != tc.want {
				t.Errorf("chartReleaseStatusForReport = %q, want %q", got, tc.want)
			}
		})
	}
}
