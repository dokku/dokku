package scheduler_k3s

import (
	"context"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/release"
)

// bundledChart returns a chart pinned in dependencies.json
func bundledChart(t *testing.T, releaseName string) HelmChart {
	t.Helper()
	chart, err := getHelmChart(releaseName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return chart
}

// setupGatewayProperties points the property store at an empty directory
func setupGatewayProperties(t *testing.T) {
	t.Helper()
	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
}

func TestChartValuesGatewayOverlay(t *testing.T) {
	setupGatewayProperties(t)

	cases := []struct {
		chart        string
		ingressClass string
		path         string
		want         interface{}
	}{
		{chart: "traefik", ingressClass: "traefik", path: "providers.kubernetesGateway.enabled", want: nil},
		{chart: "traefik", ingressClass: "traefik-gateway", path: "providers.kubernetesGateway.enabled", want: true},
		{chart: "traefik", ingressClass: "traefik-gateway", path: "providers.kubernetesCRD.enabled", want: true},
		{chart: "traefik", ingressClass: "traefik-gateway", path: "gateway.enabled", want: false},
		{chart: "traefik", ingressClass: "traefik-gateway", path: "gatewayClass.enabled", want: false},
		{chart: "cert-manager", ingressClass: "nginx", path: "config.gatewayAPI.enabled", want: nil},
		{chart: "cert-manager", ingressClass: "nginx-gateway", path: "config.gatewayAPI.enabled", want: true},
		{chart: "cert-manager", ingressClass: "envoy-gateway", path: "crds.enabled", want: true},
		{chart: "envoy-gateway", ingressClass: "envoy-gateway", path: "crds.enabled", want: false},
		{chart: "nginx-gateway-fabric", ingressClass: "nginx-gateway", path: "nginxGateway.gatewayClassName", want: "nginx-gateway"},
		{chart: "nginx-gateway-fabric", ingressClass: "nginx-gateway", path: "nginx.config.compression.type", want: "gzip"},
		{chart: "nginx-gateway-fabric", ingressClass: "nginx-gateway", path: "nginx.config.compression.gzip.vary", want: true},
		{chart: "nginx-gateway-fabric", ingressClass: "nginx-gateway", path: "nginx.service.externalTrafficPolicy", want: "Cluster"},
	}

	for _, tc := range cases {
		t.Run(strings.Join([]string{tc.chart, tc.ingressClass, tc.path}, " "), func(t *testing.T) {
			values, err := chartValues(bundledChart(t, tc.chart), tc.ingressClass)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := valueAtPath(values, strings.Split(tc.path, ".")); got != tc.want {
				t.Errorf("%s = %v, want %v", tc.path, got, tc.want)
			}
		})
	}

	t.Run("nginx gateway compresses more than html", func(t *testing.T) {
		values, err := chartValues(bundledChart(t, "nginx-gateway-fabric"), "nginx-gateway")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		types, _ := valueAtPath(values, []string{"nginx", "config", "compression", "mimeTypes"}).([]interface{})
		found := map[interface{}]bool{}
		for _, mimeType := range types {
			found[mimeType] = true
		}
		for _, want := range []string{"text/css", "application/javascript", "application/json", "image/svg+xml"} {
			if !found[want] {
				t.Errorf("mimeTypes %v does not include %s", types, want)
			}
		}
		if len(types) > 32 {
			t.Errorf("mimeTypes has %d entries, above the limit of 32", len(types))
		}
	})
}

func TestGatewayValuesChanged(t *testing.T) {
	setupGatewayProperties(t)

	enabled := map[string]interface{}{"providers": map[string]interface{}{"kubernetesGateway": map[string]interface{}{"enabled": true}}, "gateway": map[string]interface{}{"enabled": false}, "gatewayClass": map[string]interface{}{"enabled": false}}
	cases := []struct {
		name         string
		chart        string
		ingressClass string
		deployed     map[string]interface{}
		want         bool
	}{
		{name: "traefik to traefik", chart: "traefik", ingressClass: "traefik", deployed: nil, want: false},
		{name: "traefik to traefik-gateway", chart: "traefik", ingressClass: "traefik-gateway", deployed: nil, want: true},
		{name: "traefik-gateway to traefik-gateway", chart: "traefik", ingressClass: "traefik-gateway", deployed: enabled, want: false},
		{name: "traefik-gateway to traefik", chart: "traefik", ingressClass: "traefik", deployed: enabled, want: true},
		{name: "cert-manager to a gateway class", chart: "cert-manager", ingressClass: "envoy-gateway", deployed: nil, want: true},
		{name: "a chart without an overlay", chart: "keda", ingressClass: "traefik-gateway", deployed: nil, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := gatewayValuesChanged(bundledChart(t, tc.chart), Release{Name: tc.chart, Values: tc.deployed}, func(chart HelmChart) (map[string]interface{}, error) {
				return chartValues(chart, tc.ingressClass)
			})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("changed = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestPlanChartInstallsIngressClassValues(t *testing.T) {
	setupGatewayProperties(t)

	charts := []HelmChart{bundledChart(t, "cert-manager"), bundledChart(t, "traefik"), bundledChart(t, "ingress-nginx"), bundledChart(t, "nginx-gateway-fabric"), bundledChart(t, "envoy-gateway")}
	plan := func(t *testing.T, ingressClass string, installed map[string]Release, versions map[string]string) []ChartInstallPlan {
		t.Helper()
		input := planFixture(charts, "v1.37.4+k3s1", installed, versions)
		input.IngressClass = ingressClass
		input.Values = func(chart HelmChart) (map[string]interface{}, error) {
			return chartValues(chart, ingressClass)
		}
		plans, err := planChartInstalls(context.Background(), input)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return plans
	}
	deploy := func(t *testing.T, ingressClass string) map[string]Release {
		t.Helper()
		installed := map[string]Release{}
		for _, planned := range plan(t, ingressClass, map[string]Release{}, nil) {
			installed[planned.Chart.ReleaseName] = Release{Name: planned.Chart.ReleaseName, Version: planned.Target.Version, Status: release.StatusDeployed, Values: planned.Values}
		}
		return installed
	}

	for _, from := range ingressClassNames() {
		for _, to := range ingressClassNames() {
			t.Run(from+" to "+to, func(t *testing.T) {
				want := map[string]bool{}
				if ingressClassDefinitions[from].Chart != ingressClassDefinitions[to].Chart {
					want[ingressClassDefinitions[to].Chart] = true
				}
				if isGatewayClass(from) != isGatewayClass(to) {
					want["cert-manager"] = true
					want[ingressClassDefinitions[to].Chart] = true
				}

				plans := plan(t, to, deploy(t, from), nil)
				if len(plans) != len(want) {
					t.Fatalf("planned %d charts, want %v", len(plans), want)
				}
				for _, planned := range plans {
					if !want[planned.Chart.ReleaseName] {
						t.Errorf("unexpected plan for %s", planned.Chart.ReleaseName)
					}

					replaces := []string{}
					for _, replaced := range planned.ReplacesCharts {
						replaces = append(replaces, replaced.ReleaseName)
					}
					wantReplaces := []string{}
					if planned.Chart.ReleaseName == ingressClassDefinitions[to].Chart && ingressClassDefinitions[from].Chart != ingressClassDefinitions[to].Chart {
						wantReplaces = append(wantReplaces, ingressClassDefinitions[from].Chart)
					}
					if !equalStrings(replaces, wantReplaces) {
						t.Errorf("%s replaces %v, want %v", planned.Chart.ReleaseName, replaces, wantReplaces)
					}
				}
			})
		}
	}

	t.Run("a newer installed release is reinstalled at its own version", func(t *testing.T) {
		installed := deploy(t, "traefik")
		newer := installed["traefik"]
		newer.Version = "99.0.0"
		installed["traefik"] = newer

		for _, planned := range plan(t, "traefik-gateway", installed, map[string]string{"traefik@99.0.0": ">=1.30.0-0"}) {
			if planned.Chart.ReleaseName == "traefik" && planned.Target.Version != "99.0.0" {
				t.Errorf("target = %s, want 99.0.0", planned.Target.Version)
			}
		}
	})

	t.Run("later upgrade steps see the planned values", func(t *testing.T) {
		input := planFixture(charts, "", deploy(t, "traefik"), nil)
		input.IngressClass = "traefik-gateway"
		input.Values = func(chart HelmChart) (map[string]interface{}, error) {
			return chartValues(chart, "traefik-gateway")
		}
		decisions := &decisionLog{}
		input.Log = decisions.log

		if err := planChartPath(context.Background(), input, []string{"v1.37.3+k3s1", "v1.37.4+k3s1"}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		reasons := decisions.reasons["traefik"]
		if len(reasons) != 2 || !strings.HasPrefix(reasons[0], "Reinstalling chart") || !strings.HasPrefix(reasons[1], "Skipping chart") {
			t.Errorf("unexpected decisions: %v", reasons)
		}
	})
}

func TestCustomIngressClassNeverSelectsGatewayCharts(t *testing.T) {
	for _, releaseName := range []string{"nginx-gateway-fabric", "envoy-gateway"} {
		if chartSelectedByIngressClass(bundledChart(t, releaseName), "custom") {
			t.Errorf("%s is selected by a custom class", releaseName)
		}
	}
	for _, releaseName := range []string{"traefik", "ingress-nginx"} {
		if !chartSelectedByIngressClass(bundledChart(t, releaseName), "custom") {
			t.Errorf("%s is no longer selected by a custom class", releaseName)
		}
	}
}

func TestOCIChartReference(t *testing.T) {
	for _, repoURL := range []string{"oci://docker.io/envoyproxy", "oci://docker.io/envoyproxy/"} {
		if got := ociChartReference(repoURL, "gateway-helm"); got != "oci://docker.io/envoyproxy/gateway-helm" {
			t.Errorf("ociChartReference(%q) = %q", repoURL, got)
		}
	}
}

func TestFilterCRDGroups(t *testing.T) {
	crds, err := parseCRDDocuments([][]byte{[]byte(`apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: gateways.gateway.networking.k8s.io
spec:
  group: gateway.networking.k8s.io
---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: envoyproxies.gateway.envoyproxy.io
spec:
  group: gateway.envoyproxy.io
`)})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got := filterCRDGroups(crds, nil); len(got) != 2 {
		t.Errorf("expected every CRD without groups, got %d", len(got))
	}
	got := filterCRDGroups(crds, bundledChart(t, "envoy-gateway").CRDGroups)
	if len(got) != 1 || got[0].GetName() != "envoyproxies.gateway.envoyproxy.io" {
		t.Errorf("unexpected CRDs: %v", got)
	}
}
