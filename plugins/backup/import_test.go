package backup

import (
	"strings"
	"testing"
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
