package scheduler_k3s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dokku/dokku/plugins/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
	utilexec "k8s.io/client-go/util/exec"
)

func TestNeedsImagePullSecretsPrune(t *testing.T) {
	cases := []struct {
		name    string
		live    []corev1.LocalObjectReference
		keepSet map[string]struct{}
		want    bool
	}{
		{
			name:    "empty live, empty keep",
			live:    []corev1.LocalObjectReference{},
			keepSet: map[string]struct{}{},
			want:    false,
		},
		{
			name: "matches keep set exactly",
			live: []corev1.LocalObjectReference{{Name: "pull-secret-foo"}},
			keepSet: map[string]struct{}{
				"pull-secret-foo": {},
			},
			want: false,
		},
		{
			name: "leaked entries beyond keep set",
			live: []corev1.LocalObjectReference{
				{Name: "ims-foo.111"},
				{Name: "ims-foo.222"},
				{Name: "pull-secret-foo"},
			},
			keepSet: map[string]struct{}{
				"pull-secret-foo": {},
			},
			want: true,
		},
		{
			name: "live missing the keep entry",
			live: []corev1.LocalObjectReference{
				{Name: "ims-foo.111"},
			},
			keepSet: map[string]struct{}{
				"pull-secret-foo": {},
			},
			want: true,
		},
		{
			name:    "live populated, keep set empty",
			live:    []corev1.LocalObjectReference{{Name: "ims-foo.111"}},
			keepSet: map[string]struct{}{},
			want:    true,
		},
		{
			name:    "empty live, keep set populated",
			live:    []corev1.LocalObjectReference{},
			keepSet: map[string]struct{}{"pull-secret-foo": {}},
			want:    true,
		},
		{
			name: "user override only, no leaked entries",
			live: []corev1.LocalObjectReference{{Name: "my-custom-secret"}},
			keepSet: map[string]struct{}{
				"my-custom-secret": {},
			},
			want: false,
		},
		{
			name: "user override with leaked dokku-managed entries",
			live: []corev1.LocalObjectReference{
				{Name: "ims-foo.111"},
				{Name: "my-custom-secret"},
			},
			keepSet: map[string]struct{}{
				"my-custom-secret": {},
			},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := needsImagePullSecretsPrune(tc.live, tc.keepSet)
			if got != tc.want {
				t.Errorf("needsImagePullSecretsPrune() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInitializeInstallerArgs(t *testing.T) {
	cases := []struct {
		name       string
		input      InitializeInstallerArgsInput
		wantPairs  [][2]string
		wantAbsent []string
	}{
		{
			name: "no kubelet args",
			input: InitializeInstallerArgsInput{
				IngressClass: "traefik",
				NodeName:     "ip-10-0-0-1-abc",
			},
			wantAbsent: []string{"--kubelet-arg", "--node-taint"},
		},
		{
			name: "single kubelet arg",
			input: InitializeInstallerArgsInput{
				IngressClass: "traefik",
				KubeletArgs:  []string{"allowed-unsafe-sysctls=net.ipv4.tcp_rmem"},
				NodeName:     "ip-10-0-0-1-abc",
			},
			wantPairs: [][2]string{
				{"--kubelet-arg", "allowed-unsafe-sysctls=net.ipv4.tcp_rmem"},
			},
		},
		{
			name: "multiple kubelet args each get their own flag",
			input: InitializeInstallerArgsInput{
				IngressClass: "traefik",
				KubeletArgs:  []string{"allowed-unsafe-sysctls=net.ipv4.tcp_rmem", "max-pods=150"},
				NodeName:     "ip-10-0-0-1-abc",
			},
			wantPairs: [][2]string{
				{"--kubelet-arg", "allowed-unsafe-sysctls=net.ipv4.tcp_rmem"},
				{"--kubelet-arg", "max-pods=150"},
			},
		},
		{
			name: "kubelet args coexist with taint scheduling",
			input: InitializeInstallerArgsInput{
				IngressClass:    "nginx",
				KubeletArgs:     []string{"max-pods=150"},
				NodeName:        "ip-10-0-0-1-abc",
				TaintScheduling: true,
			},
			wantPairs: [][2]string{
				{"--node-taint", "CriticalAddonsOnly=true:NoSchedule"},
				{"--kubelet-arg", "max-pods=150"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := initializeInstallerArgs(tc.input)

			for _, pair := range tc.wantPairs {
				if !containsArgPair(got, pair[0], pair[1]) {
					t.Errorf("initializeInstallerArgs() missing %q %q, got %v", pair[0], pair[1], got)
				}
			}

			for _, absent := range tc.wantAbsent {
				for _, arg := range got {
					if arg == absent {
						t.Errorf("initializeInstallerArgs() unexpectedly contains %q, got %v", absent, got)
					}
				}
			}
		})
	}
}

func countArgPair(args []string, flag string, value string) int {
	count := 0
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag && args[i+1] == value {
			count++
		}
	}
	return count
}

// TestInitializeInstallerArgsKubeconfigMode pins that the kubeconfig of the
// Dokku server is readable by its group, and by no other user.
func TestInitializeInstallerArgsKubeconfigMode(t *testing.T) {
	args := initializeInstallerArgs(InitializeInstallerArgsInput{IngressClass: "traefik", NodeName: "n"})
	if !containsArgPair(args, "--write-kubeconfig-mode", "0640") {
		t.Errorf("missing --write-kubeconfig-mode 0640, got %v", args)
	}
}

func TestInstallerArgsForEveryNode(t *testing.T) {
	cases := map[string][]string{
		"initialize traefik": initializeInstallerArgs(InitializeInstallerArgsInput{IngressClass: "traefik", NodeName: "n"}),
		"initialize nginx":   initializeInstallerArgs(InitializeInstallerArgsInput{IngressClass: "nginx", NodeName: "n"}),
		"join server":        joinInstallerArgs(JoinInstallerArgsInput{Role: "server", NodeName: "n", ServerIP: "10.0.0.1"}),
		"join worker":        joinInstallerArgs(JoinInstallerArgsInput{Role: "worker", NodeName: "n", ServerIP: "10.0.0.1"}),
	}

	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			for _, component := range []string{"traefik", "local-storage"} {
				if got := countArgPair(args, "--disable", component); got != 1 {
					t.Errorf("--disable %s appears %d times, want 1, got %v", component, got, args)
				}
			}
			for _, arg := range args {
				if strings.HasPrefix(arg, "--token") {
					t.Errorf("unexpectedly contains %q, got %v", arg, args)
				}
			}
		})
	}
}

func TestInstallerArgsHelmControllerTolerations(t *testing.T) {
	const toleration = `job-tolerations-=[{"key":"CriticalAddonsOnly","operator":"Exists"}]`
	builders := map[string]func(version string, taint bool) []string{
		"initialize": func(version string, taint bool) []string {
			return initializeInstallerArgs(InitializeInstallerArgsInput{K3sVersion: version, NodeName: "n", TaintScheduling: taint})
		},
		"join server": func(version string, taint bool) []string {
			return joinInstallerArgs(JoinInstallerArgsInput{K3sVersion: version, NodeName: "n", Role: "server", ServerIP: "10.0.0.1", TaintScheduling: taint})
		},
		"join worker": func(version string, taint bool) []string {
			return joinInstallerArgs(JoinInstallerArgsInput{K3sVersion: version, NodeName: "n", Role: "worker", ServerIP: "10.0.0.1", TaintScheduling: taint})
		},
		"cluster:add server": func(version string, taint bool) []string {
			return shellWords(t, clusterAddInstallerArgs(JoinInstallerArgsInput{K3sVersion: version, NodeName: "n", Role: "server", ServerIP: "10.0.0.1", TaintScheduling: taint}))
		},
	}

	for name, build := range builders {
		for version, bundled := range map[string]bool{
			"v1.32.0+k3s1": false,
			"v1.36.8+k3s1": false,
			"v1.37.0+k3s1": true,
			"v1.37.4+k3s1": true,
			"v1.38.0+k3s1": true,
			"":             false,
		} {
			for _, taint := range []bool{true, false} {
				args := build(version, taint)
				want := 0
				if bundled && name != "join worker" {
					want = 1
				}
				if got := countArgPair(args, "--helm-controller-arg", toleration); got != want || slices.Contains(args, "--helm-controller-arg") != (want == 1) {
					t.Errorf("%s on %q with taint %t has the toleration %d times, want %d, got %v", name, version, taint, got, want, args)
				}
			}
		}
	}
}

// shellWords runs words through sh as one command line, as the remote shell
// runs an ssh command, and returns the arguments sh passes on
func shellWords(t *testing.T, words []string) []string {
	t.Helper()
	dir := t.TempDir()
	output, err := exec.Command("sh", "-c", "cd "+dir+" && printf '%s\\0' "+strings.Join(words, " ")).Output()
	if err != nil {
		t.Fatalf("sh failed: %v", err)
	}
	parts := strings.Split(string(output), "\x00")
	return parts[:len(parts)-1]
}

func TestShellQuote(t *testing.T) {
	values := []string{
		"plain",
		"",
		"eviction-hard=memory.available<200Mi",
		"a b",
		"it's",
		"'''",
		"$(touch pwned) `id` $HOME",
		"semi;colon|pipe&amp>out",
		`back\slash`,
		"new\nline",
	}
	for _, value := range values {
		got := shellWords(t, []string{shellQuote(value)})
		if len(got) != 1 || got[0] != value {
			t.Errorf("shellQuote(%q) is read by sh as %q", value, got)
		}
	}
}

func TestClusterAddInstallerArgs(t *testing.T) {
	input := JoinInstallerArgsInput{
		KubeletArgs: []string{"protect-kernel-defaults=true", "eviction-hard=memory.available<200Mi"},
		NodeName:    "ip-10-0-0-2-abcde",
		Role:        "worker",
		ServerIP:    "10.0.0.1",
	}
	want := joinInstallerArgs(input)
	got := shellWords(t, clusterAddInstallerArgs(input))
	if !reflect.DeepEqual(got, want) {
		t.Errorf("sh reads the installer arguments as %q, want %q", got, want)
	}
}

func TestJoinInstallerArgs(t *testing.T) {
	t.Run("server", func(t *testing.T) {
		args := joinInstallerArgs(JoinInstallerArgsInput{
			KubeletArgs:     []string{"max-pods=150"},
			NodeName:        "ip-10-0-0-2-abc",
			Role:            "server",
			ServerIP:        "10.0.0.1",
			TaintScheduling: true,
		})

		if args[0] != "server" {
			t.Errorf("first arg = %q, want server, got %v", args[0], args)
		}
		for _, pair := range [][2]string{
			{"--server", "https://10.0.0.1:6443"},
			{"--node-name", "ip-10-0-0-2-abc"},
			{"--write-kubeconfig-mode", "0600"},
			{"--node-taint", "CriticalAddonsOnly=true:NoSchedule"},
			{"--kubelet-arg", "max-pods=150"},
		} {
			if !containsArgPair(args, pair[0], pair[1]) {
				t.Errorf("missing %q %q, got %v", pair[0], pair[1], args)
			}
		}
		for _, absent := range []string{"--cluster-init", "--disable-apiserver"} {
			for _, arg := range args {
				if arg == absent {
					t.Errorf("unexpectedly contains %q, got %v", absent, args)
				}
			}
		}
	})

	t.Run("worker", func(t *testing.T) {
		args := joinInstallerArgs(JoinInstallerArgsInput{
			NodeName: "ip-10-0-0-3-abc",
			Role:     "worker",
			ServerIP: "10.0.0.1",
		})

		if args[0] == "server" {
			t.Errorf("worker args start with server: %v", args)
		}
		for _, flag := range []string{"--disable-etcd", "--disable-apiserver", "--disable-controller-manager", "--disable-scheduler"} {
			found := false
			for _, arg := range args {
				if arg == flag {
					found = true
				}
			}
			if !found {
				t.Errorf("missing %q, got %v", flag, args)
			}
		}
		for _, absent := range []string{"--write-kubeconfig-mode", "--node-taint"} {
			for _, arg := range args {
				if arg == absent {
					t.Errorf("unexpectedly contains %q, got %v", absent, args)
				}
			}
		}
	})
}

func TestKubernetesNodeToNodeRoles(t *testing.T) {
	node := corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name: "worker-0",
			Labels: map[string]string{
				"node-role.kubernetes.io/worker": "worker",
				"node-role.kubernetes.io/etcd":   "",
				NodeProfileLabel:                 "edge",
			},
			Annotations: map[string]string{
				InsecureAllowUnknownHostsAnnotation: "false",
			},
		},
	}

	got := kubernetesNodeToNode(node)
	if !reflect.DeepEqual(got.Roles, []string{"worker"}) {
		t.Errorf("Roles = %v, want [worker]", got.Roles)
	}
	if got.Labels[NodeProfileLabel] != "edge" {
		t.Errorf("Labels not carried over: %v", got.Labels)
	}
	if got.Annotations[InsecureAllowUnknownHostsAnnotation] != "false" {
		t.Errorf("Annotations not carried over: %v", got.Annotations)
	}
}

func TestResolveAllowUnknownHosts(t *testing.T) {
	setupReportTest(t)
	strict, err := json.Marshal(NodeProfile{Name: "strict", AllowUknownHosts: false})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	if err := common.PropertyWrite("scheduler-k3s", "--global", "node-profile-strict.json", string(strict)); err != nil {
		t.Fatalf("PropertyWrite: %v", err)
	}

	cases := []struct {
		name string
		flag bool
		node Node
		want bool
	}{
		{
			name: "flag wins over a false annotation",
			flag: true,
			node: Node{Annotations: map[string]string{InsecureAllowUnknownHostsAnnotation: "false"}},
			want: true,
		},
		{
			name: "annotation false",
			node: Node{Annotations: map[string]string{InsecureAllowUnknownHostsAnnotation: "false"}, Labels: map[string]string{NodeProfileLabel: "relaxed"}},
			want: false,
		},
		{
			name: "annotation true",
			node: Node{Annotations: map[string]string{InsecureAllowUnknownHostsAnnotation: "true"}, Labels: map[string]string{NodeProfileLabel: "strict"}},
			want: true,
		},
		{
			name: "node added before the annotation existed ignores its profile setting",
			node: Node{Labels: map[string]string{NodeProfileLabel: "strict"}},
			want: true,
		},
		{
			name: "node added before the annotation existed",
			node: Node{},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := resolveAllowUnknownHosts(tc.flag, tc.node); got != tc.want {
				t.Errorf("resolveAllowUnknownHosts() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestWaitForNodeToExist(t *testing.T) {
	t.Run("list errors are retried until the node appears", func(t *testing.T) {
		client := fake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "node-a"}})
		failures := 2
		client.PrependReactor("list", "nodes", func(action k8stesting.Action) (bool, runtime.Object, error) {
			if failures > 0 {
				failures--
				return true, nil, errors.New("connection refused")
			}
			return false, nil, nil
		})

		nodes, err := waitForNodeToExist(context.Background(), WaitForNodeToExistInput{
			Clientset:     KubernetesClient{Client: client},
			NodeName:      "node-a",
			RetryCount:    5,
			RetryInterval: time.Millisecond,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(nodes) != 1 || nodes[0].Name != "node-a" {
			t.Fatalf("expected node-a, got %v", nodes)
		}
	})

	t.Run("a persistent list error is returned", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		client.PrependReactor("list", "nodes", func(action k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errors.New("connection refused")
		})

		_, err := waitForNodeToExist(context.Background(), WaitForNodeToExistInput{
			Clientset:     KubernetesClient{Client: client},
			NodeName:      "node-a",
			RetryCount:    3,
			RetryInterval: time.Millisecond,
		})
		if err == nil || !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("expected the list error, got %v", err)
		}
	})

	t.Run("a cancelled context stops the wait", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := waitForNodeToExist(ctx, WaitForNodeToExistInput{
			Clientset:     KubernetesClient{Client: client},
			NodeName:      "node-a",
			RetryCount:    1000,
			RetryInterval: time.Hour,
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})
}

func containsArgPair(args []string, flag string, value string) bool {
	for i := 0; i < len(args)-1; i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}

func TestNodeLabels(t *testing.T) {
	cases := []struct {
		name        string
		role        string
		profileName string
		wantKey     string
		wantValue   string
		wantProfile bool
	}{
		{
			name:        "server without a profile",
			role:        "server",
			profileName: "",
			wantKey:     "svccontroller.k3s.cattle.io/enablelb",
			wantValue:   "true",
			wantProfile: false,
		},
		{
			name:        "worker without a profile",
			role:        "worker",
			profileName: "",
			wantKey:     "node-role.kubernetes.io/worker",
			wantValue:   "worker",
			wantProfile: false,
		},
		{
			name:        "worker with a profile",
			role:        "worker",
			profileName: "edge-workers",
			wantKey:     "node-role.kubernetes.io/worker",
			wantValue:   "worker",
			wantProfile: true,
		},
		{
			name:        "server with a profile",
			role:        "server",
			profileName: "control-plane",
			wantKey:     "svccontroller.k3s.cattle.io/enablelb",
			wantValue:   "true",
			wantProfile: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := nodeLabels(tc.role, tc.profileName)

			if got[tc.wantKey] != tc.wantValue {
				t.Errorf("nodeLabels() role label = %q, want %q", got[tc.wantKey], tc.wantValue)
			}

			profile, ok := got[NodeProfileLabel]
			if ok != tc.wantProfile {
				t.Errorf("nodeLabels() has %s = %v, want %v", NodeProfileLabel, ok, tc.wantProfile)
			}
			if tc.wantProfile && profile != tc.profileName {
				t.Errorf("nodeLabels() %s = %q, want %q", NodeProfileLabel, profile, tc.profileName)
			}
		})
	}
}

func TestNodeLabelsDoesNotMutatePackageLabels(t *testing.T) {
	serverBefore := len(ServerLabels)
	workerBefore := len(WorkerLabels)

	nodeLabels("server", "control-plane")
	nodeLabels("worker", "edge-workers")

	if len(ServerLabels) != serverBefore {
		t.Errorf("nodeLabels() mutated ServerLabels: len = %d, want %d", len(ServerLabels), serverBefore)
	}
	if len(WorkerLabels) != workerBefore {
		t.Errorf("nodeLabels() mutated WorkerLabels: len = %d, want %d", len(WorkerLabels), workerBefore)
	}
}

func TestIsNamespacedSysctl(t *testing.T) {
	cases := []struct {
		name string
		want bool
	}{
		{name: "net.core.somaxconn", want: true},
		{name: "net.ipv4.tcp_rmem", want: true},
		{name: "kernel.shm_rmid_forced", want: true},
		{name: "kernel.shmmax", want: true},
		{name: "kernel.msgmax", want: true},
		{name: "kernel.sem", want: true},
		{name: "fs.mqueue.msg_max", want: true},
		{name: "vm.max_map_count", want: false},
		{name: "vm.swappiness", want: false},
		{name: "kernel.pid_max", want: false},
		{name: "kernel.semaphore", want: false},
		{name: "fs.file-max", want: false},
		{name: "", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isNamespacedSysctl(tc.name); got != tc.want {
				t.Errorf("isNamespacedSysctl(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestParseSysctls(t *testing.T) {
	cases := []struct {
		name    string
		values  []string
		want    []Sysctl
		wantErr bool
	}{
		{
			name:   "empty input",
			values: []string{},
			want:   []Sysctl{},
		},
		{
			name:   "single namespaced sysctl",
			values: []string{"net.core.somaxconn=1024"},
			want:   []Sysctl{{Name: "net.core.somaxconn", Value: "1024"}},
		},
		{
			name:   "sorted by name regardless of input order",
			values: []string{"net.core.somaxconn=1024", "kernel.sem=250", "fs.mqueue.msg_max=20"},
			want: []Sysctl{
				{Name: "fs.mqueue.msg_max", Value: "20"},
				{Name: "kernel.sem", Value: "250"},
				{Name: "net.core.somaxconn", Value: "1024"},
			},
		},
		{
			name:   "last value of a repeated sysctl is used",
			values: []string{"kernel.sem=250", "kernel.sem=500"},
			want:   []Sysctl{{Name: "kernel.sem", Value: "500"}},
		},
		{
			name:   "value containing an equals sign is preserved",
			values: []string{"net.ipv4.tcp_rmem=4096 87380 6291456"},
			want:   []Sysctl{{Name: "net.ipv4.tcp_rmem", Value: "4096 87380 6291456"}},
		},
		{
			name:    "non-namespaced sysctl is rejected",
			values:  []string{"vm.max_map_count=262144"},
			wantErr: true,
		},
		{
			name:    "missing equals sign is rejected",
			values:  []string{"net.core.somaxconn"},
			wantErr: true,
		},
		{
			name:    "empty name is rejected",
			values:  []string{"=1024"},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseSysctls(tc.values)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseSysctls(%v) expected an error, got %v", tc.values, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseSysctls(%v) unexpected error: %v", tc.values, err)
			}

			if len(got) != len(tc.want) {
				t.Fatalf("parseSysctls(%v) = %v, want %v", tc.values, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("parseSysctls(%v)[%d] = %v, want %v", tc.values, i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestNormalizeCertIssuerKind(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		want    string
		wantErr bool
	}{
		{name: "empty is left unset", value: "", want: ""},
		{name: "canonical issuer", value: "Issuer", want: CertIssuerKindIssuer},
		{name: "canonical cluster issuer", value: "ClusterIssuer", want: CertIssuerKindClusterIssuer},
		{name: "lowercase issuer is canonicalized", value: "issuer", want: CertIssuerKindIssuer},
		{name: "lowercase cluster issuer is canonicalized", value: "clusterissuer", want: CertIssuerKindClusterIssuer},
		{name: "uppercase issuer is canonicalized", value: "ISSUER", want: CertIssuerKindIssuer},
		{name: "unknown kind", value: "Certificate", wantErr: true},
		{name: "typo", value: "ClusterIssue", wantErr: true},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := normalizeCertIssuerKind(tc.value)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("normalizeCertIssuerKind(%q) expected an error, got %q", tc.value, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeCertIssuerKind(%q) unexpected error: %v", tc.value, err)
			}
			if got != tc.want {
				t.Errorf("normalizeCertIssuerKind(%q) = %q, want %q", tc.value, got, tc.want)
			}
		})
	}
}

func TestValidateCertIssuerName(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "empty unsets the property", value: ""},
		{name: "reserved disabled value", value: CertIssuerNameDisabled},
		{name: "simple name", value: "acme-dns"},
		{name: "dotted name", value: "my.issuer.example"},
		{name: "underscores are not legal kubernetes names", value: "my_own_issuer_name", wantErr: true},
		{name: "uppercase is not a legal kubernetes name", value: "AcmeDNS", wantErr: true},
		{name: "leading dash", value: "-acme-dns", wantErr: true},
		{name: "trailing dash", value: "acme-dns-", wantErr: true},
		{name: "too long", value: strings.Repeat("a", 254), wantErr: true},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := validateCertIssuerName(tc.value)
			if tc.wantErr && err == nil {
				t.Fatalf("validateCertIssuerName(%q) expected an error", tc.value)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("validateCertIssuerName(%q) unexpected error: %v", tc.value, err)
			}
		})
	}
}

func TestGetHelmChart(t *testing.T) {
	for _, chart := range HelmCharts {
		got, err := getHelmChart(chart.ReleaseName)
		if err != nil {
			t.Fatalf("getHelmChart(%q) unexpected error: %v", chart.ReleaseName, err)
		}
		if got.ReleaseName != chart.ReleaseName {
			t.Fatalf("getHelmChart(%q) returned chart %q", chart.ReleaseName, got.ReleaseName)
		}
	}

	for _, name := range []string{"", "not-a-chart", "Traefik"} {
		_, err := getHelmChart(name)
		if err == nil {
			t.Fatalf("getHelmChart(%q) expected an error", name)
		}
		if !strings.HasPrefix(err.Error(), fmt.Sprintf("Invalid chart name %q, valid charts: ", name)) {
			t.Fatalf("getHelmChart(%q) unexpected error: %v", name, err)
		}

		listed := strings.Split(strings.SplitN(err.Error(), "valid charts: ", 2)[1], ", ")
		if len(listed) != len(HelmCharts) {
			t.Fatalf("getHelmChart(%q) listed %d charts, want %d", name, len(listed), len(HelmCharts))
		}
		for i := 1; i < len(listed); i++ {
			if listed[i-1] > listed[i] {
				t.Fatalf("getHelmChart(%q) listed charts out of order: %v", name, listed)
			}
		}
	}
}

func TestValidateLetsencryptServer(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "empty unsets the property", value: ""},
		{name: "prod", value: "prod"},
		{name: "production", value: "production"},
		{name: "stag", value: "stag"},
		{name: "staging", value: "staging"},
		{name: "disabled", value: LetsencryptServerDisabled},
		{name: "typo", value: "prodd", wantErr: true},
		{name: "issuer name is not a server", value: "my-own-issuer", wantErr: true},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := validateLetsencryptServer(tc.value)
			if tc.wantErr && err == nil {
				t.Fatalf("validateLetsencryptServer(%q) expected an error", tc.value)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("validateLetsencryptServer(%q) unexpected error: %v", tc.value, err)
			}
		})
	}
}

func TestDomainSlug(t *testing.T) {
	cases := []struct {
		name   string
		domain string
		want   string
	}{
		{name: "plain domain", domain: "example.com", want: "example-com"},
		{name: "wildcard domain keeps a distinct slug", domain: "*.example.com", want: "wildcard-example-com"},
		{name: "subdomain", domain: "app.example.com", want: "app-example-com"},
		{name: "wildcard subdomain", domain: "*.app.example.com", want: "wildcard-app-example-com"},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := domainSlug(tc.domain); got != tc.want {
				t.Errorf("domainSlug(%q) = %q, want %q", tc.domain, got, tc.want)
			}
		})
	}
}

func TestParseMemoryQuantity(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "unitless value defaults to megabytes", input: "512", want: "512Mi"},
		{name: "lowercase megabytes are not millibytes", input: "256m", want: "256Mi"},
		{name: "uppercase gigabytes are binary", input: "1G", want: "1Gi"},
		{name: "lowercase gigabytes", input: "1g", want: "1Gi"},
		{name: "kubernetes binary unit", input: "1Gi", want: "1Gi"},
		{name: "two letter unit", input: "512MB", want: "512Mi"},
		{name: "decimal value", input: "1.5g", want: "1536Mi"},
		{name: "bytes", input: "100b", want: "100"},
		{name: "zero", input: "0Mi", want: "0"},
		{name: "invalid unit", input: "1x", wantErr: true},
		{name: "kubernetes exponent", input: "1e9", wantErr: true},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseMemoryQuantity(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseMemoryQuantity(%q) = %q, want error", tc.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseMemoryQuantity(%q) unexpected error: %v", tc.input, err)
			}
			if got != tc.want {
				t.Errorf("parseMemoryQuantity(%q) = %q, want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestDomainSlugDistinguishesWildcardFromApex(t *testing.T) {
	// A kubernetes wildcard host matches exactly one label, so *.example.com does not
	// cover example.com and both are commonly added to the same app. The generated
	// ingress name is derived from this slug, so a collision would render two objects
	// with the same name and fail the helm install.
	if domainSlug("*.example.com") == domainSlug("example.com") {
		t.Fatalf("domainSlug collides for *.example.com and example.com: %q", domainSlug("example.com"))
	}
}

func TestResolveAppTLSConfig(t *testing.T) {
	cases := []struct {
		name               string
		appProperties      map[string]string
		globalProperties   map[string]string
		importedCertExists bool
		want               AppTLSConfig
		wantErr            bool
	}{
		{
			name: "defaults to the shared production ClusterIssuer once a global email is set",
			globalProperties: map[string]string{
				"letsencrypt-email-prod": "ops@dokku.me",
			},
			want: AppTLSConfig{
				Enabled:    true,
				IssuerKind: CertIssuerKindClusterIssuer,
				IssuerName: "letsencrypt-prod",
			},
		},
		{
			name: "no letsencrypt email leaves tls disabled",
			want: AppTLSConfig{
				IssuerKind: CertIssuerKindClusterIssuer,
				IssuerName: "letsencrypt-prod",
			},
		},
		{
			name: "an app level email renders a namespaced Issuer",
			appProperties: map[string]string{
				"letsencrypt-server":     "staging",
				"letsencrypt-email-stag": "app@dokku.me",
			},
			want: AppTLSConfig{
				Enabled:    true,
				IssuerKind: CertIssuerKindIssuer,
				IssuerName: "myapp-letsencrypt-stag",
				Issuer: AppIssuer{
					Email:        "app@dokku.me",
					Enabled:      true,
					Gateway:      true,
					IngressClass: DefaultIngressClass,
					Name:         "myapp-letsencrypt-stag",
					Server:       LetsencryptServerStag,
				},
			},
		},
		{
			name:               "an imported certificate wins over a custom issuer",
			importedCertExists: true,
			appProperties: map[string]string{
				"cert-issuer-name": "acme-dns",
			},
			want: AppTLSConfig{
				Enabled:         true,
				UseImportedCert: true,
			},
		},
		{
			name: "letsencrypt-server false disables a globally configured custom issuer",
			appProperties: map[string]string{
				"letsencrypt-server": LetsencryptServerDisabled,
			},
			globalProperties: map[string]string{
				"cert-issuer-name": "acme-dns",
			},
			want: AppTLSConfig{},
		},
		{
			name: "a custom issuer enables tls with no letsencrypt email anywhere",
			appProperties: map[string]string{
				"cert-issuer-name": "acme-dns",
			},
			want: AppTLSConfig{
				Enabled:          true,
				IssuerKind:       CertIssuerKindClusterIssuer,
				IssuerName:       "acme-dns",
				UsesCustomIssuer: true,
			},
		},
		{
			name: "a namespaced custom issuer renders no Dokku managed issuer",
			appProperties: map[string]string{
				"cert-issuer-name": "acme-dns",
				"cert-issuer-kind": CertIssuerKindIssuer,
			},
			want: AppTLSConfig{
				Enabled:          true,
				IssuerKind:       CertIssuerKindIssuer,
				IssuerName:       "acme-dns",
				UsesCustomIssuer: true,
			},
		},
		{
			name: "a custom issuer beats a fully configured letsencrypt setup",
			appProperties: map[string]string{
				"cert-issuer-name":       "acme-dns",
				"letsencrypt-email-prod": "app@dokku.me",
			},
			want: AppTLSConfig{
				Enabled:          true,
				IssuerKind:       CertIssuerKindClusterIssuer,
				IssuerName:       "acme-dns",
				UsesCustomIssuer: true,
			},
		},
		{
			name: "an app level custom issuer overrides the global one",
			appProperties: map[string]string{
				"cert-issuer-name": "app-issuer",
			},
			globalProperties: map[string]string{
				"cert-issuer-name": "global-issuer",
			},
			want: AppTLSConfig{
				Enabled:          true,
				IssuerKind:       CertIssuerKindClusterIssuer,
				IssuerName:       "app-issuer",
				UsesCustomIssuer: true,
			},
		},
		{
			name: "the reserved disabled value falls back to letsencrypt",
			appProperties: map[string]string{
				"cert-issuer-name": CertIssuerNameDisabled,
			},
			globalProperties: map[string]string{
				"cert-issuer-name":       "global-issuer",
				"letsencrypt-email-prod": "ops@dokku.me",
			},
			want: AppTLSConfig{
				Enabled:    true,
				IssuerKind: CertIssuerKindClusterIssuer,
				IssuerName: "letsencrypt-prod",
			},
		},
		{
			name: "an invalid letsencrypt server still errors",
			appProperties: map[string]string{
				"letsencrypt-server": "prodd",
			},
			wantErr: true,
		},
		{
			name: "an invalid stored cert issuer kind errors",
			appProperties: map[string]string{
				"cert-issuer-name": "acme-dns",
				"cert-issuer-kind": "Certificate",
			},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			setupReportTest(t, "myapp")
			for key, value := range tc.appProperties {
				if err := common.PropertyWrite("scheduler-k3s", "myapp", key, value); err != nil {
					t.Fatalf("PropertyWrite(%q): %v", key, err)
				}
			}
			for key, value := range tc.globalProperties {
				if err := common.PropertyWrite("scheduler-k3s", "--global", key, value); err != nil {
					t.Fatalf("PropertyWrite(--global, %q): %v", key, err)
				}
			}

			got, err := resolveAppTLSConfig(ResolveAppTLSConfigInput{
				AppName:            "myapp",
				ImportedCertExists: tc.importedCertExists,
			})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("resolveAppTLSConfig() expected an error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveAppTLSConfig() unexpected error: %v", err)
			}

			if got != tc.want {
				t.Errorf("resolveAppTLSConfig() = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestAttachExitError(t *testing.T) {
	plainErr := errors.New("boom")
	codedErr := utilexec.CodeExitError{
		Err:  fmt.Errorf("command terminated with exit code 3"),
		Code: 3,
	}

	if err := attachExitError(nil); err != nil {
		t.Errorf("attachExitError(nil) = %v, want nil", err)
	}

	if err := attachExitError(plainErr); err != plainErr {
		t.Errorf("attachExitError(plain error) = %v, want the original error", err)
	}

	err := attachExitError(codedErr)
	if err == nil {
		t.Fatal("attachExitError(CodeExitError) = nil, want ExitCodeError")
	}
	exitErr, ok := err.(*ExitCodeError)
	if !ok {
		t.Fatalf("attachExitError(CodeExitError) returned %T, want *ExitCodeError", err)
	}
	if exitErr.Code != 3 {
		t.Errorf("Code = %d, want 3", exitErr.Code)
	}
	if err.Error() != "command terminated with exit code 3" {
		t.Errorf("Error() = %q, want %q", err.Error(), "command terminated with exit code 3")
	}

	zeroCodeErr := utilexec.CodeExitError{
		Err:  fmt.Errorf("command terminated with exit code 0"),
		Code: 0,
	}
	if err := attachExitError(zeroCodeErr); err != zeroCodeErr {
		t.Errorf("attachExitError(zero code error) = %v, want the original error", err)
	}
}

func TestChartInstallDecision(t *testing.T) {
	traefik := HelmChart{ChartPath: "traefik", ReleaseName: "traefik", Version: "26.0.0", KubeVersion: ">=1.16.0-0"}
	ingressNginx := HelmChart{ChartPath: "ingress-nginx", ReleaseName: "ingress-nginx", Version: "4.15.1"}
	installed := Release{Name: "traefik", Version: "26.0.0"}
	pinned := ChartTarget{ClusterVersion: "v1.36.7+k3s1", KubeVersion: ">=1.16.0-0", Version: "26.0.0"}
	incompatible := ChartTarget{ClusterVersion: "v1.15.0", LowestKubeVersion: ">=1.16.0-0"}

	cases := []struct {
		name        string
		input       ChartInstallDecisionInput
		wantInstall bool
		wantReason  string
		wantErr     string
		wantVersion string
		wantWarning bool
	}{
		{
			name: "a disabled chart is skipped even when forced",
			input: ChartInstallDecisionInput{
				Chart:           traefik,
				Disabled:        true,
				ForceChartNames: []string{"traefik"},
				ForceInstall:    true,
				IngressClass:    "traefik",
				Target:          pinned,
			},
			wantInstall: false,
			wantReason:  "Skipping chart: disabled",
		},
		{
			name: "traefik is skipped when the ingress class is nginx",
			input: ChartInstallDecisionInput{
				Chart:        traefik,
				ForceInstall: true,
				IngressClass: "nginx",
				Target:       pinned,
			},
			wantInstall: false,
			wantReason:  "Skipping chart due to ingress-class mismatch",
		},
		{
			name: "ingress-nginx is skipped when the ingress class is traefik",
			input: ChartInstallDecisionInput{
				Chart:        ingressNginx,
				ForceInstall: true,
				IngressClass: "traefik",
			},
			wantInstall: false,
			wantReason:  "Skipping chart due to ingress-class mismatch",
		},
		{
			name: "an installed chart with no compatible version is left alone",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				IngressClass:      "traefik",
				InstalledRevision: Release{Name: "traefik", Version: "25.0.0"},
				Target:            incompatible,
			},
			wantInstall: false,
			wantReason:  "Skipping chart: no version is compatible with Kubernetes v1.15.0, leaving installed 25.0.0",
			wantWarning: true,
		},
		{
			name: "a missing chart with no compatible version is an error",
			input: ChartInstallDecisionInput{
				Chart:        traefik,
				IngressClass: "traefik",
				Target:       incompatible,
			},
			wantInstall: false,
			wantErr:     "Chart traefik requires Kubernetes >=1.16.0-0, but the cluster runs v1.15.0",
		},
		{
			name: "a forced chart with no compatible version is an error",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				ForceChartNames:   []string{"traefik"},
				IngressClass:      "traefik",
				InstalledRevision: Release{Name: "traefik", Version: "25.0.0"},
				Target:            incompatible,
			},
			wantInstall: false,
			wantErr:     "Chart traefik requires Kubernetes >=1.16.0-0",
		},
		{
			name: "force installs an up to date chart",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				ForceInstall:      true,
				IngressClass:      "traefik",
				InstalledRevision: installed,
				Target:            pinned,
			},
			wantInstall: true,
			wantReason:  "Force installing chart at 26.0.0",
		},
		{
			name: "force reinstalls a release ahead of the target at its version when it supports the cluster",
			input: ChartInstallDecisionInput{
				Chart:                         traefik,
				ForceInstall:                  true,
				IngressClass:                  "traefik",
				InstalledKubeVersion:          ">=1.22.0-0",
				InstalledKubeVersionSatisfied: true,
				InstalledRevision:             Release{Name: "traefik", Version: "41.6.0"},
				Target:                        pinned,
			},
			wantInstall: true,
			wantReason:  "Force reinstalling chart at installed version 41.6.0, which is newer than target 26.0.0",
			wantVersion: "41.6.0",
		},
		{
			name: "force refuses a release ahead of the target that does not support the cluster",
			input: ChartInstallDecisionInput{
				Chart:                traefik,
				ForceChartNames:      []string{"traefik"},
				IngressClass:         "traefik",
				InstalledKubeVersion: ">=1.40.0-0",
				InstalledRevision:    Release{Name: "traefik", Version: "41.6.0"},
				Target:               pinned,
			},
			wantInstall: false,
			wantErr:     "Chart traefik is installed at 41.6.0, which requires Kubernetes >=1.40.0-0, but the cluster runs v1.36.7+k3s1. Run 'dokku scheduler-k3s:upgrade' to upgrade k3s on every node, or pass --allow-downgrade to install 26.0.0",
		},
		{
			name: "force refusal on an external cluster names generic Kubernetes upgrades",
			input: ChartInstallDecisionInput{
				Chart:                traefik,
				ExternalCluster:      true,
				ForceChartNames:      []string{"traefik"},
				IngressClass:         "traefik",
				InstalledKubeVersion: ">=1.40.0-0",
				InstalledRevision:    Release{Name: "traefik", Version: "41.6.0"},
				Target:               pinned,
			},
			wantInstall: false,
			wantErr:     "Chart traefik is installed at 41.6.0, which requires Kubernetes >=1.40.0-0, but the cluster runs v1.36.7+k3s1. Upgrade Kubernetes on every node, or pass --allow-downgrade to install 26.0.0",
		},
		{
			name: "force with allow downgrade moves a release ahead of the target down",
			input: ChartInstallDecisionInput{
				AllowDowngrade:    true,
				Chart:             traefik,
				ForceInstall:      true,
				IngressClass:      "traefik",
				InstalledRevision: Release{Name: "traefik", Version: "41.6.0"},
				Target:            pinned,
			},
			wantInstall: true,
			wantReason:  "Force downgrading chart from 41.6.0 to 26.0.0",
		},
		{
			name: "a release whose newest revision failed is reinstalled at the target",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				IngressClass:      "traefik",
				InstalledRevision: installed,
				LatestFailed:      true,
				Target:            pinned,
			},
			wantInstall: true,
			wantReason:  "Reinstalling chart at 26.0.0 after a failed helm operation",
		},
		{
			name: "a chart named in the force list is installed",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				ForceChartNames:   []string{"traefik"},
				IngressClass:      "traefik",
				InstalledRevision: installed,
				Target:            pinned,
			},
			wantInstall: true,
			wantReason:  "Force installing chart at 26.0.0 due to flag",
		},
		{
			name: "a chart named for another release is left alone",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				ForceChartNames:   []string{"vector"},
				IngressClass:      "traefik",
				InstalledRevision: installed,
				Target:            pinned,
			},
			wantInstall: false,
			wantReason:  "Skipping chart: already installed",
		},
		{
			name: "a missing release is installed",
			input: ChartInstallDecisionInput{
				Chart:        traefik,
				IngressClass: "traefik",
				Target:       pinned,
			},
			wantInstall: true,
			wantReason:  "Installing missing chart at 26.0.0",
		},
		{
			name: "a release behind the target is upgraded",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				IngressClass:      "traefik",
				InstalledRevision: Release{Name: "traefik", Version: "25.0.0"},
				Target:            pinned,
			},
			wantInstall: true,
			wantReason:  "Installing chart due to version mismatch: 25.0.0 != 26.0.0",
		},
		{
			name: "a release ahead of the target is not downgraded",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				IngressClass:      "traefik",
				InstalledRevision: Release{Name: "traefik", Version: "41.6.0"},
				Target:            pinned,
			},
			wantInstall: false,
			wantReason:  "Skipping chart: installed version 41.6.0 is newer than target 26.0.0",
		},
		{
			name: "the comparison uses the chart version, not the app version",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				IngressClass:      "traefik",
				InstalledRevision: Release{Name: "traefik", AppVersion: "v3.0.0", Version: "25.0.0"},
				Target:            pinned,
			},
			wantInstall: true,
			wantReason:  "Installing chart due to version mismatch: 25.0.0 != 26.0.0",
		},
		{
			name: "a leading v does not count as a version mismatch",
			input: ChartInstallDecisionInput{
				Chart:             HelmChart{ChartPath: "cert-manager", ReleaseName: "cert-manager", Version: "v1.13.3"},
				InstalledRevision: Release{Name: "cert-manager", Version: "1.13.3"},
				Target:            ChartTarget{ClusterVersion: "v1.36.7", Version: "v1.13.3"},
			},
			wantInstall: false,
			wantReason:  "Skipping chart: already installed",
		},
		{
			name: "a release capped below the pin is upgraded to the cap",
			input: ChartInstallDecisionInput{
				Chart:             HelmChart{ChartPath: "keda", ReleaseName: "keda", Version: "2.21.1"},
				InstalledRevision: Release{Name: "keda", Version: "2.16.1"},
				Target:            ChartTarget{ClusterVersion: "v1.30.4", Version: "2.17.3"},
			},
			wantInstall: true,
			wantReason:  "Installing chart due to version mismatch: 2.16.1 != 2.17.3",
		},
		{
			name: "a release at the target is skipped",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				IngressClass:      "traefik",
				InstalledRevision: installed,
				Target:            pinned,
			},
			wantInstall: false,
			wantReason:  "Skipping chart: already installed",
		},
		{
			name: "a release with an unknown chart version is refused",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				IngressClass:      "traefik",
				InstalledRevision: Release{Name: "traefik", Namespace: "traefik", Version: ""},
				Target:            pinned,
			},
			wantInstall: false,
			wantErr:     "Chart traefik is deployed as release traefik in namespace traefik, but its installed chart version is unknown",
		},
		{
			name: "a release with an unknown chart version is refused when every chart is forced",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				ForceInstall:      true,
				IngressClass:      "traefik",
				InstalledRevision: Release{Name: "traefik", Namespace: "traefik", Version: ""},
				Target:            pinned,
			},
			wantInstall: false,
			wantErr:     "Passing --force or --charts does not get past this",
		},
		{
			name: "a release with an unknown chart version is refused when named with --charts",
			input: ChartInstallDecisionInput{
				AllowDowngrade:    true,
				Chart:             traefik,
				ForceChartNames:   []string{"traefik"},
				IngressClass:      "traefik",
				InstalledRevision: Release{Name: "traefik", Namespace: "traefik", Version: ""},
				Target:            pinned,
			},
			wantInstall: false,
			wantErr:     "helm -n traefik rollback traefik <revision>",
		},
		{
			name: "a disabled release with an unknown chart version is skipped",
			input: ChartInstallDecisionInput{
				Chart:             traefik,
				Disabled:          true,
				IngressClass:      "traefik",
				InstalledRevision: Release{Name: "traefik", Namespace: "traefik", Version: ""},
				Target:            pinned,
			},
			wantInstall: false,
			wantReason:  "Skipping chart: disabled",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := chartInstallDecision(tc.input)
			if got.Install != tc.wantInstall {
				t.Errorf("Install = %t, want %t", got.Install, tc.wantInstall)
			}
			if tc.wantErr != "" {
				if got.Err == nil || !strings.Contains(got.Err.Error(), tc.wantErr) {
					t.Errorf("Err = %v, want it to contain %q", got.Err, tc.wantErr)
				}
				return
			}
			if got.Err != nil {
				t.Errorf("unexpected Err: %v", got.Err)
			}
			if got.Reason != tc.wantReason {
				t.Errorf("Reason = %q, want %q", got.Reason, tc.wantReason)
			}
			if got.Warning != tc.wantWarning {
				t.Errorf("Warning = %t, want %t", got.Warning, tc.wantWarning)
			}
			if got.Version != tc.wantVersion {
				t.Errorf("Version = %q, want %q", got.Version, tc.wantVersion)
			}
		})
	}
}

func TestParseOverrideKey(t *testing.T) {
	cases := []struct {
		key     string
		want    []overridePathElement
		wantErr bool
	}{
		{key: "a", want: []overridePathElement{{Key: "a"}}},
		{key: "a.b.c", want: []overridePathElement{{Key: "a"}, {Key: "b"}, {Key: "c"}}},
		{
			key:  `podAnnotations.example\.com/key`,
			want: []overridePathElement{{Key: "podAnnotations"}, {Key: "example.com/key"}},
		},
		{
			key:  "tolerations[1].key",
			want: []overridePathElement{{Key: "tolerations"}, {Index: 1, IsIndex: true}, {Key: "key"}},
		},
		{
			key:  "matrix[0][2]",
			want: []overridePathElement{{Key: "matrix"}, {Index: 0, IsIndex: true}, {Index: 2, IsIndex: true}},
		},
		{key: "", wantErr: true},
		{key: "a..b", wantErr: true},
		{key: "a.", wantErr: true},
		{key: "[0]", wantErr: true},
		{key: "a[x]", wantErr: true},
		{key: "a[-1]", wantErr: true},
		{key: "a[0", wantErr: true},
		{key: "a[0]b", wantErr: true},
		{key: "a[999999]", wantErr: true},
		{key: `a\`, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			got, err := parseOverrideKey(tc.key)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("parseOverrideKey(%q) = %+v, want %+v", tc.key, got, tc.want)
			}
		})
	}
}

// stubProcfileCommandFetcher replaces the procfile-get-command call for the duration of a test
func stubProcfileCommandFetcher(t *testing.T, command string, err error) {
	t.Helper()

	original := procfileCommandFetcher
	procfileCommandFetcher = func(appName string, processType string, port string) (string, error) {
		return command, err
	}
	t.Cleanup(func() {
		procfileCommandFetcher = original
	})
}

func TestResolveRunCommand(t *testing.T) {
	testCases := []struct {
		name            string
		args            []string
		procfileCommand string
		procfileErr     error
		expected        []string
		expectError     bool
	}{
		{
			name:     "no arguments runs the shell",
			args:     []string{},
			expected: []string{"/bin/bash"},
		},
		{
			name:        "multiple arguments run as given",
			args:        []string{"python3", "manage.py"},
			procfileErr: errors.New("should not be called"),
			expected:    []string{"python3", "manage.py"},
		},
		{
			name:            "procfile process type runs its command",
			args:            []string{"worker"},
			procfileCommand: "python3 worker.py --queue 'high priority'",
			expected:        []string{"python3", "worker.py", "--queue", "high priority"},
		},
		{
			name:     "missing process type runs the argument",
			args:     []string{"ls"},
			expected: []string{"ls"},
		},
		{
			name:        "lookup failure is returned",
			args:        []string{"worker"},
			procfileErr: errors.New("config-export failed"),
			expectError: true,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Setenv("DOKKU_QUIET_OUTPUT", "1")
			stubProcfileCommandFetcher(t, testCase.procfileCommand, testCase.procfileErr)

			command, err := resolveRunCommand("test-app", testCase.args, "/bin/bash")
			if testCase.expectError {
				if err == nil {
					t.Fatal("expected the lookup error to be returned, got none")
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if strings.Join(command, "\x00") != strings.Join(testCase.expected, "\x00") {
				t.Fatalf("expected command %q, got %q", testCase.expected, command)
			}
		})
	}
}

func TestTypedOverrideValue(t *testing.T) {
	cases := []struct {
		value string
		want  interface{}
	}{
		{value: "true", want: true},
		{value: "FALSE", want: false},
		{value: "Null", want: nil},
		{value: "0", want: int64(0)},
		{value: "42", want: int64(42)},
		{value: "-3", want: int64(-3)},
		{value: "007", want: "007"},
		{value: "1.10", want: "1.10"},
		{value: "1e3", want: "1e3"},
		{value: `"9090"`, want: "9090"},
		{value: `"true"`, want: "true"},
		{value: `"a" "b"`, want: `"a" "b"`},
		{value: "a,b,c", want: "a,b,c"},
		{value: "{a,b}", want: "{a,b}"},
		{value: `{"key": "value"}`, want: `{"key": "value"}`},
		{value: `^/api\,v[0-9]+$`, want: `^/api\,v[0-9]+$`},
		{value: "line one\nline two", want: "line one\nline two"},
		{value: "", want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			if got := typedOverrideValue(tc.value); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("typedOverrideValue(%q) = %#v, want %#v", tc.value, got, tc.want)
			}
		})
	}
}

func TestSetOverride(t *testing.T) {
	values := map[string]interface{}{
		"controller": map[string]interface{}{"replicas": 1, "kind": "Deployment"},
		"tolerations": []interface{}{
			map[string]interface{}{"key": "first"},
		},
	}

	if err := setOverride(values, "controller.replicas", "3"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := setOverride(values, `podAnnotations.example\.com/key`, "a,b"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := setOverride(values, "tolerations[1].key", "second"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := setOverride(values, "config", "line one\nline two"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := setOverride(values, "[0]", "x"); err == nil {
		t.Errorf("expected an error for a key starting with a list index")
	}

	want := map[string]interface{}{
		"controller":     map[string]interface{}{"replicas": int64(3), "kind": "Deployment"},
		"podAnnotations": map[string]interface{}{"example.com/key": "a,b"},
		"tolerations": []interface{}{
			map[string]interface{}{"key": "first"},
			map[string]interface{}{"key": "second"},
		},
		"config": "line one\nline two",
	}
	if !reflect.DeepEqual(values, want) {
		t.Errorf("values = %#v, want %#v", values, want)
	}
}

func TestChartTargetCapped(t *testing.T) {
	chart := HelmChart{ReleaseName: "traefik", Version: "2.0.0"}
	cases := []struct {
		target string
		want   bool
	}{
		{target: "2.0.0", want: false},
		{target: "1.0.0", want: true},
		{target: "3.0.0", want: false},
		{target: "not-a-version", want: false},
	}

	for _, tc := range cases {
		if got := chartTargetCapped(chart, ChartTarget{Version: tc.target}); got != tc.want {
			t.Errorf("chartTargetCapped(%q) = %v, want %v", tc.target, got, tc.want)
		}
	}
}

func TestApplyChartOverrides(t *testing.T) {
	t.Run("applies keys in sorted order", func(t *testing.T) {
		values := map[string]interface{}{}
		err := applyChartOverrides(values, map[string]string{
			"b.c":      "2",
			"a":        "x",
			"list[1]":  "second",
			"list[0]":  "first",
			"b.d":      `"007"`,
			"b.regexp": `^(a|b),c$`,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := map[string]interface{}{
			"a":    "x",
			"b":    map[string]interface{}{"c": int64(2), "d": "007", "regexp": `^(a|b),c$`},
			"list": []interface{}{"first", "second"},
		}
		if !reflect.DeepEqual(values, want) {
			t.Errorf("values = %#v, want %#v", values, want)
		}
	})

	t.Run("a parent and child key conflict", func(t *testing.T) {
		values := map[string]interface{}{}
		err := applyChartOverrides(values, map[string]string{
			"controller":          "x",
			"controller.replicas": "2",
		})
		if err == nil {
			t.Fatalf("expected an error, got %#v", values)
		}
		if !strings.Contains(err.Error(), `"controller"`) || !strings.Contains(err.Error(), `"controller.replicas"`) {
			t.Errorf("expected the error to name both keys, got %v", err)
		}
	})

	t.Run("a map key and a list index at the same path conflict", func(t *testing.T) {
		cases := []map[string]string{
			{"tolerations.key": "x", "tolerations[0]": "y"},
			{"a[0].x": "1", "a[0][1]": "2"},
		}
		for _, overrides := range cases {
			values := map[string]interface{}{}
			err := applyChartOverrides(values, overrides)
			if err == nil {
				t.Fatalf("expected an error for %v, got %#v", overrides, values)
			}
			for key := range overrides {
				if !strings.Contains(err.Error(), fmt.Sprintf("%q", key)) {
					t.Errorf("expected the error to name %q, got %v", key, err)
				}
			}
		}
	})

	t.Run("sibling keys and sibling indexes do not conflict", func(t *testing.T) {
		values := map[string]interface{}{}
		err := applyChartOverrides(values, map[string]string{
			"a[0].x": "1",
			"a[1].y": "2",
			"b.x":    "3",
			"b.y":    "4",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("an escaped dot is not a parent", func(t *testing.T) {
		values := map[string]interface{}{}
		err := applyChartOverrides(values, map[string]string{
			"a":    "x",
			`a\.b`: "y",
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := map[string]interface{}{"a": "x", "a.b": "y"}
		if !reflect.DeepEqual(values, want) {
			t.Errorf("values = %#v, want %#v", values, want)
		}
	})

	t.Run("an invalid key is an error", func(t *testing.T) {
		if err := applyChartOverrides(map[string]interface{}{}, map[string]string{"a..b": "x"}); err == nil {
			t.Errorf("expected an error")
		}
	})
}

func TestWaitForLoadBalancersGone(t *testing.T) {
	loadBalancer := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "traefik", Namespace: "traefik"},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeLoadBalancer},
	}
	clusterIP := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{Name: "metrics", Namespace: "traefik"},
		Spec:       corev1.ServiceSpec{Type: corev1.ServiceTypeClusterIP},
	}

	t.Run("waits until the LoadBalancer Service is gone", func(t *testing.T) {
		client := fake.NewSimpleClientset(clusterIP)
		lists := 0
		client.PrependReactor("list", "services", func(action k8stesting.Action) (bool, runtime.Object, error) {
			lists++
			if lists > 2 {
				return false, nil, nil
			}
			return true, &corev1.ServiceList{Items: []corev1.Service{*loadBalancer, *clusterIP}}, nil
		})

		err := waitForLoadBalancersGone(context.Background(), KubernetesClient{Client: client}, "traefik", time.Millisecond, time.Second)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if lists != 3 {
			t.Errorf("services listed %d times, want 3", lists)
		}
	})

	t.Run("times out naming the remaining Service", func(t *testing.T) {
		client := fake.NewSimpleClientset(loadBalancer)
		err := waitForLoadBalancersGone(context.Background(), KubernetesClient{Client: client}, "traefik", time.Millisecond, 20*time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "traefik") {
			t.Fatalf("expected a timeout naming the Service, got %v", err)
		}
	})
}

func TestWaitForDeploymentsGone(t *testing.T) {
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "keda-add-ons-http-interceptor",
			Namespace: "keda",
			Labels:    map[string]string{"app.kubernetes.io/instance": "keda-add-ons-http"},
		},
	}
	selector := "app.kubernetes.io/instance=keda-add-ons-http"

	t.Run("waits until the deleted Deployments are gone", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		lists := 0
		client.PrependReactor("list", "deployments", func(action k8stesting.Action) (bool, runtime.Object, error) {
			lists++
			if lists > 2 {
				return false, nil, nil
			}
			return true, &appsv1.DeploymentList{Items: []appsv1.Deployment{*deployment}}, nil
		})

		err := waitForDeploymentsGone(context.Background(), KubernetesClient{Client: client}, "keda", selector, time.Millisecond, time.Second)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if lists != 3 {
			t.Errorf("deployments listed %d times, want 3", lists)
		}
	})

	t.Run("times out while a Deployment remains", func(t *testing.T) {
		client := fake.NewSimpleClientset(deployment)
		err := waitForDeploymentsGone(context.Background(), KubernetesClient{Client: client}, "keda", selector, time.Millisecond, 20*time.Millisecond)
		if err == nil {
			t.Fatal("expected a timeout error")
		}
	})
}

func TestExtractStartCommandUsesTheProcfileCommand(t *testing.T) {
	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
	stubProcfileCommandFetcher(t, "python3 web.py", nil)

	command, err := extractStartCommand(StartCommandInput{AppName: "test-app", ProcessType: "web", ImageSourceType: "pack", Port: 5000})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if command != "python3 web.py" {
		t.Fatalf("expected the Procfile command, got %q", command)
	}
}

func TestExtractStartCommandReturnsLookupErrors(t *testing.T) {
	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
	stubProcfileCommandFetcher(t, "", errors.New("config-export failed"))

	if _, err := extractStartCommand(StartCommandInput{AppName: "test-app", ProcessType: "web", ImageSourceType: "pack", Port: 5000}); err == nil {
		t.Fatal("expected the lookup error to be returned, got none")
	}
}

func TestExtractStartCommandSkipsTheLookupForHerokuish(t *testing.T) {
	stubProcfileCommandFetcher(t, "", errors.New("should not be called"))

	command, err := extractStartCommand(StartCommandInput{AppName: "test-app", ProcessType: "web", ImageSourceType: "herokuish", Port: 5000})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if command != "/start web" {
		t.Fatalf("expected the herokuish start command, got %q", command)
	}
}

func TestCronPodSelectorIsScopedToTheApp(t *testing.T) {
	selector := cronPodSelector("my-app", "abc123")
	if selector != "app.kubernetes.io/part-of=my-app,dokku.com/cron-hash=abc123" {
		t.Fatalf("unexpected selector %q", selector)
	}
}

func TestActivePodsSkipsFinishedPods(t *testing.T) {
	pods := []corev1.Pod{
		{ObjectMeta: metav1.ObjectMeta{Name: "pending"}, Status: corev1.PodStatus{Phase: corev1.PodPending}},
		{ObjectMeta: metav1.ObjectMeta{Name: "running"}, Status: corev1.PodStatus{Phase: corev1.PodRunning}},
		{ObjectMeta: metav1.ObjectMeta{Name: "succeeded"}, Status: corev1.PodStatus{Phase: corev1.PodSucceeded}},
		{ObjectMeta: metav1.ObjectMeta{Name: "failed"}, Status: corev1.PodStatus{Phase: corev1.PodFailed}},
	}

	active := activePods(pods)
	if len(active) != 2 || active[0].Name != "pending" || active[1].Name != "running" {
		t.Fatalf("unexpected active pods %v", active)
	}
}

func TestCronPodSelectorMatchesOnlyTheAppsPods(t *testing.T) {
	clientset := fake.NewSimpleClientset(
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "mine", Namespace: "default", Labels: map[string]string{"app.kubernetes.io/part-of": "my-app", "dokku.com/cron-hash": "abc"}}},
		&corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "other", Namespace: "default", Labels: map[string]string{"app.kubernetes.io/part-of": "other-app", "dokku.com/cron-hash": "abc"}}},
	)

	pods, err := clientset.CoreV1().Pods("default").List(context.Background(), metav1.ListOptions{LabelSelector: cronPodSelector("my-app", "abc")})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(pods.Items) != 1 || pods.Items[0].Name != "mine" {
		t.Fatalf("unexpected pods %v", pods.Items)
	}
}
