package dockeroptions

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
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

// setupAudit stores docker options for apps on a scheduler, keyed by app and
// then by <process-type>.<phase>
func setupAudit(t *testing.T, scheduler string, stored map[string]map[string][]string) {
	t.Helper()
	dokkuRoot := setupMigrationEnv(t)

	previous := appSchedulerFor
	appSchedulerFor = func(string) string { return scheduler }
	t.Cleanup(func() { appSchedulerFor = previous })

	for appName, properties := range stored {
		if err := os.MkdirAll(filepath.Join(dokkuRoot, appName), 0755); err != nil {
			t.Fatal(err)
		}
		for property, options := range properties {
			if err := common.PropertyListWrite("docker-options", appName, property, options); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestWarnUnusableOptions(t *testing.T) {
	setupAudit(t, "docker-local", map[string]map[string][]string{
		"alpha": {"_default_.deploy": {"--label 'a"}},
		"beta":  {"worker.deploy": {"--label 'a"}},
	})

	want := strings.Join([]string{
		" !     Unable to parse a deploy docker option of alpha: --label",
		" !     Commands using these options will fail. Review them with 'dokku docker-options:list alpha --phase deploy', clear them with 'dokku docker-options:clear alpha deploy', and add the valid ones again",
		" !     Unable to parse a deploy docker option of beta for process worker: --label",
		" !     Commands using these options will fail. Review them with 'dokku docker-options:list beta --process worker --phase deploy', clear them with 'dokku docker-options:clear --process worker beta deploy', and add the valid ones again",
		"",
	}, "\n")

	for _, run := range []string{"first", "second"} {
		if got := captureStderr(t, warnUnusableOptions); got != want {
			t.Errorf("%s run: warnings = %q, want %q", run, got, want)
		}
	}

	for appName, property := range map[string]string{"alpha": "_default_.deploy", "beta": "worker.deploy"} {
		properties, err := common.PropertyGetAll("docker-options", appName)
		if err != nil {
			t.Fatal(err)
		}
		if len(properties) != 1 || properties[property] != "--label 'a\n" {
			t.Errorf("%s properties = %q, want them unchanged", appName, properties)
		}
	}
}

func TestWarnUnusableOptionsHidesValues(t *testing.T) {
	cases := map[string]string{
		"-e SECRET='abc":  "-e",
		"-eSECRET='abc":   "-e",
		"-eabc123'x":      "-e",
		"'--env=K=abc":    "--env",
		"SECRET=abc 'def": "not an option",
	}

	for option, want := range cases {
		t.Run(option, func(t *testing.T) {
			setupAudit(t, "docker-local", map[string]map[string][]string{"alpha": {"_default_.deploy": {option}}})

			got := captureStderr(t, warnUnusableOptions)
			if !strings.Contains(got, "docker option of alpha: "+want+"\n") {
				t.Errorf("warnings = %q, want them to name %q", got, want)
			}
			for _, value := range []string{"SECRET", "K=", "abc"} {
				if strings.Contains(got, value) {
					t.Errorf("warnings = %q, want them not to contain %q", got, value)
				}
			}
		})
	}
}

func TestWarnUnusableOptionsReservedLabels(t *testing.T) {
	cases := []struct {
		scheduler string
		phase     string
		want      bool
	}{
		{"docker-local", "deploy", true},
		{"docker-local", "build", true},
		{"k3s", "deploy", false},
		{"k3s", "build", true},
	}

	for _, tc := range cases {
		t.Run(tc.scheduler+" "+tc.phase, func(t *testing.T) {
			setupAudit(t, tc.scheduler, map[string]map[string][]string{"alpha": {"_default_." + tc.phase: {"--label com.dokku.x=y"}}})

			got := captureStderr(t, warnUnusableOptions)
			if !tc.want {
				if got != "" {
					t.Errorf("warnings = %q, want none", got)
				}
				return
			}
			for _, want := range []string{"sets the reserved label \"com.dokku.x\"\n", "docker-options:remove alpha " + tc.phase} {
				if !strings.Contains(got, want) {
					t.Errorf("warnings = %q, want them to contain %q", got, want)
				}
			}
		})
	}
}

func TestWarnUnusableOptionsReservedLabelOnLineWithOtherOptions(t *testing.T) {
	setupAudit(t, "docker-local", map[string]map[string][]string{"alpha": {"worker.deploy": {"--label com.dokku.x=y --memory 1g", "--label com.dokku.z=y"}}})

	got := captureStderr(t, warnUnusableOptions)
	for _, want := range []string{
		"cannot be removed on its own",
		"clearing removes every deploy docker option of alpha for process worker",
		"docker-options:clear --process worker alpha deploy",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("warnings = %q, want them to contain %q", got, want)
		}
	}
	if strings.Contains(got, "docker-options:remove") {
		t.Errorf("warnings = %q, want them not to suggest docker-options:remove", got)
	}
}

func TestWarnUnusableOptionsContinuesAfterUnreadableProperty(t *testing.T) {
	setupAudit(t, "docker-local", map[string]map[string][]string{
		"alpha": {"worker.deploy": {"--label 'a"}},
	})
	unreadable := filepath.Join(os.Getenv("DOKKU_LIB_ROOT"), "config", "docker-options", "alpha", "_default_.build")
	if err := os.Symlink(t.TempDir(), unreadable); err != nil {
		t.Fatal(err)
	}

	got := captureStderr(t, warnUnusableOptions)
	for _, want := range []string{
		"Unable to check the build docker options of alpha: ",
		"Unable to parse a deploy docker option of alpha for process worker: --label\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("warnings = %q, want them to contain %q", got, want)
		}
	}
}

func TestWarnUnusableOptionsIsQuietForUsableOptions(t *testing.T) {
	stored := map[string]map[string]map[string][]string{
		"no apps":                         {},
		"usable options":                  {"alpha": {"_default_.deploy": {"\u00a0--memory 1g", "--memory 1g", "-v /a:/b", "--privileged", "# it's a note"}}},
		"process type no command accepts": {"alpha": {"$(id).deploy": {"--label 'a"}}},
	}

	for name, options := range stored {
		t.Run(name, func(t *testing.T) {
			setupAudit(t, "docker-local", options)
			if got := captureStderr(t, warnUnusableOptions); got != "" {
				t.Errorf("warnings = %q, want none", got)
			}
		})
	}
}
