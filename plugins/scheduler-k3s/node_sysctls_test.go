package scheduler_k3s

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"helm.sh/helm/v3/pkg/release"
	batchv1 "k8s.io/api/batch/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
)

func TestGetNodeSysctlsProperty(t *testing.T) {
	if got := getNodeSysctlsProperty(""); got != "node-sysctls.global" {
		t.Errorf("getNodeSysctlsProperty(\"\") = %q, want node-sysctls.global", got)
	}
	if got := getNodeSysctlsProperty("edge-workers"); got != "node-sysctls.profile.edge-workers" {
		t.Errorf("getNodeSysctlsProperty(\"edge-workers\") = %q, want node-sysctls.profile.edge-workers", got)
	}
}

// TestGetNodeSysctlsPropertyIsReserved asserts the property prefix is excluded from
// the annotations scan. Without this a property like node-sysctls.profile.pod would
// be mistaken for a pod annotation.
func TestGetNodeSysctlsPropertyIsReserved(t *testing.T) {
	reserved := false
	for _, prefix := range reservedAnnotationPrefixes {
		if prefix == "node-sysctls." {
			reserved = true
		}
	}

	if !reserved {
		t.Error("node-sysctls. is not in reservedAnnotationPrefixes")
	}
}

func TestGetNodeSysctlsReleaseName(t *testing.T) {
	if got := getNodeSysctlsReleaseName(""); got != "dokku-node-sysctls-global" {
		t.Errorf("getNodeSysctlsReleaseName(\"\") = %q, want dokku-node-sysctls-global", got)
	}
	if got := getNodeSysctlsReleaseName("edge-workers"); got != "dokku-node-sysctls-profile-edge-workers" {
		t.Errorf("getNodeSysctlsReleaseName(\"edge-workers\") = %q, want dokku-node-sysctls-profile-edge-workers", got)
	}
}

func TestSortedSysctls(t *testing.T) {
	got := sortedSysctls(map[string]string{
		"vm.swappiness":    "10",
		"vm.max_map_count": "262144",
		"fs.file-max":      "100000",
	})

	want := []Sysctl{
		{Name: "fs.file-max", Value: "100000"},
		{Name: "vm.max_map_count", Value: "262144"},
		{Name: "vm.swappiness", Value: "10"},
	}

	if len(got) != len(want) {
		t.Fatalf("sortedSysctls() = %v, want %v", got, want)
	}
	for i := range got {
		if got[i] != want[i] {
			t.Errorf("sortedSysctls()[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}

func TestSortedSysctlsEmpty(t *testing.T) {
	if got := sortedSysctls(map[string]string{}); len(got) != 0 {
		t.Errorf("sortedSysctls(empty) = %v, want empty", got)
	}
}

func TestNodeSysctlsScopeLabel(t *testing.T) {
	if got := nodeSysctlsScopeLabel(""); got != "unprofiled nodes" {
		t.Errorf("nodeSysctlsScopeLabel(\"\") = %q, want 'unprofiled nodes'", got)
	}
	if got := nodeSysctlsScopeLabel("edge"); got != "node profile edge" {
		t.Errorf("nodeSysctlsScopeLabel(\"edge\") = %q, want 'node profile edge'", got)
	}
}

func renderNodeSysctlsTemplate(t *testing.T, values NodeSysctlsGlobalValues) string {
	t.Helper()

	chartDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(chartDir, "templates"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	chartYAML := []byte("apiVersion: v2\nname: test\nversion: 0.0.1\n")
	if err := os.WriteFile(filepath.Join(chartDir, "Chart.yaml"), chartYAML, 0o644); err != nil {
		t.Fatalf("write Chart.yaml: %v", err)
	}

	tpl, err := templates.ReadFile("templates/node-sysctls-chart/templates/daemonset.yaml")
	if err != nil {
		t.Fatalf("read daemonset template: %v", err)
	}
	if err := os.WriteFile(filepath.Join(chartDir, "templates", "daemonset.yaml"), tpl, 0o644); err != nil {
		t.Fatalf("write daemonset template: %v", err)
	}

	loaded, err := loader.Load(chartDir)
	if err != nil {
		t.Fatalf("load chart: %v", err)
	}

	sysctls := []interface{}{}
	for _, sysctl := range values.Sysctls {
		sysctls = append(sysctls, map[string]interface{}{"name": sysctl.Name, "value": sysctl.Value})
	}

	renderValues, err := chartutil.ToRenderValues(loaded, map[string]interface{}{
		"global": map[string]interface{}{
			"image":        values.Image,
			"pause_image":  values.PauseImage,
			"profile_name": values.ProfileName,
			"release_name": values.ReleaseName,
			"sysctls":      sysctls,
		},
	}, chartutil.ReleaseOptions{Name: "test", Namespace: "kube-system"}, nil)
	if err != nil {
		t.Fatalf("ToRenderValues: %v", err)
	}

	rendered, err := engine.Render(loaded, renderValues)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for name, content := range rendered {
		if filepath.Base(name) == "daemonset.yaml" {
			return content
		}
	}
	t.Fatalf("daemonset.yaml not rendered; got: %v", rendered)
	return ""
}

// TestNodeSysctlsDaemonSetRendering asserts each scope targets a disjoint set of
// nodes. If both the global and a profile DaemonSet landed on the same node they
// would race writing the same /proc/sys file, making the result depend on pod
// scheduling order.
func TestNodeSysctlsDaemonSetRendering(t *testing.T) {
	base := NodeSysctlsGlobalValues{
		Image:      DefaultNodeSysctlsImage,
		PauseImage: DefaultNodeSysctlsPauseImage,
		Sysctls:    []Sysctl{{Name: "vm.max_map_count", Value: "262144"}},
	}

	t.Run("global scope excludes profiled nodes", func(t *testing.T) {
		values := base
		values.ReleaseName = "dokku-node-sysctls-global"
		manifest := renderNodeSysctlsTemplate(t, values)

		if !strings.Contains(manifest, "operator: DoesNotExist") {
			t.Errorf("global daemonset missing DoesNotExist affinity:\n%s", manifest)
		}
		if !strings.Contains(manifest, "key: dokku.com/node-profile") {
			t.Errorf("global daemonset missing node profile affinity key:\n%s", manifest)
		}
		if strings.Contains(manifest, "nodeSelector:") {
			t.Errorf("global daemonset should not use a nodeSelector:\n%s", manifest)
		}
	})

	t.Run("profile scope targets only its own nodes", func(t *testing.T) {
		values := base
		values.ProfileName = "edge-workers"
		values.ReleaseName = "dokku-node-sysctls-profile-edge-workers"
		manifest := renderNodeSysctlsTemplate(t, values)

		if !strings.Contains(manifest, "dokku.com/node-profile: \"edge-workers\"") {
			t.Errorf("profile daemonset missing nodeSelector:\n%s", manifest)
		}
		if strings.Contains(manifest, "DoesNotExist") {
			t.Errorf("profile daemonset should not carry the global affinity:\n%s", manifest)
		}
	})

	t.Run("tolerates every taint", func(t *testing.T) {
		values := base
		values.ReleaseName = "dokku-node-sysctls-global"
		manifest := renderNodeSysctlsTemplate(t, values)

		if !strings.Contains(manifest, "- operator: Exists") {
			t.Errorf("daemonset does not tolerate all taints:\n%s", manifest)
		}
	})

	t.Run("applies each sysctl privileged", func(t *testing.T) {
		values := base
		values.ReleaseName = "dokku-node-sysctls-global"
		values.Sysctls = []Sysctl{
			{Name: "vm.max_map_count", Value: "262144"},
			{Name: "vm.swappiness", Value: "10"},
		}
		manifest := renderNodeSysctlsTemplate(t, values)

		if !strings.Contains(manifest, "privileged: true") {
			t.Errorf("daemonset init container is not privileged:\n%s", manifest)
		}
		if !strings.Contains(manifest, `sysctl -w "vm.max_map_count=262144"`) {
			t.Errorf("daemonset missing max_map_count write:\n%s", manifest)
		}
		if !strings.Contains(manifest, `sysctl -w "vm.swappiness=10"`) {
			t.Errorf("daemonset missing swappiness write:\n%s", manifest)
		}
	})

	t.Run("image overrides reach both containers", func(t *testing.T) {
		values := base
		values.ReleaseName = "dokku-node-sysctls-global"
		values.Image = "registry.internal/busybox:1.36"
		values.PauseImage = "registry.internal/pause:3.9"
		manifest := renderNodeSysctlsTemplate(t, values)

		if count := strings.Count(manifest, `image: "registry.internal/busybox:1.36"`); count != 2 {
			t.Errorf("daemonset used the sysctl image override %d times, want 2 (init and main containers):\n%s", count, manifest)
		}
		if strings.Contains(manifest, "registry.internal/pause:3.9") {
			t.Errorf("daemonset used the deprecated pause image override:\n%s", manifest)
		}
	})

	t.Run("main container re-applies each sysctl", func(t *testing.T) {
		values := base
		values.ReleaseName = "dokku-node-sysctls-global"
		values.Sysctls = []Sysctl{
			{Name: "vm.max_map_count", Value: "262144"},
			{Name: "vm.swappiness", Value: "10"},
		}
		manifest := renderNodeSysctlsTemplate(t, values)

		index := strings.Index(manifest, "- name: reapply-sysctls")
		if index == -1 {
			t.Fatalf("daemonset missing the reapply-sysctls container:\n%s", manifest)
		}
		mainContainer := manifest[index:]
		if !strings.Contains(mainContainer, "sleep 60") {
			t.Errorf("main container does not loop:\n%s", manifest)
		}
		if !strings.Contains(mainContainer, "privileged: true") {
			t.Errorf("main container is not privileged:\n%s", manifest)
		}
		for _, write := range []string{`sysctl -w "vm.max_map_count=262144"`, `sysctl -w "vm.swappiness=10"`} {
			if !strings.Contains(mainContainer, write) {
				t.Errorf("main container missing %s:\n%s", write, manifest)
			}
		}
	})
}

// TestMergeNodeSysctls asserts a profile scope inherits the global sysctls and
// overrides them on conflict. Profiled nodes are excluded from the global
// DaemonSet, so a global value omitted here would never reach them.
func TestMergeNodeSysctls(t *testing.T) {
	cases := []struct {
		name    string
		global  map[string]string
		profile map[string]string
		want    []Sysctl
	}{
		{
			name:    "no sysctls at all",
			global:  map[string]string{},
			profile: map[string]string{},
			want:    []Sysctl{},
		},
		{
			name:    "profile inherits global values",
			global:  map[string]string{"vm.max_map_count": "262144"},
			profile: map[string]string{},
			want:    []Sysctl{{Name: "vm.max_map_count", Value: "262144"}},
		},
		{
			name:    "profile wins on conflict",
			global:  map[string]string{"vm.max_map_count": "262144"},
			profile: map[string]string{"vm.max_map_count": "524288"},
			want:    []Sysctl{{Name: "vm.max_map_count", Value: "524288"}},
		},
		{
			name:    "profile adds to global",
			global:  map[string]string{"vm.max_map_count": "262144"},
			profile: map[string]string{"vm.swappiness": "10"},
			want: []Sysctl{
				{Name: "vm.max_map_count", Value: "262144"},
				{Name: "vm.swappiness", Value: "10"},
			},
		},
		{
			name:    "profile only",
			global:  map[string]string{},
			profile: map[string]string{"vm.swappiness": "10"},
			want:    []Sysctl{{Name: "vm.swappiness", Value: "10"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := mergeNodeSysctls(tc.global, tc.profile)
			if len(got) != len(tc.want) {
				t.Fatalf("mergeNodeSysctls() = %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("mergeNodeSysctls()[%d] = %v, want %v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// TestMergeNodeSysctlsDoesNotMutateInputs asserts the merge leaves the caller's maps
// alone, since resolveNodeSysctlScopes reuses the global map across every profile.
func TestMergeNodeSysctlsDoesNotMutateInputs(t *testing.T) {
	global := map[string]string{"vm.max_map_count": "262144"}
	profile := map[string]string{"vm.max_map_count": "524288", "vm.swappiness": "10"}

	mergeNodeSysctls(global, profile)

	if len(global) != 1 || global["vm.max_map_count"] != "262144" {
		t.Errorf("mergeNodeSysctls() mutated the global map: %v", global)
	}
	if len(profile) != 2 {
		t.Errorf("mergeNodeSysctls() mutated the profile map: %v", profile)
	}
}

func TestNodeSysctlsScopeKey(t *testing.T) {
	if got := nodeSysctlsScopeKey(""); got != "--global" {
		t.Errorf("nodeSysctlsScopeKey(\"\") = %q, want --global", got)
	}
	if got := nodeSysctlsScopeKey("edge-workers"); got != "edge-workers" {
		t.Errorf("nodeSysctlsScopeKey(\"edge-workers\") = %q, want edge-workers", got)
	}
}

// TestNodeSysctlScopeReportSysctls asserts a report can read back the map a scope
// stores. A profile storing nothing of its own still resolves to every global sysctl,
// so the resolved set alone cannot tell a stored value from an inherited one.
func TestNodeSysctlScopeReportSysctls(t *testing.T) {
	global := []Sysctl{{Name: "vm.max_map_count", Value: "262144"}}
	profile := nodeSysctlScope{
		ProfileName: "edge-workers",
		Sysctls: []Sysctl{
			{Name: "vm.max_map_count", Value: "262144"},
			{Name: "vm.swappiness", Value: "10"},
		},
		StoredSysctls: []Sysctl{{Name: "vm.swappiness", Value: "10"}},
	}

	cases := []struct {
		name   string
		scope  nodeSysctlScope
		stored bool
		want   []Sysctl
	}{
		{
			name:   "profile resolved set includes inherited sysctls",
			scope:  profile,
			stored: false,
			want:   profile.Sysctls,
		},
		{
			name:   "profile stored map excludes inherited sysctls",
			scope:  profile,
			stored: true,
			want:   profile.StoredSysctls,
		},
		{
			name:   "global scope resolves to what it stores",
			scope:  nodeSysctlScope{Sysctls: global, StoredSysctls: global},
			stored: true,
			want:   global,
		},
		{
			name:   "profile storing nothing reports an empty map",
			scope:  nodeSysctlScope{ProfileName: "edge-workers", Sysctls: global, StoredSysctls: []Sysctl{}},
			stored: true,
			want:   []Sysctl{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.scope.reportSysctls(tc.stored)
			if len(got) != len(tc.want) {
				t.Fatalf("reportSysctls(%t) = %v, want %v", tc.stored, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("reportSysctls(%t)[%d] = %v, want %v", tc.stored, i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestFilterNodeSysctlScopes(t *testing.T) {
	scopes := []nodeSysctlScope{
		{ReleaseName: "dokku-node-sysctls-global"},
		{ProfileName: "edge-workers", ReleaseName: "dokku-node-sysctls-profile-edge-workers"},
		{ProfileName: "gpu-workers", ReleaseName: "dokku-node-sysctls-profile-gpu-workers"},
	}

	cases := []struct {
		name        string
		global      bool
		profileName string
		want        []string
	}{
		{
			name: "no filter keeps every scope",
			want: []string{"", "edge-workers", "gpu-workers"},
		},
		{
			name:   "global keeps only the unprofiled scope",
			global: true,
			want:   []string{""},
		},
		{
			name:        "profile keeps only its own scope",
			profileName: "edge-workers",
			want:        []string{"edge-workers"},
		},
		{
			name:        "unknown profile keeps nothing",
			profileName: "missing-profile",
			want:        []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := filterNodeSysctlScopes(scopes, tc.global, tc.profileName)
			if len(got) != len(tc.want) {
				t.Fatalf("filterNodeSysctlScopes() returned %d scopes, want %d", len(got), len(tc.want))
			}
			for i := range got {
				if got[i].ProfileName != tc.want[i] {
					t.Errorf("filterNodeSysctlScopes()[%d].ProfileName = %q, want %q", i, got[i].ProfileName, tc.want[i])
				}
			}
		})
	}
}

func TestJoinedNodeNeedsSysctls(t *testing.T) {
	scopes := []nodeSysctlScope{
		{ReleaseName: getNodeSysctlsReleaseName(""), Sysctls: []Sysctl{{Name: "vm.max_map_count", Value: "262144"}}},
		{ProfileName: "edge", ReleaseName: getNodeSysctlsReleaseName("edge"), Sysctls: []Sysctl{{Name: "vm.max_map_count", Value: "262144"}}},
		{ProfileName: "empty", ReleaseName: getNodeSysctlsReleaseName("empty")},
	}

	cases := []struct {
		name        string
		profileName string
		want        bool
	}{
		{name: "a node without a profile is covered by the global DaemonSet", profileName: "", want: false},
		{name: "a profile inheriting global sysctls needs its DaemonSet", profileName: "edge", want: true},
		{name: "a profile resolving to no sysctls needs nothing", profileName: "empty", want: false},
		{name: "an unknown profile needs nothing", profileName: "missing", want: false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := joinedNodeNeedsSysctls(c.profileName, scopes); got != c.want {
				t.Errorf("joinedNodeNeedsSysctls(%q) = %v, want %v", c.profileName, got, c.want)
			}
		})
	}
}

func TestInstallNodeSysctlsChartRefusesPendingRelease(t *testing.T) {
	scope := nodeSysctlScope{
		ReleaseName: "dokku-node-sysctls-global",
		Sysctls:     []Sysctl{{Name: "vm.max_map_count", Value: "262144"}},
	}

	agent := memoryHelmAgent(t, storedRelease(scope.ReleaseName, NodeSysctlsNamespace, 1, release.StatusPendingUpgrade))
	err := installNodeSysctlsChartWith(context.Background(), agent, scope)
	want := "helm -n " + NodeSysctlsNamespace + " rollback " + scope.ReleaseName
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %v, want it to contain %q", err, want)
	}

	agent = memoryHelmAgent(t, storedRelease(scope.ReleaseName, NodeSysctlsNamespace, 1, release.StatusDeployed))
	if err := installNodeSysctlsChartWith(context.Background(), agent, scope); err != nil {
		t.Fatalf("upgrade of a deployed release failed: %v", err)
	}
	state, err := agent.ReleaseState(scope.ReleaseName)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if state.Deployed.Revision != 2 {
		t.Errorf("deployed revision = %d, want 2", state.Deployed.Revision)
	}
}

// nodeSysctlsGuardTest points the node-sysctls commands at a temporary data
// directory and an unreachable kubeconfig, and installs guard as their guard,
// returning the node sysctls cluster changes the command makes
func nodeSysctlsGuardTest(t *testing.T, guard clusterChangeGuard) *[]string {
	t.Helper()
	return clusterChangeGuardTest(t, &nodeSysctlsChangeGuard, guard)
}

// clusterChangeGuardTest points a command at a temporary data directory and
// an unreachable kubeconfig, and replaces the guard at target with guard. It
// returns the node sysctls cluster changes the command makes, which are
// recorded rather than run.
func clusterChangeGuardTest(t *testing.T, target *clusterChangeGuard, guard clusterChangeGuard) *[]string {
	t.Helper()
	changes := []string{}
	previousReconcile := nodeSysctlsReconcile
	previousRemove := nodeSysctlsReleaseRemove
	nodeSysctlsReconcile = func(ctx context.Context) error {
		changes = append(changes, "reconcile")
		return nil
	}
	nodeSysctlsReleaseRemove = func(releaseName string) error {
		changes = append(changes, "remove "+releaseName)
		return nil
	}
	t.Cleanup(func() {
		nodeSysctlsReconcile = previousReconcile
		nodeSysctlsReleaseRemove = previousRemove
	})

	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
	if err := common.PropertyWrite("scheduler-k3s", "--global", "kubeconfig-path", filepath.Join(t.TempDir(), "missing.yaml")); err != nil {
		t.Fatalf("PropertyWrite: %v", err)
	}
	lockPath := clusterLockPath()
	if err := os.MkdirAll(filepath.Dir(lockPath), 0755); err != nil {
		t.Fatalf("unable to create lock directory: %v", err)
	}
	if err := os.WriteFile(lockPath, nil, 0644); err != nil {
		t.Fatalf("unable to create lock file: %v", err)
	}

	previous := *target
	*target = guard
	t.Cleanup(func() { *target = previous })
	return &changes
}

// unreachableAfterFirstCheck returns an Available function that reports the
// cluster as unreachable on its first call and reachable afterwards, as when
// the API server comes back while a command runs
func unreachableAfterFirstCheck() func() error {
	calls := 0
	return func() error {
		calls++
		if calls == 1 {
			return errors.New("unreachable")
		}
		return nil
	}
}

func TestNodeSysctlsCommandsHoldClusterLock(t *testing.T) {
	activeJob := testJob("agent", upgradeAgentPlanName, "b", testTarget, 1, "paused")
	cases := []struct {
		name          string
		available     error
		recovers      bool
		jobs          []batchv1.Job
		holdLock      bool
		wantErr       string
		wantWrite     bool
		wantReconcile bool
	}{
		{name: "the change is refused while another command holds the lock", holdLock: true, wantErr: "Another scheduler-k3s command"},
		{name: "the change is refused while an upgrade job is unfinished", jobs: []batchv1.Job{activeJob}, wantErr: "active upgrade jobs: agent"},
		{name: "the change is written when nothing blocks it", wantWrite: true, wantReconcile: true},
		{name: "without a cluster the change is refused while another command holds the lock", available: errors.New("unreachable"), holdLock: true, wantErr: "Another scheduler-k3s command"},
		{name: "without a cluster only the properties change", available: errors.New("unreachable"), jobs: []batchv1.Job{activeJob}, wantWrite: true},
		{name: "a cluster that becomes reachable after the check is left unchanged", recovers: true, jobs: []batchv1.Job{activeJob}, wantWrite: true},
	}

	commands := []struct {
		name    string
		command string
		seed    bool
		run     func() error
		written func(values map[string]string) bool
	}{
		{
			name:    "set",
			command: "scheduler-k3s:node-sysctls:set",
			run: func() error {
				return CommandNodeSysctlsSet(NodeSysctlsSetInput{Key: "vm.max_map_count", Value: "262144"})
			},
			written: func(values map[string]string) bool { return values["vm.max_map_count"] == "262144" },
		},
		{
			name:    "set --replace",
			command: "scheduler-k3s:node-sysctls:set",
			seed:    true,
			run: func() error {
				return CommandNodeSysctlsSet(NodeSysctlsSetInput{Replace: true, Pairs: []string{"vm.max_map_count=262144"}})
			},
			written: func(values map[string]string) bool {
				return values["vm.max_map_count"] == "262144" && values["vm.swappiness"] == ""
			},
		},
		{
			name:    "clear",
			command: "scheduler-k3s:node-sysctls:clear",
			seed:    true,
			run:     func() error { return CommandNodeSysctlsClear("") },
			written: func(values map[string]string) bool { return len(values) == 0 },
		},
	}

	for _, command := range commands {
		for _, tc := range cases {
			t.Run(command.name+": "+tc.name, func(t *testing.T) {
				objects := []runtime.Object{}
				for i := range tc.jobs {
					objects = append(objects, &tc.jobs[i])
				}
				client := fake.NewSimpleClientset(objects...)
				available := func() error { return tc.available }
				if tc.recovers {
					available = unreachableAfterFirstCheck()
				}
				changes := nodeSysctlsGuardTest(t, clusterChangeGuard{
					Available: available,
					Lock:      acquireClusterLock,
					NewClient: func() (KubernetesClient, error) { return KubernetesClient{Client: client}, nil },
				})

				if command.seed {
					if err := common.PropertyMapSet("scheduler-k3s", "--global", getNodeSysctlsProperty(""), "vm.swappiness", "10"); err != nil {
						t.Fatalf("PropertyMapSet: %v", err)
					}
				}

				if tc.holdLock {
					release, err := acquireFileLock(clusterLockPath())
					if err != nil {
						t.Fatalf("acquire failed: %v", err)
					}
					defer release()
				}

				err := command.run()
				if tc.wantErr == "" && err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), command.command)) {
					t.Fatalf("error = %v, want it to contain %q and %q", err, tc.wantErr, command.command)
				}

				values, err := common.PropertyMapGet("scheduler-k3s", "--global", getNodeSysctlsProperty(""))
				if err != nil {
					t.Fatalf("PropertyMapGet: %v", err)
				}
				if got := command.written(values); got != tc.wantWrite {
					t.Errorf("property written = %v, want %v (values %v)", got, tc.wantWrite, values)
				}
				if reconciled := len(*changes) > 0; reconciled != tc.wantReconcile {
					t.Errorf("cluster changes = %v, want reconciled = %v", *changes, tc.wantReconcile)
				}

				if !tc.holdLock {
					release, err := acquireFileLock(clusterLockPath())
					if err != nil {
						t.Fatalf("the lock was not released: %v", err)
					}
					release()
				}
			})
		}
	}
}

// stubNodeSysctlsReleasesCheck replaces the node sysctls release check with
// check for the duration of the test, recording the commands it is run for
func stubNodeSysctlsReleasesCheck(t *testing.T, check func(command string) error) *[]string {
	t.Helper()
	commands := []string{}
	previous := nodeSysctlsReleasesCheck
	nodeSysctlsReleasesCheck = func(command string) error {
		commands = append(commands, command)
		return check(command)
	}
	t.Cleanup(func() { nodeSysctlsReleasesCheck = previous })
	return &commands
}

func TestPendingNodeSysctlsReleases(t *testing.T) {
	sysctls := []Sysctl{{Name: "vm.max_map_count", Value: "262144"}}
	agent := memoryHelmAgent(t,
		storedRelease("dokku-node-sysctls-global", NodeSysctlsNamespace, 1, release.StatusPendingUpgrade),
		storedRelease("dokku-node-sysctls-cleared", NodeSysctlsNamespace, 1, release.StatusPendingUpgrade),
		storedRelease("dokku-node-sysctls-deployed", NodeSysctlsNamespace, 1, release.StatusDeployed),
		storedRelease("dokku-node-sysctls-installing", NodeSysctlsNamespace, 1, release.StatusPendingInstall),
	)
	scopes := []nodeSysctlScope{
		{ReleaseName: "dokku-node-sysctls-global", Sysctls: sysctls},
		{ProfileName: "cleared", ReleaseName: "dokku-node-sysctls-cleared"},
		{ProfileName: "deployed", ReleaseName: "dokku-node-sysctls-deployed", Sysctls: sysctls},
		{ProfileName: "installing", ReleaseName: "dokku-node-sysctls-installing", Sysctls: sysctls},
		{ProfileName: "Invalid_Name", ReleaseName: "dokku-node-sysctls-Invalid_Name", Sysctls: sysctls},
		{ProfileName: "missing", ReleaseName: "dokku-node-sysctls-missing", Sysctls: sysctls},
	}

	err := pendingNodeSysctlsReleases(scopes, agent.ReleaseState, "scheduler-k3s:upgrade")
	if err == nil {
		t.Fatal("expected the pending releases to be refused")
	}
	for _, want := range []string{
		"helm -n " + NodeSysctlsNamespace + " rollback dokku-node-sysctls-global' and re-run 'dokku scheduler-k3s:upgrade'",
		"helm -n " + NodeSysctlsNamespace + " uninstall dokku-node-sysctls-installing' and re-run 'dokku scheduler-k3s:upgrade'",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want it to contain %q", err, want)
		}
	}
	for _, unwanted := range []string{"cleared", "deployed", "Invalid_Name", "missing"} {
		if strings.Contains(err.Error(), "dokku-node-sysctls-"+unwanted) {
			t.Errorf("error = %v, want no mention of the %s scope", err, unwanted)
		}
	}

	failing := func(releaseName string) (ReleaseState, error) {
		return ReleaseState{}, errors.New("forbidden")
	}
	err = pendingNodeSysctlsReleases(scopes[:1], failing, "scheduler-k3s:upgrade")
	if err == nil || !strings.Contains(err.Error(), "forbidden") {
		t.Errorf("error = %v, want the release state error", err)
	}
}
