package network

import (
	"os"
	"path/filepath"
	"testing"
)

const hostNetworkRootError = "The host network can only be set as the initial-network as root on the Dokku server"

func TestValidateInitialNetworkForCaller(t *testing.T) {
	t.Setenv("SSH_USER", "dokku")
	for _, value := range []string{"host", "HOST"} {
		err := validateInitialNetworkForCaller(value)
		if err == nil || err.Error() != hostNetworkRootError {
			t.Fatalf("expected %q to be refused, got %v", value, err)
		}
	}
	for _, value := range []string{"", "mynet", "bridge", "hostnet"} {
		if err := validateInitialNetworkForCaller(value); err != nil {
			t.Fatalf("expected %q to be accepted, got %v", value, err)
		}
	}

	t.Setenv("SSH_USER", "root")
	if err := validateInitialNetworkForCaller("host"); err != nil {
		t.Fatalf("expected host to be accepted for root, got %v", err)
	}
}

func TestCommandSetInitialNetworkHostNonRoot(t *testing.T) {
	dokkuRoot := t.TempDir()
	libRoot := t.TempDir()
	t.Setenv("DOKKU_ROOT", dokkuRoot)
	t.Setenv("DOKKU_LIB_ROOT", libRoot)
	t.Setenv("PLUGIN_PATH", filepath.Join(libRoot, "plugins"))
	t.Setenv("SSH_USER", "dokku")
	if err := os.MkdirAll(filepath.Join(dokkuRoot, "demo"), 0755); err != nil {
		t.Fatalf("mkdir app root: %v", err)
	}

	for _, appName := range []string{"demo", "--global"} {
		err := CommandSet(appName, "initial-network", "host", nil)
		if err == nil || err.Error() != hostNetworkRootError {
			t.Fatalf("expected %s to be refused, got %v", appName, err)
		}
	}
}
