package scheduler_k3s

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/dokku/dokku/plugins/common"
	"github.com/fluxcd/pkg/kustomize/filesys"
	"helm.sh/helm/v3/pkg/action"
	"helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/cli"
	"helm.sh/helm/v3/pkg/helmpath"
	"helm.sh/helm/v3/pkg/kube"
	"helm.sh/helm/v3/pkg/postrender"
	"helm.sh/helm/v3/pkg/registry"
	"helm.sh/helm/v3/pkg/release"
	"helm.sh/helm/v3/pkg/storage/driver"
	"k8s.io/apimachinery/pkg/api/meta"
	"sigs.k8s.io/kustomize/api/konfig"
)

var DevNullPrinter = func(format string, v ...interface{}) {}

var DeployLogPrinter = func(format string, v ...interface{}) {
	message := strings.TrimSpace(fmt.Sprintf(format, v...))
	if message == "" {
		return
	}
	r := []rune(message)
	r[0] = unicode.ToUpper(r[0])
	s := string(r)

	if strings.HasPrefix(s, "Beginning wait") {
		common.LogExclaim(s)
	} else if strings.HasPrefix(s, "Warning:") {
		common.LogExclaim(s)
	} else {
		common.LogVerboseQuiet(s)
	}
}

// ChartInput is the input for the InstallOrUpgradeChart function
type ChartInput struct {
	// Chart is an already loaded chart to install or upgrade, used instead of
	// locating and loading the chart from ChartPath when set
	Chart *chart.Chart

	// ChartPath is the path to the chart to install or upgrade
	ChartPath string

	// KustomizeRootPath is the path to the kustomize root path to use
	KustomizeRootPath string

	// Namespace is the namespace to install or upgrade the chart in
	Namespace string

	// ReleaseName is the name of the release to install or upgrade
	ReleaseName string

	// RepoURL is the URL of the chart repository to install or upgrade the chart from
	RepoURL string

	// RollbackOnFailure is whether to rollback on failure
	RollbackOnFailure bool

	// Timeout is the timeout for the install or upgrade
	Timeout time.Duration

	// Wait is whether to wait for the install or upgrade to complete
	Wait bool

	// Version is the version of the chart to install or upgrade
	Version string

	// Values is the values to pass to the chart
	Values map[string]interface{}
}

type Release struct {
	AppVersion string

	// Deployed marks a release that chart path planning carries forward as
	// deployed at Version, without a real revision behind it
	Deployed bool

	Name      string
	Namespace string
	Revision  int
	Status    release.Status

	// Values are the values the revision was installed with
	Values map[string]interface{}

	Version string
}

// applyChartPathOptions pins the repository and the version from input onto the
// chart path options used to locate a chart. Both the install and the upgrade
// path must do this, otherwise helm resolves the newest chart published to the
// repository instead of the version dokku pins.
func applyChartPathOptions(options *action.ChartPathOptions, input ChartInput) {
	if input.RepoURL != "" {
		options.RepoURL = input.RepoURL
	}
	if input.Version != "" {
		options.Version = input.Version
	}
}

// locateChart returns the local path of a chart, downloading it first when the
// chart options point at a remote repository. Downloads from a remote
// repository are retried, as chart archives are often served from release
// hosts that return transient errors. helm looks for a bare chart name in the
// working directory before using the repository, so a remote chart is located
// from within directory, the helm scratch directory, and the previous working
// directory is restored afterwards. The working directory may not be readable
// by the dokku user, so failing to read or restore it does not fail the call.
func locateChart(ctx context.Context, options *action.ChartPathOptions, chartPath string, settings *cli.EnvSettings, directory string) (string, error) {
	if options.RepoURL == "" && !registry.IsOCI(chartPath) {
		return options.LocateChart(chartPath, settings)
	}

	previous, _ := os.Getwd()
	if err := os.Chdir(directory); err != nil {
		return "", fmt.Errorf("Error changing to the helm scratch directory: %w", err)
	}
	defer restoreWorkingDirectory(previous, filepath.Dir(directory))

	var location string
	err := retryOperation(ctx, RetryInput{
		Description: fmt.Sprintf("locate chart %s", chartPath),
		Operation: func(ctx context.Context) error {
			var err error
			location, err = options.LocateChart(chartPath, settings)
			return err
		},
	})

	return location, err
}

// restoreWorkingDirectory changes back to previous, or to fallback and then to
// the root directory when previous is empty or can no longer be entered, so
// the process never stays inside a scratch directory that is about to be
// removed.
func restoreWorkingDirectory(previous string, fallback string) {
	for _, candidate := range []string{previous, fallback, "/"} {
		if candidate == "" {
			continue
		}
		if err := os.Chdir(candidate); err == nil {
			return
		}
	}
}

// requestedChart returns input.Chart when it is set, and otherwise locates and
// loads the chart named by input
func requestedChart(ctx context.Context, options *action.ChartPathOptions, input ChartInput) (*chart.Chart, error) {
	if input.Chart != nil {
		return input.Chart, nil
	}
	if registry.IsOCI(input.RepoURL) {
		return loadRemoteChart(ctx, input)
	}

	settings, directory, cleanup, err := newHelmSettings()
	if err != nil {
		return nil, err
	}
	defer cleanup()

	location, err := locateChart(ctx, options, input.ChartPath, settings, directory)
	if err != nil {
		return nil, fmt.Errorf("Error locating chart: %w", err)
	}

	loaded, err := loader.Load(location)
	if err != nil {
		return nil, fmt.Errorf("Error loading chart: %w", err)
	}

	return loaded, nil
}

// ociChartReference returns the reference of a chart held under an oci://
// repository url, as helm takes it in place of a repository and a chart name
func ociChartReference(repoURL string, chartPath string) string {
	return strings.TrimSuffix(repoURL, "/") + "/" + chartPath
}

// loadRemoteChart downloads the chart named by input at input.Version and
// loads it without installing it, so that its metadata and CRDs can be read
func loadRemoteChart(ctx context.Context, input ChartInput) (*chart.Chart, error) {
	if input.ChartPath == "" {
		return nil, fmt.Errorf("Chart path is required")
	}

	settings, directory, cleanup, err := newHelmSettings()
	if err != nil {
		return nil, err
	}
	defer cleanup()

	client := action.NewInstall(new(action.Configuration))
	chartPath := input.ChartPath
	if registry.IsOCI(input.RepoURL) {
		registryClient, err := registry.NewClient(registry.ClientOptCredentialsFile(settings.RegistryConfig))
		if err != nil {
			return nil, fmt.Errorf("Error creating registry client: %w", err)
		}
		client.SetRegistryClient(registryClient)

		chartPath = ociChartReference(input.RepoURL, input.ChartPath)
		input.RepoURL = ""
	}
	applyChartPathOptions(&client.ChartPathOptions, input)

	location, err := locateChart(ctx, &client.ChartPathOptions, chartPath, settings, directory)
	if err != nil {
		return nil, fmt.Errorf("Error locating chart: %w", err)
	}

	loaded, err := loader.Load(location)
	if err != nil {
		return nil, fmt.Errorf("Error loading chart: %w", err)
	}

	return loaded, nil
}

// helmHomeEnvVars are the environment variables helm resolves its cache, config
// and data homes from, mapped to the scratch subdirectory each one gets.
var helmHomeEnvVars = map[string]string{
	helmpath.CacheHomeEnvVar:  "cache",
	helmpath.ConfigHomeEnvVar: "config",
	helmpath.DataHomeEnvVar:   "data",
}

// newHelmSettings returns helm settings backed by a private scratch directory,
// the directory itself, and a function that restores the environment and
// removes the scratch directory. It never reads the working directory, which
// the dokku user may not be able to read after dokku drops privileges.
//
// helm otherwise resolves its cache, config and data homes from $HOME. Dokku
// runs scheduler-k3s:initialize as root and every other subcommand as the dokku
// user, so $HOME is not always readable by the user a command ends up as, and
// helm treats a repositories file it cannot read as a fatal error rather than
// an absent one. Nothing dokku keeps there needs to outlive a command: every
// chart carries its own repository url, and helm re-fetches both the repository
// index and the chart archive on every call.
func newHelmSettings() (*cli.EnvSettings, string, func(), error) {
	directory, err := os.MkdirTemp("", "dokku-helm-")
	if err != nil {
		return nil, "", nil, fmt.Errorf("Error creating helm scratch directory: %w", err)
	}

	restore := map[string]*string{}
	cleanup := func() {
		for envVar, previous := range restore {
			if previous == nil {
				os.Unsetenv(envVar) // nolint: errcheck
				continue
			}

			os.Setenv(envVar, *previous) // nolint: errcheck
		}

		os.RemoveAll(directory) // nolint: errcheck
	}

	for envVar, subdirectory := range helmHomeEnvVars {
		if previous, ok := os.LookupEnv(envVar); ok {
			restore[envVar] = &previous
		} else {
			restore[envVar] = nil
		}

		if err := os.Setenv(envVar, filepath.Join(directory, subdirectory)); err != nil {
			cleanup()
			return nil, "", nil, fmt.Errorf("Error setting %s: %w", envVar, err)
		}
	}

	return cli.New(), directory, cleanup, nil
}

type HelmAgent struct {
	Configuration *action.Configuration
	Namespace     string
	Logger        action.DebugLog
}

func NewHelmAgent(namespace string, logger action.DebugLog) (*HelmAgent, error) {
	actionConfig := new(action.Configuration)

	helmDriver := os.Getenv("HELM_DRIVER")
	if helmDriver == "" {
		helmDriver = "secrets"
	}

	kubeconfigPath := getComputedKubeconfigPath()
	kubeContext := getComputedKubeContext()
	kubeConfig := kube.GetConfig(kubeconfigPath, kubeContext, namespace)
	if err := actionConfig.Init(kubeConfig, namespace, helmDriver, logger); err != nil {
		return nil, err
	}

	return &HelmAgent{
		Configuration: actionConfig,
		Namespace:     namespace,
		Logger:        logger,
	}, nil
}

// ResetDiscovery drops the kinds helm knows about, so that the next operation
// lists them again. Helm only does so for CRDs it creates itself, and otherwise
// keeps using the kinds in kubectl's cache on disk, which predate CRDs that
// were just applied.
func (h *HelmAgent) ResetDiscovery() error {
	mapper, err := h.Configuration.RESTClientGetter.ToRESTMapper()
	if err != nil {
		return err
	}
	meta.MaybeResetRESTMapper(mapper)
	return nil
}

func (h *HelmAgent) ChartExists(releaseName string) (bool, error) {
	if releaseName == "" {
		return false, fmt.Errorf("Release name is required")
	}

	client := action.NewHistory(h.Configuration)
	client.Max = 1
	releases, err := client.Run(releaseName)
	if err != nil {
		if errors.Is(err, driver.ErrReleaseNotFound) {
			return false, nil
		}
		return false, err
	}

	if len(releases) > 0 {
		return true, nil
	}

	return false, nil
}

func (h *HelmAgent) DeleteRevision(ctx context.Context, releaseName string, revision int) error {
	clientset, err := NewKubernetesClient()
	if err != nil {
		return fmt.Errorf("Error creating kubernetes client: %w", err)
	}

	secretName := fmt.Sprintf("sh.helm.release.v1.%s.v%d", releaseName, revision)
	err = clientset.DeleteSecret(ctx, DeleteSecretInput{
		Name:      secretName,
		Namespace: h.Namespace,
	})
	if err != nil {
		return fmt.Errorf("Error deleting secret: %w", err)
	}
	return nil
}

func (h *HelmAgent) GetValues(releaseName string) (map[string]interface{}, error) {
	client := action.NewGetValues(h.Configuration)
	client.AllValues = true
	values, err := client.Run(releaseName)
	if err != nil {
		return nil, fmt.Errorf("Error getting values: %w", err)
	}

	return values, nil
}

func (h *HelmAgent) InstallOrUpgradeChart(ctx context.Context, input ChartInput) error {
	chartExists, err := h.ChartExists(input.ReleaseName)
	if err != nil {
		return fmt.Errorf("Error checking if chart exists: %w", err)
	}

	if chartExists {
		return h.UpgradeChart(ctx, input)
	}

	return h.InstallChart(ctx, input)
}

func (h *HelmAgent) InstallChart(ctx context.Context, input ChartInput) error {
	namespace := input.Namespace
	if namespace == "" {
		namespace = h.Namespace
	}

	if input.ChartPath == "" && input.Chart == nil {
		return fmt.Errorf("Chart path is required")
	}
	if input.ReleaseName == "" {
		return fmt.Errorf("Release name is required")
	}
	if input.Values == nil {
		input.Values = map[string]interface{}{}
	}

	kustomizeRenderer := KustomizeRenderer{
		KustomizeRootPath: input.KustomizeRootPath,
		Namespace:         namespace,
		ReleaseName:       input.ReleaseName,
	}

	client := action.NewInstall(h.Configuration)
	client.Atomic = false
	client.CreateNamespace = true
	client.DryRun = false
	if os.Getenv("DOKKU_TRACE") == "1" {
		client.PostRenderer = &DebugRenderer{
			Renderer: &kustomizeRenderer,
		}
	} else {
		client.PostRenderer = &kustomizeRenderer
	}
	client.Namespace = namespace
	client.ReleaseName = input.ReleaseName
	client.Timeout = input.Timeout
	client.Wait = input.Wait

	applyChartPathOptions(&client.ChartPathOptions, input)

	chartRequested, err := requestedChart(ctx, &client.ChartPathOptions, input)
	if err != nil {
		return err
	}

	_, err = client.RunWithContext(ctx, chartRequested, input.Values)
	if err != nil {
		return fmt.Errorf("Error deploying: %w", err)
	}

	return nil
}

// ReleaseState is the state of a helm release as seen by chart planning
type ReleaseState struct {
	// Deployed is the newest revision with status deployed, or the newest
	// superseded revision when none is deployed and the newest revision
	// failed, empty when the release has no such revision
	Deployed Release

	// Latest is the newest revision of any status, empty when the release
	// does not exist
	Latest Release
}

// LatestFailed reports whether the newest revision of the release failed
func (s ReleaseState) LatestFailed() bool {
	return s.Latest.Name != "" && s.Latest.Status == release.StatusFailed
}

// LatestPending reports whether the newest revision of the release is left
// pending or uninstalling, as an interrupted helm operation leaves it. Helm
// refuses to upgrade a release in either state.
func (s ReleaseState) LatestPending() bool {
	return s.Latest.Name != "" && (s.Latest.Status.IsPending() || s.Latest.Status == release.StatusUninstalling)
}

// releaseStateFromRevisions builds the state of a release from its revisions,
// sorted ascending by revision. When no revision is deployed and the newest
// one failed, such as after a failed helm rollback, which marks the last good
// revision superseded, the newest superseded revision counts as deployed, as
// it is what the cluster last ran successfully and helm upgrades the release
// from there.
func releaseStateFromRevisions(revisions []Release) ReleaseState {
	state := ReleaseState{}
	if len(revisions) == 0 {
		return state
	}

	state.Latest = revisions[len(revisions)-1]
	for i := len(revisions) - 1; i >= 0; i-- {
		if revisions[i].Status == release.StatusDeployed {
			state.Deployed = revisions[i]
			return state
		}
	}

	if !state.LatestFailed() {
		return state
	}

	for i := len(revisions) - 1; i >= 0; i-- {
		if revisions[i].Status == release.StatusSuperseded {
			state.Deployed = revisions[i]
			break
		}
	}
	return state
}

// ReleaseState returns the deployed and newest revisions of a release
func (h *HelmAgent) ReleaseState(releaseName string) (ReleaseState, error) {
	revisions, err := h.ListRevisions(ListRevisionsInput{
		ReleaseName: releaseName,
	})
	if err != nil {
		return ReleaseState{}, err
	}

	return releaseStateFromRevisions(revisions), nil
}

// silentReleaseState reads the state of a helm release without logging it
func silentReleaseState(namespace string, releaseName string) (ReleaseState, error) {
	helmAgent, err := NewHelmAgent(namespace, DevNullPrinter)
	if err != nil {
		return ReleaseState{}, fmt.Errorf("Error creating helm agent: %w", err)
	}
	return helmAgent.ReleaseState(releaseName)
}

// DeployedRevision returns the deployed revision of a release as
// releaseStateFromRevisions decides it, or an empty Release when there is
// none. A failed or pending revision is not serving, so it does not count as
// installed.
func (h *HelmAgent) DeployedRevision(releaseName string) (Release, error) {
	state, err := h.ReleaseState(releaseName)
	if err != nil {
		return Release{}, err
	}

	return state.Deployed, nil
}

// pendingReleaseHint explains how to clear a release left pending by an
// interrupted helm operation. A pending install or an interrupted uninstall
// is uninstalled, as it has no deployed revision to return to, while a
// pending upgrade or rollback is rolled back.
func pendingReleaseHint(revision Release) string {
	return pendingReleaseHintThen(revision, "try again")
}

// pendingReleaseRerunHint explains, as pendingReleaseHint does, how to clear
// a release left pending by an interrupted helm operation, and tells the
// operator to re-run command once it is cleared
func pendingReleaseRerunHint(revision Release, command string) string {
	return pendingReleaseHintThen(revision, fmt.Sprintf("re-run 'dokku %s'", command))
}

// pendingReleaseHintThen explains how to clear a release left pending by an
// interrupted helm operation, ending with next, what to do once it is cleared
func pendingReleaseHintThen(revision Release, next string) string {
	command := fmt.Sprintf("helm -n %s rollback %s", revision.Namespace, revision.Name)
	if revision.Status == release.StatusPendingInstall || revision.Status == release.StatusUninstalling {
		command = fmt.Sprintf("helm -n %s uninstall %s", revision.Namespace, revision.Name)
	}

	return fmt.Sprintf("Release %s in namespace %s is %s, left by an interrupted helm operation. If no other helm operation is running, clear it with '%s' and %s", revision.Name, revision.Namespace, revision.Status, command, next)
}

// pendingReleaseError is returned when a release cannot be installed or
// upgraded as its newest revision is left pending by an interrupted helm
// operation
type pendingReleaseError struct {
	// Revision is the pending revision
	Revision Release
}

// Error explains how to clear the pending release
func (e *pendingReleaseError) Error() string {
	return pendingReleaseHint(e.Revision)
}

// rerunPendingReleaseError rewrites err, when it is or wraps a
// pendingReleaseError, so that it tells the operator to re-run command once
// the release is cleared, and returns any other error unchanged
func rerunPendingReleaseError(err error, command string) error {
	var pending *pendingReleaseError
	if errors.As(err, &pending) {
		return errors.New(pendingReleaseRerunHint(pending.Revision, command))
	}
	return err
}

// installOrUpgradeChartUnlessPending installs or upgrades a release, and
// fails with the command that clears the release when its newest revision is
// left pending by an interrupted helm operation, as helm refuses to upgrade it
func installOrUpgradeChartUnlessPending(ctx context.Context, helmAgent *HelmAgent, input ChartInput) error {
	state, err := helmAgent.ReleaseState(input.ReleaseName)
	if err != nil {
		return fmt.Errorf("Error reading the state of release %s: %w", input.ReleaseName, err)
	}
	if state.LatestPending() {
		return &pendingReleaseError{Revision: state.Latest}
	}

	return helmAgent.InstallOrUpgradeChart(ctx, input)
}

type ListRevisionsInput struct {
	ReleaseName string
	Max         int
}

// selectRevisions sorts releases ascending by revision and keeps at most the
// most recent max entries. A max of zero keeps every revision. helm's history
// action ignores its own Max field and hands back the entire ledger unsorted,
// so both the ordering and the truncation happen here.
func selectRevisions(releases []Release, max int) []Release {
	sort.Slice(releases, func(i, j int) bool {
		return releases[i].Revision < releases[j].Revision
	})

	if max > 0 && len(releases) > max {
		return releases[len(releases)-max:]
	}

	return releases
}

func (h *HelmAgent) ListRevisions(input ListRevisionsInput) ([]Release, error) {
	client := action.NewHistory(h.Configuration)

	releases := []Release{}
	response, err := client.Run(input.ReleaseName)
	if err != nil {
		if errors.Is(err, driver.ErrReleaseNotFound) {
			return releases, nil
		}

		return nil, fmt.Errorf("Error getting revisions: %w", err)
	}

	for _, release := range response {
		appVersion := "MISSING"
		version := ""
		if release.Chart != nil && release.Chart.Metadata != nil {
			appVersion = release.Chart.AppVersion()
			version = release.Chart.Metadata.Version
		}

		releases = append(releases, Release{
			AppVersion: appVersion,
			Name:       release.Name,
			Namespace:  release.Namespace,
			Revision:   release.Version,
			Status:     release.Info.Status,
			Values:     release.Config,
			Version:    version,
		})
	}

	return selectRevisions(releases, input.Max), nil
}

func (h *HelmAgent) UpgradeChart(ctx context.Context, input ChartInput) error {
	namespace := input.Namespace
	if namespace == "" {
		namespace = h.Namespace
	}

	if input.ChartPath == "" && input.Chart == nil {
		return fmt.Errorf("Chart path is required")
	}
	if input.ReleaseName == "" {
		return fmt.Errorf("Release name is required")
	}
	if input.Values == nil {
		input.Values = map[string]interface{}{}
	}

	kustomizeRenderer := KustomizeRenderer{
		KustomizeRootPath: input.KustomizeRootPath,
		Namespace:         namespace,
		ReleaseName:       input.ReleaseName,
	}

	client := action.NewUpgrade(h.Configuration)
	client.Atomic = input.RollbackOnFailure
	client.CleanupOnFail = true
	client.MaxHistory = 10
	if os.Getenv("DOKKU_TRACE") == "1" {
		client.PostRenderer = &DebugRenderer{
			Renderer: &kustomizeRenderer,
		}
	} else {
		client.PostRenderer = &kustomizeRenderer
	}
	client.Namespace = namespace
	client.Timeout = input.Timeout
	client.Wait = input.Wait

	applyChartPathOptions(&client.ChartPathOptions, input)

	chartRequested, err := requestedChart(ctx, &client.ChartPathOptions, input)
	if err != nil {
		return err
	}

	_, err = client.RunWithContext(ctx, input.ReleaseName, chartRequested, input.Values)
	if err != nil {
		return fmt.Errorf("Error deploying: %w", err)
	}

	return nil
}

func (h *HelmAgent) UninstallChart(releaseName string) error {
	exists, err := h.ChartExists(releaseName)
	if err != nil {
		return fmt.Errorf("Error checking if chart exists: %w", err)
	}

	if !exists {
		return nil
	}

	uninstall := action.NewUninstall(h.Configuration)
	uninstall.DeletionPropagation = "foreground"
	_, err = uninstall.Run(releaseName)
	if err != nil {
		return fmt.Errorf("Error uninstalling chart: %w", err)
	}

	return nil
}

type DebugRenderer struct {
	Renderer postrender.PostRenderer
}

func (p *DebugRenderer) Run(renderedManifests *bytes.Buffer) (*bytes.Buffer, error) {
	renderedManifests, err := p.Renderer.Run(renderedManifests)
	if err != nil {
		return nil, err
	}

	for _, line := range strings.Split(renderedManifests.String(), "\n") {
		common.LogWarn(line)
	}
	return renderedManifests, nil
}

// KustomizeRenderer is a post renderer that kustomizes the rendered manifests
type KustomizeRenderer struct {
	// KustomizeRootPath is the path to the kustomize root path to use
	KustomizeRootPath string

	// Namespace is the namespace the release is installed into
	Namespace string

	// ReleaseName is the name of the release to kustomize, which is also the app name
	ReleaseName string
}

// Run kustomizes the rendered manifests
func (p *KustomizeRenderer) Run(renderedManifests *bytes.Buffer) (*bytes.Buffer, error) {
	if p.KustomizeRootPath == "" {
		return renderedManifests, nil
	}

	if !common.DirectoryExists(p.KustomizeRootPath) {
		return renderedManifests, nil
	}

	common.LogVerboseQuiet(fmt.Sprintf("Applying kustomization to %s", p.ReleaseName))
	fs, err := filesys.MakeFsOnDiskSecure(p.KustomizeRootPath)
	if err != nil {
		return nil, fmt.Errorf("Error creating filesystem: %w", err)
	}

	var kfile string
	for _, f := range konfig.RecognizedKustomizationFileNames() {
		if kf := filepath.Join(p.KustomizeRootPath, f); fs.Exists(kf) {
			kfile = kf
			break
		}
	}
	if kfile == "" {
		return nil, fmt.Errorf("%s not found", konfig.DefaultKustomizationFileName())
	}

	if err := validateKustomizeSources(p.KustomizeRootPath); err != nil {
		return nil, err
	}

	if err := fs.WriteFile(filepath.Join(p.KustomizeRootPath, "rendered.yaml"), renderedManifests.Bytes()); err != nil {
		return nil, fmt.Errorf("Error writing rendered.yaml: %w", err)
	}

	resources, err := buildKustomization(p.KustomizeRootPath)
	if err != nil {
		return nil, err
	}

	if getGlobalAllowUnrestrictedKustomize() {
		return bytes.NewBuffer(resources), nil
	}

	resources, err = validateKustomizeOutput(KustomizeValidationInput{
		AppName:       p.ReleaseName,
		Namespace:     p.Namespace,
		Rendered:      renderedManifests.Bytes(),
		Output:        resources,
		AllowSnippets: getGlobalAllowSnippetAnnotations(),
	})
	if err != nil {
		return nil, err
	}

	return bytes.NewBuffer(resources), nil
}
