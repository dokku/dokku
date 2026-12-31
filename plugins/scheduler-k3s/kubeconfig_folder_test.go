package scheduler_k3s

import (
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
)

// TestCreateKubeconfigFolder pins that files created in the folder, whether it
// is new or exists already, get the group of the dokku user, and that a new
// folder can be reached by every user when a strict umask is set.
func TestCreateKubeconfigFolder(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("changing the group of a folder requires root")
	}
	group, err := user.LookupGroup("daemon")
	if err != nil {
		t.Skip("the daemon group does not exist")
	}
	t.Setenv("DOKKU_SYSTEM_GROUP", group.Name)

	umask := syscall.Umask(0077)
	t.Cleanup(func() { syscall.Umask(umask) })

	parent := filepath.Join(t.TempDir(), "rancher")
	for name, folder := range map[string]string{"new": filepath.Join(parent, "k3s"), "existing": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			if err := createKubeconfigFolder(folder); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(folder)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0755 || info.Sys().(*syscall.Stat_t).Uid != 0 {
				t.Errorf("folder has mode %s and owner %d, want 0755 and root", info.Mode(), info.Sys().(*syscall.Stat_t).Uid)
			}

			file := filepath.Join(folder, "k3s.yaml")
			if err := os.WriteFile(file, nil, 0600); err != nil {
				t.Fatal(err)
			}
			info, err = os.Stat(file)
			if err != nil {
				t.Fatal(err)
			}
			if got := strconv.Itoa(int(info.Sys().(*syscall.Stat_t).Gid)); got != group.Gid {
				t.Errorf("file has group %s, want %s", got, group.Gid)
			}
		})
	}

	info, err := os.Stat(parent)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0755 {
		t.Errorf("parent folder has mode %s, want 0755", info.Mode())
	}
}
