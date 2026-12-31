package ps

import (
	"fmt"
	"io"
	"os"
	"os/user"
	"reflect"
	"testing"
	"time"

	"github.com/dokku/dokku/plugins/common"
	dockeroptions "github.com/dokku/dokku/plugins/docker-options"
)

// captureStderr returns what fn writes to stderr
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	stderr := os.Stderr
	os.Stderr = writer
	defer func() { os.Stderr = stderr }()
	fn()
	writer.Close()

	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(output)
}

// setupRestartPolicyEnv prepares an empty property store owned by the current
// user
func setupRestartPolicyEnv(t *testing.T) {
	t.Helper()

	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	group, err := user.LookupGroupId(current.Gid)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
	t.Setenv("DOKKU_SYSTEM_USER", current.Username)
	t.Setenv("DOKKU_SYSTEM_GROUP", group.Name)
}

func TestMigrateRestartPolicy(t *testing.T) {
	cases := []struct {
		name        string
		options     []string
		appPolicy   string
		global      string
		wantPolicy  string
		wantOptions []string
		wantWarning bool
	}{
		{name: "equals form", options: []string{"--restart=always"}, wantPolicy: "always"},
		{name: "space form", options: []string{"--restart always"}, wantPolicy: "always"},
		{name: "quoted form", options: []string{"--restart 'always'"}, wantPolicy: "always"},
		{name: "last valid policy wins", options: []string{"--restart always", "--restart=unless-stopped", "--restart=whenever"}, wantPolicy: "unless-stopped", wantWarning: true},
		{name: "invalid multi-word policy", options: []string{"--restart 'always --privileged'"}, wantWarning: true},
		{name: "policy with retries", options: []string{"--restart 'on-failure:5'"}, wantPolicy: "on-failure:5"},
		{name: "policy with another flag", options: []string{"--restart=always --memory 1g"}, wantWarning: true},
		{name: "empty policy", options: []string{"--restart="}, wantWarning: true},
		{name: "option without a value", options: []string{"--restart"}, wantOptions: []string{"--restart"}},
		{name: "option and value as one word", options: []string{"'--restart always'"}, wantOptions: []string{"'--restart always'"}},
		{name: "option that cannot be parsed", options: []string{"--restart 'always"}, wantOptions: []string{"--restart 'always"}},
		{name: "several forms of one policy", options: []string{"--restart always", "--restart 'always'", "--restart=always", "--restart always"}, wantPolicy: "always"},
		{name: "existing policy is kept", options: []string{"--restart always"}, appPolicy: "unless-stopped", wantPolicy: "unless-stopped", wantWarning: true},
		{name: "default does not override the global policy", options: []string{"--restart on-failure:10"}, global: "always"},
		{name: "other options are kept", options: []string{"--memory 1g", "--restart=always"}, wantPolicy: "always", wantOptions: []string{"--memory 1g"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupRestartPolicyEnv(t)

			for property, lines := range map[string][]string{"_default_.deploy": tc.options, "worker.deploy": {"--restart always"}} {
				if err := common.PropertyListWrite("docker-options", "test-app", property, lines); err != nil {
					t.Fatal(err)
				}
			}
			for scope, policy := range map[string]string{"test-app": tc.appPolicy, "--global": tc.global} {
				if policy == "" {
					continue
				}
				if err := common.PropertyWrite("ps", scope, "restart-policy", policy); err != nil {
					t.Fatal(err)
				}
			}

			for _, run := range []string{"first", "second"} {
				warnings := captureStderr(t, func() {
					if err := migrateRestartPolicy("test-app"); err != nil {
						t.Fatalf("%s run: %v", run, err)
					}
				})
				if got, want := warnings != "", tc.wantWarning && run == "first"; got != want {
					t.Errorf("%s run: warnings = %q, want a warning: %t", run, warnings, want)
				}
				if got := reportRestartPolicy("test-app"); got != tc.wantPolicy {
					t.Errorf("%s run: restart-policy = %q, want %q", run, got, tc.wantPolicy)
				}

				got, err := dockeroptions.GetDockerOptionsForPhase("test-app", "deploy")
				if err != nil {
					t.Fatal(err)
				}
				if len(got) != len(tc.wantOptions) || (len(got) > 0 && !reflect.DeepEqual(got, tc.wantOptions)) {
					t.Errorf("%s run: options = %v, want %v", run, got, tc.wantOptions)
				}
			}

			got, err := dockeroptions.GetDockerOptionsForProcessPhase("test-app", "worker", "deploy")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, []string{"--restart always"}) {
				t.Errorf("worker options = %v, want them untouched", got)
			}
		})
	}
}

// TestMigrateRestartPolicyAfterFailedUpdate covers a run that stored the policy
// but could not remove the options
func TestMigrateRestartPolicyAfterFailedUpdate(t *testing.T) {
	setupRestartPolicyEnv(t)
	options := []string{"--memory 1g", "--restart always", "--restart=unless-stopped"}
	if err := common.PropertyListWrite("docker-options", "test-app", "_default_.deploy", options); err != nil {
		t.Fatal(err)
	}
	if err := common.PropertyWrite("ps", "test-app", "restart-policy", "unless-stopped"); err != nil {
		t.Fatal(err)
	}

	systemUser := os.Getenv("DOKKU_SYSTEM_USER")
	t.Setenv("DOKKU_SYSTEM_USER", "missing-user")
	if err := migrateRestartPolicy("test-app"); err == nil {
		t.Fatal("expected an error")
	}
	got, err := dockeroptions.GetDockerOptionsForPhase("test-app", "deploy")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, options) {
		t.Errorf("options = %v, want %v", got, options)
	}

	t.Setenv("DOKKU_SYSTEM_USER", systemUser)
	if err := migrateRestartPolicy("test-app"); err != nil {
		t.Fatal(err)
	}
	got, err = dockeroptions.GetDockerOptionsForPhase("test-app", "deploy")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"--memory 1g"}) {
		t.Errorf("options = %v, want only the memory option", got)
	}
	if got := reportRestartPolicy("test-app"); got != "unless-stopped" {
		t.Errorf("restart-policy = %q, want unless-stopped", got)
	}
}

func TestMigrateRestartPolicyManyOptions(t *testing.T) {
	setupRestartPolicyEnv(t)
	options := []string{"--memory 1g"}
	for i := 0; i < 5000; i++ {
		options = append(options, fmt.Sprintf("--restart on-failure:%d", i+1))
	}
	if err := common.PropertyListWrite("docker-options", "test-app", "_default_.deploy", options); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	if err := migrateRestartPolicy("test-app"); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("migration took %s", elapsed)
	}

	got, err := dockeroptions.GetDockerOptionsForPhase("test-app", "deploy")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"--memory 1g"}) {
		t.Errorf("%d options left, want only the memory option", len(got))
	}
	if got := reportRestartPolicy("test-app"); got != "on-failure:5000" {
		t.Errorf("restart-policy = %q, want on-failure:5000", got)
	}
}
