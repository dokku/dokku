package nginxvhosts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestValidateLogPath(t *testing.T) {
	base := t.TempDir()
	logDir := filepath.Join(base, "log")
	outside := filepath.Join(base, "outside")
	for _, dir := range []string{logDir, outside} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(logDir, "linked")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "file.log"), filepath.Join(logDir, "file-link.log")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	valid := []string{"", "off", "/dev/null", "/dev/stdout", "/dev/stderr", filepath.Join(logDir, "app-access.log"), filepath.Join(logDir, "apps", "app.log")}
	for _, value := range valid {
		if err := validateLogPath("access-log-path", value, logDir); err != nil {
			t.Errorf("expected %q to be accepted, got %v", value, err)
		}
	}

	invalid := []string{
		logDir,
		filepath.Join(logDir, "..", "outside", "app.log"),
		filepath.Join(outside, "app.log"),
		filepath.Join(logDir, "linked", "app.log"),
		filepath.Join(logDir, "file-link.log"),
		"/home/dokku/app/ENV",
		"relative.log",
	}
	for _, value := range invalid {
		if err := validateLogPath("access-log-path", value, logDir); err == nil {
			t.Errorf("expected %q to be rejected", value)
		}
	}
}

func TestValidatePropertyValueLogPath(t *testing.T) {
	if err := ValidatePropertyValue("error-log-path", "/home/dokku/app/ENV"); err == nil {
		t.Fatal("expected a log path outside the nginx log directory to be rejected")
	}

	if err := ValidatePropertyValue("error-log-path", "off"); err != nil {
		t.Fatalf("expected off to be accepted, got %v", err)
	}
}
