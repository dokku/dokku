package scheduler_k3s

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dokku/dokku/plugins/storage"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	sigsyaml "sigs.k8s.io/yaml"
)

func TestValidateMountPairsRejectsDockerLocalEntry(t *testing.T) {
	pairs := []AppMountPair{
		{
			Entry: &storage.Entry{
				Name:      "demo-data",
				Scheduler: storage.SchedulerDockerLocal,
			},
			Attachment: &storage.Attachment{
				ContainerPath: "/data",
			},
		},
	}

	err := ValidateMountPairs(pairs)
	if err == nil {
		t.Fatal("expected error for docker-local entry, got nil")
	}
	expected := `storage entry "demo-data" is scheduler=docker-local but is mounted on a k3s app; recreate it with --scheduler k3s`
	if err.Error() != expected {
		t.Fatalf("expected error %q, got %q", expected, err.Error())
	}
}

func TestValidateMountPairsRejectsNonK3sEntry(t *testing.T) {
	pairs := []AppMountPair{
		{
			Entry: &storage.Entry{
				Name:      "demo-custom",
				Scheduler: "nomad",
			},
			Attachment: &storage.Attachment{
				ContainerPath: "/data",
			},
		},
	}

	err := ValidateMountPairs(pairs)
	if err == nil {
		t.Fatal("expected error for non-k3s entry, got nil")
	}
	expected := `storage entry "demo-custom" is scheduler=nomad but is mounted on a k3s app; recreate it with --scheduler k3s`
	if err.Error() != expected {
		t.Fatalf("expected error %q, got %q", expected, err.Error())
	}
}

// TestValidateMountPairsRejectsOutOfScopeEntry pins the reason validation is a
// separate pass: a mismatched entry scoped to a process type the caller is not
// currently building still has to fail the deploy.
func TestValidateMountPairsRejectsOutOfScopeEntry(t *testing.T) {
	pairs := []AppMountPair{
		{
			Entry: &storage.Entry{
				Name:      "demo-data",
				Scheduler: storage.SchedulerDockerLocal,
			},
			Attachment: &storage.Attachment{
				ContainerPath: "/data",
				ProcessType:   "worker",
			},
		},
	}

	if err := ValidateMountPairs(pairs); err == nil {
		t.Fatal("expected error for docker-local entry scoped to another process, got nil")
	}
}

func TestToProcessVolumesAcceptsK3sEntry(t *testing.T) {
	pairs := []AppMountPair{
		{
			Entry: &storage.Entry{
				Name:      "demo-pvc",
				Scheduler: storage.SchedulerK3s,
			},
			Attachment: &storage.Attachment{
				ContainerPath: "/app/data",
				Subpath:       "sub",
				Readonly:      true,
			},
		},
	}

	volumes := ToProcessVolumes(pairs, "web")
	if len(volumes) != 1 {
		t.Fatalf("expected 1 volume, got %d", len(volumes))
	}
	v := volumes[0]
	if v.Name != "demo-pvc" {
		t.Errorf("expected volume name demo-pvc, got %s", v.Name)
	}
	if v.MountPath != "/app/data" {
		t.Errorf("expected mount path /app/data, got %s", v.MountPath)
	}
	if v.SubPath != "sub" {
		t.Errorf("expected subpath sub, got %s", v.SubPath)
	}
	if !v.ReadOnly {
		t.Errorf("expected read only true, got %v", v.ReadOnly)
	}
	if v.PersistentClaim == nil || v.PersistentClaim.ClaimName != "demo-pvc" {
		t.Errorf("expected persistent claim name demo-pvc, got %+v", v.PersistentClaim)
	}
}

// TestToProcessVolumesCollapsesOneEntryMountedTwice covers the pod-volume
// uniqueness rule: mounting one storage entry at two container paths has to
// produce two volumeMounts and a single volume, or the API server rejects the
// chart with a duplicate volume name.
func TestToProcessVolumesCollapsesOneEntryMountedTwice(t *testing.T) {
	pairs := []AppMountPair{
		{
			Entry:      &storage.Entry{Name: "demo-pvc", Scheduler: storage.SchedulerK3s},
			Attachment: &storage.Attachment{ContainerPath: "/one", Subpath: "one"},
		},
		{
			Entry:      &storage.Entry{Name: "demo-pvc", Scheduler: storage.SchedulerK3s},
			Attachment: &storage.Attachment{ContainerPath: "/two", Subpath: "two", Readonly: true},
		},
	}

	volumes := ToProcessVolumes(pairs, "web")
	if len(volumes) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(volumes))
	}
	if volumes[0].Name != volumes[1].Name {
		t.Fatalf("expected both entries to name one volume, got %q and %q", volumes[0].Name, volumes[1].Name)
	}
	if volumes[0].MountPath != "/one" || volumes[1].MountPath != "/two" {
		t.Fatalf("expected mounts at /one and /two, got %q and %q", volumes[0].MountPath, volumes[1].MountPath)
	}
	if !volumes[1].ReadOnly || volumes[0].ReadOnly {
		t.Errorf("expected only the second mount to be read only")
	}
}

// TestProcessVolumesForRejectsSameNameDifferentSource guards the name collapse
// the chart performs: the pod volume is emitted from the first entry with a
// given name, so two different sources sharing one name would silently mount
// whichever came first. An app with a storage entry called "shmem" alongside a
// configured shm size is the way to reach it.
func TestProcessVolumesForRejectsSameNameDifferentSource(t *testing.T) {
	base := []ProcessVolume{
		{
			Name:      "shmem",
			MountPath: "/dev/shm",
			EmptyDir:  &ProcessVolumeEmptyDir{Medium: "Memory", SizeLimit: "64Mi"},
		},
	}

	pairs := []AppMountPair{
		{
			Entry:      &storage.Entry{Name: "shmem", Scheduler: storage.SchedulerK3s},
			Attachment: &storage.Attachment{ContainerPath: "/data"},
		},
	}

	if _, err := processVolumesFor(base, pairs, "web"); err == nil {
		t.Fatal("expected an error for two sources claiming one volume name, got nil")
	}
}

func TestToProcessVolumesSkipsNilPairs(t *testing.T) {
	pairs := []AppMountPair{
		{Entry: nil, Attachment: nil},
		{Entry: &storage.Entry{Name: "demo", Scheduler: storage.SchedulerK3s}, Attachment: nil},
		{Entry: nil, Attachment: &storage.Attachment{ContainerPath: "/data"}},
	}

	if volumes := ToProcessVolumes(pairs, "web"); len(volumes) != 0 {
		t.Fatalf("expected 0 volumes, got %d", len(volumes))
	}
}

// TestToProcessVolumesScopesToProcessType is the k3s half of #9059: a mount
// scoped to a named process type reaches that process and no other, while a
// default-scoped mount reaches all of them.
func TestToProcessVolumesScopesToProcessType(t *testing.T) {
	pairs := []AppMountPair{
		{
			Entry:      &storage.Entry{Name: "shared", Scheduler: storage.SchedulerK3s},
			Attachment: &storage.Attachment{ContainerPath: "/shared", ProcessType: storage.DefaultProcessType},
		},
		{
			Entry:      &storage.Entry{Name: "web-only", Scheduler: storage.SchedulerK3s},
			Attachment: &storage.Attachment{ContainerPath: "/web", ProcessType: "web"},
		},
		{
			Entry:      &storage.Entry{Name: "legacy", Scheduler: storage.SchedulerK3s},
			Attachment: &storage.Attachment{ContainerPath: "/legacy"},
		},
	}

	for _, tc := range []struct {
		processType string
		expected    []string
	}{
		{processType: "web", expected: []string{"shared", "web-only", "legacy"}},
		{processType: "worker", expected: []string{"shared", "legacy"}},
		{processType: "", expected: []string{"shared", "legacy"}},
	} {
		names := []string{}
		for _, volume := range ToProcessVolumes(pairs, tc.processType) {
			names = append(names, volume.Name)
		}
		if len(names) != len(tc.expected) {
			t.Fatalf("process type %q: expected %v, got %v", tc.processType, tc.expected, names)
		}
		for i, name := range tc.expected {
			if names[i] != name {
				t.Fatalf("process type %q: expected %v, got %v", tc.processType, tc.expected, names)
			}
		}
	}
}

// TestProcessVolumesForDoesNotAliasBase pins that each process type gets its
// own slice: appending onto a shared backing array would leak one process's
// storage mounts into another's pod spec.
func TestProcessVolumesForDoesNotAliasBase(t *testing.T) {
	base := make([]ProcessVolume, 0, 8)
	base = append(base, ProcessVolume{Name: "shmem", MountPath: "/dev/shm", EmptyDir: &ProcessVolumeEmptyDir{Medium: "Memory"}})

	pairs := []AppMountPair{
		{
			Entry:      &storage.Entry{Name: "web-only", Scheduler: storage.SchedulerK3s},
			Attachment: &storage.Attachment{ContainerPath: "/web", ProcessType: "web"},
		},
	}

	web, err := processVolumesFor(base, pairs, "web")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	worker, err := processVolumesFor(base, pairs, "worker")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(web) != 2 {
		t.Fatalf("expected web to get 2 volumes, got %d", len(web))
	}
	if len(worker) != 1 {
		t.Fatalf("expected worker to get 1 volume, got %d", len(worker))
	}
	if worker[0].Name != "shmem" {
		t.Fatalf("expected worker to keep only the base volume, got %s", worker[0].Name)
	}
	if len(base) != 1 {
		t.Fatalf("expected base to be left untouched, got %d volumes", len(base))
	}
}

func hostPathTestPV(affinity *corev1.VolumeNodeAffinity) corev1.PersistentVolume {
	return corev1.PersistentVolume{
		ObjectMeta: metav1.ObjectMeta{Name: "demo-data"},
		Spec: corev1.PersistentVolumeSpec{
			PersistentVolumeSource: corev1.PersistentVolumeSource{
				HostPath: &corev1.HostPathVolumeSource{Path: "/var/lib/demo"},
			},
			ClaimRef:     &corev1.ObjectReference{Namespace: "default", Name: "demo-data"},
			NodeAffinity: affinity,
		},
	}
}

func hostPathTestPod(name string, nodeName string, phase corev1.PodPhase, claimName string) corev1.Pod {
	return corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "default"},
		Spec: corev1.PodSpec{
			NodeName: nodeName,
			Volumes: []corev1.Volume{
				{
					Name: "data",
					VolumeSource: corev1.VolumeSource{
						PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: claimName},
					},
				},
			},
		},
		Status: corev1.PodStatus{Phase: phase},
	}
}

func TestHostPathPinNode(t *testing.T) {
	t.Run("one node", func(t *testing.T) {
		pods := []corev1.Pod{
			hostPathTestPod("web-1", "node-a", corev1.PodRunning, "demo-data"),
			hostPathTestPod("web-2", "node-a", corev1.PodRunning, "demo-data"),
			hostPathTestPod("other", "node-b", corev1.PodRunning, "other-data"),
			hostPathTestPod("old", "node-c", corev1.PodSucceeded, "demo-data"),
		}
		node, err := hostPathPinNode(hostPathTestPV(nil), pods)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if node != "node-a" {
			t.Fatalf("expected node-a, got %q", node)
		}
	})

	t.Run("several nodes", func(t *testing.T) {
		pods := []corev1.Pod{
			hostPathTestPod("web-1", "node-a", corev1.PodRunning, "demo-data"),
			hostPathTestPod("web-2", "node-b", corev1.PodRunning, "demo-data"),
		}
		node, err := hostPathPinNode(hostPathTestPV(nil), pods)
		if err == nil {
			t.Fatalf("expected an error, got node %q", node)
		}
		if !strings.Contains(err.Error(), "node-a, node-b") {
			t.Fatalf("expected error naming both nodes, got %q", err.Error())
		}
	})

	t.Run("terminating pods are not counted", func(t *testing.T) {
		terminating := hostPathTestPod("web-old", "node-b", corev1.PodRunning, "demo-data")
		terminating.DeletionTimestamp = &metav1.Time{Time: time.Now()}
		pods := []corev1.Pod{
			hostPathTestPod("web-1", "node-a", corev1.PodRunning, "demo-data"),
			terminating,
		}
		node, err := hostPathPinNode(hostPathTestPV(nil), pods)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if node != "node-a" {
			t.Fatalf("expected node-a, got %q", node)
		}
	})

	t.Run("no pods", func(t *testing.T) {
		node, err := hostPathPinNode(hostPathTestPV(nil), []corev1.Pod{
			hostPathTestPod("web-1", "", corev1.PodPending, "demo-data"),
		})
		if err == nil {
			t.Fatalf("expected an error, got node %q", node)
		}
	})

	t.Run("shared access modes are not pinned", func(t *testing.T) {
		pods := []corev1.Pod{
			hostPathTestPod("web-1", "node-a", corev1.PodRunning, "demo-data"),
		}
		for _, modes := range [][]corev1.PersistentVolumeAccessMode{
			{corev1.ReadWriteMany},
			{corev1.ReadOnlyMany},
			{corev1.ReadWriteOnce, corev1.ReadWriteMany},
		} {
			pv := hostPathTestPV(nil)
			pv.Spec.AccessModes = modes
			node, err := hostPathPinNode(pv, pods)
			if err != nil {
				t.Fatalf("unexpected error for %v: %v", modes, err)
			}
			if node != "" {
				t.Errorf("expected no node for %v, got %q", modes, node)
			}
		}
	})

	t.Run("single node access modes are pinned", func(t *testing.T) {
		pods := []corev1.Pod{
			hostPathTestPod("web-1", "node-a", corev1.PodRunning, "demo-data"),
		}
		for _, modes := range [][]corev1.PersistentVolumeAccessMode{
			{corev1.ReadWriteOnce},
			{corev1.ReadWriteOncePod},
		} {
			pv := hostPathTestPV(nil)
			pv.Spec.AccessModes = modes
			node, err := hostPathPinNode(pv, pods)
			if err != nil {
				t.Fatalf("unexpected error for %v: %v", modes, err)
			}
			if node != "node-a" {
				t.Errorf("expected node-a for %v, got %q", modes, node)
			}
		}
	})

	t.Run("storage:exec pods are not counted", func(t *testing.T) {
		exec := hostPathTestPod("dokku-storage-exec-demo-data-abcde", "node-b", corev1.PodRunning, "demo-data")
		exec.Labels = map[string]string{"dokku.com/purpose": "storage-exec"}

		node, err := hostPathPinNode(hostPathTestPV(nil), []corev1.Pod{hostPathTestPod("web-1", "node-a", corev1.PodRunning, "demo-data"), exec})
		if err != nil || node != "node-a" {
			t.Errorf("node = %q, err = %v, want node-a", node, err)
		}

		node, err = hostPathPinNode(hostPathTestPV(nil), []corev1.Pod{exec})
		if err == nil || node != "" {
			t.Errorf("node = %q, err = %v, want an error as no app pod mounts the claim", node, err)
		}
	})

	t.Run("already pinned", func(t *testing.T) {
		pods := []corev1.Pod{
			hostPathTestPod("web-1", "node-a", corev1.PodRunning, "demo-data"),
		}
		node, err := hostPathPinNode(hostPathTestPV(hostnameNodeAffinity("node-b")), pods)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if node != "" {
			t.Fatalf("expected no node for a pinned volume, got %q", node)
		}
	})
}

func renderStoragePVTemplate(t *testing.T, global map[string]interface{}) string {
	t.Helper()

	chartDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(chartDir, "templates"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	chartYAML := []byte("apiVersion: v2\nname: test\nversion: 0.0.1\n")
	if err := os.WriteFile(filepath.Join(chartDir, "Chart.yaml"), chartYAML, 0o644); err != nil {
		t.Fatalf("write Chart.yaml: %v", err)
	}

	tpl, err := templates.ReadFile("templates/storage-chart/templates/persistent-volume.yaml")
	if err != nil {
		t.Fatalf("read persistent volume template: %v", err)
	}
	if err := os.WriteFile(filepath.Join(chartDir, "templates", "persistent-volume.yaml"), tpl, 0o644); err != nil {
		t.Fatalf("write persistent volume template: %v", err)
	}

	loaded, err := loader.Load(chartDir)
	if err != nil {
		t.Fatalf("load chart: %v", err)
	}

	renderValues, err := chartutil.ToRenderValues(loaded, map[string]interface{}{"global": global}, chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, nil)
	if err != nil {
		t.Fatalf("ToRenderValues: %v", err)
	}

	rendered, err := engine.Render(loaded, renderValues)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	for name, content := range rendered {
		if filepath.Base(name) == "persistent-volume.yaml" {
			return content
		}
	}
	t.Fatalf("persistent-volume.yaml not rendered; got: %v", rendered)
	return ""
}

func TestStoragePersistentVolumeRendersExistingAffinity(t *testing.T) {
	base := map[string]interface{}{
		"entry_name": "demo-data",
		"namespace":  "default",
		"size":       "1Gi",
		"host_path":  "/var/lib/demo",
	}

	t.Run("unpinned volume has no affinity", func(t *testing.T) {
		manifest := renderStoragePVTemplate(t, base)
		if strings.Contains(manifest, "nodeAffinity") {
			t.Fatalf("expected no nodeAffinity:\n%s", manifest)
		}
	})

	t.Run("existing affinity is rendered", func(t *testing.T) {
		affinity, err := volumeNodeAffinityValues(hostnameNodeAffinity("node-a"))
		if err != nil {
			t.Fatalf("volumeNodeAffinityValues: %v", err)
		}

		global := map[string]interface{}{}
		for key, value := range base {
			global[key] = value
		}
		global["node_affinity"] = affinity
		manifest := renderStoragePVTemplate(t, global)

		var pv corev1.PersistentVolume
		if err := sigsyaml.Unmarshal([]byte(manifest), &pv); err != nil {
			t.Fatalf("unmarshal rendered persistent volume: %v\n%s", err, manifest)
		}
		if !reflect.DeepEqual(pv.Spec.NodeAffinity, hostnameNodeAffinity("node-a")) {
			t.Fatalf("rendered nodeAffinity = %+v, want hostname node-a:\n%s", pv.Spec.NodeAffinity, manifest)
		}
	})
}
