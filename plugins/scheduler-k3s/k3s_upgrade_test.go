package scheduler_k3s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/dynamic"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	k8stesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

const (
	testTarget = "v1.36.7+k3s1"
	testHash   = "hash-current"
)

// nodeOption changes a test node
type nodeOption func(node *corev1.Node)

// notReady marks a test node NotReady
func notReady(node *corev1.Node) {
	node.Status.Conditions = []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionFalse}}
}

// cordoned marks a test node unschedulable
func cordoned(node *corev1.Node) {
	node.Spec.Unschedulable = true
}

// labelled sets a label on a test node
func labelled(key string, value string) nodeOption {
	return func(node *corev1.Node) {
		node.Labels[key] = value
	}
}

// annotated sets an annotation on a test node
func annotated(key string, value string) nodeOption {
	return func(node *corev1.Node) {
		node.Annotations[key] = value
	}
}

// upgradeLabelled sets the upgrade label on a test node
var upgradeLabelled = labelled(upgradeNodeLabel, "true")

// hashLabelled sets a plan hash label on a test node
func hashLabelled(planName string, hash string) nodeOption {
	return labelled(upgradePlanHashLabelPrefix+planName, hash)
}

// testNode builds a Ready node of a role at a version
func testNode(name string, role string, version string, options ...nodeOption) corev1.Node {
	node := corev1.Node{
		ObjectMeta: metav1.ObjectMeta{
			Name:        name,
			Labels:      map[string]string{},
			Annotations: map[string]string{},
		},
		Status: corev1.NodeStatus{
			Conditions: []corev1.NodeCondition{{Type: corev1.NodeReady, Status: corev1.ConditionTrue}},
			NodeInfo:   corev1.NodeSystemInfo{KubeletVersion: version},
		},
	}
	if role == upgradeRoleServer {
		node.Labels[controlPlaneLabel] = "true"
	}
	for _, option := range options {
		option(&node)
	}
	return node
}

// jobOption changes a test job
type jobOption func(job *batchv1.Job)

// jobDeleting marks a test job as being deleted
func jobDeleting(job *batchv1.Job) {
	now := metav1.Now()
	job.DeletionTimestamp = &now
}

// jobHash sets the plan hash label of a test job
func jobHash(hash string) jobOption {
	return func(job *batchv1.Job) {
		job.Labels[upgradePlanHashLabelPrefix+job.Labels[upgradeJobPlanLabel]] = hash
	}
}

// testJob builds an upgrade job of a plan for a node, created at minute
// created, in state active, paused, complete or failed
func testJob(name string, planName string, node string, version string, created int, state string, options ...jobOption) batchv1.Job {
	job := batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:              name,
			Namespace:         upgradeNamespace,
			CreationTimestamp: metav1.NewTime(time.Date(2026, 1, 1, 0, created, 0, 0, time.UTC)),
			Labels: map[string]string{
				upgradeJobPlanLabel:                   planName,
				upgradeJobNodeLabel:                   node,
				upgradeJobVersionLabel:                mungeUpgradeVersion(version),
				upgradePlanHashLabelPrefix + planName: testHash,
			},
		},
	}
	switch state {
	case "active":
		job.Status.Active = 1
	case "complete":
		job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobComplete, Status: corev1.ConditionTrue}}
	case "failed":
		job.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}
	}
	for _, option := range options {
		option(&job)
	}
	return job
}

// testPlan builds a dokku upgrade plan
func testPlan(name string, version string) UpgradePlan {
	return UpgradePlan{
		Name:       name,
		Labels:     map[string]string{upgradeManagedByLabel: upgradeManagedByValue},
		LatestHash: testHash,
		Version:    version,
	}
}

// jobNames returns the names of jobs
func jobNames(jobs []batchv1.Job) []string {
	out := []string{}
	for _, job := range jobs {
		out = append(out, job.Name)
	}
	return out
}

func TestK3sUpgradeSteps(t *testing.T) {
	month := func(year int, month time.Month) time.Time {
		return time.Date(year, month, 15, 0, 0, 0, 0, time.UTC)
	}
	noReleases := func(ctx context.Context, minMinor uint64) ([]k3sRelease, error) {
		t.Fatalf("the releases list was read")
		return nil, nil
	}
	noChannels := func(ctx context.Context) (map[string]string, error) {
		t.Fatalf("the channels were read")
		return nil, nil
	}

	t.Run("no steps when no node is below the target", func(t *testing.T) {
		steps, err := k3sUpgradeSteps(context.Background(), testTarget, testTarget, noReleases, noChannels, false)
		if err != nil || len(steps) != 0 {
			t.Errorf("steps = %v, err = %v", steps, err)
		}
	})

	t.Run("same minor goes straight to the target without lookups", func(t *testing.T) {
		steps, err := k3sUpgradeSteps(context.Background(), "v1.36.1+k3s1", testTarget, noReleases, noChannels, false)
		if err != nil || !equalStrings(steps, []string{testTarget}) {
			t.Errorf("steps = %v, err = %v", steps, err)
		}
	})

	t.Run("one minor goes straight to the target without lookups", func(t *testing.T) {
		steps, err := k3sUpgradeSteps(context.Background(), "v1.35.4+k3s1", testTarget, noReleases, noChannels, false)
		if err != nil || !equalStrings(steps, []string{testTarget}) {
			t.Errorf("steps = %v, err = %v", steps, err)
		}
	})

	releases := []k3sRelease{
		{Tag: testTarget, Published: month(2026, time.November)},
		{Tag: "v1.35.9+k3s1", Published: month(2026, time.December)},
		{Tag: "v1.35.8+k3s1", Published: month(2026, time.October)},
		{Tag: "v1.35.7+k3s1", Published: month(2026, time.September)},
		{Tag: "v1.34.12+k3s1", Prerelease: true, Published: month(2026, time.October)},
		{Tag: "v1.34.11+k3s1", Published: month(2026, time.November)},
		{Tag: "v1.34.10+k3s2", Published: month(2026, time.October)},
		{Tag: "v1.34.10+k3s1", Published: month(2026, time.October)},
		{Tag: "v1.34.9+k3s1", Published: month(2026, time.September)},
	}
	listReleases := func(ctx context.Context, minMinor uint64) ([]k3sRelease, error) {
		return releases, nil
	}

	t.Run("intermediate minors are chosen backwards by publish month", func(t *testing.T) {
		steps, err := k3sUpgradeSteps(context.Background(), "v1.33.5+k3s1", testTarget, listReleases, noChannels, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{"v1.34.10+k3s2", "v1.35.8+k3s1", testTarget}
		if !equalStrings(steps, want) {
			t.Errorf("steps = %v, want %v", steps, want)
		}
	})

	t.Run("releases are listed back to the lowest minor", func(t *testing.T) {
		var gotMinMinor uint64
		recording := func(ctx context.Context, minMinor uint64) ([]k3sRelease, error) {
			gotMinMinor = minMinor
			return releases, nil
		}
		if _, err := k3sUpgradeSteps(context.Background(), "v1.33.5+k3s1", testTarget, recording, noChannels, false); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if gotMinMinor != 33 {
			t.Errorf("minMinor = %d, want 33", gotMinMinor)
		}
	})

	t.Run("an older patch is chosen when the newest is published after the next step", func(t *testing.T) {
		steps, err := k3sUpgradeSteps(context.Background(), "v1.34.5+k3s1", testTarget, listReleases, noChannels, false)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !equalStrings(steps, []string{"v1.35.8+k3s1", testTarget}) {
			t.Errorf("steps = %v", steps)
		}
	})

	t.Run("a target missing from the releases list does not exist", func(t *testing.T) {
		_, err := k3sUpgradeSteps(context.Background(), "v1.34.5+k3s1", "v1.36.99+k3s1", listReleases, noChannels, false)
		if err == nil || !strings.Contains(err.Error(), "does not exist") || !strings.Contains(err.Error(), "--skip-version-check") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a minor with no candidate tells the operator to step manually", func(t *testing.T) {
		_, err := k3sUpgradeSteps(context.Background(), "v1.32.5+k3s1", testTarget, listReleases, noChannels, false)
		if err == nil || !strings.Contains(err.Error(), "v1.33") || !strings.Contains(err.Error(), "--k3s-version") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"name":"stable","latest":"v1.35.9+k3s1"},{"name":"v1.34","latest":"v1.34.12+k3s1"},{"name":"v1.35","latest":"v1.35.9+k3s1"}]}`)
	}))
	defer server.Close()
	channels := func(ctx context.Context) (map[string]string, error) {
		return fetchK3sChannels(ctx, server.URL, nil)
	}

	t.Run("channel latest is used under skipVersionCheck without the releases list", func(t *testing.T) {
		steps, err := k3sUpgradeSteps(context.Background(), "v1.33.5+k3s1", testTarget, noReleases, channels, true)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := []string{"v1.34.12+k3s1", "v1.35.9+k3s1", testTarget}
		if !equalStrings(steps, want) {
			t.Errorf("steps = %v, want %v", steps, want)
		}
	})

	t.Run("a missing channel errors", func(t *testing.T) {
		_, err := k3sUpgradeSteps(context.Background(), "v1.32.5+k3s1", testTarget, noReleases, channels, true)
		if err == nil || !strings.Contains(err.Error(), "no v1.33 channel") || !strings.Contains(err.Error(), "--k3s-version") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a channel fetch failure errors", func(t *testing.T) {
		failing := func(ctx context.Context) (map[string]string, error) {
			return nil, errors.New("connection refused")
		}
		_, err := k3sUpgradeSteps(context.Background(), "v1.33.5+k3s1", testTarget, noReleases, failing, true)
		if err == nil || !strings.Contains(err.Error(), "connection refused") || !strings.Contains(err.Error(), "--k3s-version") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestIsRetryableUpgradeError(t *testing.T) {
	gr := schema.GroupResource{Group: "", Resource: "nodes"}
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "a cancelled context", err: fmt.Errorf("list: %w", context.Canceled), want: false},
		{name: "a per-call timeout", err: fmt.Errorf("list: %w", context.DeadlineExceeded), want: true},
		{name: "a missing Plan CRD", err: errPlanCRDNotFound, want: true},
		{name: "a 5xx response", err: k8serrors.NewInternalError(errors.New("restarting")), want: true},
		{name: "a 403 response", err: k8serrors.NewForbidden(gr, "", errors.New("denied")), want: false},
		{name: "a transport error", err: errors.New("connection refused"), want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRetryableUpgradeError(tc.err); got != tc.want {
				t.Errorf("isRetryableUpgradeError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestCheckStepBuildMonthsUsesReleaseList(t *testing.T) {
	month := func(year int, m time.Month) time.Time {
		return time.Date(year, m, 15, 0, 0, 0, 0, time.UTC)
	}
	fake := &fakeVersionChecker{
		releases: []k3sRelease{
			{Tag: "v1.34.5+k3s1", Published: month(2026, time.August)},
			{Tag: "v1.35.9+k3s1", Published: month(2026, time.October)},
			{Tag: testTarget, Published: month(2026, time.November)},
		},
		published: map[string]time.Time{
			"v1.33.1+k3s1": month(2026, time.July),
		},
	}
	checker := newCachingVersionChecker(fake)

	for i := 0; i < 2; i++ {
		if _, err := checker.ListReleases(context.Background(), 0); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		nodeVersions := []NodeVersion{{Name: "a", Version: "v1.34.5+k3s1"}, {Name: "b", Version: "v1.33.1+k3s1"}}
		if err := checkStepBuildMonths(context.Background(), checker, nodeVersions, []string{"v1.35.9+k3s1", testTarget}, false); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}

	want := []string{"releases", "published:v1.33.1+k3s1"}
	if !equalStrings(fake.calls, want) {
		t.Errorf("calls = %v, want %v", fake.calls, want)
	}
}

func TestCheckStepBuildMonths(t *testing.T) {
	month := func(year int, month time.Month) time.Time {
		return time.Date(year, month, 15, 0, 0, 0, 0, time.UTC)
	}
	nodes := func(versions ...string) []NodeVersion {
		out := []NodeVersion{}
		for i, version := range versions {
			out = append(out, NodeVersion{Name: fmt.Sprintf("node-%d", i), Version: version})
		}
		return out
	}

	t.Run("an intermediate published after the target is refused", func(t *testing.T) {
		checker := &fakeVersionChecker{published: map[string]time.Time{
			"v1.34.5+k3s1": month(2026, time.August),
			"v1.35.9+k3s1": month(2026, time.December),
			testTarget:     month(2026, time.November),
		}}
		err := checkStepBuildMonths(context.Background(), checker, nodes("v1.34.5+k3s1"), []string{"v1.35.9+k3s1", testTarget}, false)
		if err == nil || !strings.Contains(err.Error(), "v1.35.9+k3s1") || !strings.Contains(err.Error(), "--k3s-version") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a running node published after the first step is refused", func(t *testing.T) {
		checker := &fakeVersionChecker{published: map[string]time.Time{
			"v1.35.9+k3s1": month(2026, time.December),
			testTarget:     month(2026, time.November),
		}}
		err := checkStepBuildMonths(context.Background(), checker, nodes("v1.35.9+k3s1"), []string{testTarget}, false)
		if err == nil || !strings.Contains(err.Error(), "v1.35.9+k3s1") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a node between two steps is checked against the next step", func(t *testing.T) {
		checker := &fakeVersionChecker{published: map[string]time.Time{
			"v1.34.5+k3s1": month(2026, time.August),
			"v1.35.8+k3s1": month(2026, time.October),
			"v1.35.9+k3s1": month(2026, time.December),
			testTarget:     month(2026, time.November),
		}}
		err := checkStepBuildMonths(context.Background(), checker, nodes("v1.34.5+k3s1", "v1.35.9+k3s1"), []string{"v1.35.8+k3s1", testTarget}, false)
		if err == nil || !strings.Contains(err.Error(), "k3s v1.35.9+k3s1 was published in a later month than "+testTarget) {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("same or earlier months are allowed", func(t *testing.T) {
		checker := &fakeVersionChecker{published: map[string]time.Time{
			"v1.34.5+k3s1": month(2026, time.November),
			"v1.35.8+k3s1": month(2026, time.November),
			testTarget:     month(2026, time.November),
		}}
		if err := checkStepBuildMonths(context.Background(), checker, nodes("v1.34.5+k3s1"), []string{"v1.35.8+k3s1", testTarget}, false); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a December intermediate before a January target is allowed", func(t *testing.T) {
		checker := &fakeVersionChecker{published: map[string]time.Time{
			"v1.34.5+k3s1": month(2026, time.November),
			"v1.35.8+k3s1": month(2026, time.December),
			testTarget:     month(2027, time.January),
		}}
		if err := checkStepBuildMonths(context.Background(), checker, nodes("v1.34.5+k3s1"), []string{"v1.35.8+k3s1", testTarget}, false); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("skipped", func(t *testing.T) {
		checker := &fakeVersionChecker{}
		if err := checkStepBuildMonths(context.Background(), checker, nodes("v1.34.5+k3s1"), []string{testTarget}, true); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
		if len(checker.calls) != 0 {
			t.Errorf("calls = %v", checker.calls)
		}
	})
}

func TestPrefetchUpgradeArtifacts(t *testing.T) {
	previousDelay := DefaultRetryInitialDelay
	previousHooks := ManifestHooks
	t.Cleanup(func() {
		DefaultRetryInitialDelay = previousDelay
		ManifestHooks = previousHooks
	})
	DefaultRetryInitialDelay = time.Millisecond
	ManifestHooks = map[string]ManifestHook{
		"transformed": {Transform: func(data []byte) ([]byte, error) {
			return []byte(strings.ToUpper(string(data))), nil
		}},
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a.yaml":
			fmt.Fprint(w, "kind: a")
		case "/b.yaml":
			fmt.Fprint(w, "kind: b")
		case "/plain.yaml":
			fmt.Fprint(w, "kind: plain")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	t.Run("every file is fetched and transformed into the directory", func(t *testing.T) {
		dir := t.TempDir()
		manifests := []Manifest{
			{Name: "transformed", Version: "1.0.0", Path: server.URL + "/a.yaml"},
			{Name: "transformed", Version: "1.0.0", Path: server.URL + "/b.yaml"},
			{Name: "plain", Version: "1.0.0", Path: server.URL + "/plain.yaml"},
		}
		prefetched, err := prefetchUpgradeArtifacts(context.Background(), manifests, dir)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		want := map[string]string{"/a.yaml": "KIND: A", "/b.yaml": "KIND: B", "/plain.yaml": "kind: plain"}
		for suffix, contents := range want {
			path, ok := prefetched[server.URL+suffix]
			if !ok {
				t.Fatalf("%s was not prefetched: %v", suffix, prefetched)
			}
			if filepath.Dir(path) != dir {
				t.Errorf("%s was written outside the directory: %s", suffix, path)
			}
			data, err := os.ReadFile(path)
			if err != nil || string(data) != contents {
				t.Errorf("%s = %q, %v, want %q", suffix, data, err, contents)
			}
		}

		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 3 {
			t.Errorf("directory holds %d files, want 3: %v", len(entries), err)
		}
	})

	t.Run("one unreachable file fails the prefetch", func(t *testing.T) {
		manifests := []Manifest{
			{Name: "plain", Version: "1.0.0", Path: server.URL + "/plain.yaml"},
			{Name: "plain", Version: "1.0.0", Path: server.URL + "/missing.yaml"},
		}
		if _, err := prefetchUpgradeArtifacts(context.Background(), manifests, t.TempDir()); err == nil {
			t.Fatalf("expected an error")
		}
	})
}

func TestCheckNodeVersions(t *testing.T) {
	nodes := []NodeVersion{
		{Name: "a", Version: "v1.35.4+k3s2"},
		{Name: "b", Version: "v1.35.4+k3s1"},
		{Name: "c", Version: "v1.36.1+k3s1"},
	}

	t.Run("returns the lowest version comparing respins", func(t *testing.T) {
		lowest, err := checkNodeVersions(nodes, nil, testTarget)
		if err != nil || lowest != "v1.35.4+k3s1" {
			t.Errorf("lowest = %q, err = %v", lowest, err)
		}
	})

	t.Run("refuses a node newer than the target", func(t *testing.T) {
		_, err := checkNodeVersions(append(nodes, NodeVersion{Name: "d", Version: "v1.36.7+k3s2"}), nil, testTarget)
		if err == nil || !strings.Contains(err.Error(), "d (v1.36.7+k3s2)") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("refuses a leftover plan above the target", func(t *testing.T) {
		_, err := checkNodeVersions(nodes, []UpgradePlan{testPlan(upgradeServerPlanName, "v1.36.8+k3s1")}, testTarget)
		if err == nil || !strings.Contains(err.Error(), "--k3s-version v1.36.8+k3s1") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("names the highest of two leftover plans above the target", func(t *testing.T) {
		plans := []UpgradePlan{testPlan(upgradeServerPlanName, "v1.36.8+k3s1"), testPlan(upgradeAgentPlanName, "v1.37.1+k3s1")}
		_, err := checkNodeVersions(nodes, plans, testTarget)
		if err == nil || !strings.Contains(err.Error(), "--k3s-version v1.37.1+k3s1") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("allows a leftover plan at or below the target", func(t *testing.T) {
		plans := []UpgradePlan{testPlan(upgradeServerPlanName, testTarget), testPlan(upgradeAgentPlanName, "v1.36.1+k3s1")}
		if _, err := checkNodeVersions(nodes, plans, testTarget); err != nil {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestActiveUpgradeJobs(t *testing.T) {
	jobs := []batchv1.Job{
		testJob("running", upgradeServerPlanName, "a", testTarget, 1, "active"),
		testJob("paused", upgradeServerPlanName, "b", testTarget, 1, "paused"),
		testJob("complete", upgradeServerPlanName, "c", testTarget, 1, "complete"),
		testJob("failed", upgradeServerPlanName, "d", testTarget, 1, "failed"),
	}
	if got := jobNames(activeUpgradeJobs(jobs)); !equalStrings(got, []string{"running", "paused"}) {
		t.Errorf("active = %v", got)
	}
}

func TestInFlight(t *testing.T) {
	plans := []UpgradePlan{testPlan(upgradeServerPlanName, testTarget)}

	cases := []struct {
		name  string
		plans []UpgradePlan
		jobs  []batchv1.Job
		nodes []corev1.Node
		want  []string
	}{
		{
			name:  "a paused job is in flight",
			plans: plans,
			jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "paused")},
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, "v1.35.4+k3s1")},
			want:  []string{"a"},
		},
		{
			name:  "an unfinished job on a NotReady node is in flight",
			plans: plans,
			jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "active")},
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, testTarget, notReady)},
			want:  []string{"a"},
		},
		{
			name:  "a succeeded job without the hash label is in flight",
			plans: plans,
			jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "complete")},
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, testTarget)},
			want:  []string{"a"},
		},
		{
			name:  "a succeeded job with a stale hash label is in flight",
			plans: plans,
			jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "complete")},
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, testTarget, hashLabelled(upgradeServerPlanName, "stale"))},
			want:  []string{"a"},
		},
		{
			name:  "an older succeeded job with a stale hash is ignored when the newer matches",
			plans: plans,
			jobs: []batchv1.Job{
				testJob("old", upgradeServerPlanName, "a", testTarget, 1, "complete", jobHash("stale")),
				testJob("new", upgradeServerPlanName, "a", testTarget, 2, "complete"),
			},
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, testTarget, hashLabelled(upgradeServerPlanName, testHash))},
			want:  []string{},
		},
		{
			name:  "a succeeded job with a matching hash on a node cordoned by someone else is not in flight",
			plans: plans,
			jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "complete")},
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, testTarget, cordoned, hashLabelled(upgradeServerPlanName, testHash))},
			want:  []string{},
		},
		{
			name:  "a failed newest job is not in flight",
			plans: plans,
			jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "failed")},
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, "v1.35.4+k3s1", cordoned)},
			want:  []string{},
		},
		{
			name:  "a labelled node waiting for a job is not in flight",
			plans: plans,
			jobs:  []batchv1.Job{},
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, "v1.35.4+k3s1", upgradeLabelled)},
			want:  []string{},
		},
		{
			name:  "no plans and no jobs",
			plans: nil,
			jobs:  nil,
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, "v1.35.4+k3s1")},
			want:  []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := inFlight(tc.plans, tc.jobs, tc.nodes); !equalStrings(got, tc.want) {
				t.Errorf("inFlight = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCurrentUpgradeJobs(t *testing.T) {
	plans := []UpgradePlan{testPlan(upgradeServerPlanName, testTarget)}
	jobs := []batchv1.Job{
		testJob("current", upgradeServerPlanName, "a", testTarget, 1, "complete"),
		testJob("finished-deleting", upgradeServerPlanName, "b", testTarget, 1, "complete", jobDeleting),
		testJob("running-deleting", upgradeServerPlanName, "c", testTarget, 1, "active", jobDeleting),
		testJob("old-version", upgradeServerPlanName, "d", "v1.35.4+k3s1", 1, "active"),
		testJob("deleted-plan", upgradeAgentPlanName, "e", testTarget, 1, "complete", jobHash("stale")),
		testJob("older", upgradeServerPlanName, "f", testTarget, 1, "failed"),
		testJob("newer", upgradeServerPlanName, "f", testTarget, 2, "active"),
	}

	got := jobNames(currentUpgradeJobs(plans, jobs))
	want := []string{"current", "running-deleting", "newer"}
	if !equalStrings(got, want) {
		t.Errorf("current = %v, want %v", got, want)
	}

	nodes := []corev1.Node{testNode("e", upgradeRoleAgent, testTarget)}
	if got := inFlight(plans, jobs[4:5], nodes); len(got) != 0 {
		t.Errorf("a job of a deleted plan held inFlight: %v", got)
	}
}

func TestNeedsSettling(t *testing.T) {
	plans := []UpgradePlan{testPlan(upgradeServerPlanName, testTarget)}
	clean := []corev1.Node{testNode("a", upgradeRoleServer, testTarget)}

	if needsSettling(nil, nil, clean) {
		t.Errorf("a clean cluster needs settling")
	}
	if !needsSettling(plans, nil, clean) {
		t.Errorf("a dokku plan does not need settling")
	}
	if !needsSettling(nil, nil, []corev1.Node{testNode("a", upgradeRoleServer, testTarget, upgradeLabelled)}) {
		t.Errorf("an upgrade label does not need settling")
	}
	if !needsSettling(nil, nil, []corev1.Node{testNode("a", upgradeRoleServer, testTarget, annotated(upgradeUncordonAnnotation, "true"))}) {
		t.Errorf("an uncordon annotation does not need settling")
	}
	if needsSettling(nil, []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "failed")}, clean) {
		t.Errorf("a failed job of a deleted plan needs settling")
	}
	if !needsSettling(nil, []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "complete", jobDeleting)}, clean) {
		t.Errorf("a dokku job being deleted does not need settling")
	}
}

func TestSettleWaitDone(t *testing.T) {
	plans := []UpgradePlan{testPlan(upgradeServerPlanName, testTarget)}
	succeeded := []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "complete")}

	if !settleWaitDone([]string{"a"}, plans, succeeded, []corev1.Node{testNode("a", upgradeRoleServer, testTarget, hashLabelled(upgradeServerPlanName, testHash))}) {
		t.Errorf("nothing in flight and every start node Ready is not done")
	}

	restarting := []corev1.Node{
		testNode("a", upgradeRoleServer, testTarget, notReady, hashLabelled(upgradeServerPlanName, testHash)),
		testNode("b", upgradeRoleAgent, "v1.35.4+k3s1"),
	}
	if settleWaitDone([]string{"a"}, plans, succeeded, restarting) {
		t.Errorf("a NotReady node passed as start with a succeeded current job is done")
	}

	failed := []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "failed")}
	if !settleWaitDone([]string{"a"}, plans, failed, []corev1.Node{testNode("a", upgradeRoleServer, "v1.35.4+k3s1", notReady)}) {
		t.Errorf("a NotReady start node whose job failed holds the wait")
	}

	active := []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "active")}
	if settleWaitDone(nil, plans, active, []corev1.Node{testNode("a", upgradeRoleServer, "v1.35.4+k3s1")}) {
		t.Errorf("something in flight is done")
	}
}

func TestSUCDeploymentChecks(t *testing.T) {
	replicas := func(value *int32) appsv1.Deployment {
		return appsv1.Deployment{Spec: appsv1.DeploymentSpec{Replicas: value}}
	}
	if !sucNeedsRestore(replicas(ptr.To(int32(0)))) {
		t.Errorf("0 replicas does not need restoring")
	}
	if sucNeedsRestore(replicas(ptr.To(int32(1)))) {
		t.Errorf("1 replica needs restoring")
	}
	if sucNeedsRestore(replicas(nil)) {
		t.Errorf("unset replicas needs restoring")
	}

	tolerations := func(tolerations ...corev1.Toleration) appsv1.Deployment {
		deployment := appsv1.Deployment{}
		deployment.Spec.Template.Spec.Tolerations = tolerations
		return deployment
	}
	if !sucHasUnschedulableToleration(tolerations(sucUnschedulableToleration)) {
		t.Errorf("present toleration not found")
	}
	if sucHasUnschedulableToleration(tolerations()) {
		t.Errorf("absent toleration found")
	}
	other := sucUnschedulableToleration
	other.Effect = corev1.TaintEffectNoExecute
	if sucHasUnschedulableToleration(tolerations(other)) {
		t.Errorf("a toleration with another effect counts")
	}
}

func TestCheckSUCStopped(t *testing.T) {
	stopped := &fakeSUC{replicas: 0}
	run := &k3sUpgradeRun{clientset: stopped.clientset()}
	if err := run.checkSUCStopped(context.Background()); err != nil {
		t.Errorf("a stopped controller returned %v", err)
	}

	restarted := &fakeSUC{replicas: 1}
	run = &k3sUpgradeRun{clientset: restarted.clientset()}
	err := run.checkSUCStopped(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Re-run 'dokku scheduler-k3s:upgrade'") || !strings.Contains(err.Error(), "from another Dokku server") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestStrandedUpgradeNodes(t *testing.T) {
	plans := []UpgradePlan{testPlan(upgradeServerPlanName, testTarget), testPlan(upgradeAgentPlanName, testTarget)}
	old := "v1.35.4+k3s1"

	cases := []struct {
		name  string
		jobs  []batchv1.Job
		nodes []corev1.Node
		want  []string
	}{
		{
			name: "a cordoned node whose newest job failed is listed, labelled or not",
			jobs: []batchv1.Job{
				testJob("j1", upgradeServerPlanName, "a", testTarget, 1, "failed"),
				testJob("j2", upgradeAgentPlanName, "b", testTarget, 1, "failed"),
			},
			nodes: []corev1.Node{
				testNode("a", upgradeRoleServer, old, cordoned, upgradeLabelled),
				testNode("b", upgradeRoleAgent, old, cordoned),
			},
			want: []string{"a", "b"},
		},
		{
			name:  "a labelled cordoned node with a current hash and no job is not listed",
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, testTarget, cordoned, upgradeLabelled, hashLabelled(upgradeServerPlanName, testHash))},
			want:  []string{},
		},
		{
			name:  "a labelled cordoned node with no job is listed",
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, old, cordoned, upgradeLabelled)},
			want:  []string{"a"},
		},
		{
			name:  "an unlabelled cordoned node with the uncordon annotation is listed",
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, old, cordoned, annotated(upgradeUncordonAnnotation, "true"))},
			want:  []string{"a"},
		},
		{
			name: "a node cordoned after a succeeded newest job is not listed, labelled or not",
			jobs: []batchv1.Job{
				testJob("j1", upgradeServerPlanName, "a", testTarget, 1, "complete"),
				testJob("j2", upgradeAgentPlanName, "b", testTarget, 1, "complete"),
			},
			nodes: []corev1.Node{
				testNode("a", upgradeRoleServer, testTarget, cordoned, upgradeLabelled),
				testNode("b", upgradeRoleAgent, testTarget, cordoned),
			},
			want: []string{},
		},
		{
			name:  "an unlabelled, unannotated cordoned node with no job is not listed",
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, old, cordoned)},
			want:  []string{},
		},
		{
			name:  "a schedulable annotated node is not listed",
			nodes: []corev1.Node{testNode("a", upgradeRoleServer, old, annotated(upgradeUncordonAnnotation, "true"))},
			want:  []string{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := strandedUpgradeNodes(plans, currentUpgradeJobs(plans, tc.jobs), tc.nodes)
			if !equalStrings(got, tc.want) {
				t.Errorf("stranded = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCheckNodeReadiness(t *testing.T) {
	plans := []UpgradePlan{testPlan(upgradeServerPlanName, testTarget)}
	versions := func(nodes []corev1.Node) []NodeVersion {
		out := []NodeVersion{}
		for _, node := range nodes {
			out = append(out, NodeVersion{Name: node.Name, Version: node.Status.NodeInfo.KubeletVersion, Ready: nodeReady(node), Deleting: node.DeletionTimestamp != nil})
		}
		return out
	}

	t.Run("a NotReady node is refused", func(t *testing.T) {
		nodes := []corev1.Node{testNode("a", upgradeRoleServer, testTarget, notReady)}
		_, err := checkNodeReadiness(versions(nodes), nil, nil, nodes)
		if err == nil || !strings.Contains(err.Error(), "Node a is NotReady") || !strings.Contains(err.Error(), "cluster:remove --force") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a deleting node is refused", func(t *testing.T) {
		_, err := checkNodeReadiness([]NodeVersion{{Name: "a", Version: testTarget, Ready: true, Deleting: true}}, nil, nil, nil)
		if err == nil || !strings.Contains(err.Error(), "Node a is being deleted") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("a NotReady node with an unfinished job is exempt", func(t *testing.T) {
		nodes := []corev1.Node{testNode("a", upgradeRoleServer, testTarget, notReady), testNode("b", upgradeRoleAgent, testTarget)}
		jobs := []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "active")}
		exempt, err := checkNodeReadiness(versions(nodes), plans, jobs, nodes)
		if err != nil || !equalStrings(exempt, []string{"a"}) {
			t.Errorf("exempt = %v, err = %v", exempt, err)
		}
	})

	t.Run("a NotReady node with a succeeded job not yet processed is exempt", func(t *testing.T) {
		nodes := []corev1.Node{testNode("a", upgradeRoleServer, testTarget, notReady)}
		jobs := []batchv1.Job{testJob("j", upgradeServerPlanName, "a", testTarget, 1, "complete")}
		exempt, err := checkNodeReadiness(versions(nodes), plans, jobs, nodes)
		if err != nil || !equalStrings(exempt, []string{"a"}) {
			t.Errorf("exempt = %v, err = %v", exempt, err)
		}
	})

	t.Run("a NotReady node waiting for a job is refused", func(t *testing.T) {
		nodes := []corev1.Node{testNode("a", upgradeRoleServer, "v1.35.4+k3s1", notReady, upgradeLabelled)}
		_, err := checkNodeReadiness(versions(nodes), plans, nil, nodes)
		if err == nil {
			t.Errorf("expected an error")
		}
	})
}

func TestFailedUpgradeJobs(t *testing.T) {
	plans := []UpgradePlan{testPlan(upgradeServerPlanName, testTarget)}
	jobs := []batchv1.Job{
		testJob("failed", upgradeServerPlanName, "a", testTarget, 1, "failed"),
		testJob("complete", upgradeServerPlanName, "b", testTarget, 1, "complete"),
		testJob("active", upgradeServerPlanName, "c", testTarget, 1, "active"),
	}
	failed := failedUpgradeJobs(currentUpgradeJobs(plans, jobs))
	if len(failed) != 1 || failed[0].Name != "failed" || failed[0].Labels[upgradeJobNodeLabel] != "a" {
		t.Errorf("failed = %v", jobNames(failed))
	}
}

func TestCheckUpgradeCluster(t *testing.T) {
	k3sNodes := []NodeVersion{{Name: "a", Version: testTarget}}

	err := checkUpgradeCluster([]NodeVersion{{Name: "a", Version: testTarget}, {Name: "b", Version: "v1.30.2-eks-1234567"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "Only dokku-managed k3s clusters can be upgraded") {
		t.Errorf("unexpected error: %v", err)
	}

	foreign := UpgradePlan{Name: "k3s-server", Labels: map[string]string{}}
	err = checkUpgradeCluster(k3sNodes, []UpgradePlan{foreign, testPlan(upgradeServerPlanName, testTarget)})
	if err == nil || !strings.Contains(err.Error(), "k3s-server") {
		t.Errorf("unexpected error: %v", err)
	}

	if err := checkUpgradeCluster(k3sNodes, []UpgradePlan{testPlan(upgradeServerPlanName, testTarget)}); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestWaitForPodsGone(t *testing.T) {
	previous := upgradePollInterval
	t.Cleanup(func() { upgradePollInterval = previous })
	upgradePollInterval = time.Millisecond

	clientset := fake.NewSimpleClientset(&corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "apply-dokku-k3s-server-on-a",
			Namespace: upgradeNamespace,
			Labels: map[string]string{
				"upgrade.cattle.io/controller": "system-upgrade-controller",
				upgradeJobPlanLabel:            upgradeServerPlanName,
			},
		},
		Status: corev1.PodStatus{Phase: corev1.PodSucceeded},
	})

	if err := waitForPodsGone(context.Background(), time.Now().Add(50*time.Millisecond), clientset, upgradeNamespace, sucPodSelector); err != nil {
		t.Errorf("a finished upgrade job pod held the wait: %v", err)
	}
}

func TestBuildK3sUpgradePlan(t *testing.T) {
	spec := func(plan *unstructured.Unstructured) map[string]interface{} {
		value, _, _ := unstructured.NestedMap(plan.Object, "spec")
		return value
	}

	t.Run("server plan cordons with tolerations and the upgrade label selector", func(t *testing.T) {
		plan := buildK3sUpgradePlan(upgradeRoleServer, upgradePlanInput{Concurrency: 3, Version: testTarget})
		if plan.GetName() != upgradeServerPlanName || plan.GetNamespace() != upgradeNamespace || plan.GetLabels()[upgradeManagedByLabel] != upgradeManagedByValue {
			t.Errorf("metadata = %v", plan.Object["metadata"])
		}
		s := spec(plan)
		if s["cordon"] != true || s["drain"] != nil {
			t.Errorf("cordon = %v, drain = %v", s["cordon"], s["drain"])
		}
		if s["concurrency"] != int64(1) {
			t.Errorf("server concurrency = %v", s["concurrency"])
		}
		if s["version"] != testTarget || s["serviceAccountName"] != upgradeServiceAccount {
			t.Errorf("spec = %v", s)
		}
		expressions, _, _ := unstructured.NestedSlice(plan.Object, "spec", "nodeSelector", "matchExpressions")
		if len(expressions) != 2 || expressions[1].(map[string]interface{})["key"] != upgradeNodeLabel {
			t.Errorf("selector = %v", expressions)
		}
		assertTolerateEveryTaint(t, plan)
		if s["prepare"] != nil || s["window"] != nil {
			t.Errorf("unexpected prepare or window: %v", s)
		}
	})

	t.Run("agent plan drains with a string timeout, concurrency and window", func(t *testing.T) {
		plan := buildK3sUpgradePlan(upgradeRoleAgent, upgradePlanInput{
			Concurrency:     3,
			Drain:           true,
			Version:         testTarget,
			WindowDays:      []string{"Mon", "tuesday"},
			WindowStartTime: "01:00",
			WindowEndTime:   "04:00",
			WindowTimeZone:  "Europe/Paris",
		})
		s := spec(plan)
		if s["cordon"] != nil {
			t.Errorf("cordon set with drain")
		}
		timeout, _, _ := unstructured.NestedString(plan.Object, "spec", "drain", "timeout")
		if timeout != "5m" {
			t.Errorf("drain timeout = %v", timeout)
		}
		if s["concurrency"] != int64(3) {
			t.Errorf("concurrency = %v", s["concurrency"])
		}
		days, _, _ := unstructured.NestedStringSlice(plan.Object, "spec", "window", "days")
		if !equalStrings(days, []string{"mon", "tuesday"}) {
			t.Errorf("days = %v", days)
		}
		zone, _, _ := unstructured.NestedString(plan.Object, "spec", "window", "timeZone")
		if zone != "Europe/Paris" {
			t.Errorf("time zone = %v", zone)
		}
		expressions, _, _ := unstructured.NestedSlice(plan.Object, "spec", "nodeSelector", "matchExpressions")
		if expressions[0].(map[string]interface{})["operator"] != "DoesNotExist" {
			t.Errorf("selector = %v", expressions)
		}
		if s["prepare"] != nil {
			t.Errorf("prepare set without the flag")
		}
		assertTolerateEveryTaint(t, plan)
	})

	t.Run("prepare only with --no-wait and an applied server phase", func(t *testing.T) {
		plan := buildK3sUpgradePlan(upgradeRoleAgent, newUpgradePlanInput(map[string]string{}, testTarget, true))
		args, _, _ := unstructured.NestedStringSlice(plan.Object, "spec", "prepare", "args")
		if !equalStrings(args, []string{"prepare", upgradeServerPlanName}) {
			t.Errorf("prepare args = %v", args)
		}
		server := buildK3sUpgradePlan(upgradeRoleServer, newUpgradePlanInput(map[string]string{}, testTarget, true))
		if spec(server)["prepare"] != nil {
			t.Errorf("server plan has prepare")
		}
		if _, ok := spec(server)["jobActiveDeadlineSecs"]; ok {
			t.Errorf("server plan has jobActiveDeadlineSecs")
		}
	})

	t.Run("a prepared agent plan sets a job deadline covering the server phase", func(t *testing.T) {
		cases := []struct {
			timeout time.Duration
			want    int64
		}{
			{timeout: 0, want: 900},
			{timeout: 5 * time.Minute, want: 900},
			{timeout: 30 * time.Minute, want: 1800},
			{timeout: 90*time.Minute + 500*time.Millisecond, want: 5401},
		}
		for _, tc := range cases {
			input := newUpgradePlanInput(map[string]string{}, testTarget, true)
			input.PrepareTimeout = tc.timeout
			plan := buildK3sUpgradePlan(upgradeRoleAgent, input)
			got, found, err := unstructured.NestedInt64(plan.Object, "spec", "jobActiveDeadlineSecs")
			if err != nil || !found || got != tc.want {
				t.Errorf("timeout %s: jobActiveDeadlineSecs = %d (found %v, err %v), want %d", tc.timeout, got, found, err, tc.want)
			}
		}

		input := newUpgradePlanInput(map[string]string{}, testTarget, false)
		input.PrepareTimeout = time.Hour
		plan := buildK3sUpgradePlan(upgradeRoleAgent, input)
		if _, ok := spec(plan)["jobActiveDeadlineSecs"]; ok {
			t.Errorf("unprepared agent plan has jobActiveDeadlineSecs")
		}
	})
}

// assertTolerateEveryTaint checks that a Plan has a single toleration with
// no key and no effect, which tolerates every taint
func assertTolerateEveryTaint(t *testing.T, plan *unstructured.Unstructured) {
	t.Helper()
	tolerations, _, _ := unstructured.NestedSlice(plan.Object, "spec", "tolerations")
	if len(tolerations) != 1 {
		t.Fatalf("tolerations = %v, want a single toleration", tolerations)
	}
	toleration := tolerations[0].(map[string]interface{})
	if toleration["operator"] != "Exists" || toleration["key"] != nil || toleration["effect"] != nil {
		t.Errorf("toleration = %v, want operator Exists without a key or effect", toleration)
	}
}

func TestPostSettleDeadline(t *testing.T) {
	far := time.Now().Add(time.Hour)
	run := &k3sUpgradeRun{deadline: far}
	if got := run.postSettleDeadline(); !got.Equal(far) {
		t.Errorf("postSettleDeadline = %v, want the run deadline %v", got, far)
	}

	run.deadline = time.Now().Add(-time.Minute)
	before := time.Now()
	got := run.postSettleDeadline()
	if got.Before(before.Add(upgradePostSettleMinimum)) {
		t.Errorf("postSettleDeadline = %v, want at least %s from now", got, upgradePostSettleMinimum)
	}
}

func TestWaitForDrainBlockersRetriesTransientErrors(t *testing.T) {
	fastPolls(t)
	client := fake.NewSimpleClientset()
	lists := 0
	client.PrependReactor("list", "poddisruptionbudgets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		lists++
		if lists == 1 {
			return true, nil, k8serrors.NewServiceUnavailable("restarting")
		}
		return false, nil, nil
	})
	run := &k3sUpgradeRun{clientset: KubernetesClient{Client: client}, deadline: time.Now().Add(time.Minute), target: testTarget}

	nodeVersions := []NodeVersion{{Name: "old", Version: "v1.35.4+k3s1"}}
	if err := run.waitForDrainBlockers(context.Background(), nodeVersions); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if lists != 2 {
		t.Errorf("pod disruption budget lists = %d, want 2", lists)
	}
}

func TestStopSUCPastDeadline(t *testing.T) {
	fastPolls(t)
	suc := &fakeSUC{replicas: 1}
	clientset := suc.clientset()
	lists := 0
	clientset.Client.(*fake.Clientset).PrependReactor("list", "pods", func(action k8stesting.Action) (bool, runtime.Object, error) {
		lists++
		if lists == 1 {
			return true, &corev1.PodList{Items: []corev1.Pod{{ObjectMeta: metav1.ObjectMeta{
				Name:      "suc",
				Namespace: upgradeNamespace,
				Labels:    map[string]string{"app.kubernetes.io/name": "system-upgrade-controller", "app.kubernetes.io/component": "controller"},
			}}}}, nil
		}
		return true, &corev1.PodList{}, nil
	})
	run := &k3sUpgradeRun{clientset: clientset, deadline: time.Now().Add(-time.Minute)}

	if err := run.stopSUC(context.Background()); err != nil {
		t.Fatalf("stopping system-upgrade-controller after the settle deadline failed: %v", err)
	}
	if lists != 2 {
		t.Errorf("pod lists = %d, want 2", lists)
	}
	if suc.replicas != 0 {
		t.Errorf("replicas = %d, want 0", suc.replicas)
	}
}

func TestNodesToLabel(t *testing.T) {
	nodes := []corev1.Node{
		testNode("s1", upgradeRoleServer, "v1.36.7+k3s1"),
		testNode("s2", upgradeRoleServer, "v1.35.4+k3s1"),
		testNode("a1", upgradeRoleAgent, "v1.36.7+k3s1"),
		testNode("a2", upgradeRoleAgent, "v1.36.8+k3s1"),
	}

	if got := nodesToLabel(nodes, upgradeRoleServer, "v1.36.7+k3s2"); !equalStrings(got, []string{"s1", "s2"}) {
		t.Errorf("servers = %v", got)
	}
	if got := nodesToLabel(nodes, upgradeRoleAgent, "v1.36.7+k3s2"); !equalStrings(got, []string{"a1"}) {
		t.Errorf("agents = %v", got)
	}
	if got := nodesToLabel(nodes, upgradeRoleAgent, "v1.36.7+k3s1"); len(got) != 0 {
		t.Errorf("nothing to label = %v", got)
	}
}

func TestCordonedNodesToUncordon(t *testing.T) {
	nodes := []corev1.Node{
		testNode("s1", upgradeRoleServer, "v1.35.4+k3s1", cordoned),
		testNode("s2", upgradeRoleServer, "v1.35.4+k3s1"),
		testNode("a1", upgradeRoleAgent, "v1.35.4+k3s1", cordoned),
		testNode("a2", upgradeRoleAgent, testTarget, cordoned),
		testNode("a3", upgradeRoleAgent, "v1.35.4+k3s1", cordoned, upgradeLabelled),
	}

	if got := cordonedNodesToUncordon(nodes, testTarget); !equalStrings(got, []string{"a1", "s1"}) {
		t.Errorf("cordoned nodes = %v, want [a1 s1]", got)
	}
	if got := cordonedNodesToUncordon(nodes, "v1.35.4+k3s1"); len(got) != 0 {
		t.Errorf("cordoned nodes at the version = %v, want none", got)
	}
}

func TestUpgradeSettled(t *testing.T) {
	plan := testPlan(upgradeServerPlanName, testTarget)
	done := testJob("j", upgradeServerPlanName, "s1", testTarget, 1, "complete")
	current := hashLabelled(upgradeServerPlanName, testHash)

	cases := []struct {
		name  string
		nodes []corev1.Node
		jobs  []batchv1.Job
		want  bool
	}{
		{
			name:  "labelled node at the version with a current hash but NotReady",
			nodes: []corev1.Node{testNode("s1", upgradeRoleServer, testTarget, upgradeLabelled, current, notReady)},
			jobs:  []batchv1.Job{done},
			want:  false,
		},
		{
			name:  "version reached with the job active",
			nodes: []corev1.Node{testNode("s1", upgradeRoleServer, testTarget, upgradeLabelled, current)},
			jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "s1", testTarget, 1, "active")},
			want:  false,
		},
		{
			name:  "job done but the hash label missing",
			nodes: []corev1.Node{testNode("s1", upgradeRoleServer, testTarget, upgradeLabelled)},
			jobs:  []batchv1.Job{done},
			want:  false,
		},
		{
			name:  "job done but the hash label stale",
			nodes: []corev1.Node{testNode("s1", upgradeRoleServer, testTarget, upgradeLabelled, hashLabelled(upgradeServerPlanName, "stale"))},
			jobs:  []batchv1.Job{done},
			want:  false,
		},
		{
			name:  "job done, version reached and hash current",
			nodes: []corev1.Node{testNode("s1", upgradeRoleServer, testTarget, upgradeLabelled, current)},
			jobs:  []batchv1.Job{done},
			want:  true,
		},
		{
			name:  "version not reached",
			nodes: []corev1.Node{testNode("s1", upgradeRoleServer, "v1.35.4+k3s1", upgradeLabelled)},
			jobs:  []batchv1.Job{},
			want:  false,
		},
		{
			name: "agents labelled in an earlier step are ignored during a server phase",
			nodes: []corev1.Node{
				testNode("s1", upgradeRoleServer, testTarget, upgradeLabelled, current),
				testNode("a1", upgradeRoleAgent, "v1.35.4+k3s1", upgradeLabelled, notReady),
			},
			jobs: []batchv1.Job{done},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := upgradeSettled(tc.nodes, tc.jobs, plan, testTarget); got != tc.want {
				t.Errorf("settled = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestValidateUpgradeProperty(t *testing.T) {
	valid := map[string][]string{
		"upgrade-concurrency":       {"1", "5"},
		"upgrade-drain":             {"true", "false"},
		"upgrade-window-days":       {"0", "6", "mon", "Monday,TUE, sa"},
		"upgrade-window-start-time": {"00:00", "23:59"},
		"upgrade-window-end-time":   {"04:30"},
		"upgrade-window-time-zone":  {"UTC", "Europe/Paris"},
	}
	invalid := map[string][]string{
		"upgrade-concurrency":       {"0", "-1", "two"},
		"upgrade-drain":             {"yes"},
		"upgrade-window-days":       {"7", "funday", "mon,"},
		"upgrade-window-start-time": {"24:00", "1:00", "noon"},
		"upgrade-window-end-time":   {"12:60"},
		"upgrade-window-time-zone":  {"Not/AZone", "Local"},
	}

	for key, values := range valid {
		for _, value := range values {
			if _, err := validateUpgradeProperty(key, value); err != nil {
				t.Errorf("validateUpgradeProperty(%q, %q) = %v", key, value, err)
			}
		}
		if normalized, err := validateUpgradeProperty(key, ""); err != nil || normalized != "" {
			t.Errorf("an empty %s was not accepted: %q, %v", key, normalized, err)
		}
	}
	for key, values := range invalid {
		for _, value := range values {
			if _, err := validateUpgradeProperty(key, value); err == nil {
				t.Errorf("validateUpgradeProperty(%q, %q) returned no error", key, value)
			}
		}
	}

	normalized, err := validateUpgradeProperty("upgrade-window-days", "Monday,TUE, sa")
	if err != nil || normalized != "monday,tue,sa" {
		t.Errorf("days stored as %q, %v", normalized, err)
	}
}

func TestValidateUpgradeWindow(t *testing.T) {
	if err := validateUpgradeWindow(map[string]string{}); err != nil {
		t.Errorf("empty window: %v", err)
	}
	complete := map[string]string{"upgrade-window-days": "mon", "upgrade-window-start-time": "01:00", "upgrade-window-end-time": "04:00"}
	if err := validateUpgradeWindow(complete); err != nil {
		t.Errorf("complete window: %v", err)
	}
	partial := map[string]string{"upgrade-window-days": "mon"}
	if err := validateUpgradeWindow(partial); err == nil || !strings.Contains(err.Error(), "upgrade-window-start-time") {
		t.Errorf("partial window: %v", err)
	}
	zoneOnly := map[string]string{"upgrade-window-time-zone": "UTC"}
	if err := validateUpgradeWindow(zoneOnly); err == nil {
		t.Errorf("a time zone alone was accepted")
	}
}

// drainFixture builds the drain check input for a node below the target and a node at it
func drainFixture() ([]NodeVersion, corev1.Pod) {
	nodes := []NodeVersion{{Name: "old", Version: "v1.35.4+k3s1"}, {Name: "new", Version: testTarget}}
	pod := corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name:            "web",
			Namespace:       "apps",
			Labels:          map[string]string{"app": "web"},
			OwnerReferences: []metav1.OwnerReference{{Kind: "ReplicaSet", Name: "web", Controller: ptr.To(true)}},
		},
		Spec:   corev1.PodSpec{NodeName: "old"},
		Status: corev1.PodStatus{Phase: corev1.PodRunning},
	}
	return nodes, pod
}

func TestDrainBlockers(t *testing.T) {
	pdb := func(allowed int32) policyv1.PodDisruptionBudget {
		return policyv1.PodDisruptionBudget{
			ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "apps"},
			Spec: policyv1.PodDisruptionBudgetSpec{
				MinAvailable: ptr.To(intstr.FromInt32(1)),
				Selector:     &metav1.LabelSelector{MatchLabels: map[string]string{"app": "web"}},
			},
			Status: policyv1.PodDisruptionBudgetStatus{DisruptionsAllowed: allowed},
		}
	}

	t.Run("a blocking PDB selecting a pod on a node below the target is listed", func(t *testing.T) {
		nodes, pod := drainFixture()
		blockers, immediate := drainBlockers([]policyv1.PodDisruptionBudget{pdb(0)}, []corev1.Pod{pod}, nil, nodes, testTarget)
		if len(blockers) != 1 || len(immediate) != 0 || !strings.Contains(blockers[0], "apps/web") {
			t.Errorf("blockers = %v, immediate = %v", blockers, immediate)
		}
	})

	t.Run("a blocking PDB on a node at the target is ignored", func(t *testing.T) {
		nodes, pod := drainFixture()
		pod.Spec.NodeName = "new"
		blockers, _ := drainBlockers([]policyv1.PodDisruptionBudget{pdb(0)}, []corev1.Pod{pod}, nil, nodes, testTarget)
		if len(blockers) != 0 {
			t.Errorf("blockers = %v", blockers)
		}
	})

	t.Run("a PDB allowing disruptions is ignored", func(t *testing.T) {
		nodes, pod := drainFixture()
		blockers, _ := drainBlockers([]policyv1.PodDisruptionBudget{pdb(1)}, []corev1.Pod{pod}, nil, nodes, testTarget)
		if len(blockers) != 0 {
			t.Errorf("blockers = %v", blockers)
		}
	})

	t.Run("an ownerless pod is listed", func(t *testing.T) {
		nodes, pod := drainFixture()
		pod.OwnerReferences = nil
		_, immediate := drainBlockers(nil, []corev1.Pod{pod}, nil, nodes, testTarget)
		if len(immediate) != 1 || !strings.Contains(immediate[0], "no controller") {
			t.Errorf("immediate = %v", immediate)
		}
	})

	t.Run("a stuck pending or terminating pod is not blocked by a PDB", func(t *testing.T) {
		nodes, pulling := drainFixture()
		pulling.Status.Phase = corev1.PodPending
		pulling.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "web", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}}}}
		_, initFailing := drainFixture()
		initFailing.Name = "web-init"
		initFailing.Status.Phase = corev1.PodPending
		initFailing.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "init", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CreateContainerConfigError"}}}}
		_, terminating := drainFixture()
		terminating.Name = "web-terminating"
		terminating.DeletionTimestamp = ptr.To(metav1.Now())
		blockers, immediate := drainBlockers([]policyv1.PodDisruptionBudget{pdb(0)}, []corev1.Pod{pulling, initFailing, terminating}, nil, nodes, testTarget)
		if len(blockers) != 0 || len(immediate) != 0 {
			t.Errorf("blockers = %v, immediate = %v", blockers, immediate)
		}
	})

	t.Run("pods kept pending by an image or init container failure are not blocked by a PDB", func(t *testing.T) {
		nodes, _ := drainFixture()
		pods := []corev1.Pod{}
		for _, reason := range []string{"ErrImageNeverPull", "ImageInspectError", "RegistryUnavailable"} {
			_, pod := drainFixture()
			pod.Name = "web-" + strings.ToLower(reason)
			pod.Status.Phase = corev1.PodPending
			pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "web", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: reason}}}}
			pods = append(pods, pod)
		}
		_, crashingInit := drainFixture()
		crashingInit.Name = "web-crashing-init"
		crashingInit.Status.Phase = corev1.PodPending
		crashingInit.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "init", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}
		pods = append(pods, crashingInit)
		blockers, immediate := drainBlockers([]policyv1.PodDisruptionBudget{pdb(0)}, pods, nil, nodes, testTarget)
		if len(blockers) != 0 || len(immediate) != 0 {
			t.Errorf("blockers = %v, immediate = %v", blockers, immediate)
		}
	})

	t.Run("a pending pod with a crashing app container is blocked by a PDB", func(t *testing.T) {
		nodes, pod := drainFixture()
		pod.Status.Phase = corev1.PodPending
		pod.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "web", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "CrashLoopBackOff"}}}}
		blockers, _ := drainBlockers([]policyv1.PodDisruptionBudget{pdb(0)}, []corev1.Pod{pod}, nil, nodes, testTarget)
		if len(blockers) != 1 {
			t.Errorf("blockers = %v", blockers)
		}
	})

	t.Run("a briefly pending pod is blocked by a PDB", func(t *testing.T) {
		nodes, creating := drainFixture()
		creating.Status.Phase = corev1.PodPending
		creating.Status.ContainerStatuses = []corev1.ContainerStatus{{Name: "web", State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}}}}
		_, fresh := drainFixture()
		fresh.Name = "web-fresh"
		fresh.Status.Phase = corev1.PodPending
		blockers, _ := drainBlockers([]policyv1.PodDisruptionBudget{pdb(0)}, []corev1.Pod{creating, fresh}, nil, nodes, testTarget)
		if len(blockers) != 2 {
			t.Errorf("blockers = %v", blockers)
		}
	})

	t.Run("a pending or terminating ownerless pod is still listed", func(t *testing.T) {
		nodes, pending := drainFixture()
		pending.Status.Phase = corev1.PodPending
		pending.OwnerReferences = nil
		_, terminating := drainFixture()
		terminating.Name = "web-terminating"
		terminating.DeletionTimestamp = ptr.To(metav1.Now())
		terminating.OwnerReferences = nil
		_, immediate := drainBlockers(nil, []corev1.Pod{pending, terminating}, nil, nodes, testTarget)
		if len(immediate) != 2 {
			t.Errorf("immediate = %v", immediate)
		}
	})

	t.Run("a blocking PDB with an empty selector selects every pod in its namespace", func(t *testing.T) {
		nodes, pod := drainFixture()
		budget := pdb(0)
		budget.Spec.Selector = &metav1.LabelSelector{}
		blockers, _ := drainBlockers([]policyv1.PodDisruptionBudget{budget}, []corev1.Pod{pod}, nil, nodes, testTarget)
		if len(blockers) != 1 || !strings.Contains(blockers[0], "apps/web") {
			t.Errorf("blockers = %v", blockers)
		}
	})

	t.Run("a blocking PDB without a selector is ignored", func(t *testing.T) {
		nodes, pod := drainFixture()
		budget := pdb(0)
		budget.Spec.Selector = nil
		blockers, _ := drainBlockers([]policyv1.PodDisruptionBudget{budget}, []corev1.Pod{pod}, nil, nodes, testTarget)
		if len(blockers) != 0 {
			t.Errorf("blockers = %v", blockers)
		}
	})

	t.Run("a DaemonSet pod is ignored", func(t *testing.T) {
		nodes, pod := drainFixture()
		pod.OwnerReferences = []metav1.OwnerReference{{Kind: "DaemonSet", Name: "agent", Controller: ptr.To(true)}}
		blockers, immediate := drainBlockers([]policyv1.PodDisruptionBudget{pdb(0)}, []corev1.Pod{pod}, nil, nodes, testTarget)
		if len(blockers) != 0 || len(immediate) != 0 {
			t.Errorf("blockers = %v, immediate = %v", blockers, immediate)
		}
	})

	hostPathPV := func(pinned bool) corev1.PersistentVolume {
		pv := corev1.PersistentVolume{
			ObjectMeta: metav1.ObjectMeta{Name: "data"},
			Spec: corev1.PersistentVolumeSpec{
				PersistentVolumeSource: corev1.PersistentVolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: "/data"}},
				ClaimRef:               &corev1.ObjectReference{Namespace: "apps", Name: "data"},
			},
		}
		if pinned {
			pv.Spec.NodeAffinity = hostnameNodeAffinity("old")
		}
		return pv
	}
	withClaim := func(pod corev1.Pod) corev1.Pod {
		pod.Spec.Volumes = []corev1.Volume{{Name: "data", VolumeSource: corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: "data"}}}}
		return pod
	}

	t.Run("a pod mounting an unpinned hostPath PV is listed as immediate", func(t *testing.T) {
		nodes, pod := drainFixture()
		_, immediate := drainBlockers(nil, []corev1.Pod{withClaim(pod)}, []corev1.PersistentVolume{hostPathPV(false)}, nodes, testTarget)
		if len(immediate) != 1 || !strings.Contains(immediate[0], "hostPath PersistentVolume data") {
			t.Errorf("immediate = %v", immediate)
		}
	})

	t.Run("a pod mounting a pinned hostPath PV is ignored", func(t *testing.T) {
		nodes, pod := drainFixture()
		_, immediate := drainBlockers(nil, []corev1.Pod{withClaim(pod)}, []corev1.PersistentVolume{hostPathPV(true)}, nodes, testTarget)
		if len(immediate) != 0 {
			t.Errorf("immediate = %v", immediate)
		}
	})

	t.Run("a pod mounting a shared hostPath PV is ignored", func(t *testing.T) {
		nodes, pod := drainFixture()
		pv := hostPathPV(false)
		pv.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadWriteMany}
		_, immediate := drainBlockers(nil, []corev1.Pod{withClaim(pod)}, []corev1.PersistentVolume{pv}, nodes, testTarget)
		if len(immediate) != 0 {
			t.Errorf("immediate = %v", immediate)
		}
	})

	t.Run("a pending unscheduled pod mounting an unpinned hostPath PV is listed", func(t *testing.T) {
		nodes, pod := drainFixture()
		pod.Spec.NodeName = ""
		pod.Status.Phase = corev1.PodPending
		_, immediate := drainBlockers(nil, []corev1.Pod{withClaim(pod)}, []corev1.PersistentVolume{hostPathPV(false)}, nodes, testTarget)
		if len(immediate) != 1 {
			t.Errorf("immediate = %v", immediate)
		}
	})

	labelAffinity := func(operator corev1.NodeSelectorOperator) *corev1.VolumeNodeAffinity {
		return &corev1.VolumeNodeAffinity{Required: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
			MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "disk", Operator: operator, Values: []string{"ssd"}}},
		}}}}
	}
	unknownAffinities := map[string]*corev1.VolumeNodeAffinity{
		"a custom label":  labelAffinity(corev1.NodeSelectorOpIn),
		"a NotIn":         labelAffinity(corev1.NodeSelectorOpNotIn),
		"no terms":        {Required: &corev1.NodeSelector{}},
		"no requirements": {},
		"several hostnames": {Required: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
			MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "kubernetes.io/hostname", Operator: corev1.NodeSelectorOpIn, Values: []string{"old", "new"}}},
		}}}},
		"a hostname ORed with a custom label": {Required: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{
			{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "kubernetes.io/hostname", Operator: corev1.NodeSelectorOpIn, Values: []string{"old"}}}},
			{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "disk", Operator: corev1.NodeSelectorOpIn, Values: []string{"ssd"}}}},
		}}},
		"a hostname label and a node name with the same value": {Required: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{
			{MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "kubernetes.io/hostname", Operator: corev1.NodeSelectorOpIn, Values: []string{"new"}}}},
			{MatchFields: []corev1.NodeSelectorRequirement{{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{"new"}}}},
		}}},
	}
	for name, affinity := range unknownAffinities {
		t.Run("a pod mounting a hostPath PV whose affinity has "+name+" is listed as immediate", func(t *testing.T) {
			nodes, pod := drainFixture()
			pv := hostPathPV(false)
			pv.Spec.NodeAffinity = affinity
			_, immediate := drainBlockers(nil, []corev1.Pod{withClaim(pod)}, []corev1.PersistentVolume{pv}, nodes, testTarget)
			if len(immediate) != 1 || !strings.Contains(immediate[0], "hostPath PersistentVolume data, whose node affinity does not name a single node") || !strings.Contains(immediate[0], "cordon mode") {
				t.Errorf("immediate = %v", immediate)
			}
		})
	}

	t.Run("DaemonSet and mirror pods mounting hostPath PVs are ignored", func(t *testing.T) {
		unpinned := hostPathPV(false)
		labelled := hostPathPV(false)
		labelled.Spec.NodeAffinity = labelAffinity(corev1.NodeSelectorOpIn)
		for name, pv := range map[string]corev1.PersistentVolume{"unpinned": unpinned, "label affinity": labelled} {
			nodes, daemon := drainFixture()
			daemon.OwnerReferences = []metav1.OwnerReference{{Kind: "DaemonSet", Name: "agent", Controller: ptr.To(true)}}
			_, unscheduled := drainFixture()
			unscheduled.Name = "agent-unscheduled"
			unscheduled.Spec.NodeName = ""
			unscheduled.Status.Phase = corev1.PodPending
			unscheduled.OwnerReferences = daemon.OwnerReferences
			_, mirror := drainFixture()
			mirror.Name = "static"
			mirror.OwnerReferences = []metav1.OwnerReference{{Kind: "Node", Name: "old", Controller: ptr.To(true)}}
			mirror.Annotations = map[string]string{corev1.MirrorPodAnnotationKey: "hash"}
			pods := []corev1.Pod{withClaim(daemon), withClaim(unscheduled), withClaim(mirror)}
			blockers, immediate := drainBlockers(nil, pods, []corev1.PersistentVolume{pv}, nodes, testTarget)
			if len(blockers) != 0 || len(immediate) != 0 {
				t.Errorf("%s: blockers = %v, immediate = %v", name, blockers, immediate)
			}
		}
	})

	t.Run("a pending unscheduled pod mounting a hostPath PV with a label affinity is listed", func(t *testing.T) {
		nodes, pod := drainFixture()
		pod.Spec.NodeName = ""
		pod.Status.Phase = corev1.PodPending
		pv := hostPathPV(false)
		pv.Spec.NodeAffinity = labelAffinity(corev1.NodeSelectorOpIn)
		_, immediate := drainBlockers(nil, []corev1.Pod{withClaim(pod)}, []corev1.PersistentVolume{pv}, nodes, testTarget)
		if len(immediate) != 1 {
			t.Errorf("immediate = %v", immediate)
		}
	})

	t.Run("hostPath PVs with a label affinity are ignored when shared or mounted on an upgraded node", func(t *testing.T) {
		nodes, pod := drainFixture()
		shared := hostPathPV(false)
		shared.Spec.NodeAffinity = labelAffinity(corev1.NodeSelectorOpIn)
		shared.Spec.AccessModes = []corev1.PersistentVolumeAccessMode{corev1.ReadOnlyMany}
		_, immediate := drainBlockers(nil, []corev1.Pod{withClaim(pod)}, []corev1.PersistentVolume{shared}, nodes, testTarget)
		if len(immediate) != 0 {
			t.Errorf("shared: immediate = %v", immediate)
		}

		upgraded := hostPathPV(false)
		upgraded.Spec.NodeAffinity = labelAffinity(corev1.NodeSelectorOpIn)
		pod.Spec.NodeName = "new"
		_, immediate = drainBlockers(nil, []corev1.Pod{withClaim(pod)}, []corev1.PersistentVolume{upgraded}, nodes, testTarget)
		if len(immediate) != 0 {
			t.Errorf("upgraded node: immediate = %v", immediate)
		}
	})

	t.Run("a pod mounting a hostPath PV pinned by metadata.name is ignored", func(t *testing.T) {
		nodes, pod := drainFixture()
		pv := hostPathPV(false)
		pv.Spec.NodeAffinity = &corev1.VolumeNodeAffinity{Required: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
			MatchFields: []corev1.NodeSelectorRequirement{{Key: "metadata.name", Operator: corev1.NodeSelectorOpIn, Values: []string{"old"}}},
		}}}}
		_, immediate := drainBlockers(nil, []corev1.Pod{withClaim(pod)}, []corev1.PersistentVolume{pv}, nodes, testTarget)
		if len(immediate) != 0 {
			t.Errorf("immediate = %v", immediate)
		}
	})
}

func TestStep2Checks(t *testing.T) {
	nodes, pod := drainFixture()
	pdb := policyv1.PodDisruptionBudget{
		ObjectMeta: metav1.ObjectMeta{Name: "web", Namespace: "apps"},
		Spec:       policyv1.PodDisruptionBudgetSpec{Selector: &metav1.LabelSelector{MatchLabels: map[string]string{"app": "web"}}},
	}
	for i := range nodes {
		nodes[i].Ready = true
	}
	input := step2Input{
		Drain:        true,
		NodeVersions: nodes,
		PDBs:         []policyv1.PodDisruptionBudget{pdb},
		Pods:         []corev1.Pod{pod},
		Target:       testTarget,
	}

	t.Run("drain checks run when not skipped", func(t *testing.T) {
		if _, err := step2Checks(input, false); err == nil || !strings.Contains(err.Error(), "PodDisruptionBudget apps/web") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("drain checks are skipped when settling an earlier upgrade", func(t *testing.T) {
		input := input
		input.Plans = []UpgradePlan{testPlan(upgradeServerPlanName, testTarget)}
		input.Jobs = []batchv1.Job{testJob("j", upgradeServerPlanName, "old", testTarget, 1, "failed")}
		result, err := step2Checks(input, true)
		if err != nil || result.DrainChecked {
			t.Errorf("result = %+v, err = %v", result, err)
		}
	})

	t.Run("drain checks do not run with drain off", func(t *testing.T) {
		input := input
		input.Drain = false
		result, err := step2Checks(input, false)
		if err != nil || result.DrainChecked || result.Lowest != "v1.35.4+k3s1" {
			t.Errorf("result = %+v, err = %v", result, err)
		}
	})

	t.Run("readiness and version checks always run", func(t *testing.T) {
		input := input
		input.Drain = false
		input.NodeVersions = []NodeVersion{{Name: "old", Version: "v1.35.4+k3s1"}}
		if _, err := step2Checks(input, true); err == nil || !strings.Contains(err.Error(), "NotReady") {
			t.Errorf("unexpected error: %v", err)
		}
		input.NodeVersions = []NodeVersion{{Name: "newer", Version: "v1.37.1+k3s1", Ready: true}}
		if _, err := step2Checks(input, true); err == nil || !strings.Contains(err.Error(), "newer") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

// listerResponse is one poll of fakeListers
type listerResponse struct {
	err   error
	jobs  []batchv1.Job
	nodes []corev1.Node
	plans []UpgradePlan
}

// fakeListers replays a response per poll, repeating the last one
type fakeListers struct {
	polls     int
	responses []listerResponse
}

// current returns the response of the current poll
func (f *fakeListers) current() listerResponse {
	index := f.polls - 1
	if index >= len(f.responses) {
		index = len(f.responses) - 1
	}
	return f.responses[index]
}

func (f *fakeListers) ListUpgradePlans(ctx context.Context) ([]UpgradePlan, error) {
	f.polls++
	response := f.current()
	if response.err != nil {
		return nil, response.err
	}
	return response.plans, nil
}

func (f *fakeListers) ListUpgradePlanJobs(ctx context.Context) ([]batchv1.Job, error) {
	return f.current().jobs, nil
}

func (f *fakeListers) ListNodes(ctx context.Context, input ListNodesInput) ([]corev1.Node, error) {
	return f.current().nodes, nil
}

// fastPolls makes the upgrade waits poll without delay for a test
func fastPolls(t *testing.T) {
	previous := upgradePollInterval
	t.Cleanup(func() { upgradePollInterval = previous })
	upgradePollInterval = time.Millisecond
}

func TestWaitForUpgrade(t *testing.T) {
	fastPolls(t)
	plan := testPlan(upgradeServerPlanName, testTarget)
	settled := listerResponse{
		plans: []UpgradePlan{plan},
		jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "s1", testTarget, 1, "complete")},
		nodes: []corev1.Node{testNode("s1", upgradeRoleServer, testTarget, upgradeLabelled, hashLabelled(upgradeServerPlanName, testHash))},
	}
	deadline := func() time.Time { return time.Now().Add(time.Second) }
	gr := schema.GroupResource{Group: "upgrade.cattle.io", Resource: "plans"}

	cases := []struct {
		name      string
		responses []listerResponse
		wantErr   string
		wantPolls int
	}{
		{
			name:      "transport errors then settled",
			responses: []listerResponse{{err: errors.New("connection refused")}, {err: errors.New("connection reset")}, settled},
			wantPolls: 3,
		},
		{
			name:      "a 500 then settled",
			responses: []listerResponse{{err: k8serrors.NewInternalError(errors.New("restarting"))}, settled},
			wantPolls: 2,
		},
		{
			name:      "a 403 fails at once",
			responses: []listerResponse{{err: k8serrors.NewForbidden(gr, "", errors.New("denied"))}, settled},
			wantErr:   "forbidden",
			wantPolls: 1,
		},
		{
			name:      "plan absent then present and settled",
			responses: []listerResponse{{plans: []UpgradePlan{}, nodes: settled.nodes}, {err: errPlanCRDNotFound}, settled},
			wantPolls: 3,
		},
		{
			name: "a failed job of the current plan fails at once",
			responses: []listerResponse{{
				plans: []UpgradePlan{plan},
				jobs:  []batchv1.Job{testJob("apply-dokku-k3s-server-on-s1", upgradeServerPlanName, "s1", testTarget, 1, "failed")},
				nodes: []corev1.Node{testNode("s1", upgradeRoleServer, "v1.35.4+k3s1", upgradeLabelled, cordoned)},
			}},
			wantErr:   "logs job/apply-dokku-k3s-server-on-s1",
			wantPolls: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			listers := &fakeListers{responses: tc.responses}
			err := waitForUpgrade(context.Background(), deadline(), listers, upgradeServerPlanName, testTarget)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
			}
			if listers.polls != tc.wantPolls {
				t.Errorf("polls = %d, want %d", listers.polls, tc.wantPolls)
			}
		})
	}

	t.Run("never settled times out listing unschedulable nodes", func(t *testing.T) {
		listers := &fakeListers{responses: []listerResponse{{
			plans: []UpgradePlan{plan},
			jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "s1", testTarget, 1, "active")},
			nodes: []corev1.Node{testNode("s1", upgradeRoleServer, "v1.35.4+k3s1", upgradeLabelled, cordoned)},
		}}}
		err := waitForUpgrade(context.Background(), time.Now().Add(20*time.Millisecond), listers, upgradeServerPlanName, testTarget)
		if err == nil || !strings.Contains(err.Error(), "Unschedulable nodes: s1") || !strings.Contains(err.Error(), "get plans,jobs") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestWaitUntil(t *testing.T) {
	t.Run("a past deadline still evaluates once with a live context", func(t *testing.T) {
		calls := 0
		err := waitUntil(context.Background(), time.Now().Add(-time.Minute), func(ctx context.Context) (bool, error) {
			calls++
			if ctx.Err() != nil {
				t.Errorf("the per-call context is done: %v", ctx.Err())
			}
			return false, nil
		})
		if !errors.Is(err, errWaitTimeout) || calls != 1 {
			t.Errorf("err = %v, calls = %d", err, calls)
		}
	})

	t.Run("a cancelled parent returns its error without evaluating", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		calls := 0
		err := waitUntil(ctx, time.Now().Add(time.Minute), func(ctx context.Context) (bool, error) {
			calls++
			return true, nil
		})
		if !errors.Is(err, context.Canceled) || calls != 0 {
			t.Errorf("err = %v, calls = %d", err, calls)
		}
	})
}

func TestWaitForSettle(t *testing.T) {
	fastPolls(t)
	plans := []UpgradePlan{testPlan(upgradeServerPlanName, testTarget), testPlan(upgradeAgentPlanName, testTarget)}
	old := "v1.35.4+k3s1"
	current := hashLabelled(upgradeServerPlanName, testHash)
	deadline := func() time.Time { return time.Now().Add(time.Second) }

	active := listerResponse{
		plans: plans,
		jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "n1", testTarget, 1, "active")},
		nodes: []corev1.Node{testNode("n1", upgradeRoleServer, old)},
	}
	restarting := listerResponse{
		plans: plans,
		jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "n1", testTarget, 1, "complete")},
		nodes: []corev1.Node{testNode("n1", upgradeRoleServer, testTarget, current, notReady)},
	}
	ready := listerResponse{
		plans: plans,
		jobs:  restarting.jobs,
		nodes: []corev1.Node{testNode("n1", upgradeRoleServer, testTarget, current)},
	}

	cases := []struct {
		name      string
		exempt    []string
		responses []listerResponse
		wantPolls int
	}{
		{
			name:   "a failed job whose node stays NotReady does not hold the wait",
			exempt: []string{"n1"},
			responses: []listerResponse{{
				plans: plans,
				jobs:  []batchv1.Job{testJob("j", upgradeServerPlanName, "n1", testTarget, 1, "failed")},
				nodes: []corev1.Node{testNode("n1", upgradeRoleServer, old, notReady, cordoned)},
			}},
			wantPolls: 1,
		},
		{
			name:      "a previously in-flight node whose job succeeded is waited for until Ready",
			responses: []listerResponse{active, restarting, ready},
			wantPolls: 3,
		},
		{
			name:      "transport errors are retried",
			responses: []listerResponse{{err: errors.New("connection refused")}, ready},
			wantPolls: 2,
		},
		{
			name:      "a missing plan CRD is retried and adds in-flight nodes at the first successful poll",
			responses: []listerResponse{{err: errPlanCRDNotFound}, {err: errPlanCRDNotFound}, active, restarting, ready},
			wantPolls: 5,
		},
		{
			name: "a node in flight after the first poll whose job succeeds while NotReady keeps the wait going",
			responses: []listerResponse{
				{
					plans: plans,
					jobs:  []batchv1.Job{testJob("other", upgradeAgentPlanName, "n2", testTarget, 1, "active")},
					nodes: []corev1.Node{testNode("n1", upgradeRoleServer, old), testNode("n2", upgradeRoleAgent, old)},
				},
				{
					plans: plans,
					jobs: []batchv1.Job{
						testJob("other", upgradeAgentPlanName, "n2", testTarget, 1, "complete"),
						testJob("j", upgradeServerPlanName, "n1", testTarget, 1, "active"),
					},
					nodes: []corev1.Node{testNode("n1", upgradeRoleServer, old), testNode("n2", upgradeRoleAgent, testTarget, hashLabelled(upgradeAgentPlanName, testHash))},
				},
				{
					plans: plans,
					jobs: []batchv1.Job{
						testJob("other", upgradeAgentPlanName, "n2", testTarget, 1, "complete"),
						testJob("j", upgradeServerPlanName, "n1", testTarget, 1, "complete"),
					},
					nodes: []corev1.Node{testNode("n1", upgradeRoleServer, testTarget, current, notReady), testNode("n2", upgradeRoleAgent, testTarget, hashLabelled(upgradeAgentPlanName, testHash))},
				},
				{
					plans: plans,
					jobs: []batchv1.Job{
						testJob("other", upgradeAgentPlanName, "n2", testTarget, 1, "complete"),
						testJob("j", upgradeServerPlanName, "n1", testTarget, 1, "complete"),
					},
					nodes: []corev1.Node{testNode("n1", upgradeRoleServer, testTarget, current), testNode("n2", upgradeRoleAgent, testTarget, hashLabelled(upgradeAgentPlanName, testHash))},
				},
			},
			wantPolls: 4,
		},
		{
			name:      "an exempt node whose completion was processed but is still NotReady is waited for",
			exempt:    []string{"n1"},
			responses: []listerResponse{restarting, ready},
			wantPolls: 2,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			listers := &fakeListers{responses: tc.responses}
			if err := waitForSettle(context.Background(), deadline(), listers, tc.exempt); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if listers.polls != tc.wantPolls {
				t.Errorf("polls = %d, want %d", listers.polls, tc.wantPolls)
			}
		})
	}
}

func TestDeployBlockedByUpgrade(t *testing.T) {
	jobs := []batchv1.Job{
		testJob("server", upgradeServerPlanName, "a", testTarget, 1, "active"),
		testJob("agent-paused", upgradeAgentPlanName, "b", testTarget, 1, "paused"),
		testJob("finished", upgradeAgentPlanName, "c", testTarget, 1, "complete"),
		testJob("foreign", "k3s-server", "d", testTarget, 1, "active"),
	}
	if got := deployBlockedByUpgrade(jobs); !equalStrings(got, []string{"agent-paused", "server"}) {
		t.Errorf("blocked = %v", got)
	}
	if got := deployBlockedByUpgrade(jobs[2:]); len(got) != 0 {
		t.Errorf("blocked = %v", got)
	}
}

func TestBundledTraefikWarnings(t *testing.T) {
	object := func(name string, namespace string, annotations map[string]string) unstructured.Unstructured {
		item := unstructured.Unstructured{Object: map[string]interface{}{}}
		item.SetName(name)
		item.SetNamespace(namespace)
		item.SetAnnotations(annotations)
		return item
	}
	helmChart := object("traefik", "kube-system", nil)
	dokkuCRD := object("ingressroutes.traefik.io", "", map[string]string{"meta.helm.sh/release-name": "traefik"})
	bundledCRD := object("middlewares.traefik.io", "", map[string]string{"meta.helm.sh/release-name": "traefik-crd"})

	if got := bundledTraefikWarnings(nil, []unstructured.Unstructured{bundledCRD}); len(got) != 0 {
		t.Errorf("warnings without the helm chart = %v", got)
	}

	got := bundledTraefikWarnings([]unstructured.Unstructured{helmChart}, []unstructured.Unstructured{dokkuCRD})
	if len(got) != 1 || !strings.Contains(got[0], "cleanup steps") {
		t.Errorf("cleanup warning = %v", got)
	}

	got = bundledTraefikWarnings([]unstructured.Unstructured{helmChart}, []unstructured.Unstructured{dokkuCRD, bundledCRD})
	if len(got) != 2 || !strings.Contains(got[1], "middlewares.traefik.io") || !strings.Contains(got[1], "Detach") {
		t.Errorf("detach warning = %v", got)
	}
}

// fakeSUC serves the system-upgrade-controller Deployment from a fake
// clientset, recording every scale and failing the first scale-ups
type fakeSUC struct {
	// mu guards the fields below
	mu sync.Mutex

	// replicas is the Deployment's current replica count
	replicas int32

	// scales are the replica counts of every successful scale
	scales []int32

	// failScaleUps is how many scales to 1 fail before one succeeds
	failScaleUps int

	// jobLists counts the upgrade Job lists
	jobLists int

	// onRelist runs on the second upgrade Job list, the step 6 re-list, and
	// returns the error that list fails with
	onRelist func() error
}

// clientset builds a KubernetesClient backed by the fake Deployment and an
// empty cluster
func (f *fakeSUC) clientset() KubernetesClient {
	client := fake.NewSimpleClientset()
	client.PrependReactor("get", "deployments", func(action k8stesting.Action) (bool, runtime.Object, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return true, &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: sucDeploymentName, Namespace: upgradeNamespace},
			Spec: appsv1.DeploymentSpec{
				Replicas: ptr.To(f.replicas),
				Template: corev1.PodTemplateSpec{Spec: corev1.PodSpec{Tolerations: []corev1.Toleration{sucUnschedulableToleration}}},
			},
			Status: appsv1.DeploymentStatus{ReadyReplicas: f.replicas},
		}, nil
	})
	client.PrependReactor("update", "deployments", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if action.GetSubresource() != "scale" {
			return false, nil, nil
		}
		scale := action.(k8stesting.UpdateAction).GetObject().(*autoscalingv1.Scale)
		f.mu.Lock()
		defer f.mu.Unlock()
		if scale.Spec.Replicas == 1 && f.failScaleUps > 0 {
			f.failScaleUps--
			return true, nil, k8serrors.NewForbidden(schema.GroupResource{Group: "apps", Resource: "deployments"}, sucDeploymentName, errors.New("denied"))
		}
		f.replicas = scale.Spec.Replicas
		f.scales = append(f.scales, scale.Spec.Replicas)
		return true, scale, nil
	})
	client.PrependReactor("list", "jobs", func(action k8stesting.Action) (bool, runtime.Object, error) {
		f.mu.Lock()
		f.jobLists++
		relist := f.jobLists == 2 && f.onRelist != nil
		f.mu.Unlock()
		if relist {
			return true, nil, f.onRelist()
		}
		return false, nil, nil
	})

	listKinds := map[schema.GroupVersionResource]string{upgradePlanGVR: "PlanList"}
	dynamicClient := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), listKinds)
	return KubernetesClient{Client: client, DynamicClient: dynamicClient}
}

func TestSettleEarlierWorkRestoresSUC(t *testing.T) {
	fastPolls(t)
	unavailable := func() error { return k8serrors.NewServiceUnavailable("the API server is restarting") }

	cases := []struct {
		name         string
		cancelRelist bool
		failRelist   bool
		failScaleUps int
		wantCanceled bool
	}{
		{
			name:         "a context cancelled during the re-list restores without a scale-up on the cancelled context",
			cancelRelist: true,
			failRelist:   true,
			wantCanceled: true,
		},
		{
			name:         "a failed scale-back in the re-list loop restores",
			failRelist:   true,
			failScaleUps: 1,
		},
		{
			name:         "a failed scale-up after cleanup restores",
			failScaleUps: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			suc := &fakeSUC{replicas: 1, failScaleUps: tc.failScaleUps}
			if tc.failRelist {
				suc.onRelist = func() error {
					if tc.cancelRelist {
						cancel()
					}
					return unavailable()
				}
			}
			run := &k3sUpgradeRun{clientset: suc.clientset(), timeout: 5 * time.Second}

			_, err := run.settleEarlierWork(ctx, true, nil)
			if err == nil {
				t.Fatal("expected an error")
			}
			if tc.wantCanceled {
				if !errors.Is(err, context.Canceled) {
					t.Errorf("error = %v, want context.Canceled", err)
				}
				if strings.Contains(err.Error(), "to 1") {
					t.Errorf("error = %v, want no scale-up on the cancelled context", err)
				}
			}

			suc.mu.Lock()
			defer suc.mu.Unlock()
			if suc.replicas != 1 {
				t.Errorf("replicas = %d, want 1, scales = %v, error = %v", suc.replicas, suc.scales, err)
			}
			if len(suc.scales) != 2 || suc.scales[0] != 0 || suc.scales[1] != 1 {
				t.Errorf("scales = %v, want [0 1]", suc.scales)
			}
		})
	}
}

// cleanupAPIServer serves the cluster calls cleanUpSettled makes, honouring
// each request's context as a real API server does, and records them
type cleanupAPIServer struct {
	// mu guards requests
	mu sync.Mutex

	// requests are the method and path of every request served
	requests []string
}

// ServeHTTP answers a cleanUpSettled request with a minimal object
func (s *cleanupAPIServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requests = append(s.requests, r.Method+" "+r.URL.Path)
	s.mu.Unlock()

	var body interface{}
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/deployments/"+sucDeploymentName):
		body = appsv1.Deployment{
			TypeMeta:   metav1.TypeMeta{APIVersion: "apps/v1", Kind: "Deployment"},
			ObjectMeta: metav1.ObjectMeta{Name: sucDeploymentName, Namespace: upgradeNamespace},
			Spec:       appsv1.DeploymentSpec{Replicas: ptr.To(int32(0))},
		}
	case strings.HasPrefix(r.URL.Path, "/api/v1/nodes/"):
		body = corev1.Node{
			TypeMeta:   metav1.TypeMeta{APIVersion: "v1", Kind: "Node"},
			ObjectMeta: metav1.ObjectMeta{Name: strings.TrimPrefix(r.URL.Path, "/api/v1/nodes/")},
		}
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/plans"):
		body = map[string]interface{}{"apiVersion": "upgrade.cattle.io/v1", "kind": "PlanList", "metadata": map[string]interface{}{}, "items": []interface{}{}}
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/jobs"):
		body = batchv1.JobList{TypeMeta: metav1.TypeMeta{APIVersion: "batch/v1", Kind: "JobList"}}
	case r.Method == http.MethodDelete:
		body = metav1.Status{TypeMeta: metav1.TypeMeta{APIVersion: "v1", Kind: "Status"}, Status: metav1.StatusSuccess}
	default:
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(body); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func TestCleanUpSettledPerCallTimeouts(t *testing.T) {
	fastPolls(t)
	api := &cleanupAPIServer{}
	server := httptest.NewServer(api)
	defer server.Close()

	config := &rest.Config{Host: server.URL}
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	dynamicClient, err := dynamic.NewForConfig(config)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	old := "v1.35.4+k3s1"
	state := upgradeState{
		Plans: []UpgradePlan{testPlan(upgradeServerPlanName, testTarget)},
		Jobs:  []batchv1.Job{testJob("failed", upgradeServerPlanName, "a", testTarget, 1, "failed")},
		Nodes: []corev1.Node{
			testNode("a", upgradeRoleServer, old, cordoned, upgradeLabelled),
			testNode("b", upgradeRoleServer, old, annotated(upgradeUncordonAnnotation, "true")),
		},
	}
	run := &k3sUpgradeRun{
		clientset: KubernetesClient{Client: client, DynamicClient: dynamicClient},
		deadline:  time.Now().Add(-time.Minute),
	}

	if err := run.cleanUpSettled(context.Background(), state); err != nil {
		t.Fatalf("cleanup past the step deadline failed: %v", err)
	}

	api.mu.Lock()
	defer api.mu.Unlock()
	want := []string{
		"PATCH /api/v1/nodes/a",
		"PATCH /api/v1/nodes/b",
		"DELETE /apis/batch/v1/namespaces/" + upgradeNamespace + "/jobs/failed",
		"DELETE /apis/upgrade.cattle.io/v1/namespaces/" + upgradeNamespace + "/plans/" + upgradeServerPlanName,
	}
	for _, request := range want {
		found := false
		for _, served := range api.requests {
			if served == request {
				found = true
			}
		}
		if !found {
			t.Errorf("request %q not served, served %v", request, api.requests)
		}
	}
	patches := 0
	for _, served := range api.requests {
		if served == "PATCH /api/v1/nodes/a" {
			patches++
		}
	}
	if patches != 3 {
		t.Errorf("node a patches = %d, want 3 (annotate, label removal, uncordon), served %v", patches, api.requests)
	}
}

func TestUpgradeChartPreflightChecksNodeSysctls(t *testing.T) {
	commands := stubNodeSysctlsReleasesCheck(t, func(command string) error {
		return errors.New("Release dokku-node-sysctls-global is pending-upgrade")
	})

	err := upgradeChartPreflight(func() error { return errors.New("traefik cannot be upgraded") })
	if err == nil {
		t.Fatal("expected the preflight to fail")
	}
	for _, want := range []string{"Chart preflight over the upgrade path failed", "traefik cannot be upgraded", "dokku-node-sysctls-global"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %v, want it to contain %q", err, want)
		}
	}
	if !equalStrings(*commands, []string{"scheduler-k3s:upgrade"}) {
		t.Errorf("check ran for %v, want scheduler-k3s:upgrade", *commands)
	}

	err = upgradeChartPreflight(func() error { return nil })
	if err == nil || !strings.Contains(err.Error(), "dokku-node-sysctls-global") {
		t.Errorf("error = %v, want the pending node sysctls release with a clean chart path", err)
	}

	stubNodeSysctlsReleasesCheck(t, func(command string) error { return nil })
	if err := upgradeChartPreflight(func() error { return nil }); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}
