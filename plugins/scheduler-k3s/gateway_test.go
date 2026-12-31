package scheduler_k3s

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dokku/dokku/plugins/common"
	. "github.com/onsi/gomega"
	"helm.sh/helm/v3/pkg/release"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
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

// crdRelease returns a reader of the gateway-api-crd release that returns each
// status once and then keeps the last one, with an empty status for no release
func crdRelease(statuses ...release.Status) releaseStateReader {
	return func(namespace string, releaseName string) (ReleaseState, error) {
		if namespace != "kube-system" || releaseName != "gateway-api-crd" {
			return ReleaseState{}, errors.New("unexpected release " + namespace + "/" + releaseName)
		}
		status := statuses[0]
		if len(statuses) > 1 {
			statuses = statuses[1:]
		}
		if status == "" {
			return ReleaseState{}, nil
		}
		return ReleaseState{Latest: Release{Name: releaseName, Namespace: namespace, Status: status}}, nil
	}
}

// installPods returns a lookup of the pods of the job that installs the CRDs,
// with one pod that is unschedulable for the given reason, or none without one
func installPods(reason string) func() ([]corev1.Pod, error) {
	return func() ([]corev1.Pod, error) {
		if reason == "" {
			return nil, nil
		}
		return []corev1.Pod{{
			ObjectMeta: metav1.ObjectMeta{Name: "helm-install-gateway-api-crd-abcde"},
			Status: corev1.PodStatus{Conditions: []corev1.PodCondition{{
				Type:    corev1.PodScheduled,
				Status:  corev1.ConditionFalse,
				Reason:  corev1.PodReasonUnschedulable,
				Message: reason,
			}}},
		}}, nil
	}
}

func TestWaitForGatewayKinds(t *testing.T) {
	tainted := "0/1 nodes are available: 1 node(s) had untolerated taint(s)."
	unschedulable := "No node can run pod helm-install-gateway-api-crd-abcde in namespace kube-system, which installs them: 0/1 nodes are available: 1 node(s) had untolerated taint(s). Add a node that can run it, or let it run on tainted server nodes"
	all := []string{"ListenerSet", "TCPRoute"}
	inspect := "Check the job installing them with 'kubectl -n kube-system describe pods -l helmcharts.helm.cattle.io/chart=gateway-api-crd' and 'kubectl -n kube-system logs job/helm-install-gateway-api-crd'"
	disabled := "The cluster does not serve ListenerSet and TCPRoute in gateway.networking.k8s.io/v1. Remove gateway-api-crd from the disabled k3s components"
	cases := []struct {
		name         string
		ingressClass string
		version      string
		kinds        []string
		statuses     []release.Status
		disabled     bool
		pod          string
		polls        int
		wantErr      string
	}{
		{name: "installed by k3s", ingressClass: "nginx", kinds: all, statuses: []release.Status{release.StatusDeployed}, polls: 1},
		{name: "installed by the operator", disabled: true, ingressClass: "nginx", kinds: all, statuses: []release.Status{""}, polls: 1},
		{name: "operator CRDs before k3s installs its own", ingressClass: "nginx", kinds: all, statuses: []release.Status{"", release.StatusPendingInstall, release.StatusDeployed}, polls: 3},
		{name: "not installed yet", ingressClass: "nginx", statuses: []release.Status{""}, wantErr: "k3s has not installed its gateway-api-crd chart yet. " + inspect},
		{name: "deployed but not served", ingressClass: "nginx", statuses: []release.Status{release.StatusDeployed}, wantErr: "gateway.networking.k8s.io/v1. " + inspect},
		{name: "served while pending, then deployed", ingressClass: "nginx", kinds: all, statuses: []release.Status{release.StatusPendingInstall, release.StatusPendingInstall, release.StatusDeployed}, polls: 3},
		{name: "failed, then retried by k3s", ingressClass: "nginx-gateway", kinds: all, statuses: []release.Status{release.StatusFailed, release.StatusPendingUpgrade, release.StatusDeployed}, polls: 3},
		{name: "k3s below 1.37", ingressClass: "nginx", version: "v1.36.8+k3s1", statuses: []release.Status{""}},
		{name: "missing with nginx", disabled: true, ingressClass: "nginx", statuses: []release.Status{""}, wantErr: disabled},
		{name: "missing with traefik-gateway", disabled: true, ingressClass: "traefik-gateway", statuses: []release.Status{""}, wantErr: disabled},
		{name: "older CRDs with nginx", disabled: true, ingressClass: "nginx", kinds: []string{"ListenerSet"}, statuses: []release.Status{""}, wantErr: "does not serve TCPRoute in"},
		{name: "nginx-gateway needs no TCPRoute", disabled: true, ingressClass: "nginx-gateway", kinds: []string{"ListenerSet"}, statuses: []release.Status{""}, polls: 1},
		{name: "stays pending", ingressClass: "nginx", kinds: all, statuses: []release.Status{release.StatusPendingInstall}, wantErr: "Release gateway-api-crd in namespace kube-system is pending-install. " + inspect},
		{name: "tainted nodes with nginx", ingressClass: "nginx", statuses: []release.Status{""}, pod: tainted, wantErr: unschedulable},
		{name: "tainted nodes with traefik-gateway", ingressClass: "traefik-gateway", statuses: []release.Status{""}, pod: tainted, wantErr: unschedulable},
		{name: "ready with a newer job left unschedulable", ingressClass: "nginx", kinds: all, statuses: []release.Status{release.StatusDeployed}, pod: tainted, polls: 1},
		{name: "stays failed", ingressClass: "nginx-gateway", kinds: all, statuses: []release.Status{release.StatusFailed}, wantErr: "Release gateway-api-crd in namespace kube-system is failed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			version := tc.version
			if version == "" {
				version = "v1.37.4+k3s1"
			}
			timeout := 10 * time.Second
			if tc.wantErr != "" {
				timeout = 50 * time.Millisecond
			}
			polls := 0
			state := crdRelease(tc.statuses...)
			err := waitForGatewayKinds(context.Background(), GatewayWaitInput{
				Action:       "upgraded",
				IngressClass: tc.ingressClass,
				InstallChart: func() (bool, error) { return !tc.disabled, nil },
				InstallPods:  installPods(tc.pod),
				Interval:     time.Millisecond,
				K3sVersion:   version,
				ReleaseState: func(namespace string, releaseName string) (ReleaseState, error) {
					polls++
					return state(namespace, releaseName)
				},
				RerunCommand: "dokku scheduler-k3s:upgrade",
				ServedKinds:  servedKinds(tc.kinds...),
				Timeout:      timeout,
			})
			if tc.wantErr == "" {
				if err != nil || polls != tc.polls {
					t.Errorf("polls = %d, want %d, error = %v", polls, tc.polls, err)
				}
				return
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("error = %v, want a timeout", err)
			}
			for _, want := range []string{"k3s v1.37.4+k3s1 was upgraded, but", tc.wantErr, "and then run 'dokku scheduler-k3s:upgrade'"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want %q", err, want)
				}
			}
		})
	}
}

func TestWaitForGatewayKindsRetriesFailedLookups(t *testing.T) {
	stateCalls, chartCalls, kindCalls := 0, 0, 0
	input := GatewayWaitInput{
		Action:       "installed",
		IngressClass: "nginx",
		InstallChart: func() (bool, error) {
			chartCalls++
			if chartCalls == 1 {
				return false, errors.New("connection refused")
			}
			return false, nil
		},
		InstallPods: func() ([]corev1.Pod, error) {
			return nil, errors.New("connection refused")
		},
		Interval:   time.Millisecond,
		K3sVersion: "v1.37.4+k3s1",
		ReleaseState: func(namespace string, releaseName string) (ReleaseState, error) {
			stateCalls++
			if stateCalls == 1 {
				return ReleaseState{}, errors.New("connection refused")
			}
			return ReleaseState{}, nil
		},
		RerunCommand: "dokku scheduler-k3s:upgrade",
		ServedKinds: func() (map[string]bool, error) {
			kindCalls++
			if kindCalls == 1 {
				return nil, errors.New("not ready")
			}
			return servedKinds("ListenerSet", "TCPRoute")()
		},
		Timeout: 10 * time.Second,
	}
	if err := waitForGatewayKinds(context.Background(), input); err != nil || stateCalls != 4 || chartCalls != 3 || kindCalls != 2 {
		t.Errorf("state calls = %d, chart calls = %d, kind calls = %d, error = %v", stateCalls, chartCalls, kindCalls, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	input.ReleaseState = crdRelease(release.StatusPendingInstall)
	if err := waitForGatewayKinds(ctx, input); !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want a cancelled context", err)
	}
}

func TestGatewayCRDInstallPods(t *testing.T) {
	pod := func(namespace string, name string, chart string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: map[string]string{"helmcharts.helm.cattle.io/chart": chart}}}
	}
	client := fake.NewSimpleClientset(
		pod("kube-system", "crd", "gateway-api-crd"),
		pod("kube-system", "other-chart", "traefik"),
		pod("default", "other-namespace", "gateway-api-crd"),
	)
	pods, err := gatewayCRDInstallPods(context.Background(), KubernetesClient{Client: client})
	if err != nil || len(pods) != 1 || pods[0].Name != "crd" {
		t.Errorf("pods = %v, error = %v", pods, err)
	}
}

func TestGatewayCRDChartExists(t *testing.T) {
	chart := func(namespace string, name string) runtime.Object {
		return &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "helm.cattle.io/v1",
			"kind":       "HelmChart",
			"metadata":   map[string]interface{}{"name": name, "namespace": namespace},
		}}
	}
	for want, charts := range map[bool][]runtime.Object{
		true:  {chart("kube-system", "gateway-api-crd")},
		false: {chart("kube-system", "traefik"), chart("default", "gateway-api-crd")},
	} {
		client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{helmChartGVR: "HelmChartList"}, charts...)
		got, err := gatewayCRDChartExists(context.Background(), KubernetesClient{DynamicClient: client})
		if err != nil || got != want {
			t.Errorf("exists = %t, want %t, error = %v", got, want, err)
		}
	}
}

func TestServedOrInstallingKinds(t *testing.T) {
	cases := []struct {
		name       string
		served     bool
		installing bool
		statuses   []release.Status
		polls      int
		wantServed bool
		wantErr    string
	}{
		{name: "served", served: true, installing: true, statuses: []release.Status{release.StatusFailed}, wantServed: true},
		{name: "disabled", statuses: []release.Status{""}},
		{name: "still installing", installing: true, statuses: []release.Status{"", release.StatusPendingInstall, release.StatusDeployed}, polls: 3, wantServed: true},
		{name: "never installed", installing: true, statuses: []release.Status{""}, wantErr: "The traefik-gateway ingress-class cannot be used yet, as the Gateway API CRDs are not ready (context deadline exceeded): k3s has not installed its gateway-api-crd chart yet."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			timeout := 10 * time.Second
			if tc.wantErr != "" {
				timeout = 50 * time.Millisecond
			}
			polls := 0
			state := crdRelease(tc.statuses...)
			served, err := servedOrInstallingKinds(context.Background(), GatewayWaitInput{
				IngressClass: "traefik-gateway",
				InstallChart: func() (bool, error) { return tc.installing, nil },
				InstallPods:  installPods(""),
				Interval:     time.Millisecond,
				ReleaseState: func(namespace string, releaseName string) (ReleaseState, error) {
					polls++
					return state(namespace, releaseName)
				},
				RerunCommand: "dokku scheduler-k3s:ensure-charts",
				ServedKinds: func() (map[string]bool, error) {
					if tc.served || (tc.polls > 0 && polls == tc.polls) {
						return servedKinds("ListenerSet", "TCPRoute")()
					}
					return servedKinds()()
				},
				Timeout: timeout,
			})
			if tc.wantErr != "" {
				if err == nil || !strings.HasPrefix(err.Error(), tc.wantErr) || !strings.HasSuffix(err.Error(), "and then run 'dokku scheduler-k3s:ensure-charts'") {
					t.Errorf("error = %v, want %q", err, tc.wantErr)
				}
				return
			}
			if err != nil || polls != tc.polls || served["TCPRoute"] != tc.wantServed {
				t.Errorf("polls = %d, want %d, served = %v, error = %v", polls, tc.polls, served, err)
			}
		})
	}
}

func TestGatewayWaitReadsTheReleaseSilently(t *testing.T) {
	setupChartMigrationTest(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"kind":"SecretList","apiVersion":"v1","metadata":{},"items":[]}`)
	}))
	defer server.Close()
	kubeconfig := filepath.Join(t.TempDir(), "kubeconfig")
	config := fmt.Sprintf(`{"apiVersion":"v1","kind":"Config","current-context":"t","clusters":[{"name":"t","cluster":{"server":%q}}],"contexts":[{"name":"t","context":{"cluster":"t","user":"t"}}],"users":[{"name":"t","user":{}}]}`, server.URL)
	Expect(os.WriteFile(kubeconfig, []byte(config), 0600)).To(Succeed())
	Expect(common.PropertyWrite("scheduler-k3s", "--global", "kubeconfig-path", kubeconfig)).To(Succeed())

	original := DeployLogPrinter
	defer func() { DeployLogPrinter = original }()
	logged := []string{}
	DeployLogPrinter = func(format string, v ...interface{}) { logged = append(logged, fmt.Sprintf(format, v...)) }

	_, err := newGatewayWaitInput(context.Background(), KubernetesClient{}, "nginx").ReleaseState(gatewayCRDNamespace, gatewayCRDReleaseName)
	Expect(err).NotTo(HaveOccurred())
	Expect(logged).To(BeEmpty())

	_, err = helmReleaseState(gatewayCRDNamespace, gatewayCRDReleaseName)
	Expect(err).NotTo(HaveOccurred())
	Expect(logged).To(ContainElement(ContainSubstring("getting history for release")))
}

func TestWithGatewayKinds(t *testing.T) {
	missing := errors.New("missing CRDs")
	for _, ingressClass := range ingressClassNames() {
		events := []string{}
		err := withGatewayKinds(ingressClass, func() error {
			events = append(events, "wait")
			return missing
		}, func() error {
			events = append(events, "steps")
			return nil
		})

		want := []string{"steps", "wait"}
		if isGatewayClass(ingressClass) {
			want = []string{"wait"}
		}
		if !errors.Is(err, missing) || !slices.Equal(events, want) {
			t.Errorf("%s: events = %v, want %v, error = %v", ingressClass, events, want, err)
		}
	}
}

func TestUpgradeCommand(t *testing.T) {
	for version, want := range map[string]string{
		"":             "dokku scheduler-k3s:upgrade",
		"v1.37.4+k3s1": "dokku scheduler-k3s:upgrade --k3s-version v1.37.4+k3s1",
	} {
		if got := upgradeCommand(version); got != want {
			t.Errorf("upgradeCommand(%q) = %q, want %q", version, got, want)
		}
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
