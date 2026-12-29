package scheduler_k3s

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

func TestResolveClusterAddRole(t *testing.T) {
	cases := []struct {
		flagRole    string
		profileRole string
		want        string
	}{
		{"", "", "worker"},
		{"", "server", "server"},
		{"worker", "server", "worker"},
		{"server", "", "server"},
	}
	for _, c := range cases {
		if got := resolveClusterAddRole(c.flagRole, c.profileRole); got != c.want {
			t.Errorf("resolveClusterAddRole(%q, %q) = %q, want %q", c.flagRole, c.profileRole, got, c.want)
		}
	}
}

// planClient returns a client whose dynamic client serves the given Plans
func planClient(plans ...runtime.Object) KubernetesClient {
	listKinds := map[schema.GroupVersionResource]string{upgradePlanGVR: "PlanList"}
	return KubernetesClient{DynamicClient: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds, plans...)}
}

func TestEnsureNoUpgradeInProgress(t *testing.T) {
	t.Run("no Plans", func(t *testing.T) {
		if err := ensureNoUpgradeInProgress(context.Background(), planClient()); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a missing Plan CRD", func(t *testing.T) {
		clientset := planClient()
		clientset.DynamicClient.(*dynamicfake.FakeDynamicClient).PrependReactor("list", "plans", func(action k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, k8serrors.NewNotFound(upgradePlanGVR.GroupResource(), "")
		})
		if err := ensureNoUpgradeInProgress(context.Background(), clientset); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a Plan dokku does not manage", func(t *testing.T) {
		plan := buildK3sUpgradePlan(upgradeRoleAgent, upgradePlanInput{Version: testTarget})
		plan.SetName("other")
		if err := ensureNoUpgradeInProgress(context.Background(), planClient(plan)); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	for _, role := range []string{upgradeRoleServer, upgradeRoleAgent} {
		t.Run("a dokku "+role+" Plan", func(t *testing.T) {
			var plan *unstructured.Unstructured = buildK3sUpgradePlan(role, upgradePlanInput{Version: testTarget})
			err := ensureNoUpgradeInProgress(context.Background(), planClient(plan))
			if err == nil || !strings.Contains(err.Error(), upgradePlanName(role)) || !strings.Contains(err.Error(), "scheduler-k3s:upgrade") {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestEnsureK3sNotInstalled(t *testing.T) {
	t.Run("checks for the k3s binary with the installer's ssh settings", func(t *testing.T) {
		var got common.SshCommandInput
		run := func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
			got = input
			return common.SshResult{Stdout: "absent\n"}, nil
		}
		if err := ensureK3sNotInstalled(context.Background(), "ssh://root@node-a", true, run); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Command != "sh" || len(got.Args) != 2 || got.Args[0] != "-c" || !strings.Contains(got.Args[1], k3sBinaryPath) || !got.Sudo || !got.AllowUknownHosts || got.RemoteHost != "ssh://root@node-a" {
			t.Errorf("unexpected ssh input: %+v", got)
		}
		if !strings.HasPrefix(got.Args[1], "'") || !strings.HasSuffix(got.Args[1], "'") {
			t.Errorf("script %q is not quoted for the remote shell", got.Args[1])
		}
	})

	t.Run("a missing install with sudo warnings on stderr is accepted", func(t *testing.T) {
		run := func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
			return common.SshResult{Stdout: "absent\n", Stderr: "sudo: unable to resolve host node-a: Name or service not known\n"}, nil
		}
		if err := ensureK3sNotInstalled(context.Background(), "ssh://root@node-a", false, run); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("profile noise on stdout is ignored", func(t *testing.T) {
		run := func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
			return common.SshResult{Stdout: "Welcome to node-a\nabsent\n"}, nil
		}
		if err := ensureK3sNotInstalled(context.Background(), "ssh://root@node-a", false, run); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("an existing install is refused", func(t *testing.T) {
		run := func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
			return common.SshResult{Stdout: "present\n", Stderr: "sudo: unable to resolve host node-a\n"}, nil
		}
		err := ensureK3sNotInstalled(context.Background(), "ssh://root@node-a", false, run)
		if err == nil || !strings.Contains(err.Error(), "already installed") || !strings.Contains(err.Error(), "cluster:remove") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("an ssh or sudo failure is returned", func(t *testing.T) {
		run := func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
			return common.SshResult{ExitCode: 1, Stderr: "sudo: a password is required"}, errors.New("sudo: a password is required")
		}
		err := ensureK3sNotInstalled(context.Background(), "ssh://root@node-a", false, run)
		if err == nil || !strings.Contains(err.Error(), "password is required") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a failure exit code without output is returned", func(t *testing.T) {
		run := func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
			return common.SshResult{ExitCode: 1}, errors.New("")
		}
		err := ensureK3sNotInstalled(context.Background(), "ssh://root@node-a", false, run)
		if err == nil || !strings.Contains(err.Error(), "exit code 1") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("unexpected output is returned", func(t *testing.T) {
		run := func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
			return common.SshResult{Stdout: "something else\n"}, nil
		}
		err := ensureK3sNotInstalled(context.Background(), "ssh://root@node-a", false, run)
		if err == nil || !strings.Contains(err.Error(), "something else") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

// removeNode returns a node for the cluster:remove tests
func removeNode(name string, remoteHost string, address string) *corev1.Node {
	node := &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: name, Annotations: map[string]string{}},
		Status:     corev1.NodeStatus{Addresses: []corev1.NodeAddress{{Type: corev1.NodeInternalIP, Address: address}}},
	}
	if remoteHost != "" {
		node.Annotations[remoteHostAnnotation] = remoteHost
	}
	return node
}

// clusterRemoveFixture runs clusterRemove against the given nodes, returning
// the ssh commands it ran, the nodes left and its error
func clusterRemoveFixture(t *testing.T, nodes []*corev1.Node, input clusterRemoveInput, extra ...runtime.Object) ([]string, []string, error) {
	t.Helper()
	_, commands, left, err := clusterRemoveFixtureWithClient(t, nodes, input, extra...)
	return commands, left, err
}

// clusterRemoveNodeUnschedulable returns whether a node left by
// clusterRemoveFixtureWithClient is cordoned
func clusterRemoveNodeUnschedulable(t *testing.T, client *fake.Clientset, name string) bool {
	t.Helper()
	node, err := client.CoreV1().Nodes().Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	return node.Spec.Unschedulable
}

// clusterRemoveFixtureWithClient runs clusterRemove like clusterRemoveFixture,
// also returning the fake client
func clusterRemoveFixtureWithClient(t *testing.T, nodes []*corev1.Node, input clusterRemoveInput, extra ...runtime.Object) (*fake.Clientset, []string, []string, error) {
	t.Helper()
	objects := append([]runtime.Object{}, extra...)
	for _, node := range nodes {
		objects = append(objects, node)
	}
	client := fake.NewSimpleClientset(objects...)
	client.Resources = []*metav1.APIResourceList{{
		GroupVersion: "v1",
		APIResources: []metav1.APIResource{{Name: "pods/eviction", Kind: "Eviction", Group: "policy", Version: "v1"}},
	}}
	client.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		create := action.(k8stesting.CreateAction)
		if create.GetSubresource() != "eviction" {
			return false, nil, nil
		}
		name := create.GetObject().(metav1.Object).GetName()
		return true, nil, client.Tracker().Delete(schema.GroupVersionResource{Version: "v1", Resource: "pods"}, create.GetNamespace(), name)
	})

	commands := []string{}
	input.RunSsh = func(ctx context.Context, sshInput common.SshCommandInput) (common.SshResult, error) {
		commands = append(commands, strings.TrimSpace(sshInput.Command+" "+strings.Join(sshInput.Args, " ")))
		return common.SshResult{}, nil
	}
	if input.LocalAddresses == nil {
		input.LocalAddresses = func() ([]string, error) { return []string{"127.0.0.1", "10.0.0.1"}, nil }
	}

	err := clusterRemove(context.Background(), KubernetesClient{Client: client}, input)

	list, listErr := client.CoreV1().Nodes().List(context.Background(), metav1.ListOptions{})
	if listErr != nil {
		t.Fatalf("unexpected error: %v", listErr)
	}
	left := []string{}
	for _, node := range list.Items {
		left = append(left, node.Name)
	}
	return client, commands, left, err
}

func TestClusterRemove(t *testing.T) {
	t.Run("a node without the remote host annotation is refused without --force", func(t *testing.T) {
		commands, left, err := clusterRemoveFixture(t, []*corev1.Node{removeNode("stray", "", "10.0.0.9")}, clusterRemoveInput{NodeName: "stray"})
		if err == nil || !strings.Contains(err.Error(), "--force") || len(commands) != 0 || len(left) != 1 {
			t.Errorf("err = %v, commands = %v, left = %v", err, commands, left)
		}
	})

	t.Run("a node without the remote host annotation is deleted without ssh under --force", func(t *testing.T) {
		commands, left, err := clusterRemoveFixture(t, []*corev1.Node{removeNode("stray", "", "10.0.0.9")}, clusterRemoveInput{NodeName: "stray", Force: true})
		if err != nil || len(commands) != 0 || len(left) != 0 {
			t.Errorf("err = %v, commands = %v, left = %v", err, commands, left)
		}
	})

	t.Run("the node of this host is refused under --force", func(t *testing.T) {
		_, left, err := clusterRemoveFixture(t, []*corev1.Node{removeNode("local", "", "10.0.0.1")}, clusterRemoveInput{NodeName: "local", Force: true})
		if err == nil || !strings.Contains(err.Error(), "runs on this host") || len(left) != 1 {
			t.Errorf("err = %v, left = %v", err, left)
		}
	})

	t.Run("a node sharing its remote host is refused without --force", func(t *testing.T) {
		nodes := []*corev1.Node{removeNode("old", "ssh://root@node-a", "10.0.0.2"), removeNode("new", "ssh://root@node-a", "10.0.0.2")}
		commands, left, err := clusterRemoveFixture(t, nodes, clusterRemoveInput{NodeName: "old"})
		if err == nil || !strings.Contains(err.Error(), "new") || !strings.Contains(err.Error(), "--force") || len(commands) != 0 || len(left) != 2 {
			t.Errorf("err = %v, commands = %v, left = %v", err, commands, left)
		}
	})

	t.Run("a node sharing its remote host is deleted without the uninstall under --force", func(t *testing.T) {
		nodes := []*corev1.Node{removeNode("old", "ssh://root@node-a", "10.0.0.2"), removeNode("new", "ssh://root@node-a", "10.0.0.2")}
		commands, left, err := clusterRemoveFixture(t, nodes, clusterRemoveInput{NodeName: "old", Force: true})
		if err != nil || len(commands) != 0 || len(left) != 1 || left[0] != "new" {
			t.Errorf("err = %v, commands = %v, left = %v", err, commands, left)
		}
	})

	t.Run("a node with its own remote host is uninstalled over ssh", func(t *testing.T) {
		nodes := []*corev1.Node{removeNode("old", "ssh://root@node-a", "10.0.0.2"), removeNode("other", "ssh://root@node-b", "10.0.0.3")}
		commands, left, err := clusterRemoveFixture(t, nodes, clusterRemoveInput{NodeName: "old"})
		if err != nil || len(commands) != 2 || commands[1] != k3sUninstallScriptPath || len(left) != 1 || left[0] != "other" {
			t.Errorf("err = %v, commands = %v, left = %v", err, commands, left)
		}
	})
}

func TestCheckInitializeChartConfiguration(t *testing.T) {
	charts := []HelmChart{
		{ReleaseName: "base", ChartPath: "base", DefaultEnabled: true},
		{ReleaseName: "dependent", ChartPath: "dependent", DefaultEnabled: true, Requires: []string{"base"}},
		{ReleaseName: "optional-dependent", ChartPath: "optional-dependent", Requires: []string{"base"}},
		{ReleaseName: "traefik", ChartPath: "traefik", DefaultEnabled: true},
	}
	noOverrides := func(chart HelmChart) (map[string]string, error) {
		return map[string]string{}, nil
	}

	t.Run("passes with the default configuration", func(t *testing.T) {
		if err := checkInitializeChartConfiguration(charts, "nginx", func(chart HelmChart) string { return "" }, noOverrides); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("an enabled chart requiring a disabled chart is an error", func(t *testing.T) {
		err := checkInitializeChartConfiguration(charts, "nginx", func(chart HelmChart) string {
			if chart.ReleaseName == "base" {
				return "false"
			}
			return ""
		}, noOverrides)
		if err == nil || !strings.Contains(err.Error(), "Chart dependent requires chart base, which is not enabled") {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(err.Error(), "optional-dependent") {
			t.Errorf("error %q names a chart that is not enabled", err.Error())
		}
	})

	t.Run("a disabled chart requiring a disabled chart passes", func(t *testing.T) {
		err := checkInitializeChartConfiguration(charts, "nginx", func(chart HelmChart) string {
			if chart.ReleaseName == "base" || chart.ReleaseName == "dependent" {
				return "false"
			}
			return ""
		}, noOverrides)
		if err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("the pinned charts pass with the default configuration", func(t *testing.T) {
		for _, ingressClass := range []string{"nginx", "traefik"} {
			if err := checkInitializeChartConfiguration(HelmCharts, ingressClass, func(chart HelmChart) string { return "" }, noOverrides); err != nil {
				t.Errorf("ingress class %s: unexpected error: %v", ingressClass, err)
			}
		}
	})

	t.Run("keda-add-ons-http enabled with keda disabled is an error", func(t *testing.T) {
		err := checkInitializeChartConfiguration(HelmCharts, "nginx", func(chart HelmChart) string {
			switch chart.ReleaseName {
			case "keda":
				return "false"
			case "keda-add-ons-http":
				return "true"
			}
			return ""
		}, noOverrides)
		if err == nil || !strings.Contains(err.Error(), "Chart keda-add-ons-http requires chart keda") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("conflicting chart overrides of an installed chart are an error", func(t *testing.T) {
		overrides := func(chart HelmChart) (map[string]string, error) {
			if chart.ReleaseName == "base" || chart.ReleaseName == "traefik" {
				return map[string]string{"controller": "a", "controller.replicas": "2"}, nil
			}
			return map[string]string{}, nil
		}
		err := checkInitializeChartConfiguration(charts, "nginx", func(chart HelmChart) string { return "" }, overrides)
		if err == nil || !strings.Contains(err.Error(), "Chart base has invalid chart overrides") || !strings.Contains(err.Error(), "controller.replicas") {
			t.Fatalf("unexpected error: %v", err)
		}
		if strings.Contains(err.Error(), "Chart traefik") {
			t.Errorf("error %q names the ingress chart the ingress class does not select", err.Error())
		}
	})

	t.Run("an invalid chart override key is an error", func(t *testing.T) {
		overrides := func(chart HelmChart) (map[string]string, error) {
			if chart.ReleaseName == "dependent" {
				return map[string]string{"a..b": "1"}, nil
			}
			return map[string]string{}, nil
		}
		err := checkInitializeChartConfiguration(charts, "nginx", func(chart HelmChart) string { return "" }, overrides)
		if err == nil || !strings.Contains(err.Error(), "Chart dependent has invalid chart overrides") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestAcquireInitializeLock(t *testing.T) {
	installed := func() error { return nil }
	notInstalled := func() error { return errors.New("k3s binary is not available") }

	t.Run("refuses before taking the lock when k3s is installed", func(t *testing.T) {
		acquired := false
		_, err := acquireInitializeLock(installed, func(string) (func(), error) {
			acquired = true
			return func() {}, nil
		})
		if err == nil || !strings.Contains(err.Error(), "already installed") || acquired {
			t.Errorf("err = %v, acquired = %v", err, acquired)
		}
	})

	t.Run("refuses and releases the lock when k3s was installed while taking it", func(t *testing.T) {
		calls := 0
		isInstalled := func() error {
			calls++
			if calls == 1 {
				return notInstalled()
			}
			return installed()
		}
		released := false
		_, err := acquireInitializeLock(isInstalled, func(string) (func(), error) {
			return func() { released = true }, nil
		})
		if err == nil || !strings.Contains(err.Error(), "already installed") || !released {
			t.Errorf("err = %v, released = %v", err, released)
		}
	})

	t.Run("returns the lock error", func(t *testing.T) {
		_, err := acquireInitializeLock(notInstalled, func(string) (func(), error) {
			return nil, errors.New("lock is held")
		})
		if err == nil || !strings.Contains(err.Error(), "lock is held") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("holds the lock when k3s is not installed", func(t *testing.T) {
		released := false
		release, err := acquireInitializeLock(notInstalled, func(string) (func(), error) {
			return func() { released = true }, nil
		})
		if err != nil || released {
			t.Fatalf("err = %v, released = %v", err, released)
		}
		release()
		if !released {
			t.Error("release did not release the lock")
		}
	})
}

func TestClusterRemoveUnpinnedHostPathVolumes(t *testing.T) {
	unpinned := hostPathTestPV(nil)
	pinned := hostPathTestPV(hostnameNodeAffinity("other"))
	pinned.Name = "pinned-data"
	pinned.Spec.ClaimRef = &corev1.ObjectReference{Namespace: "default", Name: "pinned-data"}
	onNode := hostPathTestPod("web-1", "old", corev1.PodRunning, "demo-data")
	pinnedPod := hostPathTestPod("pinned-1", "other", corev1.PodRunning, "pinned-data")
	elsewhere := hostPathTestPod("web-2", "other", corev1.PodRunning, "demo-data")
	for _, pod := range []*corev1.Pod{&onNode, &pinnedPod, &elsewhere} {
		pod.OwnerReferences = []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web", Controller: ptr.To(true)}}
	}
	nodes := func() []*corev1.Node {
		return []*corev1.Node{removeNode("old", "ssh://root@node-a", "10.0.0.2"), removeNode("other", "ssh://root@node-b", "10.0.0.3")}
	}

	t.Run("is refused without --force before the node is changed", func(t *testing.T) {
		client, commands, left, err := clusterRemoveFixtureWithClient(t, nodes(), clusterRemoveInput{NodeName: "old"}, &unpinned, &onNode)
		if err == nil || !strings.Contains(err.Error(), "pod default/web-1 mounts hostPath PersistentVolume demo-data") || !strings.Contains(err.Error(), "--force") || !strings.Contains(err.Error(), "Redeploy") {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(left) != 2 || len(commands) != 1 || commands[0] == k3sUninstallScriptPath {
			t.Errorf("commands = %v, left = %v", commands, left)
		}
		if clusterRemoveNodeUnschedulable(t, client, "old") {
			t.Error("node old was cordoned")
		}
	})

	t.Run("is removed with a warning under --force", func(t *testing.T) {
		_, left, err := clusterRemoveFixture(t, nodes(), clusterRemoveInput{NodeName: "old", Force: true}, &unpinned, &onNode)
		if err != nil || len(left) != 1 || left[0] != "other" {
			t.Errorf("err = %v, left = %v", err, left)
		}
	})

	t.Run("pinned volumes and pods on other nodes do not block", func(t *testing.T) {
		_, left, err := clusterRemoveFixture(t, nodes(), clusterRemoveInput{NodeName: "old"}, &unpinned, &pinned, &pinnedPod, &elsewhere)
		if err != nil || !equalStrings(left, []string{"other"}) {
			t.Errorf("err = %v, left = %v", err, left)
		}
	})
}

func TestClusterRemovePinnedHostPathVolumes(t *testing.T) {
	pinned := hostPathTestPV(hostnameNodeAffinity("node-a-host"))
	nodes := func() []*corev1.Node {
		old := removeNode("old", "ssh://root@node-a", "10.0.0.2")
		old.Labels = map[string]string{"kubernetes.io/hostname": "node-a-host"}
		return []*corev1.Node{old, removeNode("other", "ssh://root@node-b", "10.0.0.3")}
	}

	t.Run("is refused without --force before the node is changed, even when no pod mounts it", func(t *testing.T) {
		client, commands, left, err := clusterRemoveFixtureWithClient(t, nodes(), clusterRemoveInput{NodeName: "old"}, &pinned)
		if err == nil || !strings.Contains(err.Error(), "hostPath PersistentVolume demo-data, bound to claim default/demo-data") || !strings.Contains(err.Error(), "recreate the storage entries") || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(left) != 2 || len(commands) != 1 || commands[0] == k3sUninstallScriptPath {
			t.Errorf("commands = %v, left = %v", commands, left)
		}
		if clusterRemoveNodeUnschedulable(t, client, "old") {
			t.Error("node old was cordoned")
		}
	})

	t.Run("is removed with a warning under --force", func(t *testing.T) {
		_, left, err := clusterRemoveFixture(t, nodes(), clusterRemoveInput{NodeName: "old", Force: true}, &pinned)
		if err != nil || !equalStrings(left, []string{"other"}) {
			t.Errorf("err = %v, left = %v", err, left)
		}
	})

	t.Run("a released volume does not block", func(t *testing.T) {
		released := pinned.DeepCopy()
		released.Status.Phase = corev1.VolumeReleased
		_, left, err := clusterRemoveFixture(t, nodes(), clusterRemoveInput{NodeName: "old"}, released)
		if err != nil || !equalStrings(left, []string{"other"}) {
			t.Errorf("err = %v, left = %v", err, left)
		}
	})
}

// selectorAffinity returns a required node affinity with one term per entry
// of terms
func selectorAffinity(terms ...corev1.NodeSelectorTerm) *corev1.VolumeNodeAffinity {
	return &corev1.VolumeNodeAffinity{Required: &corev1.NodeSelector{NodeSelectorTerms: terms}}
}

// expressionTerm returns a node selector term with a single match expression
func expressionTerm(key string, operator corev1.NodeSelectorOperator, values ...string) corev1.NodeSelectorTerm {
	return corev1.NodeSelectorTerm{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: key, Operator: operator, Values: values}}}
}

// fieldTerm returns a node selector term with a single match field
func fieldTerm(key string, operator corev1.NodeSelectorOperator, values ...string) corev1.NodeSelectorTerm {
	return corev1.NodeSelectorTerm{MatchFields: []corev1.NodeSelectorRequirement{{Key: key, Operator: operator, Values: values}}}
}

func TestNodePinnedHostPathBlockers(t *testing.T) {
	const pinned = "pinned"
	const selected = "selected"
	shared := func(pv *corev1.PersistentVolume) {
		pv.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}
	}
	cases := []struct {
		name     string
		affinity *corev1.VolumeNodeAffinity
		modify   func(pv *corev1.PersistentVolume)
		want     string
	}{
		{name: "a hostname expression naming the node", affinity: hostnameNodeAffinity("node-a-host"), want: pinned},
		{name: "a hostname expression naming another node", affinity: hostnameNodeAffinity("node-b-host")},
		{name: "a hostname expression naming the node name rather than its hostname label", affinity: hostnameNodeAffinity("node-a")},
		{name: "a NotIn hostname expression is ignored", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpNotIn, "node-a-host"))},
		{name: "a match in one of two terms naming different nodes", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "node-b-host"), expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "node-a-host")), want: selected},
		{name: "an expression with several values", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "node-b-host", "node-a-host")), want: selected},
		{name: "an expression with several values not listing the node", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "node-b-host", "node-c-host"))},
		{name: "a metadata.name field with several values", affinity: selectorAffinity(fieldTerm("metadata.name", corev1.NodeSelectorOpIn, "node-b", "node-a")), want: selected},
		{name: "a hostname term ORed with a custom label term", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "node-a-host"), expressionTerm("example.com/disk", corev1.NodeSelectorOpIn, "ssd")), want: selected},
		{name: "a shared volume whose affinity lists several nodes", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "node-b-host", "node-a-host")), modify: shared},
		{name: "a shared volume pinned to the node", affinity: hostnameNodeAffinity("node-a-host"), modify: shared, want: pinned},
		{name: "a hostname term and a metadata.name term with the same value naming different nodes", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "node-a-host"), fieldTerm("metadata.name", corev1.NodeSelectorOpIn, "node-a-host")), want: selected},
		{name: "two terms naming the node", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "node-a-host"), expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "node-a-host")), want: pinned},
		{name: "a hostname expression narrowed by a custom label in the same term", affinity: selectorAffinity(corev1.NodeSelectorTerm{MatchExpressions: []corev1.NodeSelectorRequirement{
			{Key: "kubernetes.io/hostname", Operator: corev1.NodeSelectorOpIn, Values: []string{"node-a-host"}},
			{Key: "example.com/disk", Operator: corev1.NodeSelectorOpIn, Values: []string{"ssd"}},
		}}), want: pinned},
		{name: "a metadata.name field naming the node", affinity: selectorAffinity(fieldTerm("metadata.name", corev1.NodeSelectorOpIn, "node-a")), want: pinned},
		{name: "a metadata.name field naming another node", affinity: selectorAffinity(fieldTerm("metadata.name", corev1.NodeSelectorOpIn, "node-b"))},
		{name: "a NotIn metadata.name field is ignored", affinity: selectorAffinity(fieldTerm("metadata.name", corev1.NodeSelectorOpNotIn, "node-a"))},
		{name: "a custom node label is left to the pod check", affinity: selectorAffinity(expressionTerm("example.com/disk", corev1.NodeSelectorOpIn, "ssd"))},
		{name: "a failed volume", affinity: hostnameNodeAffinity("node-a-host"), modify: func(pv *corev1.PersistentVolume) { pv.Status.Phase = corev1.VolumeFailed }},
		{name: "a released volume", affinity: hostnameNodeAffinity("node-a-host"), modify: func(pv *corev1.PersistentVolume) { pv.Status.Phase = corev1.VolumeReleased }},
		{name: "an unbound volume", affinity: hostnameNodeAffinity("node-a-host"), modify: func(pv *corev1.PersistentVolume) { pv.Spec.ClaimRef = nil }},
		{name: "a volume that is not a hostPath volume", affinity: hostnameNodeAffinity("node-a-host"), modify: func(pv *corev1.PersistentVolume) { pv.Spec.HostPath = nil }},
		{name: "an unpinned volume"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pv := hostPathTestPV(tc.affinity)
			if tc.modify != nil {
				tc.modify(&pv)
			}

			got := nodePinnedHostPathBlockers("node-a", "node-a-host", []corev1.PersistentVolume{pv})
			want := []string{}
			switch tc.want {
			case pinned:
				want = []string{"hostPath PersistentVolume demo-data, bound to claim default/demo-data, is pinned to the node"}
			case selected:
				want = []string{"hostPath PersistentVolume demo-data, bound to claim default/demo-data, may hold data on the node, as its node affinity selects the node among others"}
			}
			if !equalStrings(got, want) {
				t.Errorf("nodePinnedHostPathBlockers = %q, want %q", got, want)
			}
		})
	}
}

func TestPersistentVolumeAffinityNamesNodeComparesKeys(t *testing.T) {
	mixed := hostPathTestPV(selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "other"), fieldTerm("metadata.name", corev1.NodeSelectorOpIn, "other")))
	if persistentVolumeAffinityNamesNode(mixed) {
		t.Error("an affinity naming a hostname label in one term and a node name in another names a single node")
	}

	both := hostPathTestPV(selectorAffinity(
		expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "other"),
		corev1.NodeSelectorTerm{
			MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "kubernetes.io/hostname", Operator: corev1.NodeSelectorOpIn, Values: []string{"other"}}},
			MatchFields:      []corev1.NodeSelectorRequirement{{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{"other"}}},
		},
	))
	if !persistentVolumeAffinityNamesNode(both) {
		t.Error("an affinity whose terms share a hostname expression does not name a single node")
	}
	if !persistentVolumePinnedToNode(both, "old", "other") {
		t.Error("an affinity whose terms share a hostname expression naming the node is not pinned to it")
	}
}

func TestClusterRemoveHostPathAffinitySelectingSeveralNodes(t *testing.T) {
	nodes := func() []*corev1.Node {
		old := removeNode("old", "ssh://root@node-a", "10.0.0.2")
		old.Labels = map[string]string{"kubernetes.io/hostname": "node-a-host"}
		other := removeNode("other", "ssh://root@node-b", "10.0.0.3")
		other.Labels = map[string]string{"kubernetes.io/hostname": "node-b-host"}
		return []*corev1.Node{old, other}
	}
	several := hostPathTestPV(selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "node-a-host", "node-b-host")))

	t.Run("is refused without --force when the app is scaled to 0", func(t *testing.T) {
		client, commands, left, err := clusterRemoveFixtureWithClient(t, nodes(), clusterRemoveInput{NodeName: "old"}, &several)
		if err == nil || !strings.Contains(err.Error(), "hostPath PersistentVolume demo-data, bound to claim default/demo-data, may hold data on the node") || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(left) != 2 || len(commands) != 1 || commands[0] == k3sUninstallScriptPath {
			t.Errorf("commands = %v, left = %v", commands, left)
		}
		if clusterRemoveNodeUnschedulable(t, client, "old") {
			t.Error("node old was cordoned")
		}
	})

	t.Run("is reported once when a pod on the node mounts it", func(t *testing.T) {
		onNode := hostPathTestPod("web-1", "old", corev1.PodRunning, "demo-data")
		onNode.OwnerReferences = []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web", Controller: ptr.To(true)}}
		_, _, _, err := clusterRemoveFixtureWithClient(t, nodes(), clusterRemoveInput{NodeName: "old"}, &several, &onNode)
		if err == nil || !strings.Contains(err.Error(), "may hold data on the node") || strings.Contains(err.Error(), "does not name a single node") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("is removed with a warning under --force", func(t *testing.T) {
		_, left, err := clusterRemoveFixture(t, nodes(), clusterRemoveInput{NodeName: "old", Force: true}, &several)
		if err != nil || !equalStrings(left, []string{"other"}) {
			t.Errorf("err = %v, left = %v", err, left)
		}
	})

	t.Run("a volume whose affinity does not select the node does not block", func(t *testing.T) {
		elsewhere := hostPathTestPV(selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "node-b-host", "node-c-host")))
		_, left, err := clusterRemoveFixture(t, nodes(), clusterRemoveInput{NodeName: "old"}, &elsewhere)
		if err != nil || !equalStrings(left, []string{"other"}) {
			t.Errorf("err = %v, left = %v", err, left)
		}
	})

	t.Run("a hostname label equal to another node's name is not taken for that node", func(t *testing.T) {
		contrived := func() []*corev1.Node {
			old := removeNode("old", "ssh://root@node-a", "10.0.0.2")
			old.Labels = map[string]string{"kubernetes.io/hostname": "other"}
			other := removeNode("other", "ssh://root@node-b", "10.0.0.3")
			other.Labels = map[string]string{"kubernetes.io/hostname": "node-b-host"}
			return []*corev1.Node{old, other}
		}
		mixed := hostPathTestPV(selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "other"), fieldTerm("metadata.name", corev1.NodeSelectorOpIn, "other")))
		_, _, left, err := clusterRemoveFixtureWithClient(t, contrived(), clusterRemoveInput{NodeName: "old"}, &mixed)
		if err == nil || !strings.Contains(err.Error(), "may hold data on the node") {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(left) != 2 {
			t.Errorf("left = %v", left)
		}
	})
}

func TestNodeUnknownAffinityHostPathBlockers(t *testing.T) {
	customLabel := selectorAffinity(expressionTerm("example.com/disk", corev1.NodeSelectorOpIn, "ssd"))
	cases := []struct {
		name     string
		affinity *corev1.VolumeNodeAffinity
		modify   func(pv *corev1.PersistentVolume)
		podNode  string
		want     bool
	}{
		{name: "a custom node label mounted on the node", affinity: customLabel, podNode: "old", want: true},
		{name: "a NotIn hostname expression mounted on the node", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpNotIn, "other")), podNode: "old", want: true},
		{name: "an affinity without required terms mounted on the node", affinity: &corev1.VolumeNodeAffinity{}, podNode: "old", want: true},
		{name: "a custom node label mounted on another node", affinity: customLabel, podNode: "other"},
		{name: "a hostname pin is left to the pinned check", affinity: hostnameNodeAffinity("old"), podNode: "old"},
		{name: "a metadata.name pin is left to the pinned check", affinity: selectorAffinity(fieldTerm("metadata.name", corev1.NodeSelectorOpIn, "old")), podNode: "old"},
		{name: "a hostname expression listing several nodes mounted on the node", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "old", "other")), podNode: "old", want: true},
		{name: "a hostname term ORed with a custom label term mounted on the node", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "old"), expressionTerm("example.com/disk", corev1.NodeSelectorOpIn, "ssd")), podNode: "old", want: true},
		{name: "hostname terms naming different nodes mounted on the node", affinity: selectorAffinity(expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "old"), expressionTerm("kubernetes.io/hostname", corev1.NodeSelectorOpIn, "other")), podNode: "old", want: true},
		{name: "an unpinned volume is left to the unpinned check", podNode: "old"},
		{name: "a shared volume", affinity: customLabel, podNode: "old", modify: func(pv *corev1.PersistentVolume) {
			pv.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}
		}},
		{name: "a released volume", affinity: customLabel, podNode: "old", modify: func(pv *corev1.PersistentVolume) { pv.Status.Phase = corev1.VolumeReleased }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pv := hostPathTestPV(tc.affinity)
			if tc.modify != nil {
				tc.modify(&pv)
			}
			pod := hostPathTestPod("web-1", tc.podNode, corev1.PodRunning, "demo-data")

			got := nodeUnknownAffinityHostPathBlockers("old", []corev1.Pod{pod}, []corev1.PersistentVolume{pv})
			want := []string{}
			if tc.want {
				want = []string{"pod default/web-1 mounts hostPath PersistentVolume demo-data"}
			}
			if !equalStrings(got, want) {
				t.Errorf("nodeUnknownAffinityHostPathBlockers = %q, want %q", got, want)
			}
		})
	}
}

func TestClusterRemoveOtherHostPathAffinities(t *testing.T) {
	nodes := func() []*corev1.Node {
		return []*corev1.Node{removeNode("old", "ssh://root@node-a", "10.0.0.2"), removeNode("other", "ssh://root@node-b", "10.0.0.3")}
	}

	t.Run("a volume pinned by metadata.name is refused without --force", func(t *testing.T) {
		pinned := hostPathTestPV(selectorAffinity(fieldTerm("metadata.name", corev1.NodeSelectorOpIn, "old")))
		client, _, left, err := clusterRemoveFixtureWithClient(t, nodes(), clusterRemoveInput{NodeName: "old"}, &pinned)
		if err == nil || !strings.Contains(err.Error(), "hostPath PersistentVolume demo-data, bound to claim default/demo-data") || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(left) != 2 || clusterRemoveNodeUnschedulable(t, client, "old") {
			t.Errorf("left = %v, node old cordoned = %v", left, clusterRemoveNodeUnschedulable(t, client, "old"))
		}
	})

	customLabel := hostPathTestPV(selectorAffinity(expressionTerm("example.com/disk", corev1.NodeSelectorOpIn, "ssd")))
	onNode := hostPathTestPod("web-1", "old", corev1.PodRunning, "demo-data")
	onNode.OwnerReferences = []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web", Controller: ptr.To(true)}}

	t.Run("a pod mounting a volume with a custom node affinity is refused without --force", func(t *testing.T) {
		client, _, left, err := clusterRemoveFixtureWithClient(t, nodes(), clusterRemoveInput{NodeName: "old"}, &customLabel, &onNode)
		if err == nil || !strings.Contains(err.Error(), "pod default/web-1 mounts hostPath PersistentVolume demo-data") || !strings.Contains(err.Error(), "does not name a single node") || !strings.Contains(err.Error(), "--force") {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(left) != 2 || clusterRemoveNodeUnschedulable(t, client, "old") {
			t.Errorf("left = %v, node old cordoned = %v", left, clusterRemoveNodeUnschedulable(t, client, "old"))
		}
	})

	t.Run("a pod mounting a volume with a custom node affinity is removed with a warning under --force", func(t *testing.T) {
		_, left, err := clusterRemoveFixture(t, nodes(), clusterRemoveInput{NodeName: "old", Force: true}, &customLabel, &onNode)
		if err != nil || !equalStrings(left, []string{"other"}) {
			t.Errorf("err = %v, left = %v", err, left)
		}
	})
}

func TestClusterRemoveEvictsPods(t *testing.T) {
	shared := hostPathTestPV(nil)
	shared.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}
	plain := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "api-1", Namespace: "default"},
		Spec:       corev1.PodSpec{NodeName: "old"},
		Status:     corev1.PodStatus{Phase: corev1.PodRunning},
	}
	sharedPod := hostPathTestPod("web-1", "old", corev1.PodRunning, "demo-data")
	for _, pod := range []*corev1.Pod{&plain, &sharedPod} {
		pod.OwnerReferences = []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web", Controller: ptr.To(true)}}
	}
	nodes := []*corev1.Node{removeNode("old", "ssh://root@node-a", "10.0.0.2"), removeNode("other", "ssh://root@node-b", "10.0.0.3")}

	client, commands, left, err := clusterRemoveFixtureWithClient(t, nodes, clusterRemoveInput{NodeName: "old"}, &shared, &plain, &sharedPod)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !equalStrings(left, []string{"other"}) || len(commands) != 2 || commands[1] != k3sUninstallScriptPath {
		t.Errorf("commands = %v, left = %v", commands, left)
	}

	pods, err := client.CoreV1().Pods("default").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(pods.Items) != 0 {
		t.Errorf("pods left = %d, want 0", len(pods.Items))
	}

	evictions := 0
	for _, action := range client.Actions() {
		if action.GetVerb() == "create" && action.GetSubresource() == "eviction" {
			evictions++
		}
	}
	if evictions != 2 {
		t.Errorf("evictions = %d, want 2", evictions)
	}
}

func TestNodeHostPathBlockers(t *testing.T) {
	unpinned := hostPathTestPV(nil)
	shared := hostPathTestPV(nil)
	shared.Name = "shared-data"
	shared.Spec.ClaimRef = &corev1.ObjectReference{Namespace: "default", Name: "shared-data"}
	shared.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}
	pvs := []corev1.PersistentVolume{unpinned, shared}

	running := hostPathTestPod("web-1", "old", corev1.PodRunning, "demo-data")
	finished := hostPathTestPod("job-1", "old", corev1.PodSucceeded, "demo-data")
	daemon := hostPathTestPod("ds-1", "old", corev1.PodRunning, "demo-data")
	daemon.OwnerReferences = []metav1.OwnerReference{{Kind: "DaemonSet", Name: "ds", Controller: ptr.To(true)}}
	sharedPod := hostPathTestPod("web-2", "old", corev1.PodRunning, "shared-data")
	elsewhere := hostPathTestPod("web-3", "other", corev1.PodRunning, "demo-data")

	got := nodeHostPathBlockers("old", []corev1.Pod{running, finished, daemon, sharedPod, elsewhere}, pvs)
	want := []string{"pod default/web-1 mounts hostPath PersistentVolume demo-data"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("nodeHostPathBlockers = %q, want %q", got, want)
	}
}

func TestClusterRemoveDuringUpgrade(t *testing.T) {
	nodes := func() []*corev1.Node {
		return []*corev1.Node{removeNode("old", "ssh://root@node-a", "10.0.0.2"), removeNode("other", "ssh://root@node-b", "10.0.0.3")}
	}

	t.Run("is refused without --force before the node is changed", func(t *testing.T) {
		active := testJob("server", upgradeServerPlanName, "other", testTarget, 1, "active")
		client, commands, left, err := clusterRemoveFixtureWithClient(t, nodes(), clusterRemoveInput{NodeName: "old"}, &active)
		if err == nil || !strings.Contains(err.Error(), "active upgrade jobs: server") || !strings.Contains(err.Error(), "scheduler-k3s:upgrade") {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(commands) != 0 || len(left) != 2 || clusterRemoveNodeUnschedulable(t, client, "old") {
			t.Errorf("commands = %v, left = %v", commands, left)
		}
	})

	t.Run("continues with a warning under --force", func(t *testing.T) {
		active := testJob("server", upgradeServerPlanName, "old", testTarget, 1, "active")
		_, left, err := clusterRemoveFixture(t, nodes(), clusterRemoveInput{NodeName: "old", Force: true}, &active)
		if err != nil || !equalStrings(left, []string{"other"}) {
			t.Errorf("err = %v, left = %v", err, left)
		}
	})

	t.Run("finished and foreign jobs do not block", func(t *testing.T) {
		finished := testJob("server", upgradeServerPlanName, "other", testTarget, 1, "complete")
		foreign := testJob("foreign", "k3s-server", "other", testTarget, 1, "active")
		_, left, err := clusterRemoveFixture(t, nodes(), clusterRemoveInput{NodeName: "old"}, &finished, &foreign)
		if err != nil || !equalStrings(left, []string{"other"}) {
			t.Errorf("err = %v, left = %v", err, left)
		}
	})
}

func TestEnsureChartsDuringUpgrade(t *testing.T) {
	cases := []struct {
		name      string
		jobs      []batchv1.Job
		listErr   error
		wantErr   string
		installed bool
	}{
		{
			name:    "an active upgrade job refuses the change",
			jobs:    []batchv1.Job{testJob("agent", upgradeAgentPlanName, "b", testTarget, 1, "paused")},
			wantErr: "active upgrade jobs: agent",
		},
		{
			name:      "finished upgrade jobs do not block",
			jobs:      []batchv1.Job{testJob("agent", upgradeAgentPlanName, "b", testTarget, 1, "complete")},
			installed: true,
		},
		{
			name:      "a listing failure warns and continues, as for deploys",
			listErr:   errors.New("forbidden"),
			installed: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubNodeSysctlsReleasesCheck(t, func(command string) error { return nil })
			objects := []runtime.Object{}
			for i := range tc.jobs {
				objects = append(objects, &tc.jobs[i])
			}
			client := fake.NewSimpleClientset(objects...)
			if tc.listErr != nil {
				client.PrependReactor("list", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
					return true, nil, tc.listErr
				})
			}

			installed := false
			err := ensureCharts(context.Background(), KubernetesClient{Client: client}, func() error {
				installed = true
				return nil
			})
			if tc.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), "scheduler-k3s:ensure-charts")) {
				t.Fatalf("unexpected error: %v", err)
			}
			if installed != tc.installed {
				t.Errorf("installed = %v, want %v", installed, tc.installed)
			}
		})
	}
}

func TestEnsureChartsRefusesPendingNodeSysctlsRelease(t *testing.T) {
	commands := stubNodeSysctlsReleasesCheck(t, func(command string) error {
		return errors.New("Release dokku-node-sysctls-global is pending-upgrade")
	})

	installed := false
	err := ensureCharts(context.Background(), KubernetesClient{Client: fake.NewSimpleClientset()}, func() error {
		installed = true
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "dokku-node-sysctls-global") {
		t.Fatalf("error = %v, want the pending node sysctls release", err)
	}
	if installed {
		t.Error("charts were installed despite the pending node sysctls release")
	}
	if !equalStrings(*commands, []string{"scheduler-k3s:ensure-charts"}) {
		t.Errorf("check ran for %v, want scheduler-k3s:ensure-charts", *commands)
	}
}

func TestValidateEnsureChartsFlags(t *testing.T) {
	known := HelmCharts[0].ReleaseName
	cases := []struct {
		name           string
		forceInstall   bool
		chartNames     []string
		allowDowngrade bool
		wantErr        string
	}{
		{name: "no flags"},
		{name: "a known chart", chartNames: []string{known}, allowDowngrade: true},
		{name: "a misspelled chart", chartNames: []string{known, "not-a-chart"}, allowDowngrade: true, wantErr: `Invalid chart name "not-a-chart"`},
		{name: "--allow-downgrade alone", allowDowngrade: true, wantErr: "requires --force or --charts"},
		{name: "--allow-downgrade with --force", forceInstall: true, allowDowngrade: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := validateEnsureChartsFlags(c.forceInstall, c.chartNames, c.allowDowngrade)
			if c.wantErr == "" && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)) {
				t.Errorf("err = %v, want %q", err, c.wantErr)
			}
		})
	}
}

func TestCheckInitializeChartCompatibility(t *testing.T) {
	charts := []HelmChart{
		{ReleaseName: "modern", ChartPath: "modern", Version: "2.0.0", KubeVersion: ">=1.33.0-0", DefaultEnabled: true},
		{ReleaseName: "optional", ChartPath: "optional", Version: "2.0.0", KubeVersion: ">=1.33.0-0"},
		{ReleaseName: "turned-off", ChartPath: "turned-off", Version: "2.0.0", KubeVersion: ">=1.33.0-0", DefaultEnabled: true},
		{ReleaseName: "turned-on", ChartPath: "turned-on", Version: "2.0.0", KubeVersion: ">=1.33.0-0"},
		{ReleaseName: "traefik", ChartPath: "traefik", Version: "2.0.0", KubeVersion: ">=1.33.0-0", DefaultEnabled: true},
		{ReleaseName: "capped", ChartPath: "capped", Version: "2.0.0", KubeVersion: ">=1.33.0-0", DefaultEnabled: true, Fallbacks: []HelmChartVersion{{Version: "1.0.0", KubeVersion: ">=1.29.0-0"}}},
	}
	properties := map[string]string{"turned-off": "false", "turned-on": "true"}
	property := func(chart HelmChart) string {
		return properties[chart.ReleaseName]
	}

	t.Run("names every enabled and selected chart without a supporting version", func(t *testing.T) {
		err := checkInitializeChartCompatibility(charts, "v1.30.0+k3s1", "nginx", property)
		if err == nil {
			t.Fatal("expected an error")
		}
		for _, want := range []string{"Chart modern requires Kubernetes >=1.33.0-0", "Chart turned-on requires", "v1.30.0+k3s1", "--k3s-version"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q does not mention %q", err.Error(), want)
			}
		}
		for _, unwanted := range []string{"optional", "turned-off", "traefik", "capped"} {
			if strings.Contains(err.Error(), "Chart "+unwanted+" ") {
				t.Errorf("error %q names chart %s", err.Error(), unwanted)
			}
		}
	})

	t.Run("passes when every chart has a supporting version", func(t *testing.T) {
		if err := checkInitializeChartCompatibility(charts, "v1.34.1+k3s1", "nginx", property); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("the pinned k3s release supports every default chart", func(t *testing.T) {
		for _, ingressClass := range []string{"nginx", "traefik"} {
			if err := checkInitializeChartCompatibility(HelmCharts, DefaultK3sVersion, ingressClass, func(chart HelmChart) string { return "" }); err != nil {
				t.Errorf("ingress class %s: unexpected error: %v", ingressClass, err)
			}
		}
	})

	t.Run("an invalid enabled property is an error", func(t *testing.T) {
		err := checkInitializeChartCompatibility(charts, "v1.34.1+k3s1", "nginx", func(chart HelmChart) string {
			return "maybe"
		})
		if err == nil || !strings.Contains(err.Error(), "maybe") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func setupCommandSetTest(t *testing.T, apps ...string) {
	t.Helper()
	currentUser, err := user.Current()
	if err != nil {
		t.Fatalf("unable to look up the current user: %v", err)
	}
	currentGroup, err := user.LookupGroupId(currentUser.Gid)
	if err != nil {
		t.Fatalf("unable to look up the current group: %v", err)
	}
	t.Setenv("PLUGIN_PATH", "/var/lib/dokku/plugins")
	t.Setenv("PLUGIN_ENABLED_PATH", "/var/lib/dokku/plugins/enabled")
	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
	t.Setenv("DOKKU_SYSTEM_USER", currentUser.Username)
	t.Setenv("DOKKU_SYSTEM_GROUP", currentGroup.Name)
	dokkuRoot := t.TempDir()
	t.Setenv("DOKKU_ROOT", dokkuRoot)
	if err := common.PropertySetup("scheduler-k3s"); err != nil {
		t.Fatalf("PropertySetup: %v", err)
	}
	for _, appName := range apps {
		if err := os.MkdirAll(filepath.Join(dokkuRoot, appName), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
	}
}

func stubK3sInstalledCheck(t *testing.T, check func() error) {
	t.Helper()
	previous := k3sInstalledCheck
	k3sInstalledCheck = check
	t.Cleanup(func() { k3sInstalledCheck = previous })
}

func TestCommandSetToken(t *testing.T) {
	installed := func() error { return nil }
	notInstalled := func() error { return errors.New("k3s binary is not available") }

	t.Run("sets and unsets token before k3s is installed", func(t *testing.T) {
		setupCommandSetTest(t, "myapp")
		stubK3sInstalledCheck(t, notInstalled)

		if err := CommandSet("--global", "token", "initial-token"); err != nil {
			t.Fatalf("unexpected error setting token: %v", err)
		}
		if got := getGlobalGlobalToken(); got != "initial-token" {
			t.Fatalf("token = %q, want %q", got, "initial-token")
		}

		if err := CommandSet("--global", "token", "updated-token"); err != nil {
			t.Fatalf("unexpected error updating token before install: %v", err)
		}
		if got := getGlobalGlobalToken(); got != "updated-token" {
			t.Fatalf("token = %q, want %q", got, "updated-token")
		}

		if err := CommandSet("--global", "token", ""); err != nil {
			t.Fatalf("unexpected error unsetting token before install: %v", err)
		}
		if got := getGlobalGlobalToken(); got != "" {
			t.Fatalf("token = %q, want empty", got)
		}
	})

	t.Run("refuses changing token after k3s is installed", func(t *testing.T) {
		setupCommandSetTest(t, "myapp")
		stubK3sInstalledCheck(t, notInstalled)

		if err := CommandSet("--global", "token", "initial-token"); err != nil {
			t.Fatalf("unexpected error setting initial token: %v", err)
		}

		stubK3sInstalledCheck(t, installed)
		for _, value := range []string{"other-token", "initial-token", ""} {
			err := CommandSet("--global", "token", value)
			if err == nil || !strings.Contains(err.Error(), "already installed") {
				t.Errorf("CommandSet(--global, token, %q) err = %v, want already installed error", value, err)
			}
			if got := getGlobalGlobalToken(); got != "initial-token" {
				t.Errorf("token after rejected %q = %q, want %q", value, got, "initial-token")
			}
		}
	})

	t.Run("refuses setting token on an app", func(t *testing.T) {
		setupCommandSetTest(t, "myapp")
		stubK3sInstalledCheck(t, notInstalled)

		err := CommandSet("myapp", "token", "app-token")
		if err == nil || !strings.Contains(err.Error(), "globally") {
			t.Fatalf("CommandSet(myapp, token) err = %v, want global-only error", err)
		}
		if got := common.PropertyGet("scheduler-k3s", "myapp", "token"); got != "" {
			t.Fatalf("app token = %q, want empty", got)
		}
	})

	t.Run("allows setting other global properties after k3s is installed", func(t *testing.T) {
		setupCommandSetTest(t, "myapp")
		stubK3sInstalledCheck(t, installed)

		if err := CommandSet("--global", "deploy-timeout", "120s"); err != nil {
			t.Fatalf("unexpected error setting deploy-timeout: %v", err)
		}
		if got := common.PropertyGet("scheduler-k3s", "--global", "deploy-timeout"); got != "120s" {
			t.Fatalf("deploy-timeout = %q, want %q", got, "120s")
		}
	})
}
