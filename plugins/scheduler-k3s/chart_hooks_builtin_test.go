package scheduler_k3s

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"reflect"
	"testing"

	"github.com/Masterminds/semver/v3"
	"gopkg.in/yaml.v3"
	admissionregistrationv1 "k8s.io/api/admissionregistration/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
)

func TestBuiltinChartHookVersions(t *testing.T) {
	cases := map[string][]string{
		"cert-manager": {"v1.14.7", "v1.15.5", "v1.16.5", "v1.17.4", "v1.18.6", "v1.19.6", "v1.20.5", "v1.21.4"},
		"longhorn":     {"1.6.4", "1.7.3", "1.8.2", "1.9.2", "1.10.5", "1.11.2", "1.12.2", "1.13.1"},
		"traefik":      {"28.0.0"},
	}

	for releaseName, want := range cases {
		if got := versionsOf(ChartHooks[releaseName]); !equalStrings(got, want) {
			t.Errorf("%s hooks = %v, want %v", releaseName, got, want)
		}
	}

	for _, hook := range ChartHooks["longhorn"] {
		if hook.PostUpgrade == nil {
			t.Errorf("longhorn %s must wait for longhorn to finish upgrading", hook.TargetVersion)
		}
	}
	if ChartHooks["longhorn"][4].PreUpgrade == nil || ChartHooks["longhorn"][4].Preflight == nil {
		t.Errorf("longhorn 1.10.5 must check the stored CRD versions")
	}
	if ChartHooks["cert-manager"][0].Values == nil {
		t.Errorf("cert-manager v1.14.7 must use the legacy CRD values")
	}
	if !ChartHooks["traefik"][0].SkipIntermediateUpgrade {
		t.Errorf("traefik 28.0.0 must not be installed")
	}
}

func TestCertManagerUpgradeFromCurrentRelease(t *testing.T) {
	hooks, err := selectChartHooks("cert-manager", "v1.13.3", "v1.22.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	steps := summarizeSteps(chartUpgradeSteps(ChartInstallPlan{
		Chart:             HelmChart{ReleaseName: "cert-manager", Version: "v1.22.0"},
		Hooks:             hooks,
		InstalledRevision: Release{Name: "cert-manager", Version: "v1.13.3"},
		Target:            ChartTarget{Version: "v1.22.0"},
	}))

	versions := []string{}
	for _, step := range steps {
		versions = append(versions, step.Version)
	}
	want := []string{"v1.14.7", "v1.15.5", "v1.16.5", "v1.17.4", "v1.18.6", "v1.19.6", "v1.20.5", "v1.21.4", "v1.22.0"}
	if !equalStrings(versions, want) {
		t.Errorf("steps = %v, want %v", versions, want)
	}
	if !steps[0].HasValues {
		t.Errorf("the first step must transform its values")
	}
}

func TestLonghornUpgradeSteps(t *testing.T) {
	cases := []struct {
		name      string
		installed string
		target    string
		want      []string
	}{
		{name: "an old release moves one minor at a time", installed: "1.5.3", target: "1.13.1", want: []string{"1.6.4", "1.7.3", "1.8.2", "1.9.2", "1.10.5", "1.11.2", "1.12.2", "1.13.1"}},
		{name: "the pinned version is reached through 1.12", installed: "1.11.2", target: "1.13.1", want: []string{"1.12.2", "1.13.1"}},
		{name: "a cluster capped to the fallback stays on 1.12", installed: "1.11.2", target: "1.12.2", want: []string{"1.12.2"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hooks, err := selectChartHooks("longhorn", tc.installed, tc.target)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			steps := summarizeSteps(chartUpgradeSteps(ChartInstallPlan{
				Chart:             HelmChart{ReleaseName: "longhorn", Version: "1.13.1"},
				Hooks:             hooks,
				InstalledRevision: Release{Name: "longhorn", Version: tc.installed},
				Target:            ChartTarget{Version: tc.target},
			}))

			versions := []string{}
			for _, step := range steps {
				versions = append(versions, step.Version)
				if !equalStrings(step.PostUpgrade, []string{step.Version}) {
					t.Errorf("step %s post-upgrade hooks = %v, want its own", step.Version, step.PostUpgrade)
				}
			}
			if !equalStrings(versions, tc.want) {
				t.Errorf("steps = %v, want %v", versions, tc.want)
			}
		})
	}
}

// TestLonghornValuesTolerateCriticalAddonsTaint checks every longhorn workload
// the chart deploys can run on nodes added with --taint-scheduling, as the
// chart upgrade waits for all of them to become ready
func TestLonghornValuesTolerateCriticalAddonsTaint(t *testing.T) {
	contents, err := templates.ReadFile("templates/helm-config/longhorn.yaml")
	if err != nil {
		t.Fatalf("read values: %v", err)
	}
	values := map[string]interface{}{}
	if err := yaml.Unmarshal(contents, &values); err != nil {
		t.Fatalf("unmarshal values: %v", err)
	}

	want := []interface{}{map[string]interface{}{"key": "CriticalAddonsOnly", "operator": "Equal", "value": "true", "effect": "NoSchedule"}}
	for _, component := range []string{"longhornManager", "longhornGlobalManager", "longhornDriver", "longhornUI"} {
		got, _, err := unstructured.NestedFieldNoCopy(values, component, "tolerations")
		if err != nil {
			t.Fatalf("read %s tolerations: %v", component, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s tolerations = %v, want %v", component, got, want)
		}
	}
}

func TestTraefikUpgradeRewritesRoutesAfterTheFinalStep(t *testing.T) {
	hooks, err := selectChartHooks("traefik", "26.0.0", "43.1.0")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	steps := summarizeSteps(chartUpgradeSteps(ChartInstallPlan{
		Chart:             HelmChart{ReleaseName: "traefik", Version: "43.1.0", UpgradeCRDs: true},
		Hooks:             hooks,
		InstalledRevision: Release{Name: "traefik", Version: "26.0.0"},
		Target:            ChartTarget{Version: "43.1.0"},
	}))

	want := []stepSummary{{ApplyCRDs: true, Version: "43.1.0", PreUpgrade: []string{}, PostUpgrade: []string{"28.0.0"}}}
	if !reflect.DeepEqual(steps, want) {
		t.Errorf("steps = %+v, want %+v", steps, want)
	}
}

func TestCertManagerLegacyCRDValues(t *testing.T) {
	cases := []struct {
		name   string
		values map[string]interface{}
		want   map[string]interface{}
	}{
		{
			name:   "crds.enabled true yields installCRDs true",
			values: map[string]interface{}{"crds": map[string]interface{}{"enabled": true, "keep": true}, "replicaCount": 1},
			want:   map[string]interface{}{"installCRDs": true, "replicaCount": 1},
		},
		{
			name:   "crds.enabled false yields installCRDs false",
			values: map[string]interface{}{"crds": map[string]interface{}{"enabled": false, "keep": true}},
			want:   map[string]interface{}{"installCRDs": false},
		},
		{
			name:   "crds.enabled as a string is parsed",
			values: map[string]interface{}{"crds": map[string]interface{}{"enabled": "false"}},
			want:   map[string]interface{}{"installCRDs": false},
		},
		{
			name:   "an explicit installCRDs is kept",
			values: map[string]interface{}{"crds": map[string]interface{}{"enabled": true}, "installCRDs": false},
			want:   map[string]interface{}{"installCRDs": false},
		},
		{
			name:   "installCRDs defaults to true",
			values: map[string]interface{}{"replicaCount": 1},
			want:   map[string]interface{}{"installCRDs": true, "replicaCount": 1},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := certManagerLegacyCRDValues(tc.values)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("values = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestRewriteTraefikV2Wildcard(t *testing.T) {
	cases := []struct {
		match   string
		want    string
		changed bool
	}{
		{
			match:   "HostRegexp(`{subdomain:[^.]+}.example.com`)",
			want:    "HostRegexp(`^[^.]+\\.example\\.com$`)",
			changed: true,
		},
		{
			match:   "HostRegexp(`{subdomain:[^.]+}.example.com`) && PathPrefix(`/api`)",
			want:    "HostRegexp(`^[^.]+\\.example\\.com$`) && PathPrefix(`/api`)",
			changed: true,
		},
		{
			match:   "Host(`app.example.com`)",
			want:    "Host(`app.example.com`)",
			changed: false,
		},
		{
			match:   "HostRegexp(`^[^.]+\\.example\\.com$`)",
			want:    "HostRegexp(`^[^.]+\\.example\\.com$`)",
			changed: false,
		},
		{
			match:   "HostRegexp(`{name:[a-z]+}.example.com`)",
			want:    "HostRegexp(`{name:[a-z]+}.example.com`)",
			changed: false,
		},
	}

	for _, tc := range cases {
		got, changed := rewriteTraefikV2Wildcard(tc.match)
		if got != tc.want || changed != tc.changed {
			t.Errorf("rewriteTraefikV2Wildcard(%q) = (%q, %t), want (%q, %t)", tc.match, got, changed, tc.want, tc.changed)
		}
	}
}

func TestRewriteIngressRouteWildcards(t *testing.T) {
	route := &unstructured.Unstructured{Object: map[string]interface{}{
		"spec": map[string]interface{}{
			"routes": []interface{}{
				map[string]interface{}{"kind": "Rule", "match": "HostRegexp(`{subdomain:[^.]+}.example.com`)", "priority": int64(1)},
				map[string]interface{}{"kind": "Rule", "match": "Host(`app.example.com`)"},
			},
		},
	}}

	changed, err := rewriteIngressRouteWildcards(route)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !changed {
		t.Fatalf("expected the route to change")
	}

	routes, _, _ := unstructured.NestedSlice(route.Object, "spec", "routes")
	if got := routes[0].(map[string]interface{})["match"]; got != "HostRegexp(`^[^.]+\\.example\\.com$`)" {
		t.Errorf("wildcard match = %v", got)
	}
	if got := routes[0].(map[string]interface{})["priority"]; got != int64(1) {
		t.Errorf("priority = %v, want it preserved", got)
	}
	if got := routes[1].(map[string]interface{})["match"]; got != "Host(`app.example.com`)" {
		t.Errorf("exact match = %v", got)
	}

	changed, err = rewriteIngressRouteWildcards(route)
	if err != nil || changed {
		t.Errorf("a rewritten route should not change again, got (%t, %v)", changed, err)
	}

	empty := &unstructured.Unstructured{Object: map[string]interface{}{"spec": map[string]interface{}{}}}
	if changed, err := rewriteIngressRouteWildcards(empty); changed || err != nil {
		t.Errorf("a route without rules should be unchanged, got (%t, %v)", changed, err)
	}
}

// pemKey encodes a private key in the given PEM block type
func pemKey(t *testing.T, blockType string, der []byte) []byte {
	t.Helper()
	return pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der})
}

func TestIsECPrivateKey(t *testing.T) {
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ec key: %v", err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}

	sec1, err := x509.MarshalECPrivateKey(ecKey)
	if err != nil {
		t.Fatalf("marshal ec key: %v", err)
	}
	ecPKCS8, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatalf("marshal ec pkcs8: %v", err)
	}
	rsaPKCS8, err := x509.MarshalPKCS8PrivateKey(rsaKey)
	if err != nil {
		t.Fatalf("marshal rsa pkcs8: %v", err)
	}

	cases := []struct {
		name string
		data []byte
		want bool
	}{
		{name: "sec1 ec key", data: pemKey(t, "EC PRIVATE KEY", sec1), want: true},
		{name: "pkcs8 ec key", data: pemKey(t, "PRIVATE KEY", ecPKCS8), want: true},
		{name: "pkcs8 rsa key", data: pemKey(t, "PRIVATE KEY", rsaPKCS8), want: false},
		{name: "pkcs1 rsa key", data: pemKey(t, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rsaKey)), want: false},
		{name: "not pem", data: []byte("not a key"), want: false},
		{name: "empty", data: nil, want: false},
	}

	for _, tc := range cases {
		if got := isECPrivateKey(tc.data); got != tc.want {
			t.Errorf("%s: isECPrivateKey = %t, want %t", tc.name, got, tc.want)
		}
	}
}

func TestLonghornVersionReached(t *testing.T) {
	cases := []struct {
		value, target string
		want          bool
	}{
		{value: "v1.10.5", target: "1.10.5", want: true},
		{value: "v1.11.0", target: "1.10.5", want: true},
		{value: "v1.9.2", target: "1.10.5", want: false},
		{value: "", target: "1.10.5", want: false},
	}

	for _, tc := range cases {
		if got := longhornVersionReached(tc.value, tc.target); got != tc.want {
			t.Errorf("longhornVersionReached(%q, %q) = %t, want %t", tc.value, tc.target, got, tc.want)
		}
	}
}

// crdWithStoredVersions builds a CRD with the given stored versions
func crdWithStoredVersions(name string, storedVersions ...interface{}) unstructured.Unstructured {
	crd := unstructured.Unstructured{Object: map[string]interface{}{
		"status": map[string]interface{}{"storedVersions": storedVersions},
	}}
	crd.SetName(name)
	return crd
}

func TestLonghornCRDsPendingMigration(t *testing.T) {
	crds := []unstructured.Unstructured{
		crdWithStoredVersions("volumes.longhorn.io", "v1beta2"),
		crdWithStoredVersions("settings.longhorn.io", "v1beta1", "v1beta2"),
		crdWithStoredVersions("engines.longhorn.io", "v1beta1"),
		crdWithStoredVersions("ingressroutes.traefik.io", "v1alpha1"),
	}

	got := longhornCRDsPendingMigration(crds)
	if !equalStrings(got, []string{"engines.longhorn.io", "settings.longhorn.io"}) {
		t.Errorf("pending = %v", got)
	}
}

func TestLonghornStoredVersionsChecks(t *testing.T) {
	scheme := runtime.NewScheme()
	listKinds := map[schema.GroupVersionResource]string{customResourceDefinitionGVR: "CustomResourceDefinitionList"}
	pending := crdWithStoredVersions("engines.longhorn.io", "v1beta1")
	pending.SetAPIVersion("apiextensions.k8s.io/v1")
	pending.SetKind("CustomResourceDefinition")
	clientset := KubernetesClient{DynamicClient: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(scheme, listKinds, &pending)}
	chart := HelmChart{ReleaseName: "longhorn", Namespace: longhornNamespace}

	cases := []struct {
		name           string
		installed      Release
		wantPreflight  bool
		wantPreUpgrade bool
	}{
		{name: "before the 1.9 step the check runs before the upgrade", installed: Release{Name: "longhorn", Version: "1.8.2"}, wantPreUpgrade: true},
		{name: "at the 1.9 step the check runs in preflight", installed: Release{Name: "longhorn", Version: "1.9.2"}, wantPreflight: true},
		{name: "past the 1.9 step the check runs in preflight", installed: Release{Name: "longhorn", Version: "1.9.3"}, wantPreflight: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := verifyLonghornStoredVersionsPreflight(context.Background(), clientset, chart, tc.installed)
			if (err != nil) != tc.wantPreflight {
				t.Errorf("preflight error = %v, want an error: %t", err, tc.wantPreflight)
			}

			err = verifyLonghornStoredVersionsPreUpgrade(context.Background(), clientset, chart, tc.installed)
			if (err != nil) != tc.wantPreUpgrade {
				t.Errorf("pre-upgrade error = %v, want an error: %t", err, tc.wantPreUpgrade)
			}
		})
	}
}

func TestReplaceSystemUpgradeClusterRoleBinding(t *testing.T) {
	cases := []struct {
		name        string
		objects     []rbacv1.ClusterRoleBinding
		wantDeleted bool
	}{
		{
			name:        "a cluster-admin binding is deleted",
			objects:     []rbacv1.ClusterRoleBinding{{ObjectMeta: metav1.ObjectMeta{Name: "system-upgrade"}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "cluster-admin"}}},
			wantDeleted: true,
		},
		{
			name:        "a narrower binding is kept",
			objects:     []rbacv1.ClusterRoleBinding{{ObjectMeta: metav1.ObjectMeta{Name: "system-upgrade"}, RoleRef: rbacv1.RoleRef{Kind: "ClusterRole", Name: "system-upgrade-controller"}}},
			wantDeleted: false,
		},
		{
			name:        "a missing binding is fine",
			objects:     nil,
			wantDeleted: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset()
			for i := range tc.objects {
				if _, err := client.RbacV1().ClusterRoleBindings().Create(context.Background(), &tc.objects[i], metav1.CreateOptions{}); err != nil {
					t.Fatalf("create binding: %v", err)
				}
			}
			clientset := KubernetesClient{Client: client}

			if err := replaceSystemUpgradeClusterRoleBinding(context.Background(), clientset); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			_, err := clientset.GetClusterRoleBinding(context.Background(), ClusterRoleBindingInput{Name: "system-upgrade"})
			if deleted := k8serrors.IsNotFound(err); deleted != tc.wantDeleted {
				t.Errorf("deleted = %t, want %t (err %v)", deleted, tc.wantDeleted, err)
			}
		})
	}
}

func TestRecreateLonghornWebhooksForECCA(t *testing.T) {
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ec key: %v", err)
	}
	sec1, err := x509.MarshalECPrivateKey(ecKey)
	if err != nil {
		t.Fatalf("marshal ec key: %v", err)
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}

	chart := HelmChart{ReleaseName: "longhorn", Namespace: "longhorn-system"}
	cases := []struct {
		name        string
		key         []byte
		wantDeleted bool
	}{
		{name: "an EC CA recreates the webhooks", key: pemKey(t, "EC PRIVATE KEY", sec1), wantDeleted: true},
		{name: "an RSA CA leaves the webhooks alone", key: pemKey(t, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rsaKey)), wantDeleted: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := fake.NewSimpleClientset(
				&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "longhorn-webhook-ca", Namespace: "longhorn-system"}, Data: map[string][]byte{"tls.key": tc.key}},
				&admissionregistrationv1.MutatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "longhorn-webhook-mutator"}},
				&admissionregistrationv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: "longhorn-webhook-validator"}},
				&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "longhorn-manager-abc", Namespace: "longhorn-system", Labels: map[string]string{"app": "longhorn-manager"}}},
			)
			clientset := KubernetesClient{Client: client}

			if err := recreateLonghornWebhooksForECCA(context.Background(), clientset, chart, Release{}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			_, mutatorErr := client.AdmissionregistrationV1().MutatingWebhookConfigurations().Get(context.Background(), "longhorn-webhook-mutator", metav1.GetOptions{})
			_, validatorErr := client.AdmissionregistrationV1().ValidatingWebhookConfigurations().Get(context.Background(), "longhorn-webhook-validator", metav1.GetOptions{})
			pods, err := client.CoreV1().Pods("longhorn-system").List(context.Background(), metav1.ListOptions{})
			if err != nil {
				t.Fatalf("list pods: %v", err)
			}

			if k8serrors.IsNotFound(mutatorErr) != tc.wantDeleted || k8serrors.IsNotFound(validatorErr) != tc.wantDeleted {
				t.Errorf("webhooks deleted = (%v, %v), want %t", mutatorErr, validatorErr, tc.wantDeleted)
			}
			if (len(pods.Items) == 0) != tc.wantDeleted {
				t.Errorf("manager pods = %d, want deleted %t", len(pods.Items), tc.wantDeleted)
			}
		})
	}

	t.Run("a missing CA is fine", func(t *testing.T) {
		clientset := KubernetesClient{Client: fake.NewSimpleClientset()}
		if err := recreateLonghornWebhooksForECCA(context.Background(), clientset, chart, Release{}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

// lastMinorOfMajor names, per chart, the last minor version released in each
// major version that a chart's pin has moved past. A maintainer adds the
// previous major's last minor here when bumping cert-manager to a new major
// version, so that TestChartStepHooksCoverPinnedVersions can require the step
// hook upgrades pass through before crossing into the new major.
var lastMinorOfMajor = map[string]map[uint64]uint64{}

// TestChartStepHooksCoverPinnedVersions fails a bump of cert-manager or
// longhorn to a new minor until its step hook is added: cert-manager only
// supports upgrading one minor at a time, so it needs a step at the minor just
// below the pinned version, or at the last minor of the previous major version
// listed in lastMinorOfMajor when pinned at a new major's first minor, and
// longhorn needs a step in the pinned minor so that upgrades wait for longhorn
// to finish
func TestChartStepHooksCoverPinnedVersions(t *testing.T) {
	cases := map[string]int64{
		"cert-manager": -1,
		"longhorn":     0,
	}

	for releaseName, minorOffset := range cases {
		var pinned *semver.Version
		for _, chart := range HelmCharts {
			if chart.ReleaseName != releaseName {
				continue
			}
			version, err := semver.NewVersion(chart.Version)
			if err != nil {
				t.Fatalf("invalid %s version %q: %v", releaseName, chart.Version, err)
			}
			pinned = version
		}
		if pinned == nil {
			t.Fatalf("%s is not a bundled chart", releaseName)
		}

		wantMajor := pinned.Major()
		wantMinor := int64(pinned.Minor()) + minorOffset
		if wantMinor < 0 {
			if wantMajor == 0 {
				t.Errorf("%s is pinned at %s, which has no earlier minor version to require a step hook for", releaseName, pinned.Original())
				continue
			}

			previousMajor := wantMajor - 1
			lastMinor, ok := lastMinorOfMajor[releaseName][previousMajor]
			if !ok {
				t.Errorf("%s is pinned at %s, the first minor of major version %d. Add the last minor of major version %d to lastMinorOfMajor for %s, along with its step hook in chart_hooks_builtin.go", releaseName, pinned.Original(), wantMajor, previousMajor, releaseName)
				continue
			}
			wantMajor = previousMajor
			wantMinor = int64(lastMinor)
		}

		found := false
		for _, hook := range ChartHooks[releaseName] {
			version, err := semver.NewVersion(hook.TargetVersion)
			if err != nil {
				t.Fatalf("invalid %s hook version %q: %v", releaseName, hook.TargetVersion, err)
			}
			if version.Major() == wantMajor && int64(version.Minor()) == wantMinor {
				found = true
			}
		}
		if !found {
			t.Errorf("%s is pinned at %s but has no step hook for %d.%d in chart_hooks_builtin.go", releaseName, pinned.Original(), wantMajor, wantMinor)
		}
	}
}
