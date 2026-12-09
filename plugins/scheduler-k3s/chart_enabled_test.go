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
