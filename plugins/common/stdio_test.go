package common

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// brokenStdoutHelperEnv is set to a result file path when the test binary is
// re-run as a helper process whose stdout is a pipe with a closed reader
const brokenStdoutHelperEnv = "COMMON_BROKEN_STDOUT_HELPER_RESULT"

// runWithBrokenStdout re-runs the named test as a helper process whose stdout
// is a pipe with a closed reader, returning what the helper wrote to its result file
func runWithBrokenStdout(t *testing.T, testName string) string {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("unable to create pipe: %v", err)
	}
	if err := reader.Close(); err != nil {
		t.Fatalf("unable to close pipe reader: %v", err)
	}
	defer writer.Close()

	resultPath := filepath.Join(t.TempDir(), "result")
	cmd := exec.Command(os.Args[0], "-test.run=^"+testName+"$")
	cmd.Env = append(os.Environ(), brokenStdoutHelperEnv+"="+resultPath)
	cmd.Stdout = writer
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("helper did not return normally: %v", err)
	}

	contents, err := os.ReadFile(resultPath)
	if err != nil {
		t.Fatalf("helper did not write a result: %v", err)
	}
	return string(contents)
}

// writeHelperResult writes the helper's result and exits the helper process
func writeHelperResult(resultPath string, result string) {
	if err := os.WriteFile(resultPath, []byte(result), 0o600); err != nil {
		os.Exit(2)
	}
	os.Exit(0)
}

func TestBestEffortWriterDropsOutputAfterFailure(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("unable to create pipe: %v", err)
	}
	reader.Close()

	w := &bestEffortWriter{writer: writer}
	for i := 0; i < 3; i++ {
		n, err := w.Write([]byte("line\n"))
		if n != 5 || err != nil {
			t.Fatalf("Write() = %d, %v, want 5, nil", n, err)
		}
	}
	writer.Close()
	if !w.failed.Load() {
		t.Error("the writer did not record the failed write")
	}
}

func TestCallExecCommandWithContextSurvivesBrokenStdout(t *testing.T) {
	if resultPath := os.Getenv(brokenStdoutHelperEnv); resultPath != "" {
		signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
		marker := resultPath + ".marker"
		res, err := CallExecCommandWithContext(context.Background(), ExecCommandInput{
			Command:     "sh",
			Args:        []string{"-c", "echo one; sleep 0.3; echo two; echo three; touch " + marker},
			StreamStdio: true,
		})
		_, statErr := os.Stat(marker)
		writeHelperResult(resultPath, fmt.Sprintf("exit=%d err=%v finished=%v stdout=%q", res.ExitCode, err, statErr == nil, res.Stdout))
	}

	got := runWithBrokenStdout(t, "TestCallExecCommandWithContextSurvivesBrokenStdout")
	want := `exit=0 err=<nil> finished=true stdout="one\ntwo\nthree\n"`
	if got != want {
		t.Errorf("streamed command result = %s, want %s", got, want)
	}
}

// startExitingSshServer starts an in-process ssh server accepting any public
// key, whose exec requests write output to stdout and exit with status 0
func startExitingSshServer(t *testing.T, output string) *net.TCPAddr {
	t.Helper()
	server := startSshServer(t, func(channel ssh.Channel) {
		for _, line := range strings.SplitAfter(output, "\n") {
			_, _ = channel.Write([]byte(line))
			time.Sleep(100 * time.Millisecond)
		}
		_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
		_ = channel.Close()
	})
	return server.addr
}

func TestSshTaskExecuteSurvivesBrokenStdout(t *testing.T) {
	if resultPath := os.Getenv(brokenStdoutHelperEnv); resultPath != "" {
		signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
		dir := filepath.Dir(resultPath)
		t.Setenv("HOME", dir)
		t.Setenv("DOKKU_ROOT", dir)
		keyPath := writeTestSshKey(t, dir)
		addr := startExitingSshServer(t, "one\ntwo\nthree\n")

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		res, err := SshTask{
			AllowUknownHosts: true,
			Command:          "true",
			Hostname:         addr.IP.String(),
			Port:             uint(addr.Port),
			SshKeyPath:       keyPath,
			StreamStdio:      true,
			Username:         "dokku",
		}.Execute(ctx)
		writeHelperResult(resultPath, fmt.Sprintf("exit=%d err=%v stdout=%q", res.ExitCode, err, res.Stdout))
	}

	got := runWithBrokenStdout(t, "TestSshTaskExecuteSurvivesBrokenStdout")
	want := `exit=0 err=<nil> stdout="one\ntwo\nthree\n"`
	if got != want {
		t.Errorf("streamed ssh command result = %s, want %s", got, want)
	}
}
