package scheduler_k3s

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
)

// runInShell runs the command of an ssh call in a local shell, which parses the
// command line as the shell of a remote host does
func runInShell(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
	line := strings.Join(append([]string{input.Command}, input.Args...), " ")
	out, err := exec.CommandContext(ctx, "sh", "-c", line).Output()
	return common.SshResult{Stdout: string(out)}, err
}

// TestInstallerFolder pins that each run gets a new folder that only its owner
// can access, and that the folder is removed with its contents.
func TestInstallerFolder(t *testing.T) {
	seen := map[string]bool{}
	for range 2 {
		folder, err := createInstallerFolder(context.Background(), "ssh://root@node-a", false, runInShell)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(folder) })
		if seen[folder] {
			t.Errorf("folder %s was returned twice", folder)
		}
		seen[folder] = true

		info, err := os.Stat(folder)
		if err != nil {
			t.Fatal(err)
		}
		if !info.IsDir() || info.Mode().Perm() != 0700 {
			t.Errorf("%s has mode %s, want a folder with mode 0700", folder, info.Mode())
		}
		if err := os.WriteFile(filepath.Join(folder, "k3s-installer.sh"), nil, 0755); err != nil {
			t.Fatal(err)
		}

		removeInstallerFolder(folder, "ssh://root@node-a", false, runInShell)
		if _, err := os.Stat(folder); !os.IsNotExist(err) {
			t.Errorf("%s was not removed", folder)
		}
	}
}

// TestCreateInstallerFolderOutput pins which output is accepted as the folder.
func TestCreateInstallerFolderOutput(t *testing.T) {
	folder := "/tmp/dokku-k3s-installer.aB3dE6gH9j"
	tests := []struct {
		name   string
		result common.SshResult
		err    error
		want   string
		errHas string
	}{
		{name: "folder", result: common.SshResult{Stdout: folder + "\n"}, want: folder},
		{name: "login profile output", result: common.SshResult{Stdout: "Welcome\n" + folder + "\n"}, want: folder},
		{name: "no output", errHas: "unexpected output"},
		{name: "other path", result: common.SshResult{Stdout: "/tmp\n"}, errHas: "unexpected output"},
		{name: "extra words", result: common.SshResult{Stdout: folder + " /etc\n"}, errHas: "unexpected output"},
		{name: "failed command", result: common.SshResult{Stdout: folder + "\n", Stderr: "No space left on device\n", ExitCode: 1}, errHas: "No space left on device"},
		{name: "failed connection", err: errors.New("knownhosts: key is unknown"), errHas: "key is unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := createInstallerFolder(context.Background(), "ssh://root@node-a", true, func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error) {
				if !input.AllowUknownHosts || input.RemoteHost != "ssh://root@node-a" || input.Sudo {
					t.Errorf("unexpected ssh settings: %+v", input)
				}
				return tt.result, tt.err
			})
			if got != tt.want {
				t.Errorf("folder = %q, want %q", got, tt.want)
			}
			if tt.errHas == "" && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if tt.errHas != "" && (err == nil || !strings.Contains(err.Error(), tt.errHas)) {
				t.Errorf("error = %v, want it to contain %q", err, tt.errHas)
			}
		})
	}
}

// TestInstallerExecutorScript pins that the script runs the installer it is
// given, with the k3s version, the token and all arguments, and that its trace
// output has the version but not the token.
func TestInstallerExecutorScript(t *testing.T) {
	token := "it's $HOME a `token`"
	folder := t.TempDir()
	installer := filepath.Join(folder, "k3s-installer.sh")
	if err := os.WriteFile(installer, []byte("#!/bin/sh\nprintf '%s|' \"$INSTALL_K3S_VERSION\" \"$K3S_TOKEN\" \"$@\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	executor := filepath.Join(folder, "k3s-installer-executor.sh")
	if err := os.WriteFile(executor, []byte(installerExecutorScript(installer, "v1.30.0+k3s1", token)), 0755); err != nil {
		t.Fatal(err)
	}

	var stderr strings.Builder
	cmd := exec.Command(executor, "agent", "--node-name=a b")
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(out), "v1.30.0+k3s1|"+token+"|agent|--node-name=a b|"; got != want {
		t.Errorf("output = %q, want %q", got, want)
	}
	if !strings.Contains(stderr.String(), "v1.30.0+k3s1") || strings.Contains(stderr.String(), "K3S_TOKEN") {
		t.Errorf("trace output = %q, want the version and no token", stderr.String())
	}
}
