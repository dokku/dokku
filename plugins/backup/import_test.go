package backup

import (
	"context"
	"io"
	"strings"
	"testing"
)

// TestParsePendingPlugins verifies trigger output is parsed into plugins and
// that lines without a remote are ignored.
func TestParsePendingPlugins(t *testing.T) {
	plugins := parsePendingPlugins("postgres\thttps://example.com/postgres.git\tbranch\tmaster\nredis\thttps://example.com/redis.git\tdefault\t\nbroken\n")
	if len(plugins) != 2 {
		t.Fatalf("expected 2 plugins, got %v", plugins)
	}
	if got := plugins[0].String(); got != "postgres (https://example.com/postgres.git at branch master)" {
		t.Errorf("unexpected description: %s", got)
	}
	if got := plugins[1].String(); got != "redis (https://example.com/redis.git at the default branch)" {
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
		if got := (recordedPlugin{Name: "p", URL: url}).String(); got != "p ("+want+" at the default branch)" {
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

// TestReadAnswer verifies a line is returned and that cancelling ends the wait.
func TestReadAnswer(t *testing.T) {
	answer, err := readAnswer(context.Background(), strings.NewReader("name\n"))
	if err != nil || answer != "name\n" {
		t.Fatalf("unexpected answer %q, error %v", answer, err)
	}

	reader, writer := io.Pipe()
	defer writer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := readAnswer(ctx, reader); !interrupted(ctx, err) {
		t.Fatalf("expected a cancelled wait, got %v", err)
	}
}

// TestPrintable verifies archive text cannot change how a terminal shows it.
func TestPrintable(t *testing.T) {
	if got := printable("a\x1b[8m\u202eb\nc d"); got != "a?[8m?b?c d" {
		t.Errorf("unexpected text %q", got)
	}
}

// TestSkipUnrestorable verifies unsafe and uncreatable names are dropped and
// reported while the rest are kept.
func TestSkipUnrestorable(t *testing.T) {
	apps := []string{"", ".", "..", "../dokku", "app/", "lost+found", "my_app", "app\x1b[8m", "node-app.example"}
	services := []serviceRef{{"postgres", ""}, {"postgres", ".."}, {"..", "db"}, {"postgres", "a/b"}, {"postgres", "my-DB_1"}}

	validApps, validServices, failures := skipUnrestorable(apps, services)
	if len(validApps) != 1 || validApps[0] != "node-app.example" {
		t.Errorf("unexpected apps %q", validApps)
	}
	if len(validServices) != 1 || validServices[0].Name != "my-DB_1" {
		t.Errorf("unexpected services %v", validServices)
	}
	if len(failures) != 12 {
		t.Errorf("expected 12 failures, got %q", failures)
	}
	if strings.Contains(strings.Join(failures, ""), "\x1b") {
		t.Error("expected escape characters to be quoted")
	}
}
