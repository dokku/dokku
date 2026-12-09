package scheduler_k3s

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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
	calls       []string
	err         error
	imageErr    error
	published   map[string]time.Time
	releases    []k3sRelease
	releasesErr error
}

func (f *fakeVersionChecker) K3sReleaseExists(ctx context.Context, version string) error {
	f.calls = append(f.calls, version)
	return f.err
}

func (f *fakeVersionChecker) UpgradeImageExists(ctx context.Context, version string) error {
	f.calls = append(f.calls, "image:"+version)
	return f.imageErr
}

func (f *fakeVersionChecker) ListReleases(ctx context.Context, minMinor uint64) ([]k3sRelease, error) {
	f.calls = append(f.calls, "releases")
	return f.releases, f.releasesErr
}

func (f *fakeVersionChecker) ReleasePublished(ctx context.Context, version string) (time.Time, error) {
	f.calls = append(f.calls, "published:"+version)
	published, ok := f.published[version]
	if !ok {
		return time.Time{}, fmt.Errorf("k3s version %s has no GitHub release", version)
	}
	return published, nil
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

// registryHandler serves the manifest of every tag in tags, and a 404 for any other tag
func registryHandler(tags map[string]bool, requests *atomic.Int32) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/v2/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		prefix := "/v2/rancher/k3s-upgrade/manifests/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !tags[strings.TrimPrefix(r.URL.Path, prefix)] {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.oci.image.index.v1+json")
		w.Header().Set("Docker-Content-Digest", "sha256:44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a")
		w.Header().Set("Content-Length", "2")
		w.WriteHeader(http.StatusOK)
	}
}

func TestGithubVersionCheckerUpgradeImageExists(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(registryHandler(map[string]bool{"v1.36.7-k3s1": true}, &requests))
	defer server.Close()

	checker := githubVersionChecker{
		Attempts:        1,
		ImageRepository: strings.TrimPrefix(server.URL, "http://") + "/rancher/k3s-upgrade",
		InitialDelay:    time.Millisecond,
		PlainHTTP:       true,
	}

	t.Run("tag maps + to -", func(t *testing.T) {
		if got := upgradeImageTag("v1.36.7+k3s1"); got != "v1.36.7-k3s1" {
			t.Errorf("upgradeImageTag = %q", got)
		}
	})

	t.Run("exists", func(t *testing.T) {
		if err := checker.UpgradeImageExists(context.Background(), "v1.36.7+k3s1"); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("404", func(t *testing.T) {
		err := checker.UpgradeImageExists(context.Background(), "v1.36.99+k3s1")
		if err == nil {
			t.Fatalf("expected an error")
		}
		if !strings.Contains(err.Error(), "does not exist") || !strings.Contains(err.Error(), "--skip-version-check") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		unreachable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		host := strings.TrimPrefix(unreachable.URL, "http://")
		unreachable.Close()

		checker := checker
		checker.ImageRepository = host + "/rancher/k3s-upgrade"
		err := checker.UpgradeImageExists(context.Background(), "v1.36.7+k3s1")
		if err == nil {
			t.Fatalf("expected an error")
		}
		if !strings.Contains(err.Error(), "Unable to check") || !strings.Contains(err.Error(), "--skip-version-check") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestGithubVersionCheckerListReleases(t *testing.T) {
	var authorization atomic.Value
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization.Store(r.Header.Get("Authorization"))
		if r.URL.Path != "/repos/k3s-io/k3s/releases" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		switch r.URL.Query().Get("page") {
		case "":
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/k3s-io/k3s/releases?per_page=100&page=2>; rel="next", <%s/repos/k3s-io/k3s/releases?per_page=100&page=2>; rel="last"`, server.URL, server.URL))
			fmt.Fprint(w, `[{"tag_name":"v1.36.7+k3s1","prerelease":false,"published_at":"2026-11-10T00:00:00Z"},{"tag_name":"v1.37.0-rc1+k3s1","prerelease":true,"published_at":"2026-11-20T00:00:00Z"}]`)
		case "2":
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/k3s-io/k3s/releases?per_page=100&page=1>; rel="prev"`, server.URL))
			fmt.Fprint(w, `[{"tag_name":"v1.35.9+k3s1","prerelease":false,"published_at":"2026-10-01T00:00:00Z"}]`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	checker := githubVersionChecker{APIURL: server.URL, Attempts: 1, InitialDelay: time.Millisecond, Token: "secret"}
	releases, err := checker.ListReleases(context.Background(), 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(releases) != 3 {
		t.Fatalf("releases = %+v, want 3 across both pages", releases)
	}
	if releases[0].Tag != "v1.36.7+k3s1" || releases[0].Prerelease || !releases[0].Published.Equal(time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("first release = %+v", releases[0])
	}
	if !releases[1].Prerelease {
		t.Errorf("prerelease flag dropped: %+v", releases[1])
	}
	if releases[2].Tag != "v1.35.9+k3s1" {
		t.Errorf("second page release = %+v", releases[2])
	}
	if got := authorization.Load(); got != "Bearer secret" {
		t.Errorf("authorization = %v", got)
	}
}

func TestGithubVersionCheckerListReleasesStopsAtThe1000ResultLimit(t *testing.T) {
	var pageRequests sync.Map
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		page := r.URL.Query().Get("page")
		count, _ := pageRequests.LoadOrStore(page, new(int32))
		atomic.AddInt32(count.(*int32), 1)
		switch page {
		case "":
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/k3s-io/k3s/releases?per_page=100&page=2>; rel="next"`, server.URL))
			fmt.Fprint(w, `[{"tag_name":"v1.36.7+k3s1","published_at":"2026-11-10T00:00:00Z"}]`)
		case "2":
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/k3s-io/k3s/releases?per_page=100&page=3>; rel="next"`, server.URL))
			fmt.Fprint(w, `[{"tag_name":"v1.35.9+k3s1","published_at":"2026-10-01T00:00:00Z"}]`)
		default:
			w.WriteHeader(http.StatusUnprocessableEntity)
			fmt.Fprint(w, `{"message":"Only the first 1000 results are available."}`)
		}
	}))
	defer server.Close()

	checker := githubVersionChecker{APIURL: server.URL, Attempts: 3, InitialDelay: time.Millisecond}
	releases, err := checker.ListReleases(context.Background(), 0)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(releases) != 2 {
		t.Fatalf("releases = %+v, want the 2 releases before the 422 page", releases)
	}
	count, ok := pageRequests.Load("3")
	if !ok || atomic.LoadInt32(count.(*int32)) != 1 {
		t.Errorf("the 422 page was not requested exactly once")
	}
}

func TestGithubVersionCheckerListReleasesStopsBelowMinMinor(t *testing.T) {
	var lastPageRequests int32
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "":
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/k3s-io/k3s/releases?per_page=100&page=2>; rel="next"`, server.URL))
			fmt.Fprint(w, `[{"tag_name":"v1.36.7+k3s1","published_at":"2026-11-10T00:00:00Z"},{"tag_name":"v1.33.9+k3s1","published_at":"2026-11-09T00:00:00Z"}]`)
		case "2":
			w.Header().Set("Link", fmt.Sprintf(`<%s/repos/k3s-io/k3s/releases?per_page=100&page=3>; rel="next"`, server.URL))
			fmt.Fprint(w, `[{"tag_name":"v1.37.0-rc1+k3s1","prerelease":true,"published_at":"2026-10-02T00:00:00Z"},{"tag_name":"v1.33.8+k3s1","published_at":"2026-10-01T00:00:00Z"},{"tag_name":"v1.32.9+k3s1","published_at":"2026-10-01T00:00:00Z"}]`)
		default:
			atomic.AddInt32(&lastPageRequests, 1)
			fmt.Fprint(w, `[{"tag_name":"v1.32.8+k3s1","published_at":"2026-09-01T00:00:00Z"}]`)
		}
	}))
	defer server.Close()

	checker := githubVersionChecker{APIURL: server.URL, Attempts: 1, InitialDelay: time.Millisecond}
	releases, err := checker.ListReleases(context.Background(), 34)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(releases) != 5 {
		t.Errorf("releases = %+v, want the 5 releases of the first two pages", releases)
	}
	if got := atomic.LoadInt32(&lastPageRequests); got != 0 {
		t.Errorf("the page after one older than v1.34 was requested %d times", got)
	}
}

func TestGithubVersionCheckerRetriesOnlyTransientStatuses(t *testing.T) {
	cases := []struct {
		status   int
		attempts int32
	}{
		{status: http.StatusBadRequest, attempts: 1},
		{status: http.StatusUnauthorized, attempts: 1},
		{status: http.StatusForbidden, attempts: 2},
		{status: http.StatusTooManyRequests, attempts: 2},
		{status: http.StatusBadGateway, attempts: 2},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			var requests int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&requests, 1)
				w.WriteHeader(tc.status)
			}))
			defer server.Close()

			checker := githubVersionChecker{APIURL: server.URL, Attempts: 2, InitialDelay: time.Millisecond}
			if _, err := checker.ListReleases(context.Background(), 0); err == nil || !strings.Contains(err.Error(), fmt.Sprint(tc.status)) {
				t.Errorf("unexpected error: %v", err)
			}
			if got := atomic.LoadInt32(&requests); got != tc.attempts {
				t.Errorf("requests = %d, want %d", got, tc.attempts)
			}
		})
	}
}

func TestCachingVersionCheckerListsAgainForAnOlderMinor(t *testing.T) {
	fake := &fakeVersionChecker{releases: []k3sRelease{{Tag: "v1.36.7+k3s1"}}}
	checker := newCachingVersionChecker(fake)
	for _, minMinor := range []uint64{34, 35, 33, 34} {
		if _, err := checker.ListReleases(context.Background(), minMinor); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	}
	if !equalStrings(fake.calls, []string{"releases", "releases"}) {
		t.Errorf("calls = %v, want a list for v1.34 and again for v1.33", fake.calls)
	}
}

func TestGithubVersionCheckerReleasePublished(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/k3s-io/k3s/releases/tags/v1.36.7+k3s1":
			fmt.Fprint(w, `{"tag_name":"v1.36.7+k3s1","published_at":"2026-11-10T12:00:00Z"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	checker := githubVersionChecker{APIURL: server.URL, Attempts: 1, InitialDelay: time.Millisecond}

	t.Run("parses published_at", func(t *testing.T) {
		published, err := checker.ReleasePublished(context.Background(), "v1.36.7+k3s1")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !published.Equal(time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)) {
			t.Errorf("published = %v", published)
		}
	})

	t.Run("404", func(t *testing.T) {
		_, err := checker.ReleasePublished(context.Background(), "v1.36.99+k3s1")
		if err == nil || !strings.Contains(err.Error(), "--skip-version-check") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		unreachable := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		unreachableURL := unreachable.URL
		unreachable.Close()

		checker := githubVersionChecker{APIURL: unreachableURL, Attempts: 1, InitialDelay: time.Millisecond}
		_, err := checker.ReleasePublished(context.Background(), "v1.36.7+k3s1")
		if err == nil || !strings.Contains(err.Error(), "Unable to read") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}
