package scheduler_k3s

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"helm.sh/helm/v3/pkg/release"
)

// servedKinds returns a lookup of the given Gateway API kinds
func servedKinds(kinds ...string) func() (map[string]bool, error) {
	return func() (map[string]bool, error) {
		served := map[string]bool{}
		for _, kind := range kinds {
			served[kind] = true
		}
		return served, nil
	}
}

func TestCheckGatewayKubernetesVersion(t *testing.T) {
	for _, ingressClass := range ingressClassNames() {
		if err := checkGatewayKubernetesVersion(ingressClass, "v1.37.4+k3s1"); err != nil {
			t.Errorf("%s is refused on 1.37: %v", ingressClass, err)
		}
		err := checkGatewayKubernetesVersion(ingressClass, "v1.36.7+k3s1")
		if (err != nil) != isGatewayClass(ingressClass) {
			t.Errorf("%s on 1.36: %v", ingressClass, err)
		}
	}
}

func TestCheckGatewayRequirements(t *testing.T) {
	enabled := func(chart HelmChart) (bool, error) { return true, nil }
	cases := []struct {
		name         string
		ingressClass string
		version      string
		external     bool
		kinds        []string
		wantErr      string
	}{
		{name: "nginx needs nothing", ingressClass: "nginx", version: "v1.30.0+k3s1"},
		{name: "k3s below 1.37", ingressClass: "nginx-gateway", version: "v1.36.7+k3s1", kinds: []string{"ListenerSet"}, wantErr: "requires Kubernetes 1.37 or newer"},
		{name: "k3s 1.37", ingressClass: "traefik-gateway", version: "v1.37.4+k3s1", kinds: []string{"ListenerSet", "TCPRoute"}},
		{name: "k3s 1.37 without the CRDs", ingressClass: "envoy-gateway", version: "v1.37.4+k3s1", wantErr: "gateway-api-crd"},
		{name: "traefik without TCPRoute", ingressClass: "traefik-gateway", version: "v1.37.4+k3s1", kinds: []string{"ListenerSet"}, wantErr: "serves TCPRoute"},
		{name: "external nginx-gateway below 1.37", ingressClass: "nginx-gateway", version: "v1.35.0", external: true, kinds: []string{"ListenerSet"}},
		{name: "external without the CRDs", ingressClass: "envoy-gateway", version: "v1.37.4", external: true, wantErr: "Install the Gateway API"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkGatewayRequirements(GatewayRequirementsInput{
				Charts:          HelmCharts,
				ClusterVersion:  tc.version,
				Enabled:         enabled,
				ExternalCluster: tc.external,
				IngressClass:    tc.ingressClass,
				ServedKinds:     servedKinds(tc.kinds...),
			})
			if tc.wantErr == "" && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Errorf("error = %v, want %q", err, tc.wantErr)
			}
		})
	}

	t.Run("old chart versions", func(t *testing.T) {
		for name, version := range map[string]string{"traefik": "41.0.0", "cert-manager": "v1.20.0"} {
			charts := []HelmChart{{ReleaseName: name, Version: version, KubeVersion: ">=1.30.0-0"}}
			input := GatewayRequirementsInput{Charts: charts, ClusterVersion: "v1.35.0", Enabled: enabled, ExternalCluster: true, IngressClass: "traefik-gateway", ServedKinds: servedKinds("ListenerSet", "TCPRoute")}
			if err := checkGatewayRequirements(input); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s@%s is accepted: %v", name, version, err)
			}
			input.Enabled = func(chart HelmChart) (bool, error) { return false, nil }
			if err := checkGatewayRequirements(input); err != nil {
				t.Errorf("disabled %s is checked: %v", name, err)
			}
		}
	})
}

func TestWaitForGatewayKinds(t *testing.T) {
	calls := 0
	err := waitForGatewayKinds(context.Background(), "traefik-gateway", func() (map[string]bool, error) {
		calls++
		if calls < 3 {
			return nil, errors.New("not ready")
		}
		return servedKinds("ListenerSet", "TCPRoute")()
	}, time.Millisecond, time.Second)
	if err != nil || calls != 3 {
		t.Errorf("calls = %d, error = %v", calls, err)
	}

	err = waitForGatewayKinds(context.Background(), "nginx-gateway", servedKinds(), time.Millisecond, 10*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "gateway-api-crd component bundled with k3s is not disabled") {
		t.Errorf("unexpected error: %v", err)
	}
}

// gatewayRecorder records the operations a run performs
type gatewayRecorder struct {
	events   []string
	releases map[string]ReleaseState
	waitErr  error
}

// operations returns operations that record their calls
func (r *gatewayRecorder) operations() GatewayOperations {
	return GatewayOperations{
		Install: func(ctx context.Context, ingressClass string) error {
			r.events = append(r.events, "install "+ingressClass)
			return nil
		},
		ReleaseState: func(namespace string, releaseName string) (ReleaseState, error) {
			return r.releases[namespace+"/"+releaseName], nil
		},
		Uninstall: func(namespace string, releaseName string) error {
			r.events = append(r.events, "uninstall "+namespace+"/"+releaseName)
			delete(r.releases, namespace+"/"+releaseName)
			return nil
		},
		WaitGone: func(ctx context.Context, ingressClass string) error {
			r.events = append(r.events, "wait "+ingressClass)
			return r.waitErr
		},
	}
}

// releaseState returns the state of a release with a single revision
func releaseState(status release.Status) ReleaseState {
	revision := Release{Name: GatewayReleaseName, Status: status}
	state := ReleaseState{Latest: revision}
	if status == release.StatusDeployed {
		state.Deployed = revision
	}
	return state
}

func TestRemoveReplacedGateway(t *testing.T) {
	cases := []struct {
		chart     string
		installed bool
		want      []string
	}{
		{chart: "traefik", installed: true, want: []string{"uninstall traefik/dokku-gateway"}},
		{chart: "traefik", want: nil},
		{chart: "ingress-nginx", want: nil},
		{chart: "nginx-gateway-fabric", installed: true, want: []string{"uninstall nginx-gateway/dokku-gateway", "wait nginx-gateway"}},
		{chart: "envoy-gateway", installed: true, want: []string{"uninstall envoy-gateway-system/dokku-gateway", "wait envoy-gateway"}},
		{chart: "envoy-gateway", want: []string{"wait envoy-gateway"}},
	}
	for _, tc := range cases {
		chart := bundledChart(t, tc.chart)
		recorder := &gatewayRecorder{releases: map[string]ReleaseState{}}
		if tc.installed {
			recorder.releases[chart.Namespace+"/"+GatewayReleaseName] = releaseState(release.StatusDeployed)
		}
		if err := removeReplacedGateway(context.Background(), recorder.operations(), chart); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !slices.Equal(recorder.events, tc.want) {
			t.Errorf("%s installed %t: %v, want %v", tc.chart, tc.installed, recorder.events, tc.want)
		}
	}

	recorder := &gatewayRecorder{releases: map[string]ReleaseState{}, waitErr: errors.New("timed out")}
	if err := removeReplacedGateway(context.Background(), recorder.operations(), bundledChart(t, "envoy-gateway")); err == nil {
		t.Errorf("a Gateway that is not removed is ignored")
	}
}

func TestReconcileGateway(t *testing.T) {
	for _, ingressClass := range []string{"traefik-gateway", "nginx-gateway", "envoy-gateway"} {
		recorder := &gatewayRecorder{}
		if err := reconcileGateway(context.Background(), recorder.operations(), ingressClass); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !slices.Equal(recorder.events, []string{"install " + ingressClass}) {
			t.Errorf("%s: %v", ingressClass, recorder.events)
		}
	}

	recorder := &gatewayRecorder{releases: map[string]ReleaseState{"traefik/dokku-gateway": releaseState(release.StatusDeployed)}}
	for _, ingressClass := range []string{"traefik", "traefik", "nginx", "custom"} {
		if err := reconcileGateway(context.Background(), recorder.operations(), ingressClass); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if !slices.Equal(recorder.events, []string{"uninstall traefik/dokku-gateway"}) {
		t.Errorf("unexpected operations: %v", recorder.events)
	}
}

func TestCheckIngressReleases(t *testing.T) {
	pending := releaseState(release.StatusPendingUpgrade)
	cases := []struct {
		name         string
		ingressClass string
		pending      string
		wantErr      bool
	}{
		{name: "nothing pending", ingressClass: "nginx-gateway"},
		{name: "pending gateway", ingressClass: "nginx-gateway", pending: "nginx-gateway/dokku-gateway", wantErr: true},
		{name: "pending gateway of another class", ingressClass: "envoy-gateway", pending: "nginx-gateway/dokku-gateway"},
		{name: "pending cluster issuers", ingressClass: "nginx", pending: "cert-manager/cluster-issuers", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &gatewayRecorder{releases: map[string]ReleaseState{tc.pending: pending}}
			err := checkIngressReleases(tc.ingressClass, recorder.operations().ReleaseState)
			if (err != nil) != tc.wantErr {
				t.Errorf("error = %v, want error %t", err, tc.wantErr)
			}
		})
	}
}

func TestShouldApplyClusterIssuers(t *testing.T) {
	deployed := releaseState(release.StatusDeployed)
	cases := []struct {
		name     string
		releases map[string]ReleaseState
		want     bool
	}{
		{name: "neither", releases: map[string]ReleaseState{}},
		{name: "cert-manager only", releases: map[string]ReleaseState{"cert-manager/cert-manager": deployed}},
		{name: "issuers without cert-manager", releases: map[string]ReleaseState{"cert-manager/cluster-issuers": deployed}},
		{name: "both", releases: map[string]ReleaseState{"cert-manager/cert-manager": deployed, "cert-manager/cluster-issuers": deployed}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recorder := &gatewayRecorder{releases: tc.releases}
			got, err := shouldApplyClusterIssuers(recorder.operations().ReleaseState)
			if err != nil || got != tc.want {
				t.Errorf("apply = %t, error = %v, want %t", got, err, tc.want)
			}
		})
	}
}

func TestTraefikGatewayChanged(t *testing.T) {
	setupGatewayProperties(t)
	values := func(ingressClass string) map[string]interface{} {
		values, err := chartValues(bundledChart(t, "traefik"), ingressClass)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return values
	}
	plan := func(from string, to string) ChartInstallPlan {
		plan := ChartInstallPlan{Chart: bundledChart(t, "traefik"), Values: values(to)}
		if from != "" {
			plan.InstalledRevision = Release{Name: "traefik", Values: values(from)}
		}
		return plan
	}

	cases := []struct {
		from string
		to   string
		want bool
	}{
		{from: "", to: "traefik-gateway"},
		{from: "traefik", to: "traefik"},
		{from: "traefik-gateway", to: "traefik-gateway"},
		{from: "traefik", to: "traefik-gateway", want: true},
		{from: "traefik-gateway", to: "traefik", want: true},
	}
	for _, tc := range cases {
		if got := traefikGatewayChanged([]ChartInstallPlan{plan(tc.from, tc.to)}); got != tc.want {
			t.Errorf("%q to %q = %t, want %t", tc.from, tc.to, got, tc.want)
		}
	}
	if traefikGatewayChanged(nil) {
		t.Errorf("a run without plans changes the class")
	}
}

func TestGatewayChartTemplate(t *testing.T) {
	for _, ingressClass := range []string{"traefik-gateway", "nginx-gateway", "envoy-gateway"} {
		values := gatewayChartValues(ingressClass).Global
		docs := renderTemplateDocuments(t, "templates/gateway-chart/templates", "gateway.yaml", map[string]interface{}{
			"global": map[string]interface{}{
				"controller_name": values.ControllerName,
				"envoy_proxy":     values.EnvoyProxy,
				"http_port":       values.HTTPPort,
				"ingress_class":   values.IngressClass,
				"name":            values.Name,
				"namespace":       values.Namespace,
			},
		}, nil)

		kinds := []string{}
		for _, doc := range docs {
			kinds = append(kinds, doc["kind"].(string))
		}
		want := map[string][]string{
			"envoy-gateway":   {"GatewayClass", "EnvoyProxy", "Gateway"},
			"nginx-gateway":   {"Gateway"},
			"traefik-gateway": {"GatewayClass", "Gateway"},
		}[ingressClass]
		if !slices.Equal(kinds, want) {
			t.Fatalf("%s renders %v, want %v", ingressClass, kinds, want)
		}

		gateway := docs[len(docs)-1]
		if field(t, gateway, "spec", "gatewayClassName") != ingressClass || field(t, gateway, "spec", "allowedListeners", "namespaces", "from") != "All" {
			t.Errorf("%s gateway = %v", ingressClass, gateway)
		}
		if ingressClass == "envoy-gateway" && field(t, docs[0], "spec", "parametersRef", "name") != field(t, docs[1], "metadata", "name") {
			t.Errorf("the GatewayClass does not use the EnvoyProxy")
		}
	}
}

func TestGatewaySystemRequirements(t *testing.T) {
	cases := []struct {
		name    string
		served  ServedClusterResources
		wantErr string
	}{
		{name: "kind missing", served: ServedClusterResources{Gateways: map[string]bool{"traefik/dokku": true}, GatewayKinds: map[string]bool{"TCPRoute": true}}, wantErr: "ListenerSet"},
		{name: "gateway missing", served: ServedClusterResources{GatewayKinds: map[string]bool{"ListenerSet": true, "TCPRoute": true}}, wantErr: "scheduler-k3s:ensure-charts"},
		{name: "gateway of another class", served: ServedClusterResources{Gateways: map[string]bool{"nginx-gateway/dokku": true}, GatewayKinds: map[string]bool{"ListenerSet": true, "TCPRoute": true}}, wantErr: "the traefik/dokku Gateway"},
		{name: "met", served: ServedClusterResources{Gateways: map[string]bool{"traefik/dokku": true}, GatewayKinds: map[string]bool{"ListenerSet": true, "TCPRoute": true}}},
	}
	values := gatewayTestValues("traefik-gateway", gatewayTestApp{domains: []string{"app.example.com"}})
	values.Global.Issuer.Enabled = false
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := systemRequirementsError("app", unmetSystemRequirements(systemChartRequirements(values, nil), tc.served))
			if tc.wantErr == "" && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Errorf("error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}
