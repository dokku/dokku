package scheduler_k3s

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseK3sVersion(t *testing.T) {
	valid := []string{"v1.36.7+k3s1", "v1.30.0+k3s12"}
	for _, version := range valid {
		if _, err := parseK3sVersion(version); err != nil {
			t.Errorf("parseK3sVersion(%q) returned error: %v", version, err)
		}
	}

	invalid := []string{
		"",
		"1.36.7+k3s1",
		"v1.36.7",
		"v1.36+k3s1",
		"v2.0.0+k3s1",
		"v1.36.7+k3s",
		"v1.36.7-rc1+k3s1",
		"v1.36.7+k3s1 ",
		"v1.36.7+rke2r1",
		"latest",
	}
	for _, version := range invalid {
		if _, err := parseK3sVersion(version); err == nil {
			t.Errorf("parseK3sVersion(%q) returned no error", version)
		}
	}
}

func TestCompareK3sVersions(t *testing.T) {
	cases := []struct {
		a    string
		b    string
		want int
	}{
		{"v1.35.5+k3s1", "v1.36.0+k3s1", -1},
		{"v1.36.0+k3s1", "v1.35.5+k3s1", 1},
		{"v1.36.0+k3s1", "v1.36.0+k3s1", 0},
		{"v1.36.0+k3s1", "v1.36.0+k3s2", -1},
		{"v1.36.0+k3s2", "v1.36.0+k3s1", 1},
		{"v1.36.0+k3s10", "v1.36.0+k3s9", 1},
		{"v1.36.1+k3s1", "v1.36.0+k3s2", 1},
		{"v1.30.2-eks-1234567", "v1.30.2-eks-1234567", 0},
		{"v1.30.2-eks-1234567", "v1.31.0-eks-1234567", -1},
		{"v1.30.2", "v1.30.2+k3s1", -1},
		{"v1.30.2+gke.100", "v1.30.2", 0},
	}
	for _, tc := range cases {
		got, err := compareK3sVersions(tc.a, tc.b)
		if err != nil {
			t.Errorf("compareK3sVersions(%q, %q) returned error: %v", tc.a, tc.b, err)
			continue
		}
		if got != tc.want {
			t.Errorf("compareK3sVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}

	if _, err := compareK3sVersions("not-a-version", "v1.36.0+k3s1"); err == nil {
		t.Errorf("expected an error for an unparseable version")
	}
	if _, err := compareK3sVersions("v1.36.0+k3s1", "not-a-version"); err == nil {
		t.Errorf("expected an error for an unparseable version")
	}
}

func TestK3sReleaseArch(t *testing.T) {
	cases := map[string]string{"amd64": "amd64", "arm64": "arm64", "arm": "arm"}
	for goarch, want := range cases {
		if got := k3sReleaseArch(goarch); got != want {
			t.Errorf("k3sReleaseArch(%q) = %q, want %q", goarch, got, want)
		}
	}
}

func TestGithubVersionCheckerK3sReleaseExists(t *testing.T) {
	var requests atomic.Int32
	var lastMethod atomic.Value
	var lastPath atomic.Value
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		lastMethod.Store(r.Method)
		lastPath.Store(r.URL.Path)
		switch r.URL.Path {
		case "/v1.36.7+k3s1/sha256sum-amd64.txt":
			w.WriteHeader(http.StatusOK)
		case "/v1.36.8+k3s1/sha256sum-amd64.txt":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	checker := githubVersionChecker{
		Arch:         "amd64",
		Attempts:     2,
		DownloadURL:  server.URL,
		InitialDelay: time.Millisecond,
	}

	t.Run("exists", func(t *testing.T) {
		if err := checker.K3sReleaseExists(context.Background(), "v1.36.7+k3s1"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if got := lastMethod.Load(); got != http.MethodHead {
			t.Errorf("method = %v, want HEAD", got)
		}
		if got := lastPath.Load(); got != "/v1.36.7+k3s1/sha256sum-amd64.txt" {
			t.Errorf("path = %v", got)
		}
	})

	t.Run("404", func(t *testing.T) {
		before := requests.Load()
		err := checker.K3sReleaseExists(context.Background(), "v1.36.99+k3s1")
		if err == nil {
			t.Fatalf("expected an error")
		}
		if !strings.Contains(err.Error(), "does not exist") || !strings.Contains(err.Error(), "--skip-version-check") {
			t.Errorf("unexpected error: %v", err)
		}
		if got := requests.Load() - before; got != 1 {
			t.Errorf("a 404 was retried: %d requests", got)
		}
	})

	t.Run("server error is retried and reported", func(t *testing.T) {
		before := requests.Load()
		err := checker.K3sReleaseExists(context.Background(), "v1.36.8+k3s1")
		if err == nil {
			t.Fatalf("expected an error")
		}
		if !strings.Contains(err.Error(), "--skip-version-check") {
			t.Errorf("unexpected error: %v", err)
		}
		if got := requests.Load() - before; got != 2 {
			t.Errorf("requests = %d, want 2", got)
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		unreachable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		unreachableURL := unreachable.URL
		unreachable.Close()

		checker := githubVersionChecker{
			Arch:         "amd64",
			Attempts:     1,
			DownloadURL:  unreachableURL,
			InitialDelay: time.Millisecond,
		}
		err := checker.K3sReleaseExists(context.Background(), "v1.36.7+k3s1")
		if err == nil {
			t.Fatalf("expected an error")
		}
		if !strings.Contains(err.Error(), "Unable to check") || !strings.Contains(err.Error(), "--skip-version-check") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

type fakeVersionChecker struct {
	calls []string
	err   error
}

func (f *fakeVersionChecker) K3sReleaseExists(ctx context.Context, version string) error {
	f.calls = append(f.calls, version)
	return f.err
}

func TestValidateK3sVersion(t *testing.T) {
	t.Run("malformed versions are rejected without a check", func(t *testing.T) {
		for _, version := range []string{"1.36.7+k3s1", "v1.36.7", "v1.36.7+k3s1-extra", "latest"} {
			checker := &fakeVersionChecker{}
			if err := validateK3sVersion(context.Background(), checker, version, false); err == nil {
				t.Errorf("validateK3sVersion(%q) returned no error", version)
			}
			if len(checker.calls) != 0 {
				t.Errorf("validateK3sVersion(%q) checked a malformed version", version)
			}
		}
	})

	t.Run("valid version is checked", func(t *testing.T) {
		checker := &fakeVersionChecker{}
		if err := validateK3sVersion(context.Background(), checker, "v1.36.7+k3s1", false); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(checker.calls) != 1 || checker.calls[0] != "v1.36.7+k3s1" {
			t.Errorf("calls = %v", checker.calls)
		}
	})

	t.Run("check errors are returned", func(t *testing.T) {
		checker := &fakeVersionChecker{err: context.DeadlineExceeded}
		if err := validateK3sVersion(context.Background(), checker, "v1.36.7+k3s1", false); err == nil {
			t.Fatalf("expected an error")
		}
	})

	t.Run("skip check", func(t *testing.T) {
		checker := &fakeVersionChecker{err: context.DeadlineExceeded}
		if err := validateK3sVersion(context.Background(), checker, "v1.36.7+k3s1", true); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(checker.calls) != 0 {
			t.Errorf("check ran under skip: %v", checker.calls)
		}
	})
}
