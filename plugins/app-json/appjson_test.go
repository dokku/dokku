package appjson

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestValidateHealthchecksAcceptsWellFormedValues(t *testing.T) {
	tests := []struct {
		name        string
		healthcheck Healthcheck
	}{
		{name: "empty", healthcheck: Healthcheck{}},
		{name: "root path", healthcheck: Healthcheck{Path: "/"}},
		{name: "nested path", healthcheck: Healthcheck{Path: "/health/ready"}},
		{name: "query string", healthcheck: Healthcheck{Path: "/health?full=1&verbose=true"}},
		{name: "percent encoded", healthcheck: Healthcheck{Path: "/health%20check"}},
		{name: "http scheme", healthcheck: Healthcheck{Path: "/", Scheme: "http"}},
		{name: "https scheme", healthcheck: Healthcheck{Path: "/", Scheme: "https"}},
		{name: "uppercase scheme", healthcheck: Healthcheck{Path: "/", Scheme: "HTTPS"}},
		{name: "command check", healthcheck: Healthcheck{Command: []string{"/bin/sh", "-c", "echo ok"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			appJSON := AppJSON{Healthchecks: map[string][]Healthcheck{"web": {tt.healthcheck}}}
			if err := validateHealthchecks(appJSON); err != nil {
				t.Errorf("validateHealthchecks() returned unexpected error: %v", err)
			}
		})
	}
}

func TestValidateHealthchecksRejectsMalformedValues(t *testing.T) {
	tests := []struct {
		name        string
		healthcheck Healthcheck
		wantField   string
	}{
		{name: "relative path", healthcheck: Healthcheck{Path: "health"}, wantField: "path"},
		{name: "space", healthcheck: Healthcheck{Path: "/health check"}, wantField: "path"},
		{name: "tab", healthcheck: Healthcheck{Path: "/health\tcheck"}, wantField: "path"},
		{name: "newline", healthcheck: Healthcheck{Path: "/health\ncheck"}, wantField: "path"},
		{name: "control character", healthcheck: Healthcheck{Path: "/health\x00"}, wantField: "path"},
		{name: "double quote", healthcheck: Healthcheck{Path: `/health"`}, wantField: "path"},
		{name: "single quote", healthcheck: Healthcheck{Path: `/health'`}, wantField: "path"},
		{name: "backslash", healthcheck: Healthcheck{Path: `/health\ check`}, wantField: "path"},
		{name: "unknown scheme", healthcheck: Healthcheck{Path: "/", Scheme: "tcp"}, wantField: "scheme"},
		{name: "scheme with whitespace", healthcheck: Healthcheck{Path: "/", Scheme: "http s"}, wantField: "scheme"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			appJSON := AppJSON{Healthchecks: map[string][]Healthcheck{"web": {tt.healthcheck}}}
			err := validateHealthchecks(appJSON)
			if err == nil {
				t.Fatalf("validateHealthchecks() returned nil, want error for %s", tt.wantField)
			}

			if !strings.Contains(err.Error(), tt.wantField) {
				t.Errorf("validateHealthchecks() error = %q, want it to mention %q", err.Error(), tt.wantField)
			}
		})
	}
}

func TestValidateHealthchecksNamesTheOffendingCheck(t *testing.T) {
	appJSON := AppJSON{Healthchecks: map[string][]Healthcheck{
		"web": {
			{Name: "ok", Path: "/ready"},
			{Path: "/health check"},
		},
	}}

	err := validateHealthchecks(appJSON)
	if err == nil {
		t.Fatal("validateHealthchecks() returned nil, want error")
	}

	for _, want := range []string{"#2", "web"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("validateHealthchecks() error = %q, want it to mention %q", err.Error(), want)
		}
	}
}

func TestValidateFormation(t *testing.T) {
	quantity := 1
	tests := []struct {
		name      string
		formation map[string]Formation
		wantError bool
	}{
		{name: "empty", formation: nil},
		{name: "valid process type", formation: map[string]Formation{"urgent-worker": {Quantity: &quantity}}},
		{name: "invalid process type without a quantity", formation: map[string]Formation{"worker.one": {}}},
		{name: "invalid process type with a quantity", formation: map[string]Formation{"worker.one": {Quantity: &quantity}}, wantError: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateFormation(AppJSON{Formation: tt.formation})
			if (err != nil) != tt.wantError {
				t.Errorf("validateFormation() error = %v, want error: %v", err, tt.wantError)
			}
		})
	}
}

// stubProcfileCommandFetcher replaces the procfile-get-command call for the duration of a test
func stubProcfileCommandFetcher(t *testing.T, command string, err error) {
	t.Helper()

	original := procfileCommandFetcher
	procfileCommandFetcher = func(appName string, processType string, port string) (string, error) {
		if processType != "release" {
			t.Fatalf("expected the release process type, got %q", processType)
		}
		return command, err
	}
	t.Cleanup(func() {
		procfileCommandFetcher = original
	})
}

func TestGetReleaseCommandReturnsTheCommand(t *testing.T) {
	stubProcfileCommandFetcher(t, "python3 release.py", nil)

	command, err := getReleaseCommand("test-app")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if command != "python3 release.py" {
		t.Fatalf("expected the release command, got %q", command)
	}
}

func TestGetReleaseCommandReturnsEmptyWhenMissing(t *testing.T) {
	stubProcfileCommandFetcher(t, "", nil)

	command, err := getReleaseCommand("test-app")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if command != "" {
		t.Fatalf("expected an empty command, got %q", command)
	}
}

func TestGetReleaseCommandReturnsLookupErrors(t *testing.T) {
	stubProcfileCommandFetcher(t, "", errors.New("config-export failed"))

	if _, err := getReleaseCommand("test-app"); err == nil {
		t.Fatal("expected the lookup error to be returned, got none")
	}
}

func TestFilterDeployTaskDockerArgs(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want []string
	}{
		{"short publish all keeps the next option", []string{"-P", "-v", "/a:/b"}, []string{"-v", "/a:/b"}},
		{"short publish all with a value", []string{"-P=true", "-v", "/a:/b"}, []string{"-v", "/a:/b"}},
		{"publish all keeps the next option", []string{"--publish-all", "-v", "/a:/b"}, []string{"-v", "/a:/b"}},
		{"publish all with a value", []string{"--publish-all=true", "-v", "/a:/b"}, []string{"-v", "/a:/b"}},
		{"attached port", []string{"-p80:5000", "-v", "/a:/b"}, []string{"-v", "/a:/b"}},
		{"value options with a space", []string{"-p", "80:5000", "--publish", "81:5000", "--memory", "1g", "--restart", "always", "--init"}, []string{"--init"}},
		{"value options with an equals sign", []string{"-p=80:5000", "--publish=81:5000", "--cpus=1", "--gpus=all", "--memory-swap=1g", "--init"}, []string{"--init"}},
		{"similar names are kept", []string{"--pid=host", "--privileged", "--memory-swappiness=1"}, []string{"--pid=host", "--privileged", "--memory-swappiness=1"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := filterDeployTaskDockerArgs(tc.args); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}
