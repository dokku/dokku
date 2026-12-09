package scheduler_k3s

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"helm.sh/helm/v3/pkg/chartutil"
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
