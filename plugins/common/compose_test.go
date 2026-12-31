package common

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestComposeProjectFolder pins that compose runs in an empty folder of its own,
// which only its owner can access and which is removed afterwards.
func TestComposeProjectFolder(t *testing.T) {
	tests := []struct {
		name string
		run  func(composeFile string) error
		args string
	}{
		{
			name: "up",
			run: func(composeFile string) error {
				return ComposeUp(ComposeUpInput{ProjectName: "example", ComposeFile: composeFile})
			},
			args: "up --detach --quiet-pull",
		},
		{
			name: "down",
			run: func(composeFile string) error {
				return ComposeDown(ComposeDownInput{ProjectName: "example", ComposeFile: composeFile})
			},
			args: "down --remove-orphans",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			t.Setenv("TMPDIR", tmpDir)
			composeFile := filepath.Join(tmpDir, "compose.yml")
			for _, name := range []string{composeFile, filepath.Join(tmpDir, ".env")} {
				if err := os.WriteFile(name, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}

			binDir := t.TempDir()
			dockerBin := filepath.Join(binDir, "docker")
			script := "#!/bin/sh\npwd >\"" + binDir + "/pwd\"\nls -A >\"" + binDir + "/files\"\nstat -c %a . >\"" + binDir + "/mode\"\necho \"$*\" >\"" + binDir + "/args\"\n"
			if err := os.WriteFile(dockerBin, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("DOCKER_BIN", dockerBin)

			if err := tt.run(composeFile); err != nil {
				t.Fatal(err)
			}

			got := map[string]string{}
			for _, name := range []string{"pwd", "files", "mode", "args"} {
				contents, err := os.ReadFile(filepath.Join(binDir, name))
				if err != nil {
					t.Fatal(err)
				}
				got[name] = strings.TrimSpace(string(contents))
			}

			if got["pwd"] == tmpDir || filepath.Dir(got["pwd"]) != tmpDir {
				t.Errorf("compose ran in %q, want a folder inside %q", got["pwd"], tmpDir)
			}
			if got["files"] != "" {
				t.Errorf("project folder contains %q, want it to be empty", got["files"])
			}
			if got["mode"] != "700" {
				t.Errorf("project folder mode = %s, want 700", got["mode"])
			}
			want := "compose --file " + composeFile + " --project-directory " + got["pwd"] + " --project-name example " + tt.args
			if got["args"] != want {
				t.Errorf("args = %q, want %q", got["args"], want)
			}
			if _, err := os.Stat(got["pwd"]); !os.IsNotExist(err) {
				t.Errorf("project folder %q was not removed", got["pwd"])
			}
		})
	}
}

// TestComposeFailure pins that a failing compose command is reported.
func TestComposeFailure(t *testing.T) {
	dockerBin := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(dockerBin, []byte("#!/bin/sh\nexit 3\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOCKER_BIN", dockerBin)

	if err := ComposeUp(ComposeUpInput{ProjectName: "example", ComposeFile: "compose.yml"}); err == nil {
		t.Error("ComposeUp() = nil, want an error")
	}
	if err := ComposeDown(ComposeDownInput{ProjectName: "example", ComposeFile: "compose.yml"}); err == nil {
		t.Error("ComposeDown() = nil, want an error")
	}
}
