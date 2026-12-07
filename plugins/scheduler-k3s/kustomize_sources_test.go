package scheduler_k3s

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fluxcd/pkg/kustomize/filesys"
	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/api/types"
)

const kustomizeSourcesRenderedConfigMap = `apiVersion: v1
kind: ConfigMap
metadata:
  name: rendered
  namespace: default
data:
  key: value
`

func writeKustomizeTestFile(t *testing.T, path string, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
}

func writeKustomization(t *testing.T, directory string, body string) {
	t.Helper()
	writeKustomizeTestFile(t, filepath.Join(directory, "kustomization.yaml"), "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\n"+body)
}

// fakeGitDirectory creates a directory holding a git program that records each time it is run
func fakeGitDirectory(t *testing.T) (string, string) {
	t.Helper()
	directory := t.TempDir()
	marker := filepath.Join(t.TempDir(), "git-was-run")
	script := fmt.Sprintf("#!/bin/sh\necho run >> %q\nexit 1\n", marker)
	if err := os.WriteFile(filepath.Join(directory, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return directory, marker
}

// countingServer starts an http server that counts the requests it receives
func countingServer(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var count atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprint(w, "- op: add\n  path: /data/extra\n  value: added\n")
	}))
	t.Cleanup(server.Close)
	return server, &count
}

func unguardedKustomizeBuild(root string) error {
	fs, err := filesys.MakeFsOnDiskSecureBuild(root)
	if err != nil {
		return err
	}
	k := krusty.MakeKustomizer(&krusty.Options{
		LoadRestrictions: types.LoadRestrictionsNone,
		PluginConfig:     types.DisabledPluginConfig(),
	})
	_, err = k.Run(fs, root)
	return err
}

func TestIsRemoteKustomizeSource(t *testing.T) {
	remote := []string{
		"https://github.com/org/repo//deploy?ref=v1.0.0",
		"http://example.com/manifests/deployment.yaml",
		"HTTPS://example.com/manifests/deployment.yaml",
		"github.com/org/repo/deploy?ref=v1.0.0",
		"github.com:org/repo",
		"git::https://example.com/org/repo.git",
		"GIT::HTTPS://example.com/org/repo.git",
		"git::git@example.com:org/repo.git",
		"git@github.com:org/repo.git",
		"deploy@example.com:org/repo",
		"ssh://git@example.com/org/repo.git",
		"SSH://example.com/org/repo.git",
		"file:///srv/repo.git",
		"FILE:///srv/repo.git",
	}
	for _, value := range remote {
		if !isRemoteKustomizeSource(value) {
			t.Errorf("isRemoteKustomizeSource(%q) = false, want true", value)
		}
	}

	local := []string{
		"rendered.yaml",
		"base",
		"./base",
		"overlays/prod",
		"../shared",
		"/absolute/path",
		"patches/github.com.yaml",
		"1user@host/path",
	}
	for _, value := range local {
		if isRemoteKustomizeSource(value) {
			t.Errorf("isRemoteKustomizeSource(%q) = true, want false", value)
		}
	}
}

func TestValidateKustomizeSources(t *testing.T) {
	tests := []struct {
		name    string
		files   map[string]string
		wantErr string
	}{
		{
			name: "local tree",
			files: map[string]string{
				"kustomization.yaml":           "resources:\n- rendered.yaml\n- base\ncomponents:\n- component\npatches:\n- path: patch.yaml\nconfigMapGenerator:\n- name: settings\n  files:\n  - settings.txt\n  - key=settings.txt\n",
				"base/kustomization.yaml":      "resources:\n- configmap.yaml\n",
				"component/kustomization.yaml": "apiVersion: kustomize.config.k8s.io/v1alpha1\nkind: Component\n",
			},
		},
		{
			name: "remote resource",
			files: map[string]string{
				"kustomization.yaml": "resources:\n- rendered.yaml\n- https://github.com/org/repo//deploy?ref=v1.0.0\n",
			},
			wantErr: "https://github.com/org/repo//deploy?ref=v1.0.0 is not a local path",
		},
		{
			name: "remote base",
			files: map[string]string{
				"kustomization.yaml": "resources:\n- rendered.yaml\nbases:\n- github.com/org/repo/deploy\n",
			},
			wantErr: "github.com/org/repo/deploy is not a local path",
		},
		{
			name: "remote component",
			files: map[string]string{
				"kustomization.yaml": "resources:\n- rendered.yaml\ncomponents:\n- git@github.com:org/repo.git\n",
			},
			wantErr: "git@github.com:org/repo.git is not a local path",
		},
		{
			name: "remote transformer",
			files: map[string]string{
				"kustomization.yaml": "resources:\n- rendered.yaml\ntransformers:\n- ssh://example.com/org/repo.git\n",
			},
			wantErr: "ssh://example.com/org/repo.git is not a local path",
		},
		{
			name: "remote resource in a nested local base",
			files: map[string]string{
				"kustomization.yaml":               "resources:\n- rendered.yaml\n- overlays/prod\n",
				"overlays/prod/kustomization.yaml": "resources:\n- ../base\n",
				"overlays/base/kustomization.yaml": "resources:\n- file:///srv/repo.git\n",
			},
			wantErr: "kustomization overlays/base/kustomization.yaml: file:///srv/repo.git is not a local path",
		},
		{
			name: "patch from a url",
			files: map[string]string{
				"kustomization.yaml": "resources:\n- rendered.yaml\npatches:\n- path: https://example.com/patch.yaml\n",
			},
			wantErr: "https://example.com/patch.yaml is not a local path",
		},
		{
			name: "generator file from a url",
			files: map[string]string{
				"kustomization.yaml": "resources:\n- rendered.yaml\nconfigMapGenerator:\n- name: settings\n  files:\n  - key=https://example.com/settings.txt\n",
			},
			wantErr: "https://example.com/settings.txt is not a local path",
		},
		{
			name: "replacement from a url",
			files: map[string]string{
				"kustomization.yaml": "resources:\n- rendered.yaml\nreplacements:\n- path: http://example.com/replacement.yaml\n",
			},
			wantErr: "http://example.com/replacement.yaml is not a local path",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			for name, contents := range tc.files {
				if strings.HasSuffix(name, "kustomization.yaml") && !strings.Contains(contents, "kind: Component") {
					writeKustomization(t, filepath.Join(root, filepath.Dir(name)), contents)
					continue
				}
				writeKustomizeTestFile(t, filepath.Join(root, name), contents)
			}

			err := validateKustomizeSources(root)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("validateKustomizeSources() error = %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("validateKustomizeSources() succeeded, want error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("validateKustomizeSources() error = %q, want it to contain %q", err.Error(), tc.wantErr)
			}
		})
	}
}

func TestKustomizeRendererDoesNotRunGit(t *testing.T) {
	gitDirectory, marker := fakeGitDirectory(t)
	t.Setenv("PATH", gitDirectory+string(os.PathListSeparator)+os.Getenv("PATH"))

	newRoot := func(t *testing.T) string {
		root := t.TempDir()
		writeKustomizeTestFile(t, filepath.Join(root, "rendered.yaml"), kustomizeSourcesRenderedConfigMap)
		writeKustomization(t, root, "resources:\n- rendered.yaml\n- file:///srv/repo.git?ref=main\n")
		return root
	}

	t.Run("fixture runs git without the guard", func(t *testing.T) {
		os.Remove(marker)
		if err := unguardedKustomizeBuild(newRoot(t)); err == nil {
			t.Fatal("unguarded build succeeded, want an error from the fake git")
		}
		if _, err := os.Stat(marker); err != nil {
			t.Fatalf("fake git was not run by the unguarded build: %v", err)
		}
	})

	t.Run("renderer", func(t *testing.T) {
		os.Remove(marker)
		renderer := &KustomizeRenderer{KustomizeRootPath: newRoot(t), ReleaseName: "test", Namespace: "default"}
		_, err := renderer.Run(bytes.NewBufferString(kustomizeSourcesRenderedConfigMap))
		if err == nil {
			t.Fatal("Run() succeeded, want an error")
		}
		if !strings.Contains(err.Error(), "is not a local path") {
			t.Fatalf("Run() error = %q, want it to mention a non-local path", err.Error())
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("git was run during the kustomize build")
		}
	})

	t.Run("build", func(t *testing.T) {
		os.Remove(marker)
		if _, err := buildKustomization(newRoot(t)); err == nil {
			t.Fatal("buildKustomization() succeeded, want an error")
		}
		if _, err := os.Stat(marker); err == nil {
			t.Fatal("git was run during the kustomize build")
		}
	})
}

func TestKustomizeRendererDoesNotFetchURLs(t *testing.T) {
	server, count := countingServer(t)

	newRoot := func(t *testing.T) string {
		root := t.TempDir()
		writeKustomizeTestFile(t, filepath.Join(root, "rendered.yaml"), kustomizeSourcesRenderedConfigMap)
		writeKustomization(t, root, fmt.Sprintf("resources:\n- rendered.yaml\npatches:\n- path: %s/patch.yaml\n  target:\n    kind: ConfigMap\n", server.URL))
		return root
	}

	t.Run("fixture fetches without the guard", func(t *testing.T) {
		count.Store(0)
		if err := unguardedKustomizeBuild(newRoot(t)); err != nil {
			t.Fatalf("unguarded build error = %v", err)
		}
		if count.Load() == 0 {
			t.Fatal("unguarded build made no request")
		}
	})

	t.Run("renderer", func(t *testing.T) {
		count.Store(0)
		renderer := &KustomizeRenderer{KustomizeRootPath: newRoot(t), ReleaseName: "test", Namespace: "default"}
		_, err := renderer.Run(bytes.NewBufferString(kustomizeSourcesRenderedConfigMap))
		if err == nil {
			t.Fatal("Run() succeeded, want an error")
		}
		if !strings.Contains(err.Error(), "is not a local path") {
			t.Fatalf("Run() error = %q, want it to mention a non-local path", err.Error())
		}
		if got := count.Load(); got != 0 {
			t.Fatalf("server received %d requests, want 0", got)
		}
	})

	t.Run("build", func(t *testing.T) {
		count.Store(0)
		_, err := buildKustomization(newRoot(t))
		if err == nil {
			t.Fatal("buildKustomization() succeeded, want an error")
		}
		if !strings.Contains(err.Error(), "is not a local path") {
			t.Fatalf("buildKustomization() error = %q, want it to mention a non-local path", err.Error())
		}
		if got := count.Load(); got != 0 {
			t.Fatalf("server received %d requests, want 0", got)
		}
	})
}

func TestRunWithoutRemoteSourcesRestoresState(t *testing.T) {
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	originalTransport := http.DefaultTransport

	var pathDuringRun string
	var transportDuringRun http.RoundTripper
	if err := runWithoutRemoteSources(func() error {
		pathDuringRun = os.Getenv("PATH")
		transportDuringRun = http.DefaultTransport
		return nil
	}); err != nil {
		t.Fatalf("runWithoutRemoteSources() error = %v", err)
	}

	if pathDuringRun != "" {
		t.Errorf("PATH during run = %q, want empty", pathDuringRun)
	}
	if _, ok := transportDuringRun.(localOnlyTransport); !ok {
		t.Errorf("default transport during run = %T, want localOnlyTransport", transportDuringRun)
	}
	if got := os.Getenv("PATH"); got != "/usr/local/bin:/usr/bin:/bin" {
		t.Errorf("PATH after run = %q, want it restored", got)
	}
	if http.DefaultTransport != originalTransport {
		t.Error("default transport was not restored")
	}

	failure := errors.New("build failed")
	if err := runWithoutRemoteSources(func() error { return failure }); !errors.Is(err, failure) {
		t.Fatalf("runWithoutRemoteSources() error = %v, want %v", err, failure)
	}
	if got := os.Getenv("PATH"); got != "/usr/local/bin:/usr/bin:/bin" {
		t.Errorf("PATH after failed run = %q, want it restored", got)
	}
	if http.DefaultTransport != originalTransport {
		t.Error("default transport was not restored after a failed run")
	}
}

func TestKustomizeRendererAppliesLocalKustomization(t *testing.T) {
	root := t.TempDir()
	writeKustomizeTestFile(t, filepath.Join(root, "patch.yaml"), "- op: add\n  path: /data/extra\n  value: added\n")
	writeKustomization(t, root, "resources:\n- rendered.yaml\npatches:\n- path: patch.yaml\n  target:\n    kind: ConfigMap\n")

	renderer := &KustomizeRenderer{KustomizeRootPath: root, ReleaseName: "test", Namespace: "default"}
	output, err := renderer.Run(bytes.NewBufferString(kustomizeSourcesRenderedConfigMap))
	if err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if !strings.Contains(output.String(), "extra: added") {
		t.Fatalf("Run() output does not include the local patch:\n%s", output.String())
	}
}
