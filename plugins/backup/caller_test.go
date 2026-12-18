package backup

import (
	"path/filepath"
	"testing"
)

const (
	backupDirRootError    = "--backup-dir can only be set to a directory other than /tmp as root on the Dokku server"
	backupImportRootError = "backup:import can only be run as root on the Dokku server"
)

func expectError(t *testing.T, err error, message string) {
	t.Helper()
	if err == nil || err.Error() != message {
		t.Fatalf("expected error %q, got %v", message, err)
	}
}

func TestValidateBackupDirForCaller(t *testing.T) {
	t.Setenv("SSH_USER", "dokku")
	expectError(t, validateBackupDirForCaller("/var/lib/dokku"), backupDirRootError)
	for _, dir := range []string{"", "/tmp", "/tmp/"} {
		if err := validateBackupDirForCaller(dir); err != nil {
			t.Fatalf("expected %q to be accepted, got %v", dir, err)
		}
	}

	t.Setenv("SSH_USER", "root")
	if err := validateBackupDirForCaller("/var/lib/dokku"); err != nil {
		t.Fatalf("expected root to be accepted, got %v", err)
	}
}

func TestRequireRootCaller(t *testing.T) {
	t.Setenv("SSH_USER", "dokku")
	expectError(t, requireRootCaller("backup:import"), backupImportRootError)

	t.Setenv("SSH_USER", "root")
	if err := requireRootCaller("backup:import"); err != nil {
		t.Fatalf("expected root to be accepted, got %v", err)
	}
}

func TestCommandImportNonRoot(t *testing.T) {
	t.Setenv("SSH_USER", "dokku")
	err := CommandImport(filepath.Join(t.TempDir(), "missing.tar.gz"), nil, nil, false, false)
	expectError(t, err, backupImportRootError)
}

func TestCommandExportBackupDirNonRoot(t *testing.T) {
	t.Setenv("SSH_USER", "dokku")
	err := CommandExport(nil, nil, "/var/lib/dokku", false)
	expectError(t, err, backupDirRootError)
}
