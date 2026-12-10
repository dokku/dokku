package scheduler_k3s

import (
	"context"
	"reflect"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	"sigs.k8s.io/yaml"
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
	hook, ok := preApply[1]
	if !ok {
		t.Fatalf("expected the plain bundle's hook at index 1, the bundle's last file, got %v", preApply)
	}
	if err := hook(context.Background(), KubernetesClient{}); err != nil {
		t.Fatalf("hook: %v", err)
	}
	if !reflect.DeepEqual(calls, []string{"plain"}) {
		t.Errorf("hook at index 1 belongs to %v, want plain", calls)
	}

	unfiltered, _ := manifestsForCluster(manifests, []NodeVersion{{Name: "a", Version: "v1.36.7+k3s1"}})
	preApply = manifestPreApplyHooks(unfiltered, hooks)
	if len(preApply) != 2 {
		t.Fatalf("got %d hooks, want 2", len(preApply))
	}
	if _, ok := preApply[1]; !ok {
		t.Errorf("expected the k3s bundle's hook at index 1, got %v", preApply)
	}
	if _, ok := preApply[3]; !ok {
		t.Errorf("expected the plain bundle's hook at index 3, got %v", preApply)
	}
}

func TestManifestApplySource(t *testing.T) {
	manifest := Manifest{Name: "bundle", Version: "1.0.0", Path: "https://example.com/controller.yaml"}

	t.Run("a prefetched url uses its local path without a fetch", func(t *testing.T) {
		path, fetch, err := manifestApplySource(manifest, map[string]string{manifest.Path: "/tmp/controller.yaml"}, true)
		if err != nil || fetch || path != "/tmp/controller.yaml" {
			t.Errorf("got %q, %v, %v", path, fetch, err)
		}
	})

	t.Run("a url missing from the prefetched map is an error", func(t *testing.T) {
		_, _, err := manifestApplySource(manifest, map[string]string{"https://example.com/other.yaml": "/tmp/other.yaml"}, false)
		if err == nil || !strings.Contains(err.Error(), "was not prefetched") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("without a map a file with a transform is fetched", func(t *testing.T) {
		path, fetch, err := manifestApplySource(manifest, nil, true)
		if err != nil || !fetch || path != "" {
			t.Errorf("got %q, %v, %v", path, fetch, err)
		}
	})

	t.Run("without a map any other file is applied by url", func(t *testing.T) {
		path, fetch, err := manifestApplySource(manifest, nil, false)
		if err != nil || fetch || path != manifest.Path {
			t.Errorf("got %q, %v, %v", path, fetch, err)
		}
	})
}

func TestManifestPostApplyAndTransformHooksAfterFiltering(t *testing.T) {
	manifests := []Manifest{
		{Name: "plain", Version: "2.0.0", Path: "https://example.com/plain.yaml"},
		{Name: "k3s-bundle", Version: "1.0.0", Path: "https://example.com/crd.yaml", K3sOnly: true},
		{Name: "k3s-bundle", Version: "1.0.0", Path: "https://example.com/controller.yaml", K3sOnly: true},
		{Name: "hooked", Version: "3.0.0", Path: "https://example.com/hooked-a.yaml"},
		{Name: "hooked", Version: "3.0.0", Path: "https://example.com/hooked-b.yaml"},
	}

	noop := func(ctx context.Context, clientset KubernetesClient) error { return nil }
	transform := func(data []byte) ([]byte, error) { return data, nil }
	hooks := map[string]ManifestHook{
		"k3s-bundle": {PostApply: noop, Transform: transform},
		"hooked":     {PostApply: noop, Transform: transform},
	}

	unfiltered, _ := manifestsForCluster(manifests, []NodeVersion{{Name: "a", Version: "v1.36.7+k3s1"}})
	postApply := manifestPostApplyHooks(unfiltered, hooks)
	if len(postApply) != 2 || postApply[2] == nil || postApply[4] == nil {
		t.Errorf("post-apply hooks = %v, want the last file of each bundle, 2 and 4", postApply)
	}
	transforms := manifestTransformHooks(unfiltered, hooks)
	if len(transforms) != 4 || transforms[1] == nil || transforms[2] == nil || transforms[3] == nil || transforms[4] == nil {
		t.Errorf("transforms = %v, want every file of each bundle", transforms)
	}

	filtered, _ := manifestsForCluster(manifests, []NodeVersion{{Name: "a", Version: "v1.30.2-eks-1234567"}})
	postApply = manifestPostApplyHooks(filtered, hooks)
	if len(postApply) != 1 || postApply[2] == nil {
		t.Errorf("post-apply hooks after filtering = %v, want only index 2", postApply)
	}
	transforms = manifestTransformHooks(filtered, hooks)
	if len(transforms) != 2 || transforms[1] == nil || transforms[2] == nil {
		t.Errorf("transforms after filtering = %v, want indexes 1 and 2", transforms)
	}
}

const sucControllerManifest = `apiVersion: v1
kind: Namespace
metadata:
  name: system-upgrade
---
# keep this comment
apiVersion: v1
kind: ServiceAccount
metadata:
  name: system-upgrade
  namespace: system-upgrade
---
apiVersion: apps/v1
kind: Deployment
metadata:
  name: system-upgrade-controller
  namespace: system-upgrade
spec:
  selector:
    matchLabels:
      upgrade.cattle.io/controller: system-upgrade-controller
  template:
    metadata:
      labels:
        upgrade.cattle.io/controller: system-upgrade-controller
    spec:
      containers:
      - name: system-upgrade-controller
        image: rancher/system-upgrade-controller:v0.21.1
      tolerations:
      - key: CriticalAddonsOnly
        operator: Exists
`

const sucCRDManifest = `apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: plans.upgrade.cattle.io
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: system-upgrade-controller
`

func TestAddSUCUnschedulableToleration(t *testing.T) {
	t.Run("adds the toleration to the Deployment", func(t *testing.T) {
		out, err := addSUCUnschedulableToleration([]byte(sucControllerManifest))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		documents := yamlDocumentSeparator.Split(string(out), -1)
		original := yamlDocumentSeparator.Split(sucControllerManifest, -1)
		if len(documents) != 3 {
			t.Fatalf("got %d documents", len(documents))
		}
		if documents[0] != original[0] || documents[1] != original[1] {
			t.Errorf("other documents changed:\n%s", out)
		}

		deployment := appsv1.Deployment{}
		if err := yaml.Unmarshal([]byte(documents[2]), &deployment); err != nil {
			t.Fatalf("unable to parse the deployment: %v", err)
		}
		if !sucHasUnschedulableToleration(deployment) {
			t.Errorf("toleration missing: %+v", deployment.Spec.Template.Spec.Tolerations)
		}
		if len(deployment.Spec.Template.Spec.Tolerations) != 2 {
			t.Errorf("tolerations = %+v", deployment.Spec.Template.Spec.Tolerations)
		}

		again, err := addSUCUnschedulableToleration(out)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(again) != string(out) {
			t.Errorf("a manifest with the toleration changed:\n%s", again)
		}
	})

	t.Run("a file without the Deployment is unchanged", func(t *testing.T) {
		out, err := addSUCUnschedulableToleration([]byte(sucCRDManifest))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(out) != sucCRDManifest {
			t.Errorf("file changed:\n%s", out)
		}
	})
}
