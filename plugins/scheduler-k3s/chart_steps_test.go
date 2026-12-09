package scheduler_k3s

import (
	"context"
	"reflect"
	"testing"

	rbacv1 "k8s.io/api/rbac/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// stepSummary is a comparable view of a ChartUpgradeStep
type stepSummary struct {
	ApplyCRDs   bool
	HasValues   bool
	PostUpgrade []string
	PreUpgrade  []string
	Version     string
}

func summarizeSteps(steps []ChartUpgradeStep) []stepSummary {
	out := []stepSummary{}
	for _, step := range steps {
		out = append(out, stepSummary{
			ApplyCRDs:   step.ApplyCRDs,
			HasValues:   step.Values != nil,
			PostUpgrade: versionsOf(step.PostUpgrade),
			PreUpgrade:  versionsOf(step.PreUpgrade),
			Version:     step.Version,
		})
	}
	return out
}

func TestChartUpgradeSteps(t *testing.T) {
	noop := func(context.Context, KubernetesClient, HelmChart, Release) error { return nil }
	values := func(v map[string]interface{}) (map[string]interface{}, error) { return v, nil }
	chart := HelmChart{ReleaseName: "example", Version: "3.0.0"}
	installed := Release{Name: "example", Version: "1.0.0"}

	cases := []struct {
		name string
		plan ChartInstallPlan
		want []stepSummary
	}{
		{
			name: "fresh install is a single step",
			plan: ChartInstallPlan{Chart: chart, Target: ChartTarget{Version: "3.0.0"}},
			want: []stepSummary{{Version: "3.0.0", PreUpgrade: []string{}, PostUpgrade: []string{}}},
		},
		{
			name: "hooks below the target add intermediate steps",
			plan: ChartInstallPlan{
				Chart:             chart,
				InstalledRevision: installed,
				Target:            ChartTarget{Version: "3.0.0"},
				Hooks: []ChartHook{
					{TargetVersion: "2.0.0", PreUpgrade: noop, Values: values},
					{TargetVersion: "2.5.0", PostUpgrade: noop},
				},
			},
			want: []stepSummary{
				{Version: "2.0.0", HasValues: true, PreUpgrade: []string{"2.0.0"}, PostUpgrade: []string{}},
				{Version: "2.5.0", PreUpgrade: []string{}, PostUpgrade: []string{"2.5.0"}},
				{Version: "3.0.0", PreUpgrade: []string{}, PostUpgrade: []string{}},
			},
		},
		{
			name: "a hook at the target is the final step",
			plan: ChartInstallPlan{
				Chart:             chart,
				InstalledRevision: installed,
				Target:            ChartTarget{Version: "v3.0.0"},
				Hooks:             []ChartHook{{TargetVersion: "3.0.0", PreUpgrade: noop}},
			},
			want: []stepSummary{{Version: "3.0.0", PreUpgrade: []string{"3.0.0"}, PostUpgrade: []string{}}},
		},
		{
			name: "a skipped hook attaches its callbacks to the next step",
			plan: ChartInstallPlan{
				Chart:             chart,
				InstalledRevision: installed,
				Target:            ChartTarget{Version: "3.0.0"},
				Hooks: []ChartHook{
					{TargetVersion: "2.0.0", PreUpgrade: noop, PostUpgrade: noop, SkipIntermediateUpgrade: true, Values: values},
					{TargetVersion: "2.5.0", PreUpgrade: noop, PostUpgrade: noop},
				},
			},
			want: []stepSummary{
				{Version: "2.5.0", PreUpgrade: []string{"2.0.0", "2.5.0"}, PostUpgrade: []string{"2.0.0", "2.5.0"}},
				{Version: "3.0.0", PreUpgrade: []string{}, PostUpgrade: []string{}},
			},
		},
		{
			name: "a trailing skipped hook attaches to the final step",
			plan: ChartInstallPlan{
				Chart:             chart,
				InstalledRevision: installed,
				Target:            ChartTarget{Version: "3.0.0"},
				Hooks: []ChartHook{
					{TargetVersion: "2.0.0", PostUpgrade: noop, SkipIntermediateUpgrade: true},
				},
			},
			want: []stepSummary{{Version: "3.0.0", PreUpgrade: []string{}, PostUpgrade: []string{"2.0.0"}}},
		},
		{
			name: "a skipped hook at the target still gets a final step",
			plan: ChartInstallPlan{
				Chart:             chart,
				InstalledRevision: installed,
				Target:            ChartTarget{Version: "3.0.0"},
				Hooks: []ChartHook{
					{TargetVersion: "2.0.0", PreUpgrade: noop},
					{TargetVersion: "3.0.0", PostUpgrade: noop, SkipIntermediateUpgrade: true},
				},
			},
			want: []stepSummary{
				{Version: "2.0.0", PreUpgrade: []string{"2.0.0"}, PostUpgrade: []string{}},
				{Version: "3.0.0", PreUpgrade: []string{}, PostUpgrade: []string{"3.0.0"}},
			},
		},
		{
			name: "CRDs are applied before every step of an installed release",
			plan: ChartInstallPlan{
				Chart:             HelmChart{ReleaseName: "example", Version: "3.0.0", UpgradeCRDs: true},
				InstalledRevision: installed,
				Target:            ChartTarget{Version: "3.0.0"},
				Hooks:             []ChartHook{{TargetVersion: "2.0.0", PreUpgrade: noop}},
			},
			want: []stepSummary{
				{Version: "2.0.0", ApplyCRDs: true, PreUpgrade: []string{"2.0.0"}, PostUpgrade: []string{}},
				{Version: "3.0.0", ApplyCRDs: true, PreUpgrade: []string{}, PostUpgrade: []string{}},
			},
		},
		{
			name: "CRDs are left to helm on a fresh install",
			plan: ChartInstallPlan{
				Chart:  HelmChart{ReleaseName: "example", Version: "3.0.0", UpgradeCRDs: true},
				Target: ChartTarget{Version: "3.0.0"},
			},
			want: []stepSummary{{Version: "3.0.0", PreUpgrade: []string{}, PostUpgrade: []string{}}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := summarizeSteps(chartUpgradeSteps(tc.plan))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("steps = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestPlanChartInstallsSkipsPreflightForSkippedHooks(t *testing.T) {
	previous := ChartHooks
	t.Cleanup(func() { ChartHooks = previous })

	ChartHooks = map[string][]ChartHook{
		"boundary": {{TargetVersion: "2.0.0", SkipIntermediateUpgrade: true}},
	}

	chart := HelmChart{ReleaseName: "boundary", Version: "3.0.0", DefaultEnabled: true}
	input := planFixture([]HelmChart{chart}, "v1.30.0", map[string]Release{"boundary": {Name: "boundary", Version: "1.0.0"}}, nil)

	plans, err := planChartInstalls(input)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(plans) != 1 || len(plans[0].Hooks) != 1 {
		t.Fatalf("expected the boundary hook in the plan, got %+v", plans)
	}
}

func TestCopyValues(t *testing.T) {
	original := map[string]interface{}{
		"crds": map[string]interface{}{"enabled": true},
		"list": []interface{}{map[string]interface{}{"name": "a"}},
		"n":    3,
	}

	copied := copyValues(original)
	copied["crds"].(map[string]interface{})["enabled"] = false
	copied["list"].([]interface{})[0].(map[string]interface{})["name"] = "b"
	delete(copied, "n")

	if original["crds"].(map[string]interface{})["enabled"] != true {
		t.Errorf("nested map was not copied")
	}
	if original["list"].([]interface{})[0].(map[string]interface{})["name"] != "a" {
		t.Errorf("nested list was not copied")
	}
	if original["n"] != 3 {
		t.Errorf("top level key was not copied")
	}
	if copyValues(nil) != nil {
		t.Errorf("copyValues(nil) should be nil")
	}
}

func TestParseCRDDocuments(t *testing.T) {
	files := [][]byte{
		[]byte(`---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: ingressroutes.traefik.io
spec:
  group: traefik.io
---
# an empty document
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: not-a-crd
`),
		[]byte(`apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: middlewares.traefik.io
`),
	}

	crds, err := parseCRDDocuments(files)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	names := []string{}
	for _, crd := range crds {
		names = append(names, crd.GetName())
	}
	if !equalStrings(names, []string{"ingressroutes.traefik.io", "middlewares.traefik.io"}) {
		t.Errorf("names = %v", names)
	}

	if _, err := parseCRDDocuments([][]byte{[]byte("kind: CustomResourceDefinition\n")}); err == nil {
		t.Errorf("expected an error for a CRD without a name")
	}
	if _, err := parseCRDDocuments([][]byte{[]byte("kind: [")}); err == nil {
		t.Errorf("expected an error for invalid yaml")
	}
}

func TestManifestPreApplyHooks(t *testing.T) {
	called := []string{}
	hook := func(name string) ManifestHook {
		return ManifestHook{PreApply: func(context.Context, KubernetesClient) error {
			called = append(called, name)
			return nil
		}}
	}

	manifests := []Manifest{
		{Name: "bundle", Path: "crd.yaml"},
		{Name: "bundle", Path: "controller.yaml"},
		{Name: "other", Path: "other.yaml"},
		{Name: "hooked", Path: "hooked.yaml"},
	}

	selected := manifestPreApplyHooks(manifests, map[string]ManifestHook{
		"bundle": hook("bundle"),
		"hooked": hook("hooked"),
		"absent": hook("absent"),
	})

	if len(selected) != 2 {
		t.Fatalf("expected 2 hooks, got %d", len(selected))
	}
	for _, index := range []int{0, 3} {
		if selected[index] == nil {
			t.Fatalf("expected a hook at index %d", index)
		}
		if err := selected[index](context.Background(), KubernetesClient{}); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if !equalStrings(called, []string{"bundle", "hooked"}) {
		t.Errorf("called = %v", called)
	}
}

func TestClusterRoleBindingMethods(t *testing.T) {
	clientset := KubernetesClient{Client: fake.NewSimpleClientset(&rbacv1.ClusterRoleBinding{
		ObjectMeta: metav1.ObjectMeta{Name: "system-upgrade"},
		RoleRef:    rbacv1.RoleRef{Kind: "ClusterRole", Name: "cluster-admin"},
	})}

	binding, err := clientset.GetClusterRoleBinding(context.Background(), ClusterRoleBindingInput{Name: "system-upgrade"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if binding.RoleRef.Name != "cluster-admin" {
		t.Errorf("RoleRef.Name = %q", binding.RoleRef.Name)
	}

	if err := clientset.DeleteClusterRoleBinding(context.Background(), ClusterRoleBindingInput{Name: "system-upgrade"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	_, err = clientset.GetClusterRoleBinding(context.Background(), ClusterRoleBindingInput{Name: "system-upgrade"})
	if !k8serrors.IsNotFound(err) {
		t.Errorf("expected not found after delete, got %v", err)
	}
}
