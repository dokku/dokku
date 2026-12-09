package scheduler_k3s

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/dokku/plugins/storage"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	utilexec "k8s.io/client-go/util/exec"
	"k8s.io/utils/ptr"
)

// StorageExecActiveDeadlineSeconds bounds a storage:exec session to 24 hours, so the pod is
// failed and its container stopped even when the dokku process is killed before it can
// delete it. The failed pod is kept until pod garbage collection or the next storage:exec
// of the same entry deletes it.
const StorageExecActiveDeadlineSeconds = int64(86400)

// storageExecSessionLabel is the label holding the random id of the
// storage:exec session that created a pod, so a session only ever deletes its
// own pod, even when it never learned the pod's name
const storageExecSessionLabel = "dokku.com/storage-exec-session"

// StorageExecInput captures the inputs forwarded by the storage plugin
// over the scheduler-storage-exec trigger.
type StorageExecInput struct {
	EntryName   string
	Image       string
	Interactive bool
	Tty         bool
	AsUser      string
	Command     []string
}

// TriggerSchedulerStorageExec runs an interactive or non-interactive
// command against a k3s storage entry by creating a throwaway Pod that
// mounts the PVC at /data, exec-ing the user's command via the
// kubernetes API, and deleting the Pod afterwards. Errors at every
// stage (PVC missing, image pull failure, etc.) come through the
// structured Kubernetes API objects rather than kubectl-shaped strings.
func TriggerSchedulerStorageExec(ctx context.Context, scheduler string, input StorageExecInput) error {
	if scheduler != storage.SchedulerK3s {
		return nil
	}
	if !storage.EntryExists(input.EntryName) {
		return fmt.Errorf("storage entry %q does not exist", input.EntryName)
	}
	entry, err := storage.LoadEntry(input.EntryName)
	if err != nil {
		return err
	}
	if entry.Scheduler != storage.SchedulerK3s {
		return fmt.Errorf("storage entry %q has scheduler %q, not k3s", entry.Name, entry.Scheduler)
	}

	if err := isKubernetesAvailable(); err != nil {
		return fmt.Errorf("kubernetes not available: %w", err)
	}

	clientset, err := NewKubernetesClient()
	if err != nil {
		return err
	}

	namespace := entry.Namespace
	if namespace == "" {
		namespace = "default"
	}

	if _, err := clientset.Client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, entry.Name, metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return fmt.Errorf("PVC %s not found in namespace %s", entry.Name, namespace)
		}
		return fmt.Errorf("error reading PVC %s in namespace %s: %w", entry.Name, namespace, err)
	}

	if err := deleteFinishedStorageExecPods(ctx, clientset, namespace, entry.Name); err != nil {
		common.LogWarn(fmt.Sprintf("Unable to delete finished exec pods of storage entry %s: %v", entry.Name, err))
	}

	sessionID, err := newStorageExecSessionID()
	if err != nil {
		return err
	}

	pod, err := buildStoragePodSpec(sessionID, namespace, entry, input)
	if err != nil {
		return err
	}

	command := input.Command
	if len(command) == 0 {
		command = []string{"sh", "-c", "command -v bash >/dev/null 2>&1 && exec bash || exec sh"}
	}

	return runStorageExecPod(ctx, clientset, pod, command)
}

// newStorageExecSessionID returns a random id for a storage:exec session
func newStorageExecSessionID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("Unable to generate a storage:exec session id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// runStorageExecPod creates the storage:exec pod, waits for it to run, runs
// the command in it and deletes the pod. The pod is deleted by the name the
// API server returns for it. When the create returns no pod, such as when a
// signal interrupts it after the pod was persisted, the pods carrying the
// session label of this pod are deleted instead, so a pod of another session
// is never deleted.
func runStorageExecPod(ctx context.Context, clientset KubernetesClient, pod *corev1.Pod, command []string) error {
	namespace := pod.Namespace
	sessionID := pod.Labels[storageExecSessionLabel]
	if sessionID == "" {
		return fmt.Errorf("exec pod is missing the %s label", storageExecSessionLabel)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var mu sync.Mutex
	podName := ""
	deletePod := func() {
		mu.Lock()
		name := podName
		mu.Unlock()
		deleteStorageExecSessionPod(clientset, namespace, name, sessionID)
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		select {
		case <-signals:
			deletePod()
			cancel()
		case <-ctx.Done():
		}
	}()

	defer deletePod()

	common.LogVerboseQuiet(fmt.Sprintf("Creating exec pod in namespace %s", namespace))
	created, err := clientset.Client.CoreV1().Pods(namespace).Create(ctx, pod, metav1.CreateOptions{})
	if err != nil {
		return fmt.Errorf("error creating exec pod in namespace %s: %w", namespace, err)
	}
	if created == nil || created.Name == "" {
		return fmt.Errorf("error creating exec pod in namespace %s: no pod name returned", namespace)
	}

	mu.Lock()
	podName = created.Name
	mu.Unlock()
	common.LogVerboseQuiet(fmt.Sprintf("Created exec pod %s/%s", namespace, created.Name))

	if err := waitForPodRunning(ctx, clientset, namespace, created.Name, 60*time.Second); err != nil {
		return err
	}

	execErr := clientset.ExecCommand(ctx, ExecCommandInput{
		Name:          created.Name,
		Namespace:     namespace,
		ContainerName: "exec",
		Command:       command,
	})
	if execErr == nil {
		return nil
	}

	var coded utilexec.CodeExitError
	if errors.As(execErr, &coded) {
		return &common.ExitCodeError{Code: coded.Code}
	}
	return execErr
}

// deleteStorageExecSessionPod deletes a storage:exec pod by name when its name
// is known, and otherwise deletes the pods carrying the session's label
func deleteStorageExecSessionPod(clientset KubernetesClient, namespace string, podName string, sessionID string) {
	gracePeriod := int64(0)
	options := metav1.DeleteOptions{GracePeriodSeconds: &gracePeriod}
	pods := clientset.Client.CoreV1().Pods(namespace)
	if podName != "" {
		_ = pods.Delete(context.Background(), podName, options)
		return
	}

	selector := labels.SelectorFromSet(labels.Set{storageExecSessionLabel: sessionID})
	list, err := pods.List(context.Background(), metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil || list == nil {
		return
	}
	for _, item := range list.Items {
		_ = pods.Delete(context.Background(), item.Name, options)
	}
}

// deleteFinishedStorageExecPods deletes the storage:exec pods of a storage
// entry that have failed or succeeded, such as a pod failed by its active
// deadline after the dokku process that created it was killed
func deleteFinishedStorageExecPods(ctx context.Context, clientset KubernetesClient, namespace string, entryName string) error {
	selector := labels.SelectorFromSet(labels.Set{
		"dokku.com/purpose":       "storage-exec",
		"dokku.com/storage-entry": entryName,
	})
	pods, err := clientset.Client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
	if err != nil {
		return err
	}

	errs := []error{}
	for _, pod := range pods.Items {
		if pod.Status.Phase != corev1.PodFailed && pod.Status.Phase != corev1.PodSucceeded {
			continue
		}
		common.LogVerboseQuiet(fmt.Sprintf("Deleting finished exec pod %s/%s", namespace, pod.Name))
		err := clientset.Client.CoreV1().Pods(namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// buildStoragePodSpec assembles the throwaway Pod that mounts the PVC
// for storage:exec. The API server generates the pod name, and the pod
// carries the session id in a label. Split out so the unit test can verify
// the spec without hitting a cluster.
func buildStoragePodSpec(sessionID string, namespace string, entry *storage.Entry, input StorageExecInput) (*corev1.Pod, error) {
	uid, err := resolveStorageExecUID(entry.Chown, input.AsUser)
	if err != nil {
		return nil, err
	}

	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			GenerateName: fmt.Sprintf("dokku-storage-exec-%s-", entry.Name),
			Namespace:    namespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "dokku",
				"dokku.com/storage-entry":      entry.Name,
				"dokku.com/purpose":            "storage-exec",
				storageExecSessionLabel:        sessionID,
			},
		},
		Spec: corev1.PodSpec{
			ActiveDeadlineSeconds: ptr.To(StorageExecActiveDeadlineSeconds),
			RestartPolicy:         corev1.RestartPolicyNever,
			Volumes: []corev1.Volume{
				{
					Name: "data",
					VolumeSource: corev1.VolumeSource{
						PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{
							ClaimName: entry.Name,
						},
					},
				},
			},
			Containers: []corev1.Container{
				{
					Name:    "exec",
					Image:   input.Image,
					Command: []string{"sleep", "infinity"},
					Stdin:   input.Interactive,
					TTY:     input.Tty,
					VolumeMounts: []corev1.VolumeMount{
						{Name: "data", MountPath: "/data"},
					},
				},
			},
		},
	}

	if uid != nil {
		pod.Spec.SecurityContext = &corev1.PodSecurityContext{
			RunAsUser:  uid,
			RunAsGroup: uid,
			FSGroup:    uid,
		}
	}

	return pod, nil
}

// resolveStorageExecUID picks the UID to run the exec Pod as. Returns
// nil to mean "leave the image's default user in place".
func resolveStorageExecUID(chown string, asUser string) (*int64, error) {
	if asUser != "" {
		n, err := strconv.ParseInt(asUser, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("--as-user must be a numeric uid, got %q", asUser)
		}
		return &n, nil
	}
	if chown == "" || chown == "false" {
		return nil, nil
	}
	uidStr, err := storage.ResolveChownID(chown)
	if err != nil {
		return nil, err
	}
	if uidStr == "" || uidStr == "false" {
		return nil, nil
	}
	n, err := strconv.ParseInt(uidStr, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("could not parse resolved chown UID %q: %w", uidStr, err)
	}
	return &n, nil
}

// waitForPodRunning polls the Pod until its phase is Running, surfacing
// the structured Kubernetes API state on failure (image pull failures,
// scheduling problems, etc.) rather than a generic timeout.
func waitForPodRunning(ctx context.Context, clientset KubernetesClient, namespace, name string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		pod, err := clientset.Client.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return fmt.Errorf("error reading exec pod %s/%s: %w", namespace, name, err)
		}
		switch pod.Status.Phase {
		case corev1.PodRunning:
			return nil
		case corev1.PodFailed, corev1.PodSucceeded:
			return fmt.Errorf("exec pod %s/%s reached terminal phase %s before exec could attach", namespace, name, pod.Status.Phase)
		}

		for _, cs := range pod.Status.ContainerStatuses {
			if cs.State.Waiting == nil {
				continue
			}
			reason := cs.State.Waiting.Reason
			switch reason {
			case "ImagePullBackOff", "ErrImagePull", "CreateContainerConfigError", "InvalidImageName":
				return fmt.Errorf("exec pod %s/%s container %q failed to start: %s: %s", namespace, name, cs.Name, reason, cs.State.Waiting.Message)
			}
		}

		if time.Now().After(deadline) {
			return fmt.Errorf("exec pod %s/%s did not reach Running within %s (current phase: %s)", namespace, name, timeout, pod.Status.Phase)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
