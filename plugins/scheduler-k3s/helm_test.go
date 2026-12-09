package scheduler_k3s

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/helmpath"
	kubefake "helm.sh/helm/v3/pkg/kube/fake"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/repo"
	"helm.sh/helm/v3/pkg/storage"
	"helm.sh/helm/v3/pkg/storage/driver"
)

func TestApplyChartPathOptions(t *testing.T) {
	cases := []struct {
		name        string
		options     action.ChartPathOptions
		input       ChartInput
		wantRepoURL string
		wantVersion string
	}{
		{
			name:        "pins both the repository and the version",
			input:       ChartInput{RepoURL: "https://helm.traefik.io/traefik", Version: "26.0.0"},
			wantRepoURL: "https://helm.traefik.io/traefik",
			wantVersion: "26.0.0",
		},
		{
			name:        "an empty version leaves the field unset",
			input:       ChartInput{RepoURL: "https://helm.traefik.io/traefik"},
			wantRepoURL: "https://helm.traefik.io/traefik",
			wantVersion: "",
		},
		{
			name:        "an empty repository leaves the field unset",
			input:       ChartInput{Version: "26.0.0"},
			wantRepoURL: "",
			wantVersion: "26.0.0",
		},
		{
			name:        "an empty input leaves both fields unset",
			input:       ChartInput{},
			wantRepoURL: "",
			wantVersion: "",
		},
		{
			name:        "existing values are preserved when the input is empty",
			options:     action.ChartPathOptions{RepoURL: "https://charts.jetstack.io", Version: "v1.13.3"},
			input:       ChartInput{},
			wantRepoURL: "https://charts.jetstack.io",
			wantVersion: "v1.13.3",
		},
		{
			name:        "existing values are overridden by the input",
			options:     action.ChartPathOptions{RepoURL: "https://charts.jetstack.io", Version: "v1.13.3"},
			input:       ChartInput{RepoURL: "https://helm.traefik.io/traefik", Version: "26.0.0"},
			wantRepoURL: "https://helm.traefik.io/traefik",
			wantVersion: "26.0.0",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			options := tc.options
			applyChartPathOptions(&options, tc.input)

			if options.RepoURL != tc.wantRepoURL {
				t.Errorf("RepoURL = %q, want %q", options.RepoURL, tc.wantRepoURL)
			}
			if options.Version != tc.wantVersion {
				t.Errorf("Version = %q, want %q", options.Version, tc.wantVersion)
			}
		})
	}
}

func makeRevisions(revisions ...int) []Release {
	out := make([]Release, 0, len(revisions))
	for _, revision := range revisions {
		out = append(out, Release{Name: "traefik", Revision: revision})
	}
	return out
}

func revisionNumbers(releases []Release) []int {
	out := make([]int, 0, len(releases))
	for _, release := range releases {
		out = append(out, release.Revision)
	}
	return out
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestSelectRevisions(t *testing.T) {
	cases := []struct {
		name     string
		releases []Release
		max      int
		want     []int
	}{
		{
			name:     "sorts an unordered ledger ascending",
			releases: makeRevisions(3, 1, 2),
			max:      0,
			want:     []int{1, 2, 3},
		},
		{
			name:     "a max of one keeps the newest revision",
			releases: makeRevisions(3, 1, 2),
			max:      1,
			want:     []int{3},
		},
		{
			name:     "a max below the ledger size keeps the newest revisions",
			releases: makeRevisions(4, 1, 3, 2),
			max:      2,
			want:     []int{3, 4},
		},
		{
			name:     "a max above the ledger size keeps everything",
			releases: makeRevisions(2, 1),
			max:      10,
			want:     []int{1, 2},
		},
		{
			name:     "an empty ledger stays empty",
			releases: []Release{},
			max:      1,
			want:     []int{},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := revisionNumbers(selectRevisions(tc.releases, tc.max))
			if !equalInts(got, tc.want) {
				t.Errorf("selectRevisions() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNewHelmSettings(t *testing.T) {
	sentinel := map[string]string{
		helmpath.CacheHomeEnvVar:  "/sentinel/cache",
		helmpath.ConfigHomeEnvVar: "/sentinel/config",
		helmpath.DataHomeEnvVar:   "/sentinel/data",
	}
	for envVar, value := range sentinel {
		t.Setenv(envVar, value)
	}

	settings, scratch, cleanup, err := newHelmSettings()
	if err != nil {
		t.Fatalf("newHelmSettings() returned an error: %v", err)
	}

	directory := os.Getenv(helmpath.CacheHomeEnvVar)
	if directory == sentinel[helmpath.CacheHomeEnvVar] {
		t.Fatalf("%s was not overridden", helmpath.CacheHomeEnvVar)
	}
	if filepath.Dir(directory) != scratch {
		t.Fatalf("%s = %q, want a path under the returned directory %q", helmpath.CacheHomeEnvVar, directory, scratch)
	}

	if _, err := os.Stat(scratch); err != nil {
		t.Fatalf("scratch directory %q is not usable: %v", scratch, err)
	}

	for envVar, subdirectory := range helmHomeEnvVars {
		want := filepath.Join(scratch, subdirectory)
		if got := os.Getenv(envVar); got != want {
			t.Errorf("%s = %q, want %q", envVar, got, want)
		}
	}

	paths := map[string]string{
		"RepositoryConfig": settings.RepositoryConfig,
		"RepositoryCache":  settings.RepositoryCache,
		"RegistryConfig":   settings.RegistryConfig,
	}
	for name, path := range paths {
		if !strings.HasPrefix(path, scratch+string(os.PathSeparator)) {
			t.Errorf("%s = %q, want a path under %q", name, path, scratch)
		}
	}

	cleanup()

	if _, err := os.Stat(scratch); !os.IsNotExist(err) {
		t.Errorf("scratch directory %q still exists after cleanup", scratch)
	}

	for envVar, want := range sentinel {
		if got := os.Getenv(envVar); got != want {
			t.Errorf("%s = %q after cleanup, want the prior value %q", envVar, got, want)
		}
	}
}

func TestNewHelmSettingsUnsetsVariablesThatWereNotSet(t *testing.T) {
	for envVar := range helmHomeEnvVars {
		t.Setenv(envVar, "")
		os.Unsetenv(envVar) // nolint: errcheck
	}

	_, _, cleanup, err := newHelmSettings()
	if err != nil {
		t.Fatalf("newHelmSettings() returned an error: %v", err)
	}
	cleanup()

	for envVar := range helmHomeEnvVars {
		if value, ok := os.LookupEnv(envVar); ok {
			t.Errorf("%s = %q after cleanup, want it to be unset", envVar, value)
		}
	}
}

// newChartRepositoryServer serves a chart repository containing a single
// chart, failing the first failures requests for the chart archive
func newChartRepositoryServer(t *testing.T, failures int32) (*httptest.Server, *int32) {
	t.Helper()

	directory := t.TempDir()
	_, err := chartutil.Save(&chart.Chart{
		Metadata: &chart.Metadata{
			APIVersion: chart.APIVersionV2,
			Name:       "retry-test",
			Version:    "0.1.0",
		},
	}, directory)
	if err != nil {
		t.Fatalf("unable to package chart: %v", err)
	}

	var archiveRequests int32
	server := httptest.NewUnstartedServer(nil)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".tgz") && atomic.AddInt32(&archiveRequests, 1) <= failures {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		http.FileServer(http.Dir(directory)).ServeHTTP(w, r)
	})
	server.Start()
	t.Cleanup(server.Close)

	index, err := repo.IndexDirectory(directory, server.URL)
	if err != nil {
		t.Fatalf("unable to index chart repository: %v", err)
	}
	if err := index.WriteFile(filepath.Join(directory, "index.yaml"), 0644); err != nil {
		t.Fatalf("unable to write chart repository index: %v", err)
	}

	return server, &archiveRequests
}

func TestLocateChart(t *testing.T) {
	useFastRetries(t)

	cases := []struct {
		name         string
		failures     int32
		wantErr      bool
		wantRequests int32
	}{
		{
			name:         "downloads the chart on the first attempt",
			failures:     0,
			wantErr:      false,
			wantRequests: 1,
		},
		{
			name:         "retries a transient chart download error",
			failures:     1,
			wantErr:      false,
			wantRequests: 2,
		},
		{
			name:         "fails once every attempt is used",
			failures:     DefaultRetryAttempts,
			wantErr:      true,
			wantRequests: DefaultRetryAttempts,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server, archiveRequests := newChartRepositoryServer(t, tc.failures)

			settings, directory, cleanup, err := newHelmSettings()
			if err != nil {
				t.Fatalf("newHelmSettings returned an error: %v", err)
			}
			defer cleanup()

			options := action.ChartPathOptions{RepoURL: server.URL, Version: "0.1.0"}
			location, err := locateChart(context.Background(), &options, "retry-test", settings, directory)

			if got := atomic.LoadInt32(archiveRequests); got != tc.wantRequests {
				t.Errorf("archive requests = %d, want %d", got, tc.wantRequests)
			}

			if tc.wantErr {
				if err == nil {
					t.Fatal("err = nil, want an error")
				}
				return
			}

			if err != nil {
				t.Fatalf("err = %v, want nil", err)
			}
			if _, err := os.Stat(location); err != nil {
				t.Errorf("located chart %q does not exist: %v", location, err)
			}
		})
	}
}

func TestLocateChartDoesNotRetryLocalCharts(t *testing.T) {
	previous := DefaultRetryInitialDelay
	DefaultRetryInitialDelay = time.Hour
	t.Cleanup(func() {
		DefaultRetryInitialDelay = previous
	})

	settings, directory, cleanup, err := newHelmSettings()
	if err != nil {
		t.Fatalf("newHelmSettings returned an error: %v", err)
	}
	defer cleanup()

	options := action.ChartPathOptions{}
	_, err = locateChart(context.Background(), &options, filepath.Join(t.TempDir(), "missing-chart"), settings, directory)
	if err == nil {
		t.Fatal("err = nil, want an error for a missing local chart")
	}
}

func TestLocateChartIgnoresWorkingDirectoryNamedLikeChart(t *testing.T) {
	useFastRetries(t)
	server, _ := newChartRepositoryServer(t, 0)

	workingDirectory := t.TempDir()
	if err := os.Mkdir(filepath.Join(workingDirectory, "retry-test"), 0o755); err != nil {
		t.Fatalf("unable to create a directory named like the chart: %v", err)
	}
	t.Chdir(workingDirectory)

	settings, directory, cleanup, err := newHelmSettings()
	if err != nil {
		t.Fatalf("newHelmSettings returned an error: %v", err)
	}
	defer cleanup()

	options := action.ChartPathOptions{RepoURL: server.URL, Version: "0.1.0"}
	location, err := locateChart(context.Background(), &options, "retry-test", settings, directory)
	if err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
	if strings.HasPrefix(location, workingDirectory) {
		t.Errorf("located chart %q is the working directory's, want the repository's", location)
	}

	current, err := os.Getwd()
	if err != nil {
		t.Fatalf("unable to read the working directory: %v", err)
	}
	if resolved, _ := filepath.EvalSymlinks(current); resolved != mustEvalSymlinks(t, workingDirectory) {
		t.Errorf("working directory = %q after locateChart, want %q", current, workingDirectory)
	}
}

func TestHelmChartsLocateFromUnreadableWorkingDirectory(t *testing.T) {
	useFastRetries(t)
	server, _ := newChartRepositoryServer(t, 0)

	workingDirectory := filepath.Join(t.TempDir(), "unreadable")
	if err := os.Mkdir(workingDirectory, 0o755); err != nil {
		t.Fatalf("unable to create the working directory: %v", err)
	}
	t.Chdir(workingDirectory)
	if err := os.Remove(workingDirectory); err != nil {
		t.Fatalf("unable to remove the working directory: %v", err)
	}
	if _, err := os.Getwd(); err == nil {
		t.Skip("the working directory is still readable after removing it")
	}

	settings, directory, cleanup, err := newHelmSettings()
	if err != nil {
		t.Fatalf("newHelmSettings returned an error: %v", err)
	}
	defer cleanup()

	options := action.ChartPathOptions{RepoURL: server.URL, Version: "0.1.0"}
	location, err := locateChart(context.Background(), &options, "retry-test", settings, directory)
	if err != nil {
		t.Fatalf("locateChart returned an error: %v", err)
	}
	if _, err := os.Stat(location); err != nil {
		t.Errorf("located chart %q does not exist: %v", location, err)
	}

	current, err := os.Getwd()
	if err != nil {
		t.Fatalf("unable to read the working directory after locateChart: %v", err)
	}
	if resolved, _ := filepath.EvalSymlinks(current); resolved == mustEvalSymlinks(t, directory) {
		t.Errorf("working directory = %q after locateChart, want a directory outside the scratch directory", current)
	}
}

// mustEvalSymlinks resolves symlinks in a path, failing the test on error
func mustEvalSymlinks(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("unable to resolve %q: %v", path, err)
	}
	return resolved
}

func TestReleaseStateFromRevisions(t *testing.T) {
	revision := func(number int, version string, status release.Status) Release {
		return Release{Name: "example", Namespace: "example", Revision: number, Status: status, Version: version}
	}

	cases := []struct {
		name         string
		revisions    []Release
		wantDeployed string
		wantLatest   string
		wantFailed   bool
		wantPending  bool
	}{
		{name: "no release"},
		{
			name:         "newest revision deployed",
			revisions:    []Release{revision(1, "1.0.0", release.StatusSuperseded), revision(2, "1.1.0", release.StatusDeployed)},
			wantDeployed: "1.1.0",
			wantLatest:   "1.1.0",
		},
		{
			name:         "failed upgrade keeps the previous deployed revision",
			revisions:    []Release{revision(1, "1.0.0", release.StatusDeployed), revision(2, "1.1.0", release.StatusFailed)},
			wantDeployed: "1.0.0",
			wantLatest:   "1.1.0",
			wantFailed:   true,
		},
		{
			name:        "failed install has no deployed revision",
			revisions:   []Release{revision(1, "1.0.0", release.StatusFailed)},
			wantLatest:  "1.0.0",
			wantFailed:  true,
			wantPending: false,
		},
		{
			name:         "failed rollback falls back to the newest superseded revision",
			revisions:    []Release{revision(1, "1.0.0", release.StatusSuperseded), revision(2, "1.1.0", release.StatusFailed), revision(3, "1.0.0", release.StatusFailed)},
			wantDeployed: "1.0.0",
			wantLatest:   "1.0.0",
			wantFailed:   true,
		},
		{
			name:        "superseded revisions under a pending revision are not deployed",
			revisions:   []Release{revision(1, "1.0.0", release.StatusSuperseded), revision(2, "1.1.0", release.StatusPendingRollback)},
			wantLatest:  "1.1.0",
			wantPending: true,
		},
		{
			name:        "interrupted uninstall is pending without a deployed revision",
			revisions:   []Release{revision(1, "1.0.0", release.StatusSuperseded), revision(2, "1.1.0", release.StatusUninstalling)},
			wantLatest:  "1.1.0",
			wantPending: true,
		},
		{
			name:         "interrupted upgrade is pending",
			revisions:    []Release{revision(1, "1.0.0", release.StatusDeployed), revision(2, "1.1.0", release.StatusPendingUpgrade)},
			wantDeployed: "1.0.0",
			wantLatest:   "1.1.0",
			wantPending:  true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := releaseStateFromRevisions(tc.revisions)
			if state.Deployed.Version != tc.wantDeployed {
				t.Errorf("Deployed.Version = %q, want %q", state.Deployed.Version, tc.wantDeployed)
			}
			if (state.Deployed.Name != "") != (tc.wantDeployed != "") {
				t.Errorf("Deployed.Name = %q, want it set: %t", state.Deployed.Name, tc.wantDeployed != "")
			}
			if state.Latest.Version != tc.wantLatest {
				t.Errorf("Latest.Version = %q, want %q", state.Latest.Version, tc.wantLatest)
			}
			if state.LatestFailed() != tc.wantFailed {
				t.Errorf("LatestFailed() = %t, want %t", state.LatestFailed(), tc.wantFailed)
			}
			if state.LatestPending() != tc.wantPending {
				t.Errorf("LatestPending() = %t, want %t", state.LatestPending(), tc.wantPending)
			}
		})
	}
}

func TestPendingReleaseHint(t *testing.T) {
	cases := []struct {
		status release.Status
		want   string
	}{
		{status: release.StatusPendingUpgrade, want: "helm -n traefik rollback traefik"},
		{status: release.StatusPendingRollback, want: "helm -n traefik rollback traefik"},
		{status: release.StatusPendingInstall, want: "helm -n traefik uninstall traefik"},
		{status: release.StatusUninstalling, want: "helm -n traefik uninstall traefik"},
	}

	for _, tc := range cases {
		hint := pendingReleaseHint(Release{Name: "traefik", Namespace: "traefik", Status: tc.status})
		if !strings.Contains(hint, tc.want) {
			t.Errorf("pendingReleaseHint(%s) = %q, want it to contain %q", tc.status, hint, tc.want)
		}
		if !strings.Contains(hint, string(tc.status)) {
			t.Errorf("pendingReleaseHint(%s) = %q, want it to name the status", tc.status, hint)
		}
	}
}

func TestInstallChartUsesLoadedChart(t *testing.T) {
	configuration := &action.Configuration{
		Releases:     storage.Init(driver.NewMemory()),
		KubeClient:   &kubefake.PrintingKubeClient{Out: io.Discard},
		Capabilities: chartutil.DefaultCapabilities,
		Log:          func(string, ...interface{}) {},
	}
	agent := &HelmAgent{Configuration: configuration, Namespace: "default"}

	loaded := &chart.Chart{
		Metadata: &chart.Metadata{
			APIVersion: chart.APIVersionV2,
			Name:       "cached",
			Version:    "1.2.3",
		},
	}

	input := ChartInput{
		Chart:       loaded,
		ChartPath:   "cached",
		Namespace:   "default",
		ReleaseName: "cached",
		RepoURL:     "http://127.0.0.1:1/unreachable",
		Version:     "1.2.3",
	}

	if err := agent.InstallOrUpgradeChart(context.Background(), input); err != nil {
		t.Fatalf("install with a loaded chart looked up the repository: %v", err)
	}
	if err := agent.InstallOrUpgradeChart(context.Background(), input); err != nil {
		t.Fatalf("upgrade with a loaded chart looked up the repository: %v", err)
	}

	state, err := agent.ReleaseState("cached")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if state.Deployed.Version != "1.2.3" || state.Deployed.Revision != 2 {
		t.Errorf("deployed = %+v, want 1.2.3 at revision 2", state.Deployed)
	}
}

// memoryHelmAgent returns a helm agent backed by in-memory release storage
// holding the given releases
func memoryHelmAgent(t *testing.T, releases ...*release.Release) *HelmAgent {
	t.Helper()
	configuration := &action.Configuration{
		Releases:     storage.Init(driver.NewMemory()),
		KubeClient:   &kubefake.PrintingKubeClient{Out: io.Discard},
		Capabilities: chartutil.DefaultCapabilities,
		Log:          func(string, ...interface{}) {},
	}
	for _, r := range releases {
		if err := configuration.Releases.Create(r); err != nil {
			t.Fatalf("unable to store release %s: %v", r.Name, err)
		}
	}
	return &HelmAgent{Configuration: configuration, Namespace: "default"}
}

// storedRelease returns a release revision for memoryHelmAgent
func storedRelease(name string, namespace string, revision int, status release.Status) *release.Release {
	return &release.Release{
		Name:      name,
		Namespace: namespace,
		Version:   revision,
		Info:      &release.Info{Status: status},
		Chart: &chart.Chart{Metadata: &chart.Metadata{
			APIVersion: chart.APIVersionV2,
			Name:       name,
			Version:    "0.0.1",
		}},
	}
}

func TestInstallOrUpgradeChartUnlessPending(t *testing.T) {
	loaded := &chart.Chart{
		Metadata: &chart.Metadata{
			APIVersion: chart.APIVersionV2,
			Name:       "storage",
			Version:    "0.0.1",
		},
	}
	input := ChartInput{Chart: loaded, ChartPath: "storage", Namespace: "default", ReleaseName: "storage-data"}

	cases := []struct {
		name         string
		status       release.Status
		wantErr      string
		wantRevision int
	}{
		{name: "a pending upgrade is refused with the rollback command", status: release.StatusPendingUpgrade, wantErr: "helm -n default rollback storage-data", wantRevision: 1},
		{name: "a pending install is refused with the uninstall command", status: release.StatusPendingInstall, wantErr: "helm -n default uninstall storage-data", wantRevision: 1},
		{name: "a deployed release is upgraded", status: release.StatusDeployed, wantRevision: 2},
		{name: "a missing release is installed", wantRevision: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agent := memoryHelmAgent(t)
			if tc.status != "" {
				agent = memoryHelmAgent(t, storedRelease("storage-data", "default", 1, tc.status))
			}

			err := installOrUpgradeChartUnlessPending(context.Background(), agent, input)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
			}

			state, err := agent.ReleaseState("storage-data")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if state.Latest.Revision != tc.wantRevision {
				t.Errorf("latest revision = %d, want %d", state.Latest.Revision, tc.wantRevision)
			}
		})
	}
}

func TestRerunPendingReleaseError(t *testing.T) {
	agent := memoryHelmAgent(t, storedRelease("dokku-node-sysctls-global", NodeSysctlsNamespace, 1, release.StatusPendingUpgrade))
	err := installOrUpgradeChartUnlessPending(context.Background(), agent, ChartInput{ReleaseName: "dokku-node-sysctls-global", Namespace: NodeSysctlsNamespace})
	if err == nil {
		t.Fatal("expected the pending release to be refused")
	}

	wrapped := fmt.Errorf("error installing node sysctls chart: %w", err)
	got := rerunPendingReleaseError(wrapped, "scheduler-k3s:upgrade").Error()
	if !strings.HasSuffix(got, "rollback dokku-node-sysctls-global' and re-run 'dokku scheduler-k3s:upgrade'") {
		t.Errorf("error = %q, want it to end telling the operator to re-run scheduler-k3s:upgrade", got)
	}
	if strings.Contains(got, "try again") {
		t.Errorf("error = %q, want no 'try again'", got)
	}

	other := errors.New("unreachable")
	if got := rerunPendingReleaseError(other, "scheduler-k3s:upgrade"); got != other {
		t.Errorf("rerunPendingReleaseError changed an unrelated error to %v", got)
	}
}

func TestListRevisionsWithoutChartMetadata(t *testing.T) {
	noChart := storedRelease("storage-data", "default", 1, release.StatusSuperseded)
	noChart.Chart = nil
	noMetadata := storedRelease("storage-data", "default", 2, release.StatusDeployed)
	noMetadata.Chart = &chart.Chart{}
	agent := memoryHelmAgent(t, noChart, noMetadata)

	revisions, err := agent.ListRevisions(ListRevisionsInput{ReleaseName: "storage-data"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(revisions) != 2 {
		t.Fatalf("revisions = %+v, want 2", revisions)
	}
	for _, revision := range revisions {
		if revision.Version != "" || revision.AppVersion != "MISSING" {
			t.Errorf("revision %d = %+v, want an empty version and a MISSING app version", revision.Revision, revision)
		}
	}

	state, err := agent.ReleaseState("storage-data")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if state.Deployed.Revision != 2 {
		t.Errorf("deployed = %+v, want revision 2", state.Deployed)
	}
}
