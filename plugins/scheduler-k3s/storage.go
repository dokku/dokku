package scheduler_k3s

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	storage "github.com/dokku/dokku/plugins/storage"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// StorageChartValues are the helm chart inputs for the per-entry storage chart.
type StorageChartValues struct {
	Global StorageChartGlobal `yaml:"global"`
}

// StorageChartGlobal contains global values for the storage chart.
type StorageChartGlobal struct {
	EntryName     string            `yaml:"entry_name"`
	Namespace     string            `yaml:"namespace"`
	Size          string            `yaml:"size"`
	AccessMode    string            `yaml:"access_mode,omitempty"`
	StorageClass  string            `yaml:"storage_class,omitempty"`
	HostPath      string            `yaml:"host_path,omitempty"`
	ReclaimPolicy string            `yaml:"reclaim_policy,omitempty"`
	Annotations   map[string]string `yaml:"annotations,omitempty"`
	Labels        map[string]string `yaml:"labels,omitempty"`
	// NodeAffinity is the node affinity of the existing hostPath PersistentVolume, kept on upgrade
	NodeAffinity map[string]interface{} `yaml:"node_affinity,omitempty"`
}

// GetStorageReleaseName returns the helm release name for a storage entry.
func GetStorageReleaseName(entryName string) string {
	return fmt.Sprintf("storage-%s", entryName)
}

// readEntryFromStdin decodes a storage.Entry from stdin. The storage
// plugin pipes the JSON-encoded entry to scheduler triggers.
func readEntryFromStdin() (*storage.Entry, error) {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		return nil, fmt.Errorf("unable to read storage entry from stdin: %w", err)
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("no storage entry payload received on stdin")
	}
	entry := &storage.Entry{}
	if err := json.Unmarshal(raw, entry); err != nil {
		return nil, fmt.Errorf("unable to parse storage entry payload: %w", err)
	}
	return entry, nil
}

// TriggerStorageCreate provisions or updates the PVC/PV for a k3s storage
// entry. Idempotent: re-runs against the same entry are a helm upgrade.
func TriggerStorageCreate(ctx context.Context, entryName string) error {
	if err := isKubernetesAvailable(); err != nil {
		return fmt.Errorf("kubernetes not available: %w", err)
	}

	entry, err := readEntryFromStdin()
	if err != nil {
		return err
	}
	if entry.Name != entryName {
		return fmt.Errorf("entry name mismatch: stdin=%q, arg=%q", entry.Name, entryName)
	}
	if entry.Scheduler != storage.SchedulerK3s {
		return nil
	}

	if err := validateStorageClass(ctx, entry.StorageClass); err != nil {
		return err
	}

	chartDir, err := os.MkdirTemp("", "dokku-storage-chart-")
	if err != nil {
		return fmt.Errorf("error creating chart directory: %w", err)
	}
	defer os.RemoveAll(chartDir)

	releaseName := GetStorageReleaseName(entry.Name)
	namespace := entry.Namespace
	if namespace == "" {
		namespace = "default"
	}

	if err := os.MkdirAll(filepath.Join(chartDir, "templates"), 0755); err != nil {
		return fmt.Errorf("error creating chart templates directory: %w", err)
	}

	chart := &Chart{
		ApiVersion: "v2",
		AppVersion: "1.0.0",
		Name:       releaseName,
		Icon:       "https://dokku.com/assets/dokku-logo.svg",
		Version:    "0.0.1",
	}
	if err := writeYaml(WriteYamlInput{Object: chart, Path: filepath.Join(chartDir, "Chart.yaml")}); err != nil {
		return fmt.Errorf("error writing chart: %w", err)
	}

	for _, name := range []string{"persistent-volume-claim.yaml", "persistent-volume.yaml"} {
		b, err := templates.ReadFile(filepath.Join("templates", "storage-chart", "templates", name))
		if err != nil {
			return fmt.Errorf("error reading %s: %w", name, err)
		}
		if err := os.WriteFile(filepath.Join(chartDir, "templates", name), b, 0644); err != nil {
			return fmt.Errorf("error writing %s: %w", name, err)
		}
	}

	if err := entry.Validate(); err != nil {
		return err
	}
	if _, err := resource.ParseQuantity(entry.Size); err != nil {
		return fmt.Errorf("storage entry %q has an invalid size %q: %w", entry.Name, entry.Size, err)
	}
	if err := validateNamespace(namespace); err != nil {
		return err
	}

	values := &StorageChartValues{
		Global: StorageChartGlobal{
			EntryName:     entry.Name,
			Namespace:     namespace,
			Size:          entry.Size,
			AccessMode:    entry.AccessMode,
			StorageClass:  entry.StorageClass,
			HostPath:      entry.HostPath,
			ReclaimPolicy: entry.ReclaimPolicy,
			Annotations:   entry.Annotations,
			Labels:        entry.Labels,
		},
	}
	if entry.HostPath != "" {
		nodeAffinity, err := existingPersistentVolumeAffinity(ctx, entry.Name)
		if err != nil {
			return err
		}
		values.Global.NodeAffinity = nodeAffinity
	}
	if err := writeYaml(WriteYamlInput{Object: values, Path: filepath.Join(chartDir, "values.yaml")}); err != nil {
		return fmt.Errorf("error writing values: %w", err)
	}

	if err := createKubernetesNamespace(ctx, namespace); err != nil {
		return fmt.Errorf("error creating namespace: %w", err)
	}

	helmAgent, err := NewHelmAgent(namespace, DeployLogPrinter)
	if err != nil {
		return fmt.Errorf("error creating helm agent: %w", err)
	}

	chartPath, err := filepath.Abs(chartDir)
	if err != nil {
		return fmt.Errorf("error getting chart path: %w", err)
	}

	common.LogVerboseQuiet(fmt.Sprintf("Installing storage chart for %s", entry.Name))
	if err := installOrUpgradeChartUnlessPending(ctx, helmAgent, ChartInput{
		ChartPath:   chartPath,
		Namespace:   namespace,
		ReleaseName: releaseName,
		Wait:        false,
	}); err != nil {
		return fmt.Errorf("error installing storage chart: %w", err)
	}
	return nil
}

// existingPersistentVolumeAffinity returns the node affinity of an existing PersistentVolume as
// chart values, or nil when the volume does not exist or has no affinity. The affinity is
// immutable once set, so the storage chart renders it on every later install.
func existingPersistentVolumeAffinity(ctx context.Context, name string) (map[string]interface{}, error) {
	clientset, err := NewKubernetesClient()
	if err != nil {
		return nil, fmt.Errorf("error creating kubernetes client: %w", err)
	}

	pv, err := clientset.GetPersistentVolume(ctx, GetPersistentVolumeInput{Name: name})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("error reading persistent volume %s: %w", name, err)
	}

	return volumeNodeAffinityValues(pv.Spec.NodeAffinity)
}

// volumeNodeAffinityValues converts a volume node affinity into chart values
func volumeNodeAffinityValues(affinity *corev1.VolumeNodeAffinity) (map[string]interface{}, error) {
	if affinity == nil || affinity.Required == nil {
		return nil, nil
	}

	data, err := json.Marshal(affinity)
	if err != nil {
		return nil, fmt.Errorf("error encoding persistent volume node affinity: %w", err)
	}

	values := map[string]interface{}{}
	if err := json.Unmarshal(data, &values); err != nil {
		return nil, fmt.Errorf("error decoding persistent volume node affinity: %w", err)
	}

	return values, nil
}

// hostPathPinnable reports whether a hostPath PersistentVolume is pinned to the node its pods
// use: one with a claim and no node affinity yet, that is not ReadWriteMany or ReadOnlyMany. A
// hostPath volume shared between pods on several nodes, such as a network mount present on every
// node, is never pinned.
func hostPathPinnable(pv corev1.PersistentVolume) bool {
	if pv.Spec.HostPath == nil || pv.Spec.NodeAffinity != nil || pv.Spec.ClaimRef == nil {
		return false
	}

	return !hostPathShared(pv)
}

// hostPathShared reports whether a hostPath PersistentVolume is ReadWriteMany
// or ReadOnlyMany, so its path is expected to be shared between nodes
func hostPathShared(pv corev1.PersistentVolume) bool {
	for _, mode := range pv.Spec.AccessModes {
		if mode == corev1.ReadWriteMany || mode == corev1.ReadOnlyMany {
			return true
		}
	}
	return false
}

// hostPathPinNode returns the node a hostPath PersistentVolume should be pinned to: the single
// node running every pod that mounts its claim. Pods that are terminating, such as those of the
// previous deploy, and storage:exec pods, which may run on any node, are not counted. It returns an empty name and no error when the
// volume is not pinnable, such as one that is not a hostPath volume, is already pinned or is
// shared between nodes, and an error when no running pod mounts the claim or the pods span
// several nodes.
func hostPathPinNode(pv corev1.PersistentVolume, pods []corev1.Pod) (string, error) {
	if !hostPathPinnable(pv) {
		return "", nil
	}

	nodes := map[string]bool{}
	for _, pod := range pods {
		if pod.Namespace != pv.Spec.ClaimRef.Namespace || pod.Status.Phase != corev1.PodRunning || pod.Spec.NodeName == "" || pod.DeletionTimestamp != nil {
			continue
		}
		if pod.Labels["dokku.com/purpose"] == "storage-exec" {
			continue
		}

		for _, volume := range pod.Spec.Volumes {
			if volume.PersistentVolumeClaim != nil && volume.PersistentVolumeClaim.ClaimName == pv.Spec.ClaimRef.Name {
				nodes[pod.Spec.NodeName] = true
				break
			}
		}
	}

	if len(nodes) == 0 {
		return "", fmt.Errorf("no running pod mounts claim %s/%s", pv.Spec.ClaimRef.Namespace, pv.Spec.ClaimRef.Name)
	}

	names := make([]string, 0, len(nodes))
	for name := range nodes {
		names = append(names, name)
	}
	sort.Strings(names)

	if len(names) > 1 {
		return "", fmt.Errorf("pods mounting claim %s/%s run on several nodes: %s", pv.Spec.ClaimRef.Namespace, pv.Spec.ClaimRef.Name, strings.Join(names, ", "))
	}

	return names[0], nil
}

// pinAppHostPathVolumes pins each of an app's unpinned hostPath PersistentVolumes to the node its
// running pods use. Volumes that cannot be pinned are left unpinned with a warning.
func pinAppHostPathVolumes(ctx context.Context, clientset KubernetesClient, appName string) error {
	pairs, err := LoadAppMounts(appName, "deploy")
	if err != nil {
		return fmt.Errorf("Error loading app mounts: %w", err)
	}

	seen := map[string]bool{}
	for _, pair := range pairs {
		if pair.Entry == nil || pair.Entry.Scheduler != storage.SchedulerK3s || pair.Entry.HostPath == "" || seen[pair.Entry.Name] {
			continue
		}
		seen[pair.Entry.Name] = true

		pv, err := clientset.GetPersistentVolume(ctx, GetPersistentVolumeInput{Name: pair.Entry.Name})
		if err != nil {
			common.LogWarn(fmt.Sprintf("Unable to read persistent volume %s, leaving it unpinned: %v", pair.Entry.Name, err))
			continue
		}

		if !hostPathPinnable(pv) {
			continue
		}

		pods, err := clientset.ListPods(ctx, ListPodsInput{Namespace: pv.Spec.ClaimRef.Namespace})
		if err != nil {
			common.LogWarn(fmt.Sprintf("Unable to list pods for persistent volume %s, leaving it unpinned: %v", pv.Name, err))
			continue
		}

		nodeName, err := hostPathPinNode(pv, pods)
		if err != nil {
			common.LogWarn(fmt.Sprintf("Leaving hostPath persistent volume %s unpinned: %v", pv.Name, err))
			continue
		}
		if nodeName == "" {
			continue
		}

		hostname := nodeName
		node, err := clientset.GetNode(ctx, GetNodeInput{Name: nodeName})
		if err != nil {
			common.LogWarn(fmt.Sprintf("Unable to read node %s, leaving persistent volume %s unpinned: %v", nodeName, pv.Name, err))
			continue
		}
		if value := node.Labels["kubernetes.io/hostname"]; value != "" {
			hostname = value
		}

		common.LogVerboseQuiet(fmt.Sprintf("Pinning hostPath persistent volume %s to node %s", pv.Name, nodeName))
		if err := clientset.PinPersistentVolume(ctx, PinPersistentVolumeInput{Name: pv.Name, Hostname: hostname}); err != nil {
			common.LogWarn(fmt.Sprintf("Unable to pin persistent volume %s to node %s: %v", pv.Name, nodeName, err))
		}
	}

	return nil
}

// TriggerStorageDestroy removes the helm release backing a storage entry.
func TriggerStorageDestroy(ctx context.Context, entryName string) error {
	if err := isKubernetesAvailable(); err != nil {
		return fmt.Errorf("kubernetes not available: %w", err)
	}

	entry, err := readEntryFromStdin()
	if err != nil {
		return err
	}
	if entry.Scheduler != storage.SchedulerK3s {
		return nil
	}

	namespace := entry.Namespace
	if namespace == "" {
		namespace = "default"
	}
	releaseName := GetStorageReleaseName(entryName)

	helmAgent, err := NewHelmAgent(namespace, DeployLogPrinter)
	if err != nil {
		return fmt.Errorf("error creating helm agent: %w", err)
	}
	exists, err := helmAgent.ChartExists(releaseName)
	if err != nil {
		return fmt.Errorf("error checking if storage chart exists: %w", err)
	}
	if !exists {
		return nil
	}

	common.LogVerboseQuiet(fmt.Sprintf("Removing storage chart for %s", entryName))
	if err := helmAgent.UninstallChart(releaseName); err != nil {
		return fmt.Errorf("error uninstalling storage chart: %w", err)
	}
	return nil
}

// TriggerStorageStatus prints "Bound" if the entry's PVC is bound,
// "Pending" or "Lost" otherwise. Used by the storage:wait command.
func TriggerStorageStatus(ctx context.Context, entryName string) error {
	if err := isKubernetesAvailable(); err != nil {
		return fmt.Errorf("kubernetes not available: %w", err)
	}
	entry, err := readEntryFromStdin()
	if err != nil {
		return err
	}
	namespace := entry.Namespace
	if namespace == "" {
		namespace = "default"
	}

	clientset, err := NewKubernetesClient()
	if err != nil {
		return err
	}
	pvc, err := clientset.Client.CoreV1().PersistentVolumeClaims(namespace).Get(ctx, entryName, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("error fetching PVC %s/%s: %w", namespace, entryName, err)
	}
	fmt.Println(string(pvc.Status.Phase))
	return nil
}

// validateStorageClass surfaces a clear error when the requested storage
// class doesn't exist in the cluster.
func validateStorageClass(ctx context.Context, name string) error {
	if name == "" {
		return nil
	}
	clientset, err := NewKubernetesClient()
	if err != nil {
		return err
	}
	classes, err := clientset.Client.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("error listing storage classes: %w", err)
	}
	available := []string{}
	for _, cls := range classes.Items {
		if cls.Name == name {
			return nil
		}
		available = append(available, cls.Name)
	}
	if name == "longhorn" {
		return fmt.Errorf("storage class %q does not exist; available: %s. %s", name, strings.Join(available, ", "), storageClassFix(name))
	}
	return fmt.Errorf("storage class %q does not exist; available: %s", name, strings.Join(available, ", "))
}

// AppMountPair mirrors the storage plugin's wire format so we can decode
// the storage-app-mounts trigger output here.
type AppMountPair struct {
	Entry      *storage.Entry      `json:"entry"`
	Attachment *storage.Attachment `json:"attachment"`
}

// LoadAppMounts asks the storage plugin for an app's mount pairs in the
// given phase. Returns an empty slice when there are none.
func LoadAppMounts(appName string, phase string) ([]AppMountPair, error) {
	results, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "storage-app-mounts",
		Args:    []string{appName, phase},
	})
	if err != nil {
		return nil, err
	}
	output := strings.TrimSpace(results.StdoutContents())
	if output == "" {
		return nil, nil
	}
	pairs := []AppMountPair{}
	if err := json.Unmarshal([]byte(output), &pairs); err != nil {
		return nil, fmt.Errorf("unable to parse storage-app-mounts output: %w", err)
	}
	return pairs, nil
}

// ValidateMountPairs rejects any pair whose entry belongs to another
// scheduler. Kept separate from ToProcessVolumes so the chart builder can run
// it once over the whole set: folding it into the per-process conversion would
// make it reachable only for apps that have at least one scaled process or
// cron task, and an app scaled to zero would stop reporting the mismatch.
func ValidateMountPairs(pairs []AppMountPair) error {
	for _, pair := range pairs {
		if pair.Entry == nil || pair.Attachment == nil {
			continue
		}
		if pair.Entry.Scheduler != storage.SchedulerK3s {
			return fmt.Errorf("storage entry %q is scheduler=%s but is mounted on a k3s app; recreate it with --scheduler k3s", pair.Entry.Name, pair.Entry.Scheduler)
		}
		if err := pair.Attachment.Validate(); err != nil {
			return fmt.Errorf("storage entry %q is mounted with an invalid attachment: %w", pair.Entry.Name, err)
		}
	}
	return nil
}

// ToProcessVolumes converts the AppMountPairs that apply to processType into
// ProcessVolumes, one per container mount. K3s app deployments reference the
// PVC by name; the PVC itself is owned by the storage entry's separate helm
// release.
//
// An empty processType names a workload that belongs to no process type - a
// cron job - and so receives default-scoped attachments only.
func ToProcessVolumes(pairs []AppMountPair, processType string) []ProcessVolume {
	volumes := []ProcessVolume{}
	for _, pair := range pairs {
		if pair.Entry == nil || pair.Attachment == nil {
			continue
		}
		if !pair.Attachment.AppliesToProcessType(processType) {
			continue
		}
		volumes = append(volumes, ProcessVolume{
			Name:      pair.Entry.Name,
			MountPath: pair.Attachment.ContainerPath,
			SubPath:   pair.Attachment.Subpath,
			ReadOnly:  pair.Attachment.Readonly,
			PersistentClaim: &ProcessVolumePersistentClaim{
				ClaimName: pair.Entry.Name,
			},
		})
	}
	return volumes
}

// processVolumesFor returns the volumes one process type's pods receive: what
// every workload in the app gets, plus the storage attachments scoped to that
// process type. The slice is freshly allocated rather than appended onto base,
// so one workload's volumes can never alias another's.
//
// Entries repeat a Name once per container path, which is what the chart wants:
// it renders a volumeMounts entry per element and a pod volume per distinct
// Name. Two different sources claiming one Name cannot be rendered that way, so
// they are rejected rather than silently collapsed to whichever came first.
func processVolumesFor(base []ProcessVolume, pairs []AppMountPair, processType string) ([]ProcessVolume, error) {
	scoped := ToProcessVolumes(pairs, processType)

	volumes := make([]ProcessVolume, 0, len(base)+len(scoped))
	volumes = append(volumes, base...)
	volumes = append(volumes, scoped...)

	sources := map[string]ProcessVolume{}
	for _, volume := range volumes {
		existing, seen := sources[volume.Name]
		if seen && !sameVolumeSource(existing, volume) {
			return nil, fmt.Errorf("volume name %q is claimed by two different sources in one pod", volume.Name)
		}
		sources[volume.Name] = volume
	}

	return volumes, nil
}

// sameVolumeSource reports whether two same-named volumes resolve to the same
// backing source and can therefore share one pod volume.
func sameVolumeSource(first ProcessVolume, second ProcessVolume) bool {
	if (first.PersistentClaim == nil) != (second.PersistentClaim == nil) {
		return false
	}
	if first.PersistentClaim != nil && *first.PersistentClaim != *second.PersistentClaim {
		return false
	}
	if (first.EmptyDir == nil) != (second.EmptyDir == nil) {
		return false
	}
	if first.EmptyDir != nil && *first.EmptyDir != *second.EmptyDir {
		return false
	}
	return true
}

// asK8sVolumeMount converts a ProcessVolume into the corev1 mount shape for
// callers that work against the Kubernetes API types directly.
func asK8sVolumeMount(v ProcessVolume) corev1.VolumeMount {
	return corev1.VolumeMount{
		Name:      v.Name,
		MountPath: v.MountPath,
		SubPath:   v.SubPath,
		ReadOnly:  v.ReadOnly,
	}
}
