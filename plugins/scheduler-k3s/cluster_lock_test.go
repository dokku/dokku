package scheduler_k3s

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAcquireFileLockIsExclusive(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), clusterLockFileName)
	if err := os.WriteFile(lockPath, nil, 0644); err != nil {
		t.Fatalf("unable to create lock file: %v", err)
	}

	release, err := acquireFileLock(lockPath)
	if err != nil {
		t.Fatalf("first acquire failed: %v", err)
	}

	if _, err := acquireFileLock(lockPath); !errors.Is(err, errFileLockHeld) {
		t.Fatalf("second acquire while held returned %v, want errFileLockHeld", err)
	}

	_, err = acquireNamedFileLock(lockPath, "scheduler-k3s:upgrade")
	if err == nil {
		t.Fatal("named acquire while held succeeded, want an error")
	}
	for _, want := range []string{lockPath, "scheduler-k3s:upgrade", "Another scheduler-k3s command"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err.Error(), want)
		}
	}

	release()

	releaseAgain, err := acquireFileLock(lockPath)
	if err != nil {
		t.Fatalf("acquire after release failed: %v", err)
	}
	releaseAgain()
}

func TestAcquireFileLockMissingFile(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "missing.lock")
	_, err := acquireFileLock(lockPath)
	if err == nil {
		t.Fatal("acquire of a missing lock file succeeded, want an error")
	}
	if errors.Is(err, errFileLockHeld) {
		t.Fatalf("acquire of a missing lock file returned errFileLockHeld, want an open error")
	}
}

func TestCommandProfilesRemoveRefusesWhileLocked(t *testing.T) {
	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
	lockPath := clusterLockPath()
	if err := os.MkdirAll(filepath.Dir(lockPath), 0755); err != nil {
		t.Fatalf("unable to create lock directory: %v", err)
	}
	if err := os.WriteFile(lockPath, nil, 0644); err != nil {
		t.Fatalf("unable to create lock file: %v", err)
	}

	release, err := acquireFileLock(lockPath)
	if err != nil {
		t.Fatalf("acquire failed: %v", err)
	}
	defer release()

	err = CommandProfilesRemove("edge-workers")
	if err == nil || !strings.Contains(err.Error(), "scheduler-k3s:profiles:remove") || !strings.Contains(err.Error(), "Another scheduler-k3s command") {
		t.Errorf("unexpected error: %v", err)
	}
}
