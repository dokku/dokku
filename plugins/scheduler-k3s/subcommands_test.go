package scheduler_k3s

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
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
func clusterRemoveFixture(t *testing.T, nodes []*corev1.Node, input clusterRemoveInput) ([]string, []string, error) {
	t.Helper()
	objects := []runtime.Object{}
	for _, node := range nodes {
		objects = append(objects, node)
	}
	client := fake.NewSimpleClientset(objects...)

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
	return commands, left, err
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
