package scheduler_k3s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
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

	// UpgradeImageExists returns an error when the rancher/k3s-upgrade image
	// tag for the version does not exist or cannot be checked
	UpgradeImageExists(ctx context.Context, version string) error

	// ListReleases returns the k3s releases published on GitHub, newest
	// first. Releases of minor versions older than minMinor may be left out.
	ListReleases(ctx context.Context, minMinor uint64) ([]k3sRelease, error)

	// ReleasePublished returns when the GitHub release of a k3s version was published
	ReleasePublished(ctx context.Context, version string) (time.Time, error)
}

// k3sRelease is a k3s release published on GitHub
type k3sRelease struct {
	// Tag is the release tag, such as v1.36.7+k3s1
	Tag string

	// Prerelease is whether the release is marked as a prerelease
	Prerelease bool

	// Published is when the release was published
	Published time.Time
}

// githubVersionChecker checks k3s versions against the k3s GitHub releases
type githubVersionChecker struct {
	// APIURL is the GitHub API url, defaulting to defaultGithubAPIURL
	APIURL string

	// Arch is the architecture whose release assets are checked, defaulting to the running architecture
	Arch string

	// Attempts is the number of attempts made for each check, defaulting to DefaultRetryAttempts
	Attempts int

	// Client is the http client used for each check, defaulting to a client with a 30 second timeout
	Client *http.Client

	// DownloadURL is the url release assets are downloaded from, defaulting to defaultK3sReleaseDownloadURL
	DownloadURL string

	// ImageRepository is the repository of the k3s-upgrade image, defaulting to defaultK3sUpgradeImageRepository
	ImageRepository string

	// InitialDelay is the delay before the first retry, defaulting to DefaultRetryInitialDelay
	InitialDelay time.Duration

	// PlainHTTP is whether the image registry is reached over plain http
	PlainHTTP bool

	// Token is the GitHub token sent with GitHub API requests, when set
	Token string
}

// defaultGithubAPIURL is the url of the GitHub API
const defaultGithubAPIURL = "https://api.github.com"

// defaultK3sUpgradeImageRepository is the repository of the image system-upgrade-controller runs k3s upgrades with
const defaultK3sUpgradeImageRepository = "docker.io/rancher/k3s-upgrade"

// newVersionChecker returns the versionChecker used by the plugin's commands,
// authenticating GitHub API requests with GITHUB_TOKEN when it is set
func newVersionChecker() versionChecker {
	return githubVersionChecker{Token: os.Getenv("GITHUB_TOKEN")}
}

// cachingVersionChecker wraps a versionChecker for a single run, keeping the
// k3s release list once it is fetched and every publish date already read, so
// that validating an upgrade again does not repeat GitHub API calls. A
// version's publish date is taken from the release list when the list was
// fetched, and is only read on its own when the list does not hold it.
type cachingVersionChecker struct {
	// checker is the wrapped versionChecker
	checker versionChecker

	// listed is whether the release list was fetched
	listed bool

	// listedMinMinor is the minimum minor version the release list was fetched for
	listedMinMinor uint64

	// published maps each k3s version to when its release was published
	published map[string]time.Time

	// releases is the release list, once fetched
	releases []k3sRelease
}

// newCachingVersionChecker returns a cachingVersionChecker wrapping checker
func newCachingVersionChecker(checker versionChecker) *cachingVersionChecker {
	return &cachingVersionChecker{
		checker:   checker,
		published: map[string]time.Time{},
	}
}

// K3sReleaseExists returns an error when the k3s release does not exist or
// cannot be checked
func (c *cachingVersionChecker) K3sReleaseExists(ctx context.Context, version string) error {
	return c.checker.K3sReleaseExists(ctx, version)
}

// UpgradeImageExists returns an error when the rancher/k3s-upgrade image tag
// for the version does not exist or cannot be checked
func (c *cachingVersionChecker) UpgradeImageExists(ctx context.Context, version string) error {
	return c.checker.UpgradeImageExists(ctx, version)
}

// ListReleases returns the k3s releases published on GitHub, fetching the
// list again only when an older minimum minor version is asked for than the
// list was fetched for, and records each release's publish date
func (c *cachingVersionChecker) ListReleases(ctx context.Context, minMinor uint64) ([]k3sRelease, error) {
	if c.listed && c.listedMinMinor <= minMinor {
		return c.releases, nil
	}

	releases, err := c.checker.ListReleases(ctx, minMinor)
	if err != nil {
		return nil, err
	}

	c.releases = releases
	c.listed = true
	c.listedMinMinor = minMinor
	for _, release := range releases {
		if release.Published.IsZero() {
			continue
		}
		if _, ok := c.published[release.Tag]; !ok {
			c.published[release.Tag] = release.Published
		}
	}
	return releases, nil
}

// ReleasePublished returns when the GitHub release of a k3s version was
// published, reading it only when neither the release list nor an earlier
// lookup holds it
func (c *cachingVersionChecker) ReleasePublished(ctx context.Context, version string) (time.Time, error) {
	if published, ok := c.published[version]; ok {
		return published, nil
	}

	published, err := c.checker.ReleasePublished(ctx, version)
	if err != nil {
		return time.Time{}, err
	}
	c.published[version] = published
	return published, nil
}

// httpClient returns the http client used for each check
func (c githubVersionChecker) httpClient() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// apiURL returns the GitHub API url without a trailing slash
func (c githubVersionChecker) apiURL() string {
	if c.APIURL == "" {
		return defaultGithubAPIURL
	}
	return strings.TrimSuffix(c.APIURL, "/")
}

// upgradeImageTag returns the rancher/k3s-upgrade image tag of a k3s version,
// which replaces the + of the version with a -
func upgradeImageTag(version string) string {
	return strings.ReplaceAll(version, "+", "-")
}

// UpgradeImageExists checks anonymously that the rancher/k3s-upgrade image tag
// system-upgrade-controller pulls for the version exists
func (c githubVersionChecker) UpgradeImageExists(ctx context.Context, version string) error {
	repositoryName := c.ImageRepository
	if repositoryName == "" {
		repositoryName = defaultK3sUpgradeImageRepository
	}

	repository, err := remote.NewRepository(repositoryName)
	if err != nil {
		return fmt.Errorf("Invalid image repository %s: %w", repositoryName, err)
	}
	repository.PlainHTTP = c.PlainHTTP
	repository.Client = &auth.Client{Client: c.httpClient()}

	tag := upgradeImageTag(version)
	reference := fmt.Sprintf("%s:%s", repositoryName, tag)
	notFound := false
	err = retryOperation(ctx, RetryInput{
		Description:  fmt.Sprintf("check image %s", reference),
		Attempts:     c.Attempts,
		InitialDelay: c.InitialDelay,
		Operation: func(ctx context.Context) error {
			_, err := repository.Resolve(ctx, tag)
			if errors.Is(err, errdef.ErrNotFound) {
				notFound = true
				return nil
			}
			return err
		},
	})
	if err != nil {
		return fmt.Errorf("Unable to check that k3s version %s exists as image %s, pass --skip-version-check to skip this check: %w", version, reference, err)
	}
	if notFound {
		return fmt.Errorf("k3s version %s does not exist (image %s was not found), pass --skip-version-check to skip this check", version, reference)
	}
	return nil
}

// githubRelease is the part of a GitHub release the version checker reads
type githubRelease struct {
	// TagName is the release tag
	TagName string `json:"tag_name"`

	// Prerelease is whether the release is marked as a prerelease
	Prerelease bool `json:"prerelease"`

	// PublishedAt is when the release was published
	PublishedAt time.Time `json:"published_at"`
}

// githubLinkNextPattern matches the next page url in a GitHub Link header
var githubLinkNextPattern = regexp.MustCompile(`<([^>]+)>;\s*rel="next"`)

// githubResponse is the part of a GitHub API response the version checker reads
type githubResponse struct {
	// Body is the response body of a successful response
	Body []byte

	// Next is the next page url from the Link header of a successful response
	Next string

	// StatusCode is the status code of a 404 or 422 response, and 0 otherwise
	StatusCode int
}

// isRetryableGithubStatus returns whether a failed GitHub API response may
// succeed when requested again. Rate limits, timeouts and server errors are
// retried; other client errors, such as the 422 GitHub returns for a page
// past the first 1000 results, are not.
func isRetryableGithubStatus(statusCode int) bool {
	switch statusCode {
	case http.StatusForbidden, http.StatusRequestTimeout, http.StatusTooManyRequests:
		return true
	}
	return statusCode >= 500
}

// githubGet requests a GitHub API url, retrying transient failures. A 404 or
// 422 response is returned with its status code instead of an error, and is
// not retried.
func (c githubVersionChecker) githubGet(ctx context.Context, description string, url string) (githubResponse, error) {
	client := c.httpClient()
	response := githubResponse{}
	permanentStatus := 0
	err := retryOperation(ctx, RetryInput{
		Description:  description,
		Attempts:     c.Attempts,
		InitialDelay: c.InitialDelay,
		Operation: func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return err
			}
			req.Header.Set("Accept", "application/vnd.github+json")
			if c.Token != "" {
				req.Header.Set("Authorization", "Bearer "+c.Token)
			}

			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()

			response = githubResponse{}
			permanentStatus = 0
			if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusUnprocessableEntity {
				response.StatusCode = resp.StatusCode
				return nil
			}
			if resp.StatusCode < 200 || resp.StatusCode >= 300 {
				if !isRetryableGithubStatus(resp.StatusCode) {
					permanentStatus = resp.StatusCode
					return nil
				}
				return fmt.Errorf("Invalid status code: %d", resp.StatusCode)
			}

			response.Body, err = io.ReadAll(resp.Body)
			if err != nil {
				return err
			}

			if matches := githubLinkNextPattern.FindStringSubmatch(resp.Header.Get("Link")); matches != nil {
				response.Next = matches[1]
			}
			return nil
		},
	})
	if err != nil {
		return githubResponse{}, err
	}
	if permanentStatus != 0 {
		return githubResponse{}, fmt.Errorf("Invalid status code: %d", permanentStatus)
	}
	return response, nil
}

// githubReleasesOlderThan returns whether every release in a page of the
// release list whose tag parses is of a minor version older than minMinor,
// and at least one tag parses
func githubReleasesOlderThan(page []githubRelease, minMinor uint64) bool {
	parsedAny := false
	for _, release := range page {
		parsed, err := parseK3sVersion(release.TagName)
		if err != nil {
			continue
		}
		parsedAny = true
		if parsed.Major() > 1 || (parsed.Major() == 1 && parsed.Minor() >= minMinor) {
			return false
		}
	}
	return parsedAny
}

// ListReleases returns the k3s releases published on GitHub, newest first,
// following the Link header from page to page. Paging stops after a page
// whose releases are all of minor versions older than minMinor, and at the
// 422 GitHub returns for a page past the first 1000 results.
func (c githubVersionChecker) ListReleases(ctx context.Context, minMinor uint64) ([]k3sRelease, error) {
	releases := []k3sRelease{}
	url := fmt.Sprintf("%s/repos/k3s-io/k3s/releases?per_page=100", c.apiURL())
	for pageNumber := 1; url != ""; pageNumber++ {
		response, err := c.githubGet(ctx, fmt.Sprintf("list k3s releases (page %d)", pageNumber), url)
		if err != nil {
			return nil, fmt.Errorf("Unable to list k3s releases, pass --skip-version-check to skip this check or set GITHUB_TOKEN when rate limited: %w", err)
		}
		if response.StatusCode == http.StatusUnprocessableEntity && pageNumber > 1 {
			break
		}
		if response.StatusCode != 0 {
			return nil, fmt.Errorf("Unable to list k3s releases: %s returned status code %d", url, response.StatusCode)
		}

		page := []githubRelease{}
		if err := json.Unmarshal(response.Body, &page); err != nil {
			return nil, fmt.Errorf("Unable to parse k3s releases: %w", err)
		}
		for _, release := range page {
			releases = append(releases, k3sRelease{
				Tag:        release.TagName,
				Prerelease: release.Prerelease,
				Published:  release.PublishedAt,
			})
		}
		if githubReleasesOlderThan(page, minMinor) {
			break
		}
		url = response.Next
	}
	return releases, nil
}

// ReleasePublished returns when the GitHub release of a k3s version was published
func (c githubVersionChecker) ReleasePublished(ctx context.Context, version string) (time.Time, error) {
	url := fmt.Sprintf("%s/repos/k3s-io/k3s/releases/tags/%s", c.apiURL(), neturl.PathEscape(version))
	response, err := c.githubGet(ctx, fmt.Sprintf("read k3s release %s", version), url)
	if err != nil {
		return time.Time{}, fmt.Errorf("Unable to read the k3s release %s, pass --skip-version-check to skip this check or set GITHUB_TOKEN when rate limited: %w", version, err)
	}
	if response.StatusCode == http.StatusNotFound {
		return time.Time{}, fmt.Errorf("k3s version %s has no GitHub release, pass --skip-version-check to skip this check", version)
	}
	if response.StatusCode != 0 {
		return time.Time{}, fmt.Errorf("Unable to read the k3s release %s: status code %d", version, response.StatusCode)
	}

	release := githubRelease{}
	if err := json.Unmarshal(response.Body, &release); err != nil {
		return time.Time{}, fmt.Errorf("Unable to parse the k3s release %s: %w", version, err)
	}
	if release.PublishedAt.IsZero() {
		return time.Time{}, fmt.Errorf("The k3s release %s has no publish date", version)
	}
	return release.PublishedAt, nil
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
