package scheduler_k3s

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
	"helm.sh/helm/v3/pkg/chartutil"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestValidateNodeProfileName(t *testing.T) {
	tests := []struct {
		name        string
		profileName string
		wantErr     bool
	}{
		{name: "typical name", profileName: "edge-workers"},
		{name: "single character", profileName: "a"},
		{name: "digits", profileName: "pool0"},
		{name: "maximum length", profileName: strings.Repeat("a", maxNodeProfileNameLength)},
		{name: "empty", profileName: "", wantErr: true},
		{name: "uppercase", profileName: "EdgePool", wantErr: true},
		{name: "one over the maximum length", profileName: strings.Repeat("a", maxNodeProfileNameLength+1), wantErr: true},
		{name: "twenty seven characters", profileName: "a-twenty-seven-char-profile", wantErr: true},
		{name: "leading dash", profileName: "-edge", wantErr: true},
		{name: "trailing dash", profileName: "edge-", wantErr: true},
		{name: "dot", profileName: "edge.workers", wantErr: true},
		{name: "underscore", profileName: "edge_workers", wantErr: true},
		{name: "space", profileName: "edge workers", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateNodeProfileName(test.profileName)
			if test.wantErr && err == nil {
				t.Errorf("validateNodeProfileName(%q) = nil, want an error", test.profileName)
			}
			if !test.wantErr && err != nil {
				t.Errorf("validateNodeProfileName(%q) = %v, want nil", test.profileName, err)
			}
		})
	}
}

// TestMaxNodeProfileNameLengthMatchesHelm asserts the limit validateNodeProfileName
// reports is the same one helm enforces. Without it the local arithmetic could drift
// from chartutil.ValidateReleaseName, which is the failure this limit exists to prevent.
func TestMaxNodeProfileNameLengthMatchesHelm(t *testing.T) {
	longest := getNodeSysctlsReleaseName(strings.Repeat("a", maxNodeProfileNameLength))
	if err := chartutil.ValidateReleaseName(longest); err != nil {
		t.Errorf("chartutil.ValidateReleaseName(%q) = %v, want nil", longest, err)
	}

	tooLong := getNodeSysctlsReleaseName(strings.Repeat("a", maxNodeProfileNameLength+1))
	if err := chartutil.ValidateReleaseName(tooLong); err == nil {
		t.Errorf("chartutil.ValidateReleaseName(%q) = nil, want an error", tooLong)
	}
}

// TestValidateStoredNodeProfileNameAcceptsLegacyNames asserts profiles:remove can still
// address a profile stored before names were validated against their helm release name
func TestValidateStoredNodeProfileNameAcceptsLegacyNames(t *testing.T) {
	tests := []struct {
		name        string
		profileName string
		wantErr     bool
	}{
		{name: "uppercase", profileName: "EdgePool"},
		{name: "twenty seven characters", profileName: "a-twenty-seven-char-profile"},
		{name: "legacy maximum length", profileName: strings.Repeat("a", legacyMaxNodeProfileNameLength)},
		{name: "empty", profileName: "", wantErr: true},
		{name: "one over the legacy maximum length", profileName: strings.Repeat("a", legacyMaxNodeProfileNameLength+1), wantErr: true},
		{name: "underscore", profileName: "edge_workers", wantErr: true},
		{name: "path traversal", profileName: "../config", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateStoredNodeProfileName(test.profileName)
			if test.wantErr && err == nil {
				t.Errorf("validateStoredNodeProfileName(%q) = nil, want an error", test.profileName)
			}
			if !test.wantErr && err != nil {
				t.Errorf("validateStoredNodeProfileName(%q) = %v, want nil", test.profileName, err)
			}
		})
	}
}

// TestVerifyNodeProfileSysctlsSupported asserts node-sysctls:set refuses a legacy profile
// name rather than storing sysctls the reconcile loop would have to skip
func TestVerifyNodeProfileSysctlsSupported(t *testing.T) {
	if err := verifyNodeProfileSysctlsSupported("edge-workers"); err != nil {
		t.Errorf("verifyNodeProfileSysctlsSupported(\"edge-workers\") = %v, want nil", err)
	}

	if err := verifyNodeProfileSysctlsSupported("EdgePool"); err == nil {
		t.Error("verifyNodeProfileSysctlsSupported(\"EdgePool\") = nil, want an error")
	}
}

func TestCheckNodeProfileUnused(t *testing.T) {
	kubeconfigPath := filepath.Join(t.TempDir(), "k3s.yaml")
	if err := os.WriteFile(kubeconfigPath, []byte("apiVersion: v1\n"), 0o600); err != nil {
		t.Fatalf("unable to write kubeconfig: %v", err)
	}

	clientFor := func(client *fake.Clientset) func() (KubernetesClient, error) {
		return func() (KubernetesClient, error) {
			return KubernetesClient{Client: client}, nil
		}
	}

	t.Run("the check is skipped without a kubeconfig", func(t *testing.T) {
		called := false
		newClient := func() (KubernetesClient, error) {
			called = true
			return KubernetesClient{}, errors.New("unexpected client")
		}
		if err := checkNodeProfileUnused(context.Background(), "edge", filepath.Join(t.TempDir(), "missing.yaml"), newClient); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if called {
			t.Errorf("expected no client to be created")
		}
	})

	t.Run("an unreachable api fails the check", func(t *testing.T) {
		client := fake.NewSimpleClientset()
		client.PrependReactor("list", "nodes", func(action k8stesting.Action) (bool, runtime.Object, error) {
			return true, nil, errors.New("connection refused")
		})
		err := checkNodeProfileUnused(context.Background(), "edge", kubeconfigPath, clientFor(client))
		if err == nil || !strings.Contains(err.Error(), "connection refused") {
			t.Fatalf("expected the api error, got %v", err)
		}
	})

	t.Run("nodes carrying the profile are named", func(t *testing.T) {
		client := fake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "edge-1", Labels: map[string]string{NodeProfileLabel: "edge"}}})
		err := checkNodeProfileUnused(context.Background(), "edge", kubeconfigPath, clientFor(client))
		if err == nil || !strings.Contains(err.Error(), "edge-1") {
			t.Fatalf("expected an error naming edge-1, got %v", err)
		}
	})

	t.Run("an unused profile passes", func(t *testing.T) {
		client := fake.NewSimpleClientset(&corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: "other"}})
		if err := checkNodeProfileUnused(context.Background(), "edge", kubeconfigPath, clientFor(client)); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}

func TestCommandProfilesRemoveDuringUpgrade(t *testing.T) {
	activeJob := testJob("agent", upgradeAgentPlanName, "b", testTarget, 1, "paused")
	cases := []struct {
		name        string
		available   error
		recovers    bool
		kubeconfig  bool
		jobs        []batchv1.Job
		wantErr     string
		wantRemoved bool
		wantChanges []string
	}{
		{name: "the removal is refused while an upgrade job is unfinished", jobs: []batchv1.Job{activeJob}, wantErr: "active upgrade jobs: agent"},
		{name: "the profile and its node sysctls release are removed when nothing blocks it", wantRemoved: true, wantChanges: []string{"remove dokku-node-sysctls-profile-edge-workers"}},
		{name: "without a kubeconfig only the profile is removed", available: errors.New("unreachable"), jobs: []batchv1.Job{activeJob}, wantRemoved: true},
		{name: "an unreachable cluster with a kubeconfig is refused", available: errors.New("unreachable"), kubeconfig: true, jobs: []batchv1.Job{activeJob}, wantErr: "Unable to reach the kubernetes cluster"},
		{name: "a cluster that becomes reachable after the check is refused", recovers: true, kubeconfig: true, jobs: []batchv1.Job{activeJob}, wantErr: "Unable to reach the kubernetes cluster"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			objects := []runtime.Object{}
			for i := range tc.jobs {
				objects = append(objects, &tc.jobs[i])
			}
			client := fake.NewSimpleClientset(objects...)
			available := func() error { return tc.available }
			if tc.recovers {
				available = unreachableAfterFirstCheck()
			}
			changes := clusterChangeGuardTest(t, &profilesRemoveChangeGuard, clusterChangeGuard{
				Available: available,
				Lock:      acquireClusterLock,
				NewClient: func() (KubernetesClient, error) { return KubernetesClient{Client: client}, nil },
			})
			if tc.kubeconfig {
				writeEmptyClusterKubeconfig(t, getComputedKubeconfigPath())
			}

			profileProperty := "node-profile-edge-workers.json"
			if err := common.PropertyWrite("scheduler-k3s", "--global", profileProperty, "{}"); err != nil {
				t.Fatalf("PropertyWrite: %v", err)
			}
			if err := common.PropertyMapSet("scheduler-k3s", "--global", getNodeSysctlsProperty("edge-workers"), "vm.swappiness", "10"); err != nil {
				t.Fatalf("PropertyMapSet: %v", err)
			}

			err := CommandProfilesRemove("edge-workers")
			if tc.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), "scheduler-k3s:profiles:remove")) {
				t.Fatalf("error = %v, want it to contain %q and the command", err, tc.wantErr)
			}

			if exists := common.PropertyExists("scheduler-k3s", "--global", profileProperty); exists == tc.wantRemoved {
				t.Errorf("profile stored = %v, want %v", exists, !tc.wantRemoved)
			}
			sysctls, err := common.PropertyMapGet("scheduler-k3s", "--global", getNodeSysctlsProperty("edge-workers"))
			if err != nil {
				t.Fatalf("PropertyMapGet: %v", err)
			}
			if stored := len(sysctls) > 0; stored == tc.wantRemoved {
				t.Errorf("profile sysctls stored = %v, want %v", stored, !tc.wantRemoved)
			}
			if !equalStrings(*changes, tc.wantChanges) {
				t.Errorf("cluster changes = %v, want %v", *changes, tc.wantChanges)
			}
		})
	}
}

// writeEmptyClusterKubeconfig writes a kubeconfig at path for an API server
// that has no nodes, so that a command listing nodes finds none
func writeEmptyClusterKubeconfig(t *testing.T, path string) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"kind":"NodeList","apiVersion":"v1","items":[]}`)
	}))
	t.Cleanup(server.Close)

	kubeconfig := fmt.Sprintf(`apiVersion: v1
kind: Config
clusters:
- name: test
  cluster:
    server: %s
contexts:
- name: test
  context:
    cluster: test
    user: test
current-context: test
users:
- name: test
  user: {}
`, server.URL)
	if err := os.WriteFile(path, []byte(kubeconfig), 0600); err != nil {
		t.Fatalf("unable to write kubeconfig: %v", err)
	}
}
