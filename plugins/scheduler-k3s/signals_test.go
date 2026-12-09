package scheduler_k3s

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// brokenPipeHelperEnv is set when the test binary is re-run as the helper
// process of TestIgnoreBrokenPipe
const brokenPipeHelperEnv = "SCHEDULER_K3S_BROKEN_PIPE_HELPER_MARKER"

// runBrokenPipeHelper writes to a stdout whose reader is closed after
// calling ignoreBrokenPipe, then records that its deferred cleanup ran
func runBrokenPipeHelper(marker string) {
	defer func() {
		if err := os.WriteFile(marker, []byte("cleaned up"), 0o600); err != nil {
			os.Exit(2)
		}
	}()

	ignoreBrokenPipe()
	for i := 0; i < 3; i++ {
		fmt.Fprintln(os.Stdout, "output after the session dropped")
	}
}

func TestIgnoreBrokenPipe(t *testing.T) {
	if marker := os.Getenv(brokenPipeHelperEnv); marker != "" {
		runBrokenPipeHelper(marker)
		os.Exit(0)
	}

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("unable to create pipe: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("unable to close pipe reader: %v", err)
	}
	defer writer.Close()

	marker := filepath.Join(t.TempDir(), "marker")
	cmd := exec.Command(os.Args[0], "-test.run=^TestIgnoreBrokenPipe$")
	cmd.Env = append(os.Environ(), brokenPipeHelperEnv+"="+marker)
	cmd.Stdout = writer
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helper did not return normally: %v", err)
	}

	contents, err := os.ReadFile(marker)
	if err != nil || string(contents) != "cleaned up" {
		t.Errorf("deferred cleanup did not run: contents = %q, err = %v", contents, err)
	}
}
