package scheduler_k3s

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestValidateMetadataKeyLabels(t *testing.T) {
	tests := []struct {
		name    string
		key     string
		value   string
		wantErr string
	}{
		{name: "plain key", key: "team", value: "payments"},
		{name: "prefixed key", key: "example.com/team", value: "payments"},
		{name: "empty value", key: "example.com/team", value: ""},
		{name: "instance", key: "app.kubernetes.io/instance", value: "other-web", wantErr: "managed by dokku"},
		{name: "name", key: "app.kubernetes.io/name", value: "web", wantErr: "managed by dokku"},
		{name: "part-of", key: "app.kubernetes.io/part-of", value: "other", wantErr: "managed by dokku"},
		{name: "version", key: "app.kubernetes.io/version", value: "1", wantErr: "managed by dokku"},
		{name: "managed-by", key: "app.kubernetes.io/managed-by", value: "me", wantErr: "managed by dokku"},
		{name: "dokku prefix", key: "dokku.com/cron-hash", value: "abc", wantErr: "managed by dokku"},
		{name: "invalid key", key: "bad key", value: "x", wantErr: "Invalid label key"},
		{name: "key with newline", key: "a\nb", value: "x", wantErr: "Invalid label key"},
		{name: "key with colon", key: "a: b", value: "x", wantErr: "Invalid label key"},
		{name: "multi-line value", key: "example.com/team", value: "a\nb", wantErr: "Invalid label value"},
		{name: "value too long", key: "example.com/team", value: strings.Repeat("a", 64), wantErr: "Invalid label value"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateMetadataKey(labelsField, tt.key, tt.value, false)
			assertMetadataError(t, err, tt.wantErr)
		})
	}
}

func TestValidateMetadataKeyAnnotations(t *testing.T) {
	tests := []struct {
		name          string
		key           string
		value         string
		allowSnippets bool
		wantErr       string
	}{
		{name: "plain key", key: "prometheus.io/scrape", value: "true"},
		{name: "multi-line value", key: "example.com/notes", value: "a\nb"},
		{name: "dokku prefix", key: "dokku.com/cron-id", value: "x", wantErr: "managed by dokku"},
		{name: "version", key: "app.kubernetes.io/version", value: "1", wantErr: "managed by dokku"},
		{name: "default container", key: "kubectl.kubernetes.io/default-container", value: "x", wantErr: "managed by dokku"},
		{name: "ingress key set by dokku", key: "nginx.ingress.kubernetes.io/proxy-body-size", value: "10m", wantErr: "managed by dokku"},
		{name: "other ingress key", key: "nginx.ingress.kubernetes.io/ssl-redirect", value: "false"},
		{name: "server snippet", key: "nginx.ingress.kubernetes.io/server-snippet", value: "x", wantErr: "allow-snippet-annotations"},
		{name: "auth snippet", key: "nginx.ingress.kubernetes.io/auth-snippet", value: "x", wantErr: "allow-snippet-annotations"},
		{name: "server snippet allowed", key: "nginx.ingress.kubernetes.io/server-snippet", value: "x", allowSnippets: true},
		{name: "configuration snippet allowed", key: "nginx.ingress.kubernetes.io/configuration-snippet", value: "x", allowSnippets: true},
		{name: "invalid key", key: "a\nb", value: "x", wantErr: "Invalid annotation key"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateMetadataKey(annotationsField, tt.key, tt.value, tt.allowSnippets)
			assertMetadataError(t, err, tt.wantErr)
		})
	}
}

func TestValidateBooleanProperty(t *testing.T) {
	for _, value := range []string{"", "true", "false"} {
		if err := validateBooleanProperty("example", value); err != nil {
			t.Errorf("expected %q to be accepted, got %v", value, err)
		}
	}
	if err := validateBooleanProperty("example", "yes"); err == nil {
		t.Errorf("expected yes to be rejected")
	}
}

// TestChartTemplateKeysAreReserved fails when a chart template emits a literal
// label or annotation key that the reserved key lists do not cover, so a key
// dokku starts setting cannot be overridden by user metadata.
func TestChartTemplateKeysAreReserved(t *testing.T) {
	files, err := filepath.Glob("templates/chart/*.yaml")
	if err != nil {
		t.Fatalf("glob templates: %v", err)
	}

	keyPattern := regexp.MustCompile(`^\s+([a-z0-9.-]+\.[a-z]+/[A-Za-z0-9._-]+):`)
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}

		for _, line := range strings.Split(string(body), "\n") {
			match := keyPattern.FindStringSubmatch(line)
			if match == nil {
				continue
			}

			key := match[1]
			if isReservedLabelKey(key) || isReservedAnnotationKey(key) || isSnippetAnnotationKey(key) {
				continue
			}
			t.Errorf("%s emits %s, which is not a reserved label or annotation key", file, key)
		}
	}
}

func assertMetadataError(t *testing.T, err error, wantErr string) {
	t.Helper()

	if wantErr == "" {
		if err != nil {
			t.Fatalf("expected no error, got %v", err)
		}
		return
	}

	if err == nil {
		t.Fatalf("expected error containing %q, got nil", wantErr)
	}
	if !strings.Contains(err.Error(), wantErr) {
		t.Fatalf("expected error containing %q, got %v", wantErr, err)
	}
}
