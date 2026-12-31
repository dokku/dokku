package cron

import (
	"strings"
	"testing"

	appjson "github.com/dokku/dokku/plugins/app-json"
	base36 "github.com/multiformats/go-base36"
)

func TestGenerateCommandIDKeepsItsFormat(t *testing.T) {
	for _, command := range []string{"node index.js", "npm run send-email", "echo a===b", "echo ünï ✓", strings.Repeat("x", 300)} {
		got := GenerateCommandID("node-js-app", appjson.CronTask{Command: command, Schedule: "0 0 * * *"})
		want := base36.EncodeToStringLc([]byte("node-js-app===" + command + "===0 0 * * *"))
		if got != want {
			t.Errorf("GenerateCommandID(%q) = %q, want %q", command, got, want)
		}
	}
}

func TestDokkuRunCommandAppTaskDispatchesViaCronRun(t *testing.T) {
	task := CronTask{
		App:               "myapp",
		ID:                "abc123",
		Command:           "echo CRON_OK; echo hi > /tmp/appjson-test.txt",
		Schedule:          "* * * * *",
		ConcurrencyPolicy: "allow",
	}

	got := task.DokkuRunCommand()
	want := "dokku cron:run myapp abc123"
	if got != want {
		t.Errorf("DokkuRunCommand() = %q, want %q", got, want)
	}

	if strings.Contains(got, task.Command) {
		t.Errorf("DokkuRunCommand() leaked user command into crontab line: %q", got)
	}
	if strings.ContainsAny(got, ";>|&`$") {
		t.Errorf("DokkuRunCommand() contains shell metacharacters: %q", got)
	}
}

func TestDokkuRunCommandPlainCommandStillUsesCronRun(t *testing.T) {
	task := CronTask{
		App:               "myapp",
		ID:                "abc123",
		Command:           "npm run send-email",
		Schedule:          "@daily",
		ConcurrencyPolicy: "forbid",
	}

	got := task.DokkuRunCommand()
	want := "dokku cron:run myapp abc123"
	if got != want {
		t.Errorf("DokkuRunCommand() = %q, want %q", got, want)
	}
}

func TestDokkuRunCommandAltCommandUnchanged(t *testing.T) {
	task := CronTask{
		ID:         "abc123",
		AltCommand: "/usr/bin/some-internal-task --flag",
	}

	got := task.DokkuRunCommand()
	want := "/usr/bin/some-internal-task --flag"
	if got != want {
		t.Errorf("DokkuRunCommand() = %q, want %q", got, want)
	}
}

func TestValidateCronCommandAcceptsValidCommands(t *testing.T) {
	cases := []string{
		"python3 task.py schedule",
		"npm run send-email",
		"sh -c 'echo CRON_OK; echo hi > /tmp/x.txt'",
		`node -e 'console.log(1)'`,
		"true",
	}
	for _, cmd := range cases {
		if err := ValidateCronCommand(cmd); err != nil {
			t.Errorf("ValidateCronCommand(%q) returned error: %v", cmd, err)
		}
	}
}

func TestValidateCronCommandRejectsShellOperators(t *testing.T) {
	cases := []string{
		"echo CRON_OK; echo hi > /tmp/x.txt",
		"cmd1 && cmd2",
		"cmd | other",
		"cmd > file",
		"cmd $(other)",
	}
	for _, cmd := range cases {
		if err := ValidateCronCommand(cmd); err == nil {
			t.Errorf("ValidateCronCommand(%q) accepted a command containing a shell operator", cmd)
		}
	}
}

func TestValidateCronScheduleAcceptsValidSchedules(t *testing.T) {
	cases := []string{
		"* * * * *",
		"5 5 5 5 5",
		"*/15 0\t* * *",
		"@daily",
		"@every 1h",
	}
	for _, schedule := range cases {
		if err := ValidateCronSchedule(schedule); err != nil {
			t.Errorf("ValidateCronSchedule(%q) returned error: %v", schedule, err)
		}
	}
}

func TestValidateCronScheduleRejectsMultipleLines(t *testing.T) {
	cases := []string{
		"0\n0 * * *",
		"0 0 * *\r\n*",
		"* * * * *\n",
		"not a schedule",
	}
	for _, schedule := range cases {
		if err := ValidateCronSchedule(schedule); err == nil {
			t.Errorf("ValidateCronSchedule(%q) accepted an invalid schedule", schedule)
		}
	}
}

func TestDokkuRunCommandAltCommandWithLogFile(t *testing.T) {
	task := CronTask{
		ID:         "abc123",
		AltCommand: "/usr/bin/some-internal-task",
		LogFile:    "/var/log/dokku/internal-task.log",
	}

	got := task.DokkuRunCommand()
	want := "/usr/bin/some-internal-task &>> /var/log/dokku/internal-task.log"
	if got != want {
		t.Errorf("DokkuRunCommand() = %q, want %q", got, want)
	}
}

// TestDokkuRunCommandAltCommandWithMailto pins that an injected task with its
// own MAILTO keeps its output on stdout, where cron mails it from, while still
// appending it to the log file.
func TestDokkuRunCommandAltCommandWithMailto(t *testing.T) {
	task := CronTask{
		ID:         "abc123",
		AltCommand: "/usr/bin/some-internal-task",
		LogFile:    "/var/log/dokku/internal-task.log",
		Mailto:     "ops@example.com",
	}

	got := task.DokkuRunCommand()
	want := "/usr/bin/some-internal-task 2>&1 | tee -a /var/log/dokku/internal-task.log"
	if got != want {
		t.Errorf("DokkuRunCommand() = %q, want %q", got, want)
	}
}

func TestDokkuRunCommandAltCommandWithMailtoAndNoLogFile(t *testing.T) {
	task := CronTask{
		ID:         "abc123",
		AltCommand: "/usr/bin/some-internal-task",
		Mailto:     "ops@example.com",
	}

	got := task.DokkuRunCommand()
	want := "/usr/bin/some-internal-task"
	if got != want {
		t.Errorf("DokkuRunCommand() = %q, want %q", got, want)
	}
}

// TestDokkuRunCommandAppTaskIgnoresLogFile pins that LogFile is honored only
// for internally injected tasks from the cron-entries trigger. App tasks never
// interpolate a path into the crontab line - their output is shipped by the
// vector integration instead.
func TestDokkuRunCommandAppTaskIgnoresLogFile(t *testing.T) {
	task := CronTask{
		App:     "myapp",
		ID:      "abc123",
		Command: "npm run send-email",
		LogFile: "/var/log/dokku/should-not-appear.log",
	}

	got := task.DokkuRunCommand()
	want := "dokku cron:run myapp abc123"
	if got != want {
		t.Errorf("DokkuRunCommand() = %q, want %q", got, want)
	}

	if strings.Contains(got, ">>") {
		t.Errorf("DokkuRunCommand() interpolated a redirect into an app task line: %q", got)
	}
}

// TestValidateTTLSeconds pins that a cron task deadline must be a positive
// number of seconds. A zero or negative value would either expire the task the
// instant it starts or leave it running forever, and the docker-local retire
// pass only reaps containers whose deadline has actually elapsed.
func TestValidateTTLSeconds(t *testing.T) {
	cases := []struct {
		name       string
		ttlSeconds int64
		wantErr    bool
	}{
		{name: "default", ttlSeconds: DefaultTTLSeconds},
		{name: "positive override", ttlSeconds: 1},
		{name: "zero", ttlSeconds: 0, wantErr: true},
		{name: "negative", ttlSeconds: -1, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateTTLSeconds(tc.ttlSeconds)
			if tc.wantErr && err == nil {
				t.Errorf("validateTTLSeconds(%d) = nil, want an error", tc.ttlSeconds)
			}
			if !tc.wantErr && err != nil {
				t.Errorf("validateTTLSeconds(%d) = %v, want nil", tc.ttlSeconds, err)
			}
		})
	}
}
