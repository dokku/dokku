package backup

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestValidateArguments(t *testing.T) {
	for _, tc := range []struct {
		command  string
		args     []string
		maxCount int
	}{
		{"backup:export", nil, 0},
		{"backup:import", nil, 1},
		{"backup:import", []string{"/tmp/file.tar.gz"}, 1},
	} {
		if err := ValidateArguments(tc.command, tc.args, tc.maxCount); err != nil {
			t.Fatalf("expected %s %v to be accepted, got %v", tc.command, tc.args, err)
		}
	}

	expectError(t, ValidateArguments("backup:export", []string{"my-app"}, 0), "Unexpected argument for backup:export: my-app. Specify an app after the command name, as in: backup:export --app my-app")
	expectError(t, ValidateArguments("backup:import", []string{"my-app", "/tmp/file.tar.gz"}, 1), "Unexpected argument for backup:import: my-app. Specify an app after the command name, as in: backup:import --app my-app")
}

func TestValidateServiceSpecs(t *testing.T) {
	if err := validateServiceSpecs([]string{"postgres", "postgres:db", "postgres:a:b"}); err != nil {
		t.Fatalf("expected the values to be accepted, got %v", err)
	}

	t.Setenv("SSH_USER", "root")
	for _, spec := range []string{"", ":", ":db", "postgres:"} {
		message := fmt.Sprintf("Invalid --service value %q, expected TYPE or TYPE:NAME", spec)
		specs := []string{"redis", spec}
		expectError(t, CommandExport(nil, specs, filepath.Join(t.TempDir(), "missing"), false), message)
		expectError(t, CommandImport("/tmp/missing.tar.gz", nil, specs, false, false), message)
	}
}
