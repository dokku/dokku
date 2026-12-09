package scheduler_k3s

import (
	"context"
	"reflect"
	"testing"
)

func TestManifestsForCluster(t *testing.T) {
	manifests := []Manifest{
		{Name: "plain", Version: "1.0.0", Path: "https://example.com/plain.yaml"},
		{Name: "k3s-bundle", Version: "2.0.0", Path: "https://example.com/crd.yaml", K3sOnly: true},
		{Name: "k3s-bundle", Version: "2.0.0", Path: "https://example.com/controller.yaml", K3sOnly: true},
		{Name: "other", Version: "3.0.0", Path: "https://example.com/other.yaml"},
	}

	cases := []struct {
		name        string
		nodes       []NodeVersion
		wantPaths   []string
		wantSkipped []string
	}{
		{
			name: "all k3s nodes keep every bundle",
			nodes: []NodeVersion{
				{Name: "a", Version: "v1.36.7+k3s1"},
				{Name: "b", Version: "v1.35.5+k3s2"},
			},
			wantPaths: []string{
				"https://example.com/plain.yaml",
				"https://example.com/crd.yaml",
				"https://example.com/controller.yaml",
				"https://example.com/other.yaml",
			},
			wantSkipped: []string{},
		},
		{
			name: "one non-k3s node skips k3s_only bundles",
			nodes: []NodeVersion{
				{Name: "a", Version: "v1.36.7+k3s1"},
				{Name: "b", Version: "v1.30.2-eks-1234567"},
			},
			wantPaths: []string{
				"https://example.com/plain.yaml",
				"https://example.com/other.yaml",
			},
			wantSkipped: []string{"k3s-bundle"},
		},
		{
			name: "non-k3s cluster keeps bundles that are not k3s_only",
			nodes: []NodeVersion{
				{Name: "a", Version: "v1.31.0-gke.1000"},
			},
			wantPaths: []string{
				"https://example.com/plain.yaml",
				"https://example.com/other.yaml",
			},
			wantSkipped: []string{"k3s-bundle"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, skipped := manifestsForCluster(manifests, tc.nodes)
			paths := []string{}
			for _, manifest := range got {
				paths = append(paths, manifest.Path)
			}
			if !reflect.DeepEqual(paths, tc.wantPaths) {
				t.Errorf("paths = %v, want %v", paths, tc.wantPaths)
			}
			if !reflect.DeepEqual(skipped, tc.wantSkipped) {
				t.Errorf("skipped = %v, want %v", skipped, tc.wantSkipped)
			}
		})
	}
}

func TestManifestPreApplyHooksAfterFiltering(t *testing.T) {
	manifests := []Manifest{
		{Name: "k3s-bundle", Version: "1.0.0", Path: "https://example.com/crd.yaml", K3sOnly: true},
		{Name: "k3s-bundle", Version: "1.0.0", Path: "https://example.com/controller.yaml", K3sOnly: true},
		{Name: "plain", Version: "2.0.0", Path: "https://example.com/plain-a.yaml"},
		{Name: "plain", Version: "2.0.0", Path: "https://example.com/plain-b.yaml"},
	}

	calls := []string{}
	hooks := map[string]ManifestHook{
		"k3s-bundle": {
			PreApply: func(ctx context.Context, clientset KubernetesClient) error {
				calls = append(calls, "k3s-bundle")
				return nil
			},
		},
		"plain": {
			PreApply: func(ctx context.Context, clientset KubernetesClient) error {
				calls = append(calls, "plain")
				return nil
			},
		},
	}

	filtered, _ := manifestsForCluster(manifests, []NodeVersion{{Name: "a", Version: "v1.30.2-eks-1234567"}})
	preApply := manifestPreApplyHooks(filtered, hooks)
	if len(preApply) != 1 {
		t.Fatalf("got %d hooks, want 1: %v", len(preApply), preApply)
	}
	hook, ok := preApply[0]
	if !ok {
		t.Fatalf("expected the plain bundle's hook at index 0, got %v", preApply)
	}
	if err := hook(context.Background(), KubernetesClient{}); err != nil {
		t.Fatalf("hook: %v", err)
	}
	if !reflect.DeepEqual(calls, []string{"plain"}) {
		t.Errorf("hook at index 0 belongs to %v, want plain", calls)
	}

	unfiltered, _ := manifestsForCluster(manifests, []NodeVersion{{Name: "a", Version: "v1.36.7+k3s1"}})
	preApply = manifestPreApplyHooks(unfiltered, hooks)
	if len(preApply) != 2 {
		t.Fatalf("got %d hooks, want 2", len(preApply))
	}
	if _, ok := preApply[0]; !ok {
		t.Errorf("expected the k3s bundle's hook at index 0, got %v", preApply)
	}
	if _, ok := preApply[2]; !ok {
		t.Errorf("expected the plain bundle's hook at index 2, got %v", preApply)
	}
}
