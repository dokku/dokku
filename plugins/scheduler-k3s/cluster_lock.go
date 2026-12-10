package scheduler_k3s

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/dokku/dokku/plugins/common"
)

// clusterLockFileName names the lock file, inside the plugin's data
// directory, that serializes the scheduler-k3s commands that change the cluster
const clusterLockFileName = ".cluster.lock"

// errFileLockHeld is returned by acquireFileLock when another process, or
// another open file in this process, holds the lock
var errFileLockHeld = errors.New("lock is held")

// clusterLockPath returns the path of the lock file that serializes the
// scheduler-k3s commands that change the cluster
func clusterLockPath() string {
	return filepath.Join(common.GetDataDirectory("scheduler-k3s"), clusterLockFileName)
}

// acquireClusterLock takes the cluster lock and returns a function that
// releases it. It fails right away when another scheduler-k3s command that
// changes the cluster holds the lock. The command name is used in the error
// message.
func acquireClusterLock(commandName string) (func(), error) {
	lockPath := clusterLockPath()
	if err := ensureClusterLockFile(lockPath); err != nil {
		return nil, err
	}

	return acquireNamedFileLock(lockPath, commandName)
}

// ensureClusterLockFile creates the cluster lock file and its directory when
// missing, owned by the dokku user so that commands run as root and as the
// dokku user can both open it
func ensureClusterLockFile(lockPath string) error {
	directory := filepath.Dir(lockPath)
	if !common.DirectoryExists(directory) {
		if err := common.CreateDataDirectory("scheduler-k3s"); err != nil {
			return fmt.Errorf("Unable to create %s: %w", directory, err)
		}
	}

	if common.FileExists(lockPath) {
		return nil
	}

	file, err := os.OpenFile(lockPath, os.O_RDONLY|os.O_CREATE, 0644)
	if err != nil {
		return fmt.Errorf("Unable to create lock file %s: %w", lockPath, err)
	}
	file.Close()

	if err := common.SetPermissions(common.SetPermissionInput{
		Filename: lockPath,
		Mode:     os.FileMode(0644),
	}); err != nil {
		return fmt.Errorf("Unable to set permissions on lock file %s: %w", lockPath, err)
	}
	return nil
}

// acquireNamedFileLock takes an exclusive lock on lockPath, and returns an
// error naming the lock and the command when the lock is held
func acquireNamedFileLock(lockPath string, commandName string) (func(), error) {
	release, err := acquireFileLock(lockPath)
	if errors.Is(err, errFileLockHeld) {
		return nil, fmt.Errorf("Another scheduler-k3s command that changes the cluster is running, as the lock %s is held. Wait for it to finish, then re-run 'dokku %s'", lockPath, commandName)
	}
	return release, err
}

// acquireFileLock takes an exclusive, non-blocking flock on lockPath, which
// must already exist, and returns a function that releases it. It returns
// errFileLockHeld when the lock is held elsewhere.
func acquireFileLock(lockPath string) (func(), error) {
	file, err := os.Open(lockPath)
	if err != nil {
		return nil, fmt.Errorf("Unable to open lock file %s: %w", lockPath, err)
	}

	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errFileLockHeld
		}
		return nil, fmt.Errorf("Unable to lock %s: %w", lockPath, err)
	}

	return func() {
		syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
		file.Close()
	}, nil
}
