package registry

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"testing"

	"github.com/dokku/dokku/plugins/common"
)

func setupOwnershipTest(t *testing.T, apps ...string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("DOKKU_ROOT", root)
	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
	t.Setenv("PLUGIN_ENABLED_PATH", t.TempDir())
	current, err := user.Current()
	if err != nil {
		t.Fatalf("user.Current: %v", err)
	}
	group, err := user.LookupGroupId(current.Gid)
	if err != nil {
		t.Fatalf("user.LookupGroupId: %v", err)
	}
	t.Setenv("DOKKU_SYSTEM_USER", current.Username)
	t.Setenv("DOKKU_SYSTEM_GROUP", group.Name)

	for _, app := range apps {
		if err := os.MkdirAll(filepath.Join(root, app), 0755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
	}
}

func writeOwnershipProperty(t *testing.T, appName string, property string, value string) {
	t.Helper()
	if err := common.PropertyWrite("registry", appName, property, value); err != nil {
		t.Fatalf("PropertyWrite: %v", err)
	}
}

func TestImageRepoOwner(t *testing.T) {
	apps := []string{"app-a", "app-b", "app-c"}
	for i := 0; i < 40; i++ {
		apps = append(apps, fmt.Sprintf("filler-%d", i))
	}
	setupOwnershipTest(t, apps...)
	writeOwnershipProperty(t, "app-c", "image-repo", "myorg/custom-c")

	cases := []struct {
		name    string
		image   string
		exclude string
		want    string
	}{
		{"default prefix", "dokku/app-b:latest", "app-a", "app-b"},
		{"own repository", "dokku/app-a:5", "app-a", ""},
		{"public image", "dokku/smoke-test-app:dockerfile", "app-a", ""},
		{"custom image-repo", "myorg/custom-c:1", "app-a", "app-c"},
		{"fully qualified", "docker.io/dokku/app-b@sha256:" + fmt.Sprintf("%064d", 0), "app-a", "app-b"},
		{"many apps", "dokku/filler-39", "app-a", "filler-39"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			owner, err := ImageRepoOwner(tc.image, tc.exclude)
			if err != nil {
				t.Fatalf("ImageRepoOwner: %v", err)
			}
			if owner != tc.want {
				t.Errorf("ImageRepoOwner(%q) = %q, want %q", tc.image, owner, tc.want)
			}
		})
	}
}

func TestImageRepoOwnerTemplateAndServer(t *testing.T) {
	setupOwnershipTest(t, "app-a", "app-b")
	writeOwnershipProperty(t, "--global", "image-repo-template", "myorg/{{ .AppName }}")

	owner, err := ImageRepoOwner("myorg/app-b:3", "app-a")
	if err != nil {
		t.Fatalf("ImageRepoOwner: %v", err)
	}
	if owner != "app-b" {
		t.Errorf("template prefix owner = %q, want app-b", owner)
	}

	writeOwnershipProperty(t, "app-b", "server", "registry.example.com")
	owner, err = ImageRepoOwner("registry.example.com/myorg/app-b:3", "app-a")
	if err != nil {
		t.Fatalf("ImageRepoOwner: %v", err)
	}
	if owner != "app-b" {
		t.Errorf("server prefix owner = %q, want app-b", owner)
	}

	if err := ValidateAppImageRepository("app-a"); err != nil {
		t.Errorf("ValidateAppImageRepository(app-a) = %v, want nil", err)
	}

	writeOwnershipProperty(t, "app-a", "image-repo", "dokku/app-b")
	if err := ValidateAppImageRepository("app-a"); err == nil {
		t.Errorf("ValidateAppImageRepository(app-a) = nil, want error")
	}
}

func TestImageRepoOwnerNoApps(t *testing.T) {
	setupOwnershipTest(t)
	owner, err := ImageRepoOwner("dokku/app-b", "app-a")
	if err != nil {
		t.Fatalf("ImageRepoOwner: %v", err)
	}
	if owner != "" {
		t.Errorf("ImageRepoOwner = %q, want empty", owner)
	}
}
