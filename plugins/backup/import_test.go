package backup

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestParsePendingPlugins verifies trigger output is parsed into plugins and
// that lines without a remote are ignored.
func TestParsePendingPlugins(t *testing.T) {
	plugins := parsePendingPlugins("postgres\thttps://example.com/postgres.git\tmaster\nredis\thttps://example.com/redis.git\t\nbroken\n")
	if len(plugins) != 2 {
		t.Fatalf("expected 2 plugins, got %v", plugins)
	}
	if got := plugins[0].String(); got != "postgres (https://example.com/postgres.git at master)" {
		t.Errorf("unexpected description: %s", got)
	}
	if got := plugins[1].String(); got != "redis (https://example.com/redis.git)" {
		t.Errorf("unexpected description: %s", got)
	}
}

// TestNonInteractiveError verifies the refusal names both the state that would
// be overwritten and the plugins that would be installed.
func TestNonInteractiveError(t *testing.T) {
	plugins := []recordedPlugin{{Name: "postgres", URL: "https://example.com/postgres.git"}}

	message := nonInteractiveError([]string{globalConflictName}, plugins).Error()
	for _, want := range []string{"would be overwritten", globalConflictName, "would be installed", "postgres"} {
		if !strings.Contains(message, want) {
			t.Errorf("expected %q in %q", want, message)
		}
	}

	if message := nonInteractiveError([]string{"app"}, nil).Error(); strings.Contains(message, "plugins") {
		t.Errorf("expected no mention of plugins in %q", message)
	}
}

// TestRecordedPluginStringHidesCredentials verifies http credentials are
// masked without hiding the host the plugin is fetched from.
func TestRecordedPluginStringHidesCredentials(t *testing.T) {
	cases := map[string]string{
		"https://user:token@example.com/p.git":   "https://***@example.com/p.git",
		"HTTPS://token@example.com/p.git":        "HTTPS://***@example.com/p.git",
		"https://example.com?@example.org/p.git": "https://example.com?@example.org/p.git",
		"https://example.com/p@1.git":            "https://example.com/p@1.git",
		"ssh://git@example.com/p.git":            "ssh://git@example.com/p.git",
	}
	for url, want := range cases {
		if got := (recordedPlugin{Name: "p", URL: url}).String(); got != "p ("+want+")" {
			t.Errorf("unexpected description for %s: %s", url, got)
		}
	}
}

// TestOverwriteConsent verifies only listed items may be overwritten without
// --force.
func TestOverwriteConsent(t *testing.T) {
	confirmed := newOverwriteConsent(false, []string{"listed", globalConflictName})
	if !confirmed.allows("listed") {
		t.Error("expected a listed item to be allowed")
	}
	if confirmed.allows("postgres:unlisted") {
		t.Error("expected an unlisted item to be refused")
	}
	if !newOverwriteConsent(true, nil).allows("anything") {
		t.Error("expected --force to allow everything")
	}
}

// TestReadAnswer verifies a line is returned and that a signal ends the wait.
func TestReadAnswer(t *testing.T) {
	answer, err := readAnswer(strings.NewReader("name\n"))
	if err != nil || answer != "name\n" {
		t.Fatalf("unexpected answer %q, error %v", answer, err)
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt)
	defer signal.Stop(signals)

	reader, writer := io.Pipe()
	defer writer.Close()
	done := make(chan error, 1)
	go func() {
		_, err := readAnswer(reader)
		done <- err
	}()

	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("expected a cancelled wait, got %v", err)
			}
			return
		case <-ticker.C:
			if err := syscall.Kill(os.Getpid(), syscall.SIGINT); err != nil {
				t.Fatal(err)
			}
		case <-timeout:
			t.Fatal("the signal did not end the wait")
		}
	}
}
