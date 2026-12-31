package scheduler_k3s

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestGenerateClusterToken pins the format of a generated token, and that it is
// accepted and different each time.
func TestGenerateClusterToken(t *testing.T) {
	first, err := generateClusterToken()
	if err != nil {
		t.Fatal(err)
	}
	second, err := generateClusterToken()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(first) {
		t.Errorf("token %q is not 64 hex characters", first)
	}
	if first == second {
		t.Error("the same token was generated twice")
	}
	if err := validateClusterToken(first); err != nil {
		t.Errorf("a generated token is refused: %v", err)
	}
}

// TestValidateClusterToken pins which tokens are refused.
func TestValidateClusterToken(t *testing.T) {
	for _, token := range []string{"", "0a1b2c3d4e", "K10abc::server:pa+ss/wo=rd", "it's $HOME;#&*", "one space"} {
		if err := validateClusterToken(token); err != nil {
			t.Errorf("validateClusterToken(%q) = %v, want nil", token, err)
		}
	}
	for _, token := range []string{`back\slash`, "two  spaces", " leading", "trailing ", "tab\there", "new\nline"} {
		if err := validateClusterToken(token); err == nil {
			t.Errorf("validateClusterToken(%q) = nil, want an error", token)
		}
	}
}

// TestInstallerUmask pins that files the installer creates are only accessible
// to their owner, however it is run, and that its arguments are kept.
func TestInstallerUmask(t *testing.T) {
	dir := t.TempDir()
	created := filepath.Join(dir, "created")
	installer := filepath.Join(dir, "k3s-installer.sh")
	if err := os.WriteFile(installer, []byte("#!/bin/sh\ntouch "+created+"\nprintf '%s|' \"$@\"\n"), 0755); err != nil {
		t.Fatal(err)
	}
	executor := filepath.Join(dir, "k3s-installer-executor.sh")
	if err := os.WriteFile(executor, []byte(installerExecutorScript(installer, "v1.30.0+k3s1", "sometoken")), 0755); err != nil {
		t.Fatal(err)
	}

	args := []string{"--node-name", "a b"}
	commands := map[string]*exec.Cmd{
		"initialize":  exec.Command("sh", privateInstallerArgs(installer, args)...),
		"cluster:add": exec.Command(executor, args...),
	}
	for name, cmd := range commands {
		t.Run(name, func(t *testing.T) {
			out, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			if got, want := string(out), strings.Join(args, "|")+"|"; got != want {
				t.Errorf("arguments = %q, want %q", got, want)
			}
			info, err := os.Stat(created)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode().Perm() != 0600 {
				t.Errorf("mode = %s, want 0600", info.Mode())
			}
			if err := os.Remove(created); err != nil {
				t.Fatal(err)
			}
		})
	}
}
