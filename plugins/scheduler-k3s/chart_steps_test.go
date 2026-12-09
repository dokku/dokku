package scheduler_k3s

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/release"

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
			name: "CRDs are applied on a fresh install",
			plan: ChartInstallPlan{
				Chart:  HelmChart{ReleaseName: "example", Version: "3.0.0", UpgradeCRDs: true},
				Target: ChartTarget{Version: "3.0.0"},
			},
			want: []stepSummary{{Version: "3.0.0", ApplyCRDs: true, PreUpgrade: []string{}, PostUpgrade: []string{}}},
		},
		{
			name: "CRDs are left to helm when the chart does not upgrade them",
			plan: ChartInstallPlan{
				Chart:  HelmChart{ReleaseName: "example", Version: "3.0.0"},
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

	plans, err := planChartInstalls(context.Background(), input)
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
	for _, index := range []int{1, 3} {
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

func TestIsIntermediateStep(t *testing.T) {
	cases := []struct {
		name   string
		step   string
		target string
		want   bool
	}{
		{name: "leading v is insignificant", step: "v1.2.0", target: "1.2.0", want: false},
		{name: "equal versions", step: "1.2.0", target: "1.2.0", want: false},
		{name: "different versions", step: "1.1.0", target: "1.2.0", want: true},
		{name: "unparseable equal strings", step: "latest", target: "latest", want: false},
		{name: "unparseable different strings", step: "latest", target: "1.2.0", want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isIntermediateStep(tc.step, tc.target); got != tc.want {
				t.Errorf("isIntermediateStep(%q, %q) = %t, want %t", tc.step, tc.target, got, tc.want)
			}
		})
	}
}

func TestPendingHookActions(t *testing.T) {
	noop := func(context.Context, KubernetesClient, HelmChart, Release) error { return nil }
	registered := map[string][]ChartHook{
		"traefik":  {{TargetVersion: "28.0.0", PostUpgrade: noop, SkipIntermediateUpgrade: true}},
		"longhorn": {{TargetVersion: "1.11.2", PostUpgrade: noop}, {TargetVersion: "1.12.2", PostUpgrade: noop}},
		"vector":   {{TargetVersion: "0.60.0", PreUpgrade: noop}},
	}

	entries := map[string][]string{
		"traefik":  {"28.0.0"},
		"longhorn": {"1.11.2", "1.12.2"},
		"vector":   {"0.60.0"},
		"keda":     {"2.0.0"},
	}
	deployed := map[string]Release{
		"traefik":  {Name: "traefik", Version: "43.1.0"},
		"longhorn": {Name: "longhorn", Version: "1.11.2"},
		"vector":   {Name: "vector", Version: "0.63.0"},
	}

	got := map[string]PendingHookAction{}
	for _, decision := range pendingHookActions(entries, registered, deployed) {
		got[decision.ReleaseName+"@"+decision.Version] = decision.Action
		if decision.Action == PendingHookReplay && decision.Hook.PostUpgrade == nil {
			t.Errorf("%s@%s is replayed without a hook", decision.ReleaseName, decision.Version)
		}
	}

	want := map[string]PendingHookAction{
		"traefik@28.0.0":  PendingHookReplay,
		"longhorn@1.11.2": PendingHookReplay,
		"longhorn@1.12.2": PendingHookHold,
		"vector@0.60.0":   PendingHookDrop,
		"keda@2.0.0":      PendingHookDrop,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("actions = %v, want %v", got, want)
	}

	t.Run("a release without a deployed revision is dropped", func(t *testing.T) {
		decisions := pendingHookActions(map[string][]string{"traefik": {"28.0.0"}}, registered, map[string]Release{})
		if len(decisions) != 1 || decisions[0].Action != PendingHookDrop {
			t.Fatalf("expected a drop, got %+v", decisions)
		}
	})
}

func TestUpdatePendingHooks(t *testing.T) {
	entries := []string{"1.11.2", "1.12.2", "1.13.0"}
	results := map[string]error{
		"1.11.2": nil,
		"1.12.2": errors.New("boom"),
	}

	got := updatePendingHooks(entries, results)
	want := []string{"1.12.2", "1.13.0"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("updatePendingHooks() = %v, want %v", got, want)
	}

	if got := addPendingHooks([]string{"1.11.2"}, []string{"1.11.2", "1.12.2"}); !reflect.DeepEqual(got, []string{"1.11.2", "1.12.2"}) {
		t.Errorf("addPendingHooks() = %v", got)
	}
}

func TestChartStepValues(t *testing.T) {
	values := map[string]interface{}{"crds": map[string]interface{}{"enabled": true}}
	chart := HelmChart{ReleaseName: "example"}

	same, err := chartStepValues(chart, values, ChartUpgradeStep{Version: "1.0.0"})
	if err != nil || !reflect.DeepEqual(same, values) {
		t.Fatalf("expected the values unchanged, got %v, %v", same, err)
	}

	transformed, err := chartStepValues(chart, values, ChartUpgradeStep{Version: "1.0.0", Values: certManagerLegacyCRDValues})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, ok := values["crds"]; !ok {
		t.Errorf("the transform changed the shared values")
	}
	if transformed["installCRDs"] != true {
		t.Errorf("unexpected transformed values: %v", transformed)
	}
}

func TestChartStepValuesMapsCertManagerInstallCRDs(t *testing.T) {
	certManager := HelmChart{ReleaseName: "cert-manager"}
	legacyHooks := certManagerStepHooks()

	cases := []struct {
		name   string
		chart  HelmChart
		values map[string]interface{}
		step   ChartUpgradeStep
		want   map[string]interface{}
	}{
		{
			name:   "installCRDs false maps to crds.enabled false on a fresh install",
			chart:  certManager,
			values: map[string]interface{}{"crds": map[string]interface{}{"enabled": true}, "installCRDs": false},
			step:   ChartUpgradeStep{Version: "v1.21.3"},
			want:   map[string]interface{}{"crds": map[string]interface{}{"enabled": false}},
		},
		{
			name:   "installCRDs true maps to crds.enabled true at an intermediate step",
			chart:  certManager,
			values: map[string]interface{}{"crds": map[string]interface{}{"enabled": true}, "installCRDs": true},
			step:   ChartUpgradeStep{Version: "v1.15.5"},
			want:   map[string]interface{}{"crds": map[string]interface{}{"enabled": true}},
		},
		{
			name:   "a string installCRDs is parsed",
			chart:  certManager,
			values: map[string]interface{}{"installCRDs": "false"},
			step:   ChartUpgradeStep{Version: "v1.16.5"},
			want:   map[string]interface{}{"crds": map[string]interface{}{"enabled": false}},
		},
		{
			name:   "values without installCRDs are unchanged",
			chart:  certManager,
			values: map[string]interface{}{"crds": map[string]interface{}{"enabled": true}},
			step:   ChartUpgradeStep{Version: "v1.21.3"},
			want:   map[string]interface{}{"crds": map[string]interface{}{"enabled": true}},
		},
		{
			name:   "the legacy step keeps installCRDs",
			chart:  certManager,
			values: map[string]interface{}{"crds": map[string]interface{}{"enabled": true}, "installCRDs": false},
			step:   ChartUpgradeStep{Version: legacyHooks[0].TargetVersion, Values: legacyHooks[0].Values},
			want:   map[string]interface{}{"installCRDs": false},
		},
		{
			name:   "other charts keep installCRDs",
			chart:  HelmChart{ReleaseName: "example"},
			values: map[string]interface{}{"installCRDs": false},
			step:   ChartUpgradeStep{Version: "v1.21.3"},
			want:   map[string]interface{}{"installCRDs": false},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			original := copyValues(tc.values)
			got, err := chartStepValues(tc.chart, tc.values, tc.step)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("values = %v, want %v", got, tc.want)
			}
			if !reflect.DeepEqual(tc.values, original) {
				t.Errorf("the shared values changed to %v", tc.values)
			}
		})
	}
}

func TestPendingHookReleaseAction(t *testing.T) {
	cases := []struct {
		name       string
		named      bool
		forceAll   bool
		enabled    bool
		selected   bool
		wantAction PendingHookAction
	}{
		{name: "a managed chart decides per hook", enabled: true, selected: true, wantAction: ""},
		{name: "a managed chart forced with every chart decides per hook", forceAll: true, enabled: true, selected: true, wantAction: ""},
		{name: "a disabled chart is held", enabled: false, selected: true, wantAction: PendingHookHold},
		{name: "an unselected ingress chart is held", enabled: true, selected: false, wantAction: PendingHookHold},
		{name: "a disabled chart is dropped when every chart is forced", forceAll: true, enabled: false, selected: true, wantAction: PendingHookDrop},
		{name: "a named chart is dropped", named: true, enabled: true, selected: true, wantAction: PendingHookDrop},
		{name: "a named disabled chart is dropped", named: true, enabled: false, selected: true, wantAction: PendingHookDrop},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, reason := pendingHookReleaseAction(tc.named, tc.forceAll, tc.enabled, tc.selected)
			if action != tc.wantAction {
				t.Errorf("action = %q, want %q", action, tc.wantAction)
			}
			if (reason != "") != (tc.wantAction != "") {
				t.Errorf("reason = %q for action %q", reason, action)
			}
		})
	}
}

func TestReplayPendingChartHooksHoldsUnmanagedCharts(t *testing.T) {
	longhorn := HelmChart{ReleaseName: "longhorn", ChartPath: "longhorn"}
	traefik := HelmChart{ReleaseName: "traefik", ChartPath: "traefik"}
	certManager := HelmChart{ReleaseName: "cert-manager", ChartPath: "cert-manager"}

	newInput := func(pending map[string][]string, ran map[string]int) replayPendingChartHooksInput {
		hook := func(releaseName string, err error) ChartHookFunc {
			return func(context.Context, KubernetesClient, HelmChart, Release) error {
				ran[releaseName]++
				return err
			}
		}
		return replayPendingChartHooksInput{
			Charts: []HelmChart{longhorn, traefik, certManager},
			Enabled: func(chart HelmChart, deployedRevision Release) (ChartEnabledState, error) {
				return ChartEnabledState{Enabled: chart.ReleaseName != "longhorn", Source: ChartEnabledSourceProperty}, nil
			},
			Hooks: map[string][]ChartHook{
				"longhorn":     {{TargetVersion: "1.9.2", PostUpgrade: hook("longhorn", errors.New("timed out"))}},
				"traefik":      {{TargetVersion: "28.0.0", PostUpgrade: hook("traefik", errors.New("timed out"))}},
				"cert-manager": {{TargetVersion: "1.15.0", PostUpgrade: hook("cert-manager", nil)}},
			},
			IngressClass: "nginx",
			ReadPendingHooks: func(releaseName string) ([]string, error) {
				return pending[releaseName], nil
			},
			ReleaseState: func(chart HelmChart) (ReleaseState, error) {
				versions := map[string]string{"longhorn": "1.9.2", "traefik": "28.0.0", "cert-manager": "1.15.0"}
				revision := Release{Name: chart.ReleaseName, Version: versions[chart.ReleaseName], Status: release.StatusDeployed}
				return ReleaseState{Deployed: revision, Latest: revision}, nil
			},
			WritePendingHooks: func(releaseName string, entries []string) error {
				if len(entries) == 0 {
					delete(pending, releaseName)
					return nil
				}
				pending[releaseName] = entries
				return nil
			},
		}
	}

	t.Run("disabled and unselected charts are held", func(t *testing.T) {
		pending := map[string][]string{"longhorn": {"1.9.2"}, "traefik": {"28.0.0"}, "cert-manager": {"1.15.0"}}
		ran := map[string]int{}
		if err := replayPendingChartHooks(context.Background(), KubernetesClient{}, newInput(pending, ran)); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := map[string][]string{"longhorn": {"1.9.2"}, "traefik": {"28.0.0"}}
		if !reflect.DeepEqual(pending, want) {
			t.Errorf("pending = %v, want %v", pending, want)
		}
		if !reflect.DeepEqual(ran, map[string]int{"cert-manager": 1}) {
			t.Errorf("ran = %v, want only cert-manager", ran)
		}
	})

	t.Run("a disabled chart without a deployed revision drops its hooks", func(t *testing.T) {
		pending := map[string][]string{"longhorn": {"1.9.2"}, "traefik": {"28.0.0"}}
		ran := map[string]int{}
		input := newInput(pending, ran)
		deployedState := input.ReleaseState
		input.ReleaseState = func(chart HelmChart) (ReleaseState, error) {
			if chart.ReleaseName == "longhorn" {
				return ReleaseState{}, nil
			}
			return deployedState(chart)
		}
		if err := replayPendingChartHooks(context.Background(), KubernetesClient{}, input); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := map[string][]string{"traefik": {"28.0.0"}}
		if !reflect.DeepEqual(pending, want) {
			t.Errorf("pending = %v, want %v", pending, want)
		}
		if len(ran) != 0 {
			t.Errorf("ran = %v, want no hooks run", ran)
		}
	})

	t.Run("a chart named with --charts drops its hooks", func(t *testing.T) {
		pending := map[string][]string{"longhorn": {"1.9.2"}, "traefik": {"28.0.0"}}
		ran := map[string]int{}
		input := newInput(pending, ran)
		input.ForceChartNames = []string{"longhorn"}
		if err := replayPendingChartHooks(context.Background(), KubernetesClient{}, input); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := map[string][]string{"traefik": {"28.0.0"}}
		if !reflect.DeepEqual(pending, want) {
			t.Errorf("pending = %v, want %v", pending, want)
		}
		if len(ran) != 0 {
			t.Errorf("ran = %v, want nothing", ran)
		}
	})

	t.Run("forcing every chart drops the hooks of unmanaged charts", func(t *testing.T) {
		pending := map[string][]string{"longhorn": {"1.9.2"}, "traefik": {"28.0.0"}}
		ran := map[string]int{}
		input := newInput(pending, ran)
		input.ForceInstall = true
		if err := replayPendingChartHooks(context.Background(), KubernetesClient{}, input); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if len(pending) != 0 || len(ran) != 0 {
			t.Errorf("pending = %v, ran = %v, want both empty", pending, ran)
		}
	})

	t.Run("a failed replay of a managed chart stops the run and keeps the entry", func(t *testing.T) {
		pending := map[string][]string{"traefik": {"28.0.0"}}
		ran := map[string]int{}
		input := newInput(pending, ran)
		input.IngressClass = "traefik"
		err := replayPendingChartHooks(context.Background(), KubernetesClient{}, input)
		if err == nil || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("expected the replay error, got %v", err)
		}
		if !reflect.DeepEqual(pending, map[string][]string{"traefik": {"28.0.0"}}) {
			t.Errorf("pending = %v", pending)
		}
	})
}
