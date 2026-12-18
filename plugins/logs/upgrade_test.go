package logs

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/qson"
)

// captureStderr runs fn and returns what it wrote to stderr
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	original := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = original }()

	done := make(chan string)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()

	fn()
	_ = w.Close()
	return <-done
}

// parsesDifferentlyCase is one stored DSN with whether it reads differently from v1.0.1 and v1.0.2.
type parsesDifferentlyCase struct {
	value string
	v101  bool
	v102  bool
}

func TestSinkValueParsesDifferently(t *testing.T) {
	nestedBase64 := url.QueryEscape("base64enc:" + base64.StdEncoding.EncodeToString([]byte("x")))
	cases := []parsesDifferentlyCase{
		{value: `http://?a={"a":1}`, v101: true, v102: true},
		{value: `http://?a[b]={"a":1}`, v101: true, v102: true},
		{value: "http://?a=%5C", v101: true, v102: true},
		{value: "http://?a=%22a%5Cb%22", v101: true, v102: true},
		{value: "http://?a[b]=" + nestedBase64, v101: true, v102: true},
		{value: "http://?a=2&a[x]=1", v101: true, v102: true},
		{value: "http://?a=1&a[]=2", v101: true, v102: true},
		{value: "http://?a=1&a=2", v101: true, v102: true},
		{value: "http://?[a]=1", v101: true, v102: true},
		{value: "http://?a[]b=1", v101: true, v102: true},
		{value: "http://?buffer[0][type]=memory", v101: true, v102: true},
		{value: "http://?tags[2024][x]=y", v101: true, v102: true},
		{value: "http://?labels[1][x]=y", v101: true, v102: true},
		{value: "http://?a[0][]=1", v101: true, v102: true},
		{value: "http://?a[0][1]=x", v101: true, v102: true},
		{value: "http://?a[1024][k]=1", v101: true, v102: true},
		{value: "http://?a[0][k]=1&a[2][k]=1", v101: true, v102: true},
		{value: "http://?a=+1", v101: true, v102: true},
		{value: "http://?labels={}&labels[x]=y", v101: true, v102: true},
		{value: "http://?labels[x]=y&labels={}", v101: true, v102: true},
		{value: "http://?a={}&a={}", v101: true, v102: true},
		{value: "http://?a=[]&a[]=1", v101: true, v102: true},
		{value: "http://?a=1&a={}", v101: true, v102: true},
		{value: "http://?a[]=1&a=[]", v101: true, v102: true},
		{value: "http://?a=1&a=[]", v101: true, v102: true},

		{value: "http://?a[b]=%2525", v101: true, v102: false},
		{value: "aws_cloudwatch_logs://?auth[secret_access_key]=2932JSDJ%252BKSDSDJ", v101: true, v102: false},
		{value: "http://?auth[k]=a%2Bb", v101: true, v102: false},

		{value: "http://?token=abc=", v101: false, v102: true},
		{value: "http://?a[x]=1&a=2", v101: false, v102: true},
		{value: "http://?a[]=1&a=2", v101: false, v102: true},
		{value: "http://?a[]=1&a[x]=1", v101: false, v102: true},
		{value: "http://?a[x]=1&a[]=1", v101: false, v102: true},
		{value: "http://?a[]=1&a[0][k]=2", v101: false, v102: true},
		{value: "http://?a[0][k]=2&a[]=1", v101: false, v102: true},
		{value: "http://?a={}&a=1", v101: false, v102: true},
		{value: "http://?a=[]&a=1", v101: false, v102: true},
		{value: "http://?a={}&a[]=1", v101: false, v102: true},
		{value: "http://?a[]=1&a={}", v101: false, v102: true},
		{value: "http://?a=[]&a[x]=1", v101: false, v102: true},

		{value: "http://?a[=1", v101: false, v102: false},
		{value: "http://?a[b=1", v101: false, v102: false},
		{value: "http://?a]b=1", v101: false, v102: false},
		{value: "http://?a]=1", v101: false, v102: false},
		{value: "http://?a[", v101: false, v102: false},
		{value: "http://?a=1.0&b=1e3", v101: false, v102: false},
		{value: "aws_cloudwatch_logs://?group_name=g&stream_name={{ host }}", v101: false, v102: false},
		{value: "http://?uri=https%3A//loggerservice.com%3A1234/%3Ftoken%3Dabc1234%26type%3Dvector", v101: false, v102: false},
		{value: "http://?uri=https%3A//loggerservice.com%3A1234/%3Ftoken%3Dabc1234%26type%3Dvector%26key%3Dvalue%2Bvalue2", v101: false, v102: false},
		{value: "loki://?endpoint=https://host&encoding[codec]=text&auth[token]=foobar%3D&auth[strategy]=bearer", v101: false, v102: false},
		{value: "file://?path=/var/log/dokku/apps/myapp/%25Y-%25m-%25d.log", v101: false, v102: false},
		{value: "console://?encoding[codec]=json", v101: false, v102: false},
		{value: "datadog_logs://?api_key=abc123", v101: false, v102: false},
		{value: "file://?path=/var/log/dokku/apps/node-js-app/cron-{{ dokku_cron_id }}.log&encoding[codec]=text", v101: false, v102: false},
		{value: "file://?path=/var/log/dokku/apps/node-js-app/cron.log&encoding[codec]=text&idle_timeout_secs=5", v101: false, v102: false},
		{value: "http://?process=base64enc%3Ae3sgcHJpbnQgInt7IHBvZCB9fSIgfX0K", v101: false, v102: false},
		{value: "aws_cloudwatch_logs://?create_missing_group=true&create_missing_stream=true&group_name=groupname&encoding[codec]=json&region=sa-east-1&stream_name={{ host }}&auth[access_key_id]=KSDSIDJSAJD&auth[secret_access_key]=2932JSDJ%2BKSDSDJ", v101: true, v102: false},
	}

	for _, tc := range cases {
		t.Run(tc.value, func(t *testing.T) {
			if got := sinkValueParsesDifferently(tc.value, qson.LegacyV101); got != tc.v101 {
				t.Errorf("v1.0.1: got %v, want %v", got, tc.v101)
			}
			if got := sinkValueParsesDifferently(tc.value, qson.LegacyV102); got != tc.v102 {
				t.Errorf("v1.0.2: got %v, want %v", got, tc.v102)
			}
		})
	}
}

// setupInstallTest prepares a property store and logs directory for TriggerInstall
func setupInstallTest(t *testing.T, apps []string) {
	t.Helper()
	setupScopesTest(t, apps)
	t.Setenv("DOKKU_LOGS_DIR", t.TempDir())
}

// writeProperty writes a logs property without regenerating the vector config
func writeProperty(t *testing.T, scope string, key string, value string) {
	t.Helper()
	if err := common.PropertyWrite("logs", scope, key, value); err != nil {
		t.Fatalf("PropertyWrite %s %s: %v", scope, key, err)
	}
}

// runInstall runs TriggerInstall and returns its warnings
func runInstall(t *testing.T) string {
	t.Helper()
	var err error
	warnings := captureStderr(t, func() {
		err = TriggerInstall()
	})
	if err != nil {
		t.Fatalf("TriggerInstall: %v", err)
	}
	return warnings
}

const (
	changedApp    = "http://?a[b]=x%2Bc&token=SECRETAPP"
	changedGlobal = "http://?tags[2024][x]=y&token=SECRETGLOBAL"
	unchanged     = "console://?encoding[codec]=json"
)

func TestTriggerInstallMovesChangedSinkValues(t *testing.T) {
	setupInstallTest(t, []string{"appa", "appb"})
	writeProperty(t, "appa", "vector-sink", changedApp)
	writeProperty(t, "appb", "vector-sink", unchanged)
	writeProperty(t, "--global", "vector-cron-sink", changedGlobal)

	warnings := runInstall(t)

	if got := common.PropertyGet("logs", "appa", "vector-sink-legacy"); got != changedApp {
		t.Errorf("appa vector-sink-legacy = %q, want the moved value", got)
	}
	if common.PropertyExists("logs", "appa", "vector-sink") {
		t.Error("appa vector-sink should be removed after the move")
	}
	if got := common.PropertyGet("logs", "--global", "vector-cron-sink-legacy"); got != changedGlobal {
		t.Errorf("global vector-cron-sink-legacy = %q, want the moved value", got)
	}
	if common.PropertyExists("logs", "--global", "vector-cron-sink") {
		t.Error("global vector-cron-sink should be removed after the move")
	}
	if got := common.PropertyGet("logs", "appb", "vector-sink"); got != unchanged {
		t.Errorf("appb vector-sink = %q, want it kept", got)
	}
	if !common.ConfigMigrationRan("logs", sinkParserMigration) {
		t.Error("the migration marker was not recorded")
	}

	if !strings.Contains(warnings, "vector-sink for appa is now read differently and was moved to") {
		t.Errorf("missing the app move warning in %q", warnings)
	}
	if !strings.Contains(warnings, "vector-cron-sink for --global is now read differently and was moved to") {
		t.Errorf("missing the global move warning in %q", warnings)
	}
	if strings.Contains(warnings, "SECRET") {
		t.Errorf("warnings include a value: %q", warnings)
	}

	writeProperty(t, "appa", "vector-sink", changedApp)
	if warnings := runInstall(t); strings.Contains(warnings, "read differently") {
		t.Errorf("a second install compared values again: %q", warnings)
	}
	if got := common.PropertyGet("logs", "appa", "vector-sink"); got != changedApp {
		t.Errorf("appa vector-sink = %q, a second install should not move it", got)
	}
}

func TestTriggerInstallKeepsValueWhenLegacyWriteFails(t *testing.T) {
	setupInstallTest(t, []string{"appa"})
	writeProperty(t, "appa", "vector-sink", changedApp)

	original := legacyPropertyWrite
	legacyPropertyWrite = func(string, string, string, string) error { return errors.New("write failed") }
	defer func() { legacyPropertyWrite = original }()

	warnings := runInstall(t)

	if got := common.PropertyGet("logs", "appa", "vector-sink"); got != changedApp {
		t.Errorf("appa vector-sink = %q, want it kept", got)
	}
	if !strings.Contains(warnings, "vector-sink for appa is now read differently and could not be moved") {
		t.Errorf("missing the could-not-move warning in %q", warnings)
	}
	if !common.ConfigMigrationRan("logs", sinkParserMigration) {
		t.Error("the migration marker should be recorded even when a move fails")
	}
}

func TestTriggerInstallKeepsValueWhenLegacyExists(t *testing.T) {
	for _, asDirectory := range []bool{false, true} {
		t.Run(map[bool]string{false: "file", true: "directory"}[asDirectory], func(t *testing.T) {
			setupInstallTest(t, []string{"appa"})
			writeProperty(t, "appa", "vector-sink", changedApp)
			legacyPath := filepath.Join(os.Getenv("DOKKU_LIB_ROOT"), "config", "logs", "appa", "vector-sink-legacy")
			if asDirectory {
				if err := os.MkdirAll(legacyPath, 0755); err != nil {
					t.Fatal(err)
				}
			} else {
				writeProperty(t, "appa", "vector-sink-legacy", "earlier")
			}

			warnings := runInstall(t)

			if got := common.PropertyGet("logs", "appa", "vector-sink"); got != changedApp {
				t.Errorf("appa vector-sink = %q, want it kept", got)
			}
			if !strings.Contains(warnings, "vector-sink-legacy already exists so it was not moved") {
				t.Errorf("missing the already-exists warning in %q", warnings)
			}
			if !asDirectory {
				if got := common.PropertyGet("logs", "appa", "vector-sink-legacy"); got != "earlier" {
					t.Errorf("vector-sink-legacy = %q, want the earlier value kept", got)
				}
			}
		})
	}
}

func TestTriggerInstallGlobalValueReadDifferentlyByOneScheduler(t *testing.T) {
	cases := []struct {
		value     string
		scheduler string
	}{
		{value: "http://?auth[k]=a%2Bb", scheduler: "docker-local"},
		{value: "http://?token=abc=", scheduler: "k3s"},
	}
	for _, tc := range cases {
		t.Run(tc.scheduler, func(t *testing.T) {
			setupInstallTest(t, []string{})
			writeProperty(t, "--global", "vector-sink", tc.value)

			warnings := runInstall(t)

			if got := common.PropertyGet("logs", "--global", "vector-sink"); got != tc.value {
				t.Errorf("global vector-sink = %q, want it kept", got)
			}
			if common.PropertyExists("logs", "--global", "vector-sink-legacy") {
				t.Error("global vector-sink-legacy should not be written")
			}
			want := "vector-sink for --global is now read differently by the " + tc.scheduler + " scheduler and was kept"
			if !strings.Contains(warnings, want) {
				t.Errorf("missing %q in %q", want, warnings)
			}
		})
	}
}

func TestTriggerInstallWhenMarkerCannotBeRecorded(t *testing.T) {
	setupInstallTest(t, []string{"appa"})
	markerPath := filepath.Join(os.Getenv("DOKKU_LIB_ROOT"), "config", "logs", "--global", common.ConfigMigrationsProperty)
	if err := os.MkdirAll(markerPath, 0755); err != nil {
		t.Fatal(err)
	}
	writeProperty(t, "appa", "vector-sink", changedApp)

	warnings := runInstall(t)
	if !strings.Contains(warnings, "Unable to record that stored vector sink values were checked") {
		t.Errorf("missing the marker warning in %q", warnings)
	}
	if got := common.PropertyGet("logs", "appa", "vector-sink-legacy"); got != changedApp {
		t.Fatalf("vector-sink-legacy = %q, want the first value", got)
	}

	second := "http://?a[b]=y%2Bz"
	writeProperty(t, "appa", "vector-sink", second)
	warnings = runInstall(t)

	if got := common.PropertyGet("logs", "appa", "vector-sink-legacy"); got != changedApp {
		t.Errorf("vector-sink-legacy = %q, want the first value kept", got)
	}
	if got := common.PropertyGet("logs", "appa", "vector-sink"); got != second {
		t.Errorf("vector-sink = %q, want the new value kept", got)
	}
	if !strings.Contains(warnings, "vector-sink-legacy already exists so it was not moved") {
		t.Errorf("missing the already-exists warning in %q", warnings)
	}
}

func TestBackupExportLeavesOutLegacySinkValues(t *testing.T) {
	setupInstallTest(t, []string{"appa"})
	for _, scope := range []string{"appa", "--global"} {
		writeProperty(t, scope, "vector-sink", unchanged)
		writeProperty(t, scope, "vector-sink-legacy", "http://?token=OLDSECRET")
		writeProperty(t, scope, "vector-cron-sink-legacy", "http://?token=OLDSECRET")
	}

	exports := map[string]func(string) error{
		"appa":     func(dir string) error { return TriggerBackupAppExport("appa", dir) },
		"--global": TriggerBackupGlobalExport,
	}
	for scope, export := range exports {
		dir := t.TempDir()
		if err := export(dir); err != nil {
			t.Fatalf("%s export: %v", scope, err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "config", "logs.yml"))
		if err != nil {
			t.Fatalf("%s export: %v", scope, err)
		}
		if strings.Contains(string(b), "OLDSECRET") || strings.Contains(string(b), "-legacy") {
			t.Errorf("%s export includes a legacy value: %s", scope, b)
		}
		if !strings.Contains(string(b), "vector-sink") {
			t.Errorf("%s export is missing vector-sink: %s", scope, b)
		}
	}
}

func TestRenameFileSinkPath(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		want    string
		changed bool
	}{
		{
			name:    "matching path",
			value:   "file://?path=/var/log/dokku/apps/old/cron-{{ dokku_cron_id }}.log&encoding[codec]=text",
			want:    "file://?path=/var/log/dokku/apps/new/cron-{{ dokku_cron_id }}.log&encoding[codec]=text",
			changed: true,
		},
		{
			name:    "other parameters kept byte for byte",
			value:   "file://?encoding[codec]=text&path=/var/log/dokku/apps/old/%25Y.log&x=%2B",
			want:    "file://?encoding[codec]=text&path=/var/log/dokku/apps/new/%25Y.log&x=%2B",
			changed: true,
		},
		{name: "non-file sink", value: "http://?path=/var/log/dokku/apps/old/x.log"},
		{name: "other directory", value: "file://?path=/var/log/dokku/apps/older/x.log"},
		{name: "encoded key", value: "file://?pa%74h=/var/log/dokku/apps/old/x.log"},
		{name: "encoded prefix", value: "file://?path=%2Fvar%2Flog%2Fdokku%2Fapps%2Fold%2Fx.log"},
		{name: "forced string", value: `file://?path="/var/log/dokku/apps/old/x.log"`},
		{name: "base64 path", value: "file://?path=" + url.QueryEscape("base64enc:"+base64.StdEncoding.EncodeToString([]byte("/var/log/dokku/apps/old/x.log")))},
		{name: "unparseable", value: "file://?path=/var/log/dokku/apps/old/x.log&path=/var/log/dokku/apps/old/y.log"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := renameFileSinkPath(tc.value, "old", "new")
			if changed != tc.changed {
				t.Fatalf("changed = %v, want %v", changed, tc.changed)
			}
			want := tc.want
			if !tc.changed {
				want = tc.value
			}
			if got != want {
				t.Fatalf("renameFileSinkPath = %q, want %q", got, want)
			}
		})
	}
}
