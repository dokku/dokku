package scheduler_k3s

import (
	"context"
	"sort"
	"testing"

	"github.com/dokku/dokku/plugins/storage"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestBuildStoragePodSpec(t *testing.T) {
	entry := &storage.Entry{
		Name:      "demo-data",
		Scheduler: storage.SchedulerK3s,
		Namespace: "dokku",
	}
	pod, err := buildStoragePodSpec("session-1", "dokku", entry, StorageExecInput{
		Image:       "alpine:3",
		Interactive: true,
		Tty:         true,
		Command:     []string{"sh"},
	})
	if err != nil {
		t.Fatalf("buildStoragePodSpec err: %v", err)
	}

	if pod.Name != "" || pod.GenerateName != "dokku-storage-exec-demo-data-" {
		t.Fatalf("expected a generated name with prefix dokku-storage-exec-demo-data-, got name %q and generateName %q", pod.Name, pod.GenerateName)
	}
	if pod.Labels[storageExecSessionLabel] != "session-1" {
		t.Fatalf("expected the session label session-1, got %q", pod.Labels[storageExecSessionLabel])
	}
	if pod.Spec.RestartPolicy != "Never" {
		t.Fatalf("expected RestartPolicy=Never, got %s", pod.Spec.RestartPolicy)
	}
	if pod.Spec.ActiveDeadlineSeconds == nil || *pod.Spec.ActiveDeadlineSeconds != 86400 {
		t.Fatalf("expected ActiveDeadlineSeconds=86400, got %v", pod.Spec.ActiveDeadlineSeconds)
	}
	if len(pod.Spec.Volumes) != 1 || pod.Spec.Volumes[0].PersistentVolumeClaim == nil {
		t.Fatalf("expected one PVC volume, got %+v", pod.Spec.Volumes)
	}
	if pod.Spec.Volumes[0].PersistentVolumeClaim.ClaimName != "demo-data" {
		t.Fatalf("expected PVC claim name demo-data, got %s", pod.Spec.Volumes[0].PersistentVolumeClaim.ClaimName)
	}
	if len(pod.Spec.Containers) != 1 {
		t.Fatalf("expected one container, got %d", len(pod.Spec.Containers))
	}
	c := pod.Spec.Containers[0]
	if c.Image != "alpine:3" {
		t.Fatalf("expected image alpine:3, got %s", c.Image)
	}
	if !c.Stdin || !c.TTY {
		t.Fatalf("expected stdin and tty true on the container, got stdin=%v tty=%v", c.Stdin, c.TTY)
	}
	if len(c.VolumeMounts) != 1 || c.VolumeMounts[0].MountPath != "/data" {
		t.Fatalf("expected one volume mount at /data, got %+v", c.VolumeMounts)
	}
}

func TestBuildStoragePodSpecChownToSecurityContext(t *testing.T) {
	entry := &storage.Entry{
		Name:      "demo-data",
		Scheduler: storage.SchedulerK3s,
		Chown:     "herokuish",
	}
	pod, err := buildStoragePodSpec("p", "default", entry, StorageExecInput{Image: "alpine:3"})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if pod.Spec.SecurityContext == nil || pod.Spec.SecurityContext.RunAsUser == nil {
		t.Fatalf("expected SecurityContext.RunAsUser to be populated for chown=herokuish")
	}
	// Don't assert exact UID because ResolveChownID consults docker for
	// userns offset; only assert non-nil and non-zero.
	if *pod.Spec.SecurityContext.RunAsUser == 0 {
		t.Fatalf("expected non-zero UID for chown=herokuish, got 0")
	}
}

func TestBuildStoragePodSpecAsUserOverride(t *testing.T) {
	entry := &storage.Entry{
		Name:      "demo-data",
		Scheduler: storage.SchedulerK3s,
		Chown:     "herokuish",
	}
	pod, err := buildStoragePodSpec("p", "default", entry, StorageExecInput{
		Image:  "alpine:3",
		AsUser: "0",
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if pod.Spec.SecurityContext == nil || pod.Spec.SecurityContext.RunAsUser == nil {
		t.Fatalf("expected RunAsUser to be set")
	}
	if *pod.Spec.SecurityContext.RunAsUser != 0 {
		t.Fatalf("expected RunAsUser to be 0 (override), got %d", *pod.Spec.SecurityContext.RunAsUser)
	}
}

func TestBuildStoragePodSpecChownFalseLeavesDefaultUser(t *testing.T) {
	entry := &storage.Entry{
		Name:      "demo-data",
		Scheduler: storage.SchedulerK3s,
		Chown:     "false",
	}
	pod, err := buildStoragePodSpec("p", "default", entry, StorageExecInput{Image: "alpine:3"})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if pod.Spec.SecurityContext != nil {
		t.Fatalf("expected no SecurityContext when chown=false, got %+v", pod.Spec.SecurityContext)
	}
}

func TestDeleteFinishedStorageExecPods(t *testing.T) {
	pod := func(name string, entry string, phase corev1.PodPhase) *corev1.Pod {
		return &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: "default",
				Labels:    map[string]string{"dokku.com/purpose": "storage-exec", "dokku.com/storage-entry": entry},
			},
			Status: corev1.PodStatus{Phase: phase},
		}
	}
	client := fake.NewSimpleClientset(
		pod("failed", "data", corev1.PodFailed),
		pod("succeeded", "data", corev1.PodSucceeded),
		pod("running", "data", corev1.PodRunning),
		pod("other-entry", "other", corev1.PodFailed),
	)

	if err := deleteFinishedStorageExecPods(context.Background(), KubernetesClient{Client: client}, "default", "data"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	pods, err := client.CoreV1().Pods("default").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	remaining := []string{}
	for _, pod := range pods.Items {
		remaining = append(remaining, pod.Name)
	}
	sort.Strings(remaining)
	if !equalStrings(remaining, []string{"other-entry", "running"}) {
		t.Errorf("remaining pods = %v, want the running pod and the other entry's pod", remaining)
	}
}

// storageExecTestPod returns a storage:exec pod of a session for the runStorageExecPod tests
func storageExecTestPod(name string, sessionID string) *corev1.Pod {
	return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{
		Name:         name,
		GenerateName: "dokku-storage-exec-data-",
		Namespace:    "default",
		Labels: map[string]string{
			"dokku.com/purpose":       "storage-exec",
			"dokku.com/storage-entry": "data",
			storageExecSessionLabel:   sessionID,
		},
	}}
}

// remainingPodNames lists the names of the pods left in the default namespace
func remainingPodNames(t *testing.T, client *fake.Clientset) []string {
	t.Helper()
	pods, err := client.CoreV1().Pods("default").List(context.Background(), metav1.ListOptions{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	names := []string{}
	for _, pod := range pods.Items {
		names = append(names, pod.Name)
	}
	sort.Strings(names)
	return names
}

func TestRunStorageExecPodDeletesPodWhenCreateIsInterrupted(t *testing.T) {
	client := fake.NewSimpleClientset(storageExecTestPod("dokku-storage-exec-data-other", "other-session"))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		created := action.(k8stesting.CreateAction).GetObject().(*corev1.Pod).DeepCopy()
		created.Name = created.GenerateName + "abcde"
		if err := client.Tracker().Create(corev1.SchemeGroupVersion.WithResource("pods"), created, action.GetNamespace()); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		cancel()
		return true, nil, context.Canceled
	})

	pod := storageExecTestPod("", "this-session")
	if err := runStorageExecPod(ctx, KubernetesClient{Client: client}, pod, []string{"true"}); err == nil {
		t.Fatal("expected the interrupted create to return an error")
	}

	if remaining := remainingPodNames(t, client); !equalStrings(remaining, []string{"dokku-storage-exec-data-other"}) {
		t.Errorf("pods = %v, want the pod persisted by the interrupted create deleted and the other session's pod kept", remaining)
	}
}

func TestRunStorageExecPodKeepsAnotherSessionsPodOnNameCollision(t *testing.T) {
	other := storageExecTestPod("dokku-storage-exec-data-abcde", "other-session")
	client := fake.NewSimpleClientset(other)
	client.PrependReactor("create", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, apierrors.NewAlreadyExists(corev1.Resource("pods"), other.Name)
	})

	pod := storageExecTestPod(other.Name, "this-session")
	err := runStorageExecPod(context.Background(), KubernetesClient{Client: client}, pod, []string{"true"})
	if err == nil || !apierrors.IsAlreadyExists(err) {
		t.Fatalf("expected an AlreadyExists error, got %v", err)
	}

	if remaining := remainingPodNames(t, client); !equalStrings(remaining, []string{other.Name}) {
		t.Errorf("pods = %v, want the other session's pod kept", remaining)
	}
}

func TestRunStorageExecPodRequiresASessionLabel(t *testing.T) {
	client := fake.NewSimpleClientset()
	pod := storageExecTestPod("", "")
	if err := runStorageExecPod(context.Background(), KubernetesClient{Client: client}, pod, []string{"true"}); err == nil {
		t.Fatal("expected a pod without a session label to be refused")
	}
	if remaining := remainingPodNames(t, client); len(remaining) != 0 {
		t.Errorf("pods = %v, want no pod created", remaining)
	}
}
