package dockeroptions

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
)

func TestSplitOptionString(t *testing.T) {
	cases := []struct {
		name          string
		input         string
		wantOptions   []string
		wantProcesses []string
		wantErr       bool
	}{
		{
			name:        "single flag with value",
			input:       "--link foo",
			wantOptions: []string{"--link foo"},
		},
		{
			name:        "single flag with equals value",
			input:       "--build-arg FOO=bar",
			wantOptions: []string{"--build-arg FOO=bar"},
		},
		{
			name:        "two link flags split",
			input:       "--link a --link b",
			wantOptions: []string{"--link a", "--link b"},
		},
		{
			name:        "build-arg followed by two link flags",
			input:       "--build-arg X=Y --link a --link b",
			wantOptions: []string{"--build-arg X=Y", "--link a", "--link b"},
		},
		{
			name:        "boolean flag then key+value flag",
			input:       "--rm --link foo",
			wantOptions: []string{"--rm", "--link foo"},
		},
		{
			name:        "short flag with value",
			input:       "-v /tmp",
			wantOptions: []string{"-v /tmp"},
		},
		{
			name:        "restart with embedded equals and colon",
			input:       "--restart=on-failure:5",
			wantOptions: []string{"--restart=on-failure:5"},
		},
		{
			name:  "empty input",
			input: "",
		},
		{
			name:  "whitespace only",
			input: "   \t  ",
		},
		{
			name:        "value with whitespace gets shell-quoted",
			input:       `--label "foo bar"`,
			wantOptions: []string{"--label 'foo bar'"},
		},
		{
			name:        "equals value with whitespace gets shell-quoted",
			input:       `--label key="hello world"`,
			wantOptions: []string{"--label 'key=hello world'"},
		},
		{
			name:          "process flag in option content is lifted",
			input:         "--process web",
			wantProcesses: []string{"web"},
		},
		{
			name:          "process equals form is lifted",
			input:         "--process=web",
			wantProcesses: []string{"web"},
		},
		{
			name:          "process lifted from middle of multi-flag input",
			input:         "--link foo --process web --link bar",
			wantOptions:   []string{"--link foo", "--link bar"},
			wantProcesses: []string{"web"},
		},
		{
			name:          "multiple processes lifted",
			input:         "--process web --process worker",
			wantProcesses: []string{"web", "worker"},
		},
		{
			name:    "process without value errors",
			input:   "--process",
			wantErr: true,
		},
		{
			name:    "unbalanced quote errors",
			input:   `--build-arg FOO="bar`,
			wantErr: true,
		},
		{
			name:        "command substitution is stored verbatim",
			input:       "--label x=$(id)",
			wantOptions: []string{"--label 'x=$(id)'"},
		},
		{
			name:        "backtick command substitution is stored verbatim",
			input:       "--label x=`id`",
			wantOptions: []string{"--label 'x=`id`'"},
		},
		{
			name:        "parameter expansion is stored verbatim",
			input:       "--label x=$FOO",
			wantOptions: []string{"--label 'x=$FOO'"},
		},
		{
			name:        "metacharacter value that parses is shell-quoted",
			input:       `--label 'a;b'`,
			wantOptions: []string{"--label 'a;b'"},
		},
		{
			name:        "escaped backtick inside double quotes is unescaped",
			input:       "--label \"traefik.rule=Host(\\`app.example.com\\`)\"",
			wantOptions: []string{"--label 'traefik.rule=Host(`app.example.com`)'"},
		},
		{
			name:        "escaped dollar inside double quotes is unescaped",
			input:       "--label \"k=a\\$b\"",
			wantOptions: []string{"--label 'k=a$b'"},
		},
		{
			name:        "unquoted backslash escape is removed",
			input:       "--label k=a\\ b",
			wantOptions: []string{"--label 'k=a b'"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotOptions, gotProcesses, err := SplitOptionString(tc.input)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("SplitOptionString(%q) succeeded, want error", tc.input)
				}
				return
			}
			if err != nil {
				t.Fatalf("SplitOptionString(%q): %v", tc.input, err)
			}
			if !equalStringSlice(gotOptions, tc.wantOptions) {
				t.Errorf("options = %q, want %q", gotOptions, tc.wantOptions)
			}
			if !equalStringSlice(gotProcesses, tc.wantProcesses) {
				t.Errorf("processes = %q, want %q", gotProcesses, tc.wantProcesses)
			}
		})
	}
}

func TestQuoteShellArg(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "''"},
		{"plain", "plain"},
		{"FOO=bar", "FOO=bar"},
		{"hello world", "'hello world'"},
		{"it's", `'it'\''s'`},
		{"$VAR", "'$VAR'"},
		{"a|b", "'a|b'"},
	}
	for _, tc := range cases {
		if got := quoteShellArg(tc.in); got != tc.want {
			t.Errorf("quoteShellArg(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestOptionsEqual(t *testing.T) {
	cases := []struct {
		name   string
		stored string
		option string
		want   bool
	}{
		{
			name:   "identical strings",
			stored: "-v /tmp:/tmp",
			option: "-v /tmp:/tmp",
			want:   true,
		},
		{
			name:   "legacy unquoted command substitution matches canonical form",
			stored: "--group-add $(getent group docker | cut -d: -f3)",
			option: "--group-add '$(getent group docker | cut -d: -f3)'",
			want:   true,
		},
		{
			name:   "legacy unquoted parameter expansion matches canonical form",
			stored: "--label FOO=$BAR",
			option: "--label 'FOO=$BAR'",
			want:   true,
		},
		{
			name:   "double quoted matches single quoted",
			stored: `--label "hello world"`,
			option: "--label 'hello world'",
			want:   true,
		},
		{
			name:   "different values do not match",
			stored: "-v /tmp:/tmp",
			option: "-v /var:/var",
			want:   false,
		},
		{
			name:   "different flags do not match",
			stored: "--link foo",
			option: "--link bar",
			want:   false,
		},
		{
			name:   "multi-flag entry does not match a single flag",
			stored: "-v /a:/a -v /b:/b",
			option: "-v /a:/a",
			want:   false,
		},
		{
			name:   "unbalanced quote never matches",
			stored: "--label 'unbalanced",
			option: "--label unbalanced",
			want:   false,
		},
		{
			name:   "empty stored entry does not match an option",
			stored: "",
			option: "-v /tmp:/tmp",
			want:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := optionsEqual(tc.stored, tc.option); got != tc.want {
				t.Errorf("optionsEqual(%q, %q) = %v, want %v", tc.stored, tc.option, got, tc.want)
			}
		})
	}
}

func TestCanonicalOptionsFromLine(t *testing.T) {
	cases := []struct {
		name string
		line string
		want []string
	}{
		{
			name: "quotes an unquoted command substitution",
			line: "--group-add $(getent group docker | cut -d: -f3)",
			want: []string{"--group-add '$(getent group docker | cut -d: -f3)'"},
		},
		{
			name: "splits a line carrying several flags",
			line: "-v /a:/a -v /b:/b",
			want: []string{"-v /a:/a", "-v /b:/b"},
		},
		{
			name: "leaves an already canonical line untouched",
			line: "--group-add '$(getent group docker | cut -d: -f3)'",
			want: []string{"--group-add '$(getent group docker | cut -d: -f3)'"},
		},
		{
			name: "leaves a plain option untouched",
			line: "--restart=on-failure:5",
			want: []string{"--restart=on-failure:5"},
		},
		{
			name: "preserves a line with an unbalanced quote",
			line: "--label 'unbalanced",
			want: []string{"--label 'unbalanced"},
		},
		{
			name: "preserves a line whose tail reads as a shell comment",
			line: "-v /a:/a # a note",
			want: []string{"-v /a:/a # a note"},
		},
		{
			name: "returns nothing for an empty line",
			line: "",
			want: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := canonicalOptionsFromLine(tc.line)
			if !equalStringSlice(got, tc.want) {
				t.Errorf("canonicalOptionsFromLine(%q) = %q, want %q", tc.line, got, tc.want)
			}

			if len(tc.want) == 0 {
				return
			}

			// Canonicalization must be idempotent so the one-time repair
			// pass is a no-op on stores it has already rewritten.
			again := canonicalizeOptionLines(got)
			if !equalStringSlice(again, got) {
				t.Errorf("canonicalizing %q again = %q, want %q", got, again, got)
			}
		})
	}
}

func equalStringSlice(a, b []string) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestValidateOptionLabels(t *testing.T) {
	allowed := []string{
		"--label=com.example.owner=team",
		"--label com.example.owner=team",
		"-l com.example.owner=team",
		"--label 'com.example.description=my app'",
		"--label-file=/tmp/labels",
		"--memory=1g",
		"-e com.dokku.app-name=other",
		"--label=dokku-app=x",
		"-it",
		"-v /data:/data",
	}
	for _, option := range allowed {
		if err := validateOptionLabels(option); err != nil {
			t.Fatalf("expected %q to be accepted: %v", option, err)
		}
	}

	refused := []string{
		"--label=com.dokku.app-name=other",
		"--label com.dokku.process-type=web",
		"-l com.dokku.dyno=web.1",
		"-l=com.dokku.container-type=deploy",
		"-lcom.dokku.app-name=other",
		"--label org.label-schema.vendor=other",
		"--label=dokku",
		"--label 'com.dokku.app-name=other'",
		"-il com.dokku.cron-id=abc",
		"-itlcom.dokku.cron-id=abc",
	}
	for _, option := range refused {
		if err := validateOptionLabels(option); err == nil {
			t.Fatalf("expected %q to be refused", option)
		}
	}
}

func TestValidateProcessFlagRefusesInvalidNames(t *testing.T) {
	for _, processType := range []string{"../other/_default_", "web/x", "web.worker", "web worker"} {
		if err := ValidateProcessFlag([]string{processType}, []string{"deploy"}); err == nil {
			t.Fatalf("expected %q to be refused", processType)
		}
	}

	if err := ValidateProcessFlag([]string{"web", "worker-1"}, []string{"deploy"}); err != nil {
		t.Fatalf("expected valid process types to be accepted: %v", err)
	}
}

func TestEmitFilteredOptionsRefusesStoredReservedLabels(t *testing.T) {
	if err := emitFilteredOptions("app", DefaultProcessType, "deploy", "herokuish", []string{"--label=com.dokku.cron-id=abc"}); err == nil {
		t.Fatal("expected a stored reserved label to be refused")
	}

	if err := emitFilteredOptions("app", DefaultProcessType, "deploy", "herokuish", []string{"--label=com.example.owner=team"}); err != nil {
		t.Fatalf("expected other labels to be emitted: %v", err)
	}
}

func TestEmitFilteredOptionsReservedLabelInstructions(t *testing.T) {
	cases := []struct {
		name        string
		processType string
		option      string
		want        string
		unwanted    string
	}{
		{"default scope", DefaultProcessType, "--label com.dokku.x=y", "'dokku docker-options:remove app deploy <option>'", "clear"},
		{"process scope", "worker", "--label com.dokku.x=y", "'dokku docker-options:remove --process worker app deploy <option>'", "clear"},
		{"line with other options", "worker", "--label com.dokku.x=y --memory 1g", "'dokku docker-options:clear --process worker app deploy'", "docker-options:remove"},
		{"line with a process flag", DefaultProcessType, "--label com.dokku.x=y --process web", "'dokku docker-options:clear app deploy'", "docker-options:remove"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := emitFilteredOptions("app", tc.processType, "deploy", "", []string{tc.option})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
			if strings.Contains(err.Error(), tc.unwanted) {
				t.Errorf("error = %v, want it not to contain %q", err, tc.unwanted)
			}
		})
	}
}

// captureEmittedOptions returns what emitFilteredOptions writes to stdout
func captureEmittedOptions(t *testing.T, phase string, imageSourceType string, options []string) string {
	t.Helper()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	stdout := os.Stdout
	os.Stdout = writer
	emitErr := emitFilteredOptions("app", DefaultProcessType, phase, imageSourceType, options)
	os.Stdout = stdout
	writer.Close()

	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if emitErr != nil {
		t.Fatalf("emitFilteredOptions: %v", emitErr)
	}
	return string(output)
}

func TestEmitFilteredOptions(t *testing.T) {
	mounts := []string{"--link a", "-v /a:/b", "--volume=/c:/d", "--memory 1g"}
	allMounts := " --link a -v /a:/b --volume=/c:/d --memory 1g"
	buildOptions := []string{"--build-arg A=b", "--build-arg=C=d", "--file Dockerfile", "--memory 1g"}
	allBuildOptions := " --build-arg A=b --build-arg=C=d --file Dockerfile --memory 1g"

	cases := []struct {
		name            string
		phase           string
		imageSourceType string
		options         []string
		want            string
	}{
		{"dockerfile build drops mounts", "build", "dockerfile", mounts, " --memory 1g"},
		{"nixpacks build drops mounts", "build", "nixpacks", mounts, " --memory 1g"},
		{"railpack build drops mounts", "build", "railpack", mounts, " --memory 1g"},
		{"pack build keeps mounts", "build", "pack", mounts, allMounts},
		{"herokuish build keeps mounts", "build", "herokuish", mounts, allMounts},
		{"dockerfile deploy keeps mounts", "deploy", "dockerfile", mounts, allMounts},
		{"nixpacks deploy keeps mounts", "deploy", "nixpacks", mounts, allMounts},
		{"railpack run keeps mounts", "run", "railpack", mounts, allMounts},
		{"herokuish build drops build args", "build", "herokuish", buildOptions, " --memory 1g"},
		{"dockerfile build keeps build args", "build", "dockerfile", buildOptions, allBuildOptions},
		{"herokuish deploy filters nothing", "deploy", "herokuish", buildOptions, allBuildOptions},
		{"herokuish run filters nothing", "run", "herokuish", buildOptions, allBuildOptions},
		{"deploy keeps restart", "deploy", "", []string{"--restart=always"}, " --restart=always"},
		{"run drops restart", "run", "", []string{"--restart=always"}, ""},
		{"quoted mount is dropped by its name", "build", "dockerfile", []string{"'--volume=/a b:/c'", "--memory 1g"}, " --memory 1g"},
		{"quoted build arg is dropped by its name", "build", "herokuish", []string{"'--build-arg=K=a b'", "--memory 1g"}, " --memory 1g"},
		{"quoted restart is dropped by its name", "run", "", []string{"'--restart=always'", "--memory 1g"}, " --memory 1g"},
		{"option and value as one word is kept", "build", "dockerfile", []string{"'--volume x'"}, " '--volume x'"},
		{"restart and value as one word is kept", "run", "", []string{"'--restart always'"}, " '--restart always'"},
		{"option with a longer name is kept", "run", "", []string{"--restarted=x"}, " --restarted=x"},
		{"build drops restart", "build", "dockerfile", []string{"--restart=always"}, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := captureEmittedOptions(t, tc.phase, tc.imageSourceType, tc.options); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGetSpecifiedDockerOptionsForProcessPhase(t *testing.T) {
	setupMigrationEnv(t)

	stored := map[string][]string{
		"_default_.deploy": {
			"--privileged",
			"--cap-add=NET_ADMIN",
			"--cap-add SYS_TIME",
			"--cap-addition=ignored",
			"--sysctl kernel.sem=250 32000 100 128",
			"--sysctl 'kernel.sem=251 32000 100 128'",
			"'--sysctl=kernel.sem=252 32000 100 128'",
			"'--cap-add IGNORED'",
			`"--log-driver ignored"`,
			`--cap-drop\ IGNORED`,
		},
		"worker.deploy": {"--cap-add=SYS_PTRACE"},
	}
	for property, lines := range stored {
		if err := common.PropertyListWrite("docker-options", "app", property, lines); err != nil {
			t.Fatal(err)
		}
	}

	desired := []string{"--privileged", "--cap-add", "--sysctl", "--log-driver", "--cap-drop"}
	got, err := GetSpecifiedDockerOptionsForPhase("app", "deploy", desired)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"--privileged": {},
		"--cap-add":    {"NET_ADMIN", "SYS_TIME"},
		"--sysctl":     {"kernel.sem=250 32000 100 128", "kernel.sem=251 32000 100 128", "kernel.sem=252 32000 100 128"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("default scope: got %#v, want %#v", got, want)
	}

	got, err = GetSpecifiedDockerOptionsForProcessPhase("app", "worker", "deploy", desired)
	if err != nil {
		t.Fatal(err)
	}
	want = map[string][]string{"--cap-add": {"SYS_PTRACE"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("worker scope: got %#v, want %#v", got, want)
	}
}

// setupCommandEnv creates an app that docker-options commands can be run for
func setupCommandEnv(t *testing.T, appName string) {
	t.Helper()
	dokkuRoot := setupMigrationEnv(t)
	if err := os.MkdirAll(filepath.Join(dokkuRoot, appName), 0755); err != nil {
		t.Fatal(err)
	}
}

// deployOptions returns the stored app-wide deploy options of an app
func deployOptions(t *testing.T, appName string) []string {
	t.Helper()
	options, err := common.PropertyListGet("docker-options", appName, "_default_.deploy")
	if err != nil {
		t.Fatal(err)
	}
	return options
}

// assertCommandAddRefuses checks that an option is refused with an error for
// every caller, and that nothing is stored
func assertCommandAddRefuses(t *testing.T, option string, want string) {
	t.Helper()
	for _, caller := range []string{"root", "dokku"} {
		t.Run(fmt.Sprintf("%s %q", caller, option), func(t *testing.T) {
			setupCommandEnv(t, "app")
			t.Setenv("SSH_USER", caller)

			err := CommandAdd("app", nil, "deploy", option)
			if err == nil || err.Error() != want {
				t.Errorf("error = %v, want %q", err, want)
			}
			if got := deployOptions(t, "app"); len(got) != 0 {
				t.Errorf("stored options = %q, want none", got)
			}
		})
	}
}

func TestCommandAddRefusesControlCharacters(t *testing.T) {
	for _, option := range []string{"--label 'a\nb'", "--label 'a\tb'", "--label 'a\rb'"} {
		assertCommandAddRefuses(t, option, "docker options must not contain control characters")
	}
}

func TestCommandAddRefusesSurroundingWhitespace(t *testing.T) {
	for _, option := range []string{"\u00a0--label a=b", "--label a=b\u00a0", "\u2003--label a=b", "--label 'a=b\u00a0'"} {
		assertCommandAddRefuses(t, option, "docker options must not start or end with whitespace")
	}
}

func TestCommandAddStoresOptions(t *testing.T) {
	cases := []struct {
		name   string
		option string
		want   []string
	}{
		{"plain spaces around an option", " --label a=b ", []string{"--label a=b"}},
		{"quoted plain space at the end", "--label 'a=b '", []string{"--label 'a=b '"}},
		{"line break between options", "--memory 1g\n--cpus 2", []string{"--cpus 2", "--memory 1g"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupCommandEnv(t, "app")
			t.Setenv("SSH_USER", "dokku")

			if err := CommandAdd("app", nil, "deploy", tc.option); err != nil {
				t.Fatal(err)
			}
			if got := deployOptions(t, "app"); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("stored options = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestValidateStoredOptions(t *testing.T) {
	unreadable := []string{"--cap-add=NET_ADMIN", "--label 'a"}
	cases := []struct {
		name        string
		processType string
		phase       string
		options     []string
		want        []string
	}{
		{name: "default scope", processType: DefaultProcessType, phase: "deploy", options: unreadable, want: []string{"a deploy docker option of app.", "docker-options:list app --phase deploy", "docker-options:clear app deploy"}},
		{name: "empty process type", phase: "build", options: unreadable, want: []string{"docker-options:clear app build"}},
		{name: "process scope", processType: "worker", phase: "deploy", options: unreadable, want: []string{"for process worker", "docker-options:list app --process worker --phase deploy", "docker-options:clear --process worker app deploy"}},
		{name: "invalid process type", processType: "$(id)\n", phase: "deploy", options: unreadable, want: []string{`for process "$(id)\n".`, "docker-options:clear --process <process-type> app deploy"}},
		{name: "comments are skipped", processType: DefaultProcessType, phase: "deploy", options: []string{"# it's a note", "", "--memory 1g"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateStoredOptions("app", tc.processType, tc.phase, tc.options)
			if len(tc.want) == 0 {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error = %q, want it to contain %q", err, want)
				}
			}
		})
	}
}

func TestStoredOptionsThatCannotBeParsedAreErrors(t *testing.T) {
	setupMigrationEnv(t)
	for _, property := range []string{"_default_.deploy", "worker.deploy"} {
		if err := common.PropertyListWrite("docker-options", "app", property, []string{"--cap-add=NET_ADMIN", "--label 'a"}); err != nil {
			t.Fatal(err)
		}
	}

	stdin := os.Stdin
	t.Cleanup(func() { os.Stdin = stdin })
	empty, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer empty.Close()
	os.Stdin = empty

	readers := map[string]struct {
		read func() error
		want string
	}{
		"docker-args-deploy":         {func() error { return TriggerDockerArgs("deploy", "app", "") }, "docker-options:clear app deploy"},
		"docker-args-process-deploy": {func() error { return TriggerDockerArgsProcessDeploy("app", "worker") }, "docker-options:clear --process worker app deploy"},
		"specified options": {func() error {
			_, err := GetSpecifiedDockerOptionsForPhase("app", "deploy", []string{"--cap-add"})
			return err
		}, "docker-options:clear app deploy"},
	}
	for name, reader := range readers {
		t.Run(name, func(t *testing.T) {
			if err := reader.read(); err == nil || !strings.Contains(err.Error(), reader.want) {
				t.Errorf("error = %v, want it to contain %q", err, reader.want)
			}
		})
	}
}
