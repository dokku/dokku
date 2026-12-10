package scheduler_k3s

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dokku/dokku/plugins/common"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func newNode(name string, labels map[string]string, kubeletVersion string) *corev1.Node {
	return &corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: labels,
		},
		Status: corev1.NodeStatus{
			NodeInfo: corev1.NodeSystemInfo{
				KubeletVersion: kubeletVersion,
			},
		},
	}
}

func withReady(node *corev1.Node, ready bool) *corev1.Node {
	status := corev1.ConditionFalse
	if ready {
		status = corev1.ConditionTrue
	}
	node.Status.Conditions = []corev1.NodeCondition{{Type: corev1.NodeReady, Status: status}}
	return node
}

func withDeletion(node *corev1.Node) *corev1.Node {
	now := metav1.Now()
	node.DeletionTimestamp = &now
	node.Finalizers = []string{"example.com/hold"}
	return node
}

func TestGetLowestNodeVersion(t *testing.T) {
	controlPlaneLabels := map[string]string{
		"node-role.kubernetes.io/control-plane": "true",
	}
	dualLabels := map[string]string{
		"node-role.kubernetes.io/control-plane": "true",
		"node-role.kubernetes.io/master":        "true",
	}
	workerLabels := map[string]string{
		"node-role.kubernetes.io/worker": "true",
	}
	legacyMasterLabels := map[string]string{
		"node-role.kubernetes.io/master": "true",
	}

	cases := []struct {
		name      string
		nodes     []*corev1.Node
		selector  string
		onlyReady bool
		want      string
		wantErr   string
	}{
		{
			name: "single control-plane node returns its kubelet version",
			nodes: []*corev1.Node{
				newNode("cp-0", controlPlaneLabels, "v1.35.5+k3s1"),
			},
			selector: "node-role.kubernetes.io/control-plane=true",
			want:     "v1.35.5+k3s1",
		},
		{
			name: "mixed cluster returns lowest control-plane version, ignoring workers",
			nodes: []*corev1.Node{
				newNode("cp-0", controlPlaneLabels, "v1.36.0+k3s1"),
				newNode("cp-1", controlPlaneLabels, "v1.35.5+k3s1"),
				newNode("worker-0", workerLabels, "v1.30.0+k3s1"),
			},
			selector: "node-role.kubernetes.io/control-plane=true",
			want:     "v1.35.5+k3s1",
		},
		{
			name: "dual-labeled node (k8s 1.20-1.23 era) is matched by control-plane selector",
			nodes: []*corev1.Node{
				newNode("cp-0", dualLabels, "v1.23.0+k3s1"),
			},
			selector: "node-role.kubernetes.io/control-plane=true",
			want:     "v1.23.0+k3s1",
		},
		{
			name: "cluster with no control-plane label returns no nodes found",
			nodes: []*corev1.Node{
				newNode("legacy-cp", legacyMasterLabels, "v1.19.0+k3s1"),
				newNode("worker-0", workerLabels, "v1.19.0+k3s1"),
			},
			selector: "node-role.kubernetes.io/control-plane=true",
			wantErr:  "no nodes found in the cluster",
		},
		{
			name: "NotReady and deleting nodes count without OnlyReady",
			nodes: []*corev1.Node{
				withReady(newNode("cp-0", controlPlaneLabels, "v1.36.0+k3s1"), true),
				withReady(newNode("cp-1", controlPlaneLabels, "v1.34.0+k3s1"), false),
				withDeletion(withReady(newNode("cp-2", controlPlaneLabels, "v1.33.0+k3s1"), true)),
			},
			selector: "node-role.kubernetes.io/control-plane=true",
			want:     "v1.33.0+k3s1",
		},
		{
			name: "OnlyReady skips NotReady nodes",
			nodes: []*corev1.Node{
				withReady(newNode("cp-0", controlPlaneLabels, "v1.36.0+k3s1"), true),
				withReady(newNode("cp-1", controlPlaneLabels, "v1.34.0+k3s1"), false),
				newNode("cp-2", controlPlaneLabels, "v1.33.0+k3s1"),
			},
			selector:  "node-role.kubernetes.io/control-plane=true",
			onlyReady: true,
			want:      "v1.36.0+k3s1",
		},
		{
			name: "OnlyReady skips nodes being deleted",
			nodes: []*corev1.Node{
				withReady(newNode("cp-0", controlPlaneLabels, "v1.36.0+k3s1"), true),
				withDeletion(withReady(newNode("cp-1", controlPlaneLabels, "v1.34.0+k3s1"), true)),
			},
			selector:  "node-role.kubernetes.io/control-plane=true",
			onlyReady: true,
			want:      "v1.36.0+k3s1",
		},
		{
			name: "k3s respins are ordered by revision",
			nodes: []*corev1.Node{
				newNode("cp-0", controlPlaneLabels, "v1.36.0+k3s2"),
				newNode("cp-1", controlPlaneLabels, "v1.36.0+k3s1"),
				newNode("cp-2", controlPlaneLabels, "v1.36.0+k3s3"),
			},
			selector: "node-role.kubernetes.io/control-plane=true",
			want:     "v1.36.0+k3s1",
		},
		{
			name: "non-k3s versions are returned as reported",
			nodes: []*corev1.Node{
				newNode("cp-0", controlPlaneLabels, "v1.31.1-eks-1234567"),
				newNode("cp-1", controlPlaneLabels, "v1.30.2-eks-1234567"),
			},
			selector: "node-role.kubernetes.io/control-plane=true",
			want:     "v1.30.2-eks-1234567",
		},
		{
			name: "unparseable versions are skipped",
			nodes: []*corev1.Node{
				newNode("cp-0", controlPlaneLabels, "not-a-version"),
				newNode("cp-1", controlPlaneLabels, "v1.36.0+k3s1"),
			},
			selector: "node-role.kubernetes.io/control-plane=true",
			want:     "v1.36.0+k3s1",
		},
		{
			name: "OnlyReady with no ready node returns no nodes found",
			nodes: []*corev1.Node{
				withReady(newNode("cp-0", controlPlaneLabels, "v1.36.0+k3s1"), false),
			},
			selector:  "node-role.kubernetes.io/control-plane=true",
			onlyReady: true,
			wantErr:   "no nodes found in the cluster",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			objs := make([]runtime.Object, 0, len(tc.nodes))
			for _, n := range tc.nodes {
				objs = append(objs, n)
			}
			clientset := fake.NewSimpleClientset(objs...)
			k := KubernetesClient{Client: clientset}

			got, err := k.GetLowestNodeVersion(context.Background(), GetLowestNodeVersionInput{
				LabelSelector: tc.selector,
				OnlyReady:     tc.onlyReady,
			})

			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("expected error containing %q, got nil (returned version %q)", tc.wantErr, got)
				}
				if !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected error containing %q, got %q", tc.wantErr, err.Error())
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("expected version %q, got %q", tc.want, got)
			}
		})
	}
}

func TestUncordonNode(t *testing.T) {
	node := newNode("node-a", nil, "v1.36.0+k3s1")
	node.Spec.Unschedulable = true
	node.Annotations = map[string]string{
		"dokku.com/clear-me": "true",
		"dokku.com/keep-me":  "true",
	}
	clientset := fake.NewSimpleClientset(node)
	k := KubernetesClient{Client: clientset}

	if err := k.UncordonNode(context.Background(), UncordonNodeInput{Name: "node-a", ClearAnnotation: "dokku.com/clear-me"}); err != nil {
		t.Fatalf("UncordonNode: %v", err)
	}

	got, err := clientset.CoreV1().Nodes().Get(context.Background(), "node-a", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get node: %v", err)
	}
	if got.Spec.Unschedulable {
		t.Errorf("node is still unschedulable")
	}
	if _, ok := got.Annotations["dokku.com/clear-me"]; ok {
		t.Errorf("annotation was not cleared: %v", got.Annotations)
	}
	if got.Annotations["dokku.com/keep-me"] != "true" {
		t.Errorf("unrelated annotation was removed: %v", got.Annotations)
	}
}

func TestDrainNodeUncordonsOnFailure(t *testing.T) {
	node := newNode("node-a", nil, "v1.36.0+k3s1")
	ownerless := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "bare", Namespace: "default"},
		Spec:       corev1.PodSpec{NodeName: "node-a"},
	}

	t.Run("uncordons when requested", func(t *testing.T) {
		clientset := fake.NewSimpleClientset(node.DeepCopy(), ownerless.DeepCopy())
		k := KubernetesClient{Client: clientset}

		err := k.DrainNode(context.Background(), DrainNodeInput{Name: "node-a", UncordonOnFailure: true})
		if err == nil {
			t.Fatalf("expected the drain to fail on a pod without a controller")
		}

		got, getErr := clientset.CoreV1().Nodes().Get(context.Background(), "node-a", metav1.GetOptions{})
		if getErr != nil {
			t.Fatalf("get node: %v", getErr)
		}
		if got.Spec.Unschedulable {
			t.Errorf("node was left cordoned after a failed drain")
		}
	})

	t.Run("stays cordoned otherwise", func(t *testing.T) {
		clientset := fake.NewSimpleClientset(node.DeepCopy(), ownerless.DeepCopy())
		k := KubernetesClient{Client: clientset}

		if err := k.DrainNode(context.Background(), DrainNodeInput{Name: "node-a"}); err == nil {
			t.Fatalf("expected the drain to fail on a pod without a controller")
		}

		got, getErr := clientset.CoreV1().Nodes().Get(context.Background(), "node-a", metav1.GetOptions{})
		if getErr != nil {
			t.Fatalf("get node: %v", getErr)
		}
		if !got.Spec.Unschedulable {
			t.Errorf("node is not cordoned")
		}
	})
}

func TestDrainNodeKeepsPreviouslyCordonedNode(t *testing.T) {
	node := newNode("node-a", nil, "v1.36.0+k3s1")
	node.Spec.Unschedulable = true
	ownerless := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "bare", Namespace: "default"},
		Spec:       corev1.PodSpec{NodeName: "node-a"},
	}

	clientset := fake.NewSimpleClientset(node.DeepCopy(), ownerless.DeepCopy())
	k := KubernetesClient{Client: clientset}

	err := k.DrainNode(context.Background(), DrainNodeInput{Name: "node-a", UncordonOnFailure: true})
	if err == nil {
		t.Fatalf("expected the drain to fail on a pod without a controller")
	}

	got, getErr := clientset.CoreV1().Nodes().Get(context.Background(), "node-a", metav1.GetOptions{})
	if getErr != nil {
		t.Fatalf("get node: %v", getErr)
	}
	if !got.Spec.Unschedulable {
		t.Errorf("a node cordoned before the drain was uncordoned after a failed drain")
	}
}

func TestClusterRemoveDrainInput(t *testing.T) {
	input := clusterRemoveDrainInput("node-a", false)
	if !input.UncordonOnFailure || input.DisableEviction || input.SkipWaitForDeleteTimeoutSeconds != 0 {
		t.Errorf("unexpected drain input without --force: %+v", input)
	}
	helper := newDrainHelper(context.Background(), nil, input)
	if helper.SkipWaitForDeleteTimeoutSeconds != 0 {
		t.Errorf("SkipWaitForDeleteTimeoutSeconds = %d, want 0", helper.SkipWaitForDeleteTimeoutSeconds)
	}
	if helper.DisableEviction {
		t.Errorf("DisableEviction = true without --force, want false so PodDisruptionBudgets are honored")
	}

	input = clusterRemoveDrainInput("node-a", true)
	if input.UncordonOnFailure || !input.Force || !input.DisableEviction || input.SkipWaitForDeleteTimeoutSeconds != forceDrainSkipWaitForDeleteTimeoutSeconds {
		t.Errorf("unexpected drain input with --force: %+v", input)
	}
	helper = newDrainHelper(context.Background(), nil, input)
	if helper.SkipWaitForDeleteTimeoutSeconds != forceDrainSkipWaitForDeleteTimeoutSeconds {
		t.Errorf("SkipWaitForDeleteTimeoutSeconds = %d, want %d", helper.SkipWaitForDeleteTimeoutSeconds, forceDrainSkipWaitForDeleteTimeoutSeconds)
	}
	if !helper.DisableEviction {
		t.Errorf("DisableEviction = false with --force, want true so pods are deleted rather than evicted")
	}
}

func TestClusterRemoveSshPreflight(t *testing.T) {
	t.Run("runs the uninstall check with the uninstall's ssh settings", func(t *testing.T) {
		var got common.SshCommandInput
		run := func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
			got = input
			return common.SshResult{}, nil
		}

		if err := clusterRemoveSshPreflight(context.Background(), "ssh://root@node-a", false, run); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got.Command != "test" || strings.Join(got.Args, " ") != "-x "+k3sUninstallScriptPath || !got.Sudo || got.AllowUknownHosts || got.RemoteHost != "ssh://root@node-a" {
			t.Errorf("unexpected ssh input: %+v", got)
		}
	})

	t.Run("an ssh failure suggests --insecure-allow-unknown-hosts when unknown hosts are refused", func(t *testing.T) {
		run := func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
			return common.SshResult{}, errors.New("knownhosts: key is unknown")
		}

		err := clusterRemoveSshPreflight(context.Background(), "ssh://root@node-a", false, run)
		if err == nil || !strings.Contains(err.Error(), "knownhosts: key is unknown") || !strings.Contains(err.Error(), "--insecure-allow-unknown-hosts") || !strings.Contains(err.Error(), "--force") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a failed check only suggests --force when unknown hosts are allowed", func(t *testing.T) {
		run := func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
			return common.SshResult{ExitCode: 1}, errors.New("")
		}

		err := clusterRemoveSshPreflight(context.Background(), "ssh://root@node-a", true, run)
		if err == nil || !strings.Contains(err.Error(), "exit code 1") || strings.Contains(err.Error(), "--insecure-allow-unknown-hosts") || !strings.Contains(err.Error(), "--force") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestApplyKubernetesManifestHonoursContext(t *testing.T) {
	dir := t.TempDir()
	script := "#!/bin/sh\nexec sleep 30\n"
	if err := os.WriteFile(filepath.Join(dir, "kubectl"), []byte(script), 0755); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	start := time.Now()
	err := KubernetesClient{}.ApplyKubernetesManifest(ctx, ApplyKubernetesManifestInput{Manifest: filepath.Join(dir, "manifest.yaml")})
	elapsed := time.Since(start)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error = %v, want context.DeadlineExceeded", err)
	}
	if elapsed > 10*time.Second {
		t.Errorf("apply took %s, want it stopped at the context deadline", elapsed)
	}
}

func TestMarkJoinedNodeAnnotatesBeforeLabelling(t *testing.T) {
	node := newNode("node-a", map[string]string{"kubernetes.io/hostname": "node-a"}, "v1.36.0+k3s1")
	node.Annotations = map[string]string{"k3s.io/hostname": "node-a"}
	clientset := fake.NewSimpleClientset(node)
	clientset.PrependReactor("patch", "nodes", func(action k8stesting.Action) (bool, runtime.Object, error) {
		patch := action.(k8stesting.PatchAction).GetPatch()
		if strings.Contains(string(patch), "/metadata/labels/") {
			return true, nil, errors.New("labelling failed")
		}
		return false, nil, nil
	})

	err := markJoinedNode(context.Background(), KubernetesClient{Client: clientset}, markJoinedNodeInput{
		AllowUnknownHosts: true,
		Labels:            map[string]string{"node-role.kubernetes.io/worker": "true"},
		NodeName:          "node-a",
		RemoteHost:        "root@10.0.0.2",
	})
	if err == nil || !strings.Contains(err.Error(), "labelling failed") {
		t.Fatalf("expected the labelling error, got %v", err)
	}

	got, err := clientset.CoreV1().Nodes().Get(context.Background(), "node-a", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get node: %v", err)
	}
	if got.Annotations["dokku.com/remote-host"] != "root@10.0.0.2" {
		t.Errorf("remote-host annotation = %q, want it set before labelling", got.Annotations["dokku.com/remote-host"])
	}
	if got.Annotations[InsecureAllowUnknownHostsAnnotation] != "true" {
		t.Errorf("%s annotation = %q, want true", InsecureAllowUnknownHostsAnnotation, got.Annotations[InsecureAllowUnknownHostsAnnotation])
	}
}
