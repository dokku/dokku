package scheduler_k3s

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
)

// k3sVersionPattern matches a k3s release tag, such as v1.36.7+k3s1
var k3sVersionPattern = regexp.MustCompile(`^v1\.\d+\.\d+\+k3s\d+$`)

// k3sRevisionPattern matches the build metadata of a k3s release tag
var k3sRevisionPattern = regexp.MustCompile(`^k3s(\d+)$`)

// defaultK3sReleaseDownloadURL is the url k3s release assets are downloaded from
const defaultK3sReleaseDownloadURL = "https://github.com/k3s-io/k3s/releases/download"

// parseK3sVersion validates that a version is a k3s release tag, such as
// v1.36.7+k3s1, and returns it parsed as semver
func parseK3sVersion(version string) (*semver.Version, error) {
	if !k3sVersionPattern.MatchString(version) {
		return nil, fmt.Errorf("Invalid k3s version %q, expected a k3s release tag such as %s", version, DefaultK3sVersion)
	}

	parsed, err := semver.NewVersion(version)
	if err != nil {
		return nil, fmt.Errorf("Invalid k3s version %q: %w", version, err)
	}

	return parsed, nil
}

// k3sRevision returns the k3sN revision of a parsed version, treating a
// version without a k3sN revision as revision 0
func k3sRevision(version *semver.Version) int {
	matches := k3sRevisionPattern.FindStringSubmatch(version.Metadata())
	if matches == nil {
		return 0
	}

	revision, err := strconv.Atoi(matches[1])
	if err != nil {
		return 0
	}
	return revision
}

// compareK3sVersions compares two kubelet or k3s versions, returning -1, 0 or
// 1. Versions are compared as semver, and then by their k3sN revision, since
// semver ignores build metadata and would treat a +k3s2 respin as equal to
// +k3s1. A version without a k3sN revision counts as revision 0.
func compareK3sVersions(a string, b string) (int, error) {
	versionA, err := semver.NewVersion(a)
	if err != nil {
		return 0, fmt.Errorf("Invalid version %q: %w", a, err)
	}

	versionB, err := semver.NewVersion(b)
	if err != nil {
		return 0, fmt.Errorf("Invalid version %q: %w", b, err)
	}

	if result := versionA.Compare(versionB); result != 0 {
		return result, nil
	}

	revisionA := k3sRevision(versionA)
	revisionB := k3sRevision(versionB)
	switch {
	case revisionA < revisionB:
		return -1, nil
	case revisionA > revisionB:
		return 1, nil
	}
	return 0, nil
}

// versionChecker checks that k3s versions exist before they are installed
type versionChecker interface {
	// K3sReleaseExists returns an error when the k3s release does not exist
	// or cannot be checked
	K3sReleaseExists(ctx context.Context, version string) error
}

// githubVersionChecker checks k3s versions against the k3s GitHub releases
type githubVersionChecker struct {
	// Arch is the architecture whose release assets are checked, defaulting to the running architecture
	Arch string

	// Attempts is the number of attempts made for each check, defaulting to DefaultRetryAttempts
	Attempts int

	// Client is the http client used for each check, defaulting to a client with a 30 second timeout
	Client *http.Client

	// DownloadURL is the url release assets are downloaded from, defaulting to defaultK3sReleaseDownloadURL
	DownloadURL string

	// InitialDelay is the delay before the first retry, defaulting to DefaultRetryInitialDelay
	InitialDelay time.Duration
}

// newVersionChecker returns the versionChecker used by the plugin's commands
func newVersionChecker() versionChecker {
	return githubVersionChecker{}
}

// k3sReleaseArch maps a Go architecture to the one used in k3s release asset names
func k3sReleaseArch(goarch string) string {
	if strings.HasPrefix(goarch, "arm") && goarch != "arm64" {
		return "arm"
	}
	return goarch
}

// K3sReleaseExists checks that the release's sha256sum file, the first file
// the k3s installer downloads, exists for the running architecture
func (c githubVersionChecker) K3sReleaseExists(ctx context.Context, version string) error {
	arch := c.Arch
	if arch == "" {
		arch = k3sReleaseArch(runtime.GOARCH)
	}

	downloadURL := c.DownloadURL
	if downloadURL == "" {
		downloadURL = defaultK3sReleaseDownloadURL
	}

	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}

	assetURL := fmt.Sprintf("%s/%s/sha256sum-%s.txt", strings.TrimSuffix(downloadURL, "/"), version, arch)
	notFound := false
	err := retryOperation(ctx, RetryInput{
		Description:  fmt.Sprintf("check k3s release %s", version),
		Attempts:     c.Attempts,
		InitialDelay: c.InitialDelay,
		Operation: func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodHead, assetURL, nil)
			if err != nil {
				return err
			}

			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			resp.Body.Close()

			switch {
			case resp.StatusCode == http.StatusNotFound:
				notFound = true
				return nil
			case resp.StatusCode >= 200 && resp.StatusCode < 300:
				return nil
			}
			return fmt.Errorf("Invalid status code: %d", resp.StatusCode)
		},
	})
	if err != nil {
		return fmt.Errorf("Unable to check that k3s version %s exists at %s, pass --skip-version-check to skip this check: %w", version, assetURL, err)
	}
	if notFound {
		return fmt.Errorf("k3s version %s does not exist (%s was not found), pass --skip-version-check to skip this check", version, assetURL)
	}

	return nil
}

// validateK3sVersion checks that a version is a k3s release tag and, unless
// skipCheck is set, that the release exists
func validateK3sVersion(ctx context.Context, checker versionChecker, version string, skipCheck bool) error {
	if _, err := parseK3sVersion(version); err != nil {
		return err
	}

	if skipCheck {
		return nil
	}

	return checker.K3sReleaseExists(ctx, version)
}
