package scheduler_k3s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"helm.sh/helm/v3/pkg/chartutil"
)

// NodeSysctlsValues contains the values for a dokku-managed node sysctls helm chart
type NodeSysctlsValues struct {
	Global NodeSysctlsGlobalValues `yaml:"global"`
}

// NodeSysctlsGlobalValues contains the global values for the node sysctls chart
type NodeSysctlsGlobalValues struct {
	Image string `yaml:"image"`
	// PauseImage is deprecated and ignored by the chart
	PauseImage  string   `yaml:"pause_image"`
	ProfileName string   `yaml:"profile_name,omitempty"`
	ReleaseName string   `yaml:"release_name"`
	Sysctls     []Sysctl `yaml:"sysctls"`
}

// nodeSysctlScope is a resolved set of sysctls destined for a single DaemonSet
type nodeSysctlScope struct {
	// ProfileName is the node profile this scope targets, empty for the global scope
	ProfileName string
	// ReleaseName is the helm release backing this scope
	ReleaseName string
	// Sysctls are the fully resolved sysctls for this scope
	Sysctls []Sysctl
	// StoredSysctls are only the sysctls this scope stores itself, with nothing
	// inherited from the global scope
	StoredSysctls []Sysctl
}

// getNodeSysctlsProperty returns the property name backing a node sysctls scope
func getNodeSysctlsProperty(profileName string) string {
	if profileName == "" {
		return "node-sysctls.global"
	}

	return fmt.Sprintf("node-sysctls.profile.%s", profileName)
}

// nodeSysctlsProfileReleasePrefix prefixes the helm release name of every profile-scoped
// node sysctls chart. A profile name is appended to it verbatim, so this is what bounds
// how long a profile name may be.
const nodeSysctlsProfileReleasePrefix = "dokku-node-sysctls-profile-"

// getNodeSysctlsReleaseName returns the helm release name for a node sysctls scope
func getNodeSysctlsReleaseName(profileName string) string {
	if profileName == "" {
		return "dokku-node-sysctls-global"
	}

	return nodeSysctlsProfileReleasePrefix + profileName
}

// getNodeSysctls returns the sysctls stored against a single scope
func getNodeSysctls(profileName string) (map[string]string, error) {
	sysctls, err := common.PropertyMapGet("scheduler-k3s", "--global", getNodeSysctlsProperty(profileName))
	if err != nil {
		return nil, fmt.Errorf("Unable to read node sysctls: %w", err)
	}

	return sysctls, nil
}

// listNodeProfileNames returns the names of every stored node profile
func listNodeProfileNames() ([]string, error) {
	properties, err := common.PropertyGetAllByPrefix("scheduler-k3s", "--global", "node-profile-")
	if err != nil {
		return nil, fmt.Errorf("Unable to get node profiles: %w", err)
	}

	names := []string{}
	for property, data := range properties {
		if !strings.HasSuffix(property, ".json") {
			continue
		}

		var profile NodeProfile
		if err := json.Unmarshal([]byte(data), &profile); err != nil {
			return nil, fmt.Errorf("Unable to unmarshal node profile: %w", err)
		}

		names = append(names, profile.Name)
	}

	sort.Strings(names)
	return names, nil
}

// sortedSysctls converts a name/value map into sysctls sorted by name so the
// rendered manifest is stable across runs
func sortedSysctls(values map[string]string) []Sysctl {
	sysctls := make([]Sysctl, 0, len(values))
	for name, value := range values {
		sysctls = append(sysctls, Sysctl{Name: name, Value: value})
	}

	sort.Slice(sysctls, func(i int, j int) bool {
		return sysctls[i].Name < sysctls[j].Name
	})

	return sysctls
}

// mergeNodeSysctls layers a profile's sysctls over the global ones, with the profile
// winning on conflict, and returns the result sorted by name. Profile scopes must
// carry the global values too: profiled nodes are excluded from the global DaemonSet,
// so anything omitted here would never reach them.
func mergeNodeSysctls(global map[string]string, profile map[string]string) []Sysctl {
	merged := map[string]string{}
	for name, value := range global {
		merged[name] = value
	}
	for name, value := range profile {
		merged[name] = value
	}

	return sortedSysctls(merged)
}

// resolveNodeSysctlScopes returns one scope per DaemonSet that should exist, with
// profile scopes carrying the global sysctls merged underneath their own. Every
// node matches exactly one scope: profiled nodes match their profile's DaemonSet,
// and unprofiled nodes match the global one, so no two DaemonSets ever write the
// same sysctl on the same node. Each scope also carries the map it stores on its
// own, which is what that scope's set and clear commands write.
func resolveNodeSysctlScopes() ([]nodeSysctlScope, error) {
	globalSysctls, err := getNodeSysctls("")
	if err != nil {
		return nil, err
	}

	global := sortedSysctls(globalSysctls)
	scopes := []nodeSysctlScope{
		{
			ReleaseName:   getNodeSysctlsReleaseName(""),
			Sysctls:       global,
			StoredSysctls: global,
		},
	}

	profileNames, err := listNodeProfileNames()
	if err != nil {
		return nil, err
	}

	for _, profileName := range profileNames {
		profileSysctls, err := getNodeSysctls(profileName)
		if err != nil {
			return nil, err
		}

		scopes = append(scopes, nodeSysctlScope{
			ProfileName:   profileName,
			ReleaseName:   getNodeSysctlsReleaseName(profileName),
			Sysctls:       mergeNodeSysctls(globalSysctls, profileSysctls),
			StoredSysctls: sortedSysctls(profileSysctls),
		})
	}

	return scopes, nil
}

// reportSysctls returns the sysctls a report should render for this scope: the map
// the scope stores on its own when stored is set, and otherwise the resolved set its
// DaemonSet applies.
func (scope nodeSysctlScope) reportSysctls(stored bool) []Sysctl {
	if stored {
		return scope.StoredSysctls
	}

	return scope.Sysctls
}

// filterNodeSysctlScopes narrows resolved scopes to the single scope a report asked
// for, with global selecting the scope no profile owns. A report naming neither gets
// every scope.
func filterNodeSysctlScopes(scopes []nodeSysctlScope, global bool, profileName string) []nodeSysctlScope {
	if !global && profileName == "" {
		return scopes
	}

	filtered := []nodeSysctlScope{}
	for _, scope := range scopes {
		if scope.ProfileName == profileName {
			filtered = append(filtered, scope)
		}
	}

	return filtered
}

// clusterChangeGuard holds the checks a command runs before it changes the
// cluster: whether the cluster can be reached, the cluster lock, and the
// client used to look for unfinished upgrade Jobs
type clusterChangeGuard struct {
	// Available returns an error when the cluster cannot be reached
	Available func() error

	// Lock takes the cluster lock for the named command
	Lock func(commandName string) (func(), error)

	// NewClient creates the client used to list the upgrade Jobs
	NewClient func() (KubernetesClient, error)
}

// nodeSysctlsChangeGuard is the guard the node-sysctls commands run before
// they change the stored sysctls
var nodeSysctlsChangeGuard = clusterChangeGuard{
	Available: isKubernetesAvailable,
	Lock:      acquireClusterLock,
	NewClient: NewKubernetesClient,
}

// profilesRemoveChangeGuard is the guard scheduler-k3s:profiles:remove runs
// before it deletes a profile and its node sysctls
var profilesRemoveChangeGuard = clusterChangeGuard{
	Available: isKubernetesAvailable,
	Lock:      acquireClusterLock,
	NewClient: NewKubernetesClient,
}

// acquire takes the cluster lock and, when the cluster can be reached,
// refuses the change while an upgrade Job of scheduler-k3s:upgrade is
// unfinished. It returns a function that releases the lock and whether the
// cluster could be reached, which the command then relies on instead of
// checking again, so that the cluster is never changed without the upgrade
// Job check having run.
func (g clusterChangeGuard) acquire(ctx context.Context, commandName string) (func(), bool, error) {
	release, err := g.Lock(commandName)
	if err != nil {
		return nil, false, err
	}

	reachable, err := g.refuseDuringUpgrade(ctx, commandName)
	if err != nil {
		release()
		return nil, false, err
	}

	return release, reachable, nil
}

// refuseDuringUpgrade refuses the change while an upgrade Job of
// scheduler-k3s:upgrade is unfinished, and returns whether the cluster could
// be reached. When it cannot be reached nothing is checked, and the command
// must then leave the cluster unchanged.
func (g clusterChangeGuard) refuseDuringUpgrade(ctx context.Context, commandName string) (bool, error) {
	if err := g.Available(); err != nil {
		common.LogDebug(fmt.Sprintf("kubernetes not available, skipping the upgrade job check: %s", err))
		return false, nil
	}

	return true, g.checkUpgradeJobs(ctx, commandName)
}

// checkUpgradeJobs refuses the change while an upgrade Job of
// scheduler-k3s:upgrade is unfinished, without checking whether the cluster
// can be reached
func (g clusterChangeGuard) checkUpgradeJobs(ctx context.Context, commandName string) error {
	clientset, err := g.NewClient()
	if err != nil {
		return fmt.Errorf("Unable to create kubernetes client: %w", err)
	}

	return checkClusterChangeBlockedByUpgrade(ctx, clientset, commandName, false)
}

// warnClusterUnreachable tells the operator that a command only changed the
// stored properties, as the cluster could not be reached. Nothing is shown
// when there is no kubeconfig, as there is then no cluster to change.
func warnClusterUnreachable(commandName string) {
	if !common.FileExists(getComputedKubeconfigPath()) {
		common.LogDebug(fmt.Sprintf("kubernetes not available, %s only changed the stored properties", commandName))
		return
	}

	common.LogWarn(fmt.Sprintf("Unable to reach the kubernetes cluster, so %s only changed the stored properties. Re-run it, or run scheduler-k3s:ensure-charts, once the cluster can be reached", commandName))
}

// nodeSysctlsReconcile reconciles the node sysctls DaemonSets once the
// cluster is known to be reachable
var nodeSysctlsReconcile = reconcileNodeSysctls

// nodeSysctlsReleaseRemove removes the node sysctls DaemonSet of a release
// once the cluster is known to be reachable
var nodeSysctlsReleaseRemove = deleteNodeSysctlsRelease

// applyNodeSysctlsChange runs write, which changes the stored sysctls, and
// then reconciles the node sysctls DaemonSets, while holding the cluster lock.
// The change is refused before anything is written when another command holds
// the lock or an upgrade Job is unfinished. When the cluster cannot be
// reached only the stored sysctls change.
func applyNodeSysctlsChange(commandName string, write func() error) error {
	ctx := context.Background()
	release, reachable, err := nodeSysctlsChangeGuard.acquire(ctx, commandName)
	if err != nil {
		return err
	}
	defer release()

	if err := write(); err != nil {
		return err
	}

	if !reachable {
		warnClusterUnreachable(commandName)
		return nil
	}

	return nodeSysctlsReconcile(ctx)
}

// CreateOrUpdateNodeSysctls reconciles every node sysctls DaemonSet against the
// stored properties when the cluster can be reached
func CreateOrUpdateNodeSysctls(ctx context.Context) error {
	if err := isKubernetesAvailable(); err != nil {
		common.LogDebug("kubernetes not available, skipping node sysctls sync")
		return nil
	}

	return reconcileNodeSysctls(ctx)
}

// reconcileNodeSysctls reconciles every node sysctls DaemonSet against the
// stored properties, without checking whether the cluster can be reached. All
// scopes are reconciled on every call rather than only the mutated one, since
// profile scopes inherit the global sysctls at render time and would otherwise
// serve a stale value after a global change.
func reconcileNodeSysctls(ctx context.Context) error {
	scopes, err := resolveNodeSysctlScopes()
	if err != nil {
		return err
	}

	for _, scope := range scopes {
		if err := chartutil.ValidateReleaseName(scope.ReleaseName); err != nil {
			common.LogWarn(fmt.Sprintf("Skipping node sysctls for %s, its name predates profile name validation and cannot back a helm release: %s", nodeSysctlsScopeLabel(scope.ProfileName), err))
			continue
		}

		if len(scope.Sysctls) == 0 {
			if err := deleteNodeSysctlsRelease(scope.ReleaseName); err != nil {
				return err
			}
			continue
		}

		if err := installNodeSysctlsChart(ctx, scope); err != nil {
			return err
		}
	}

	return nil
}

// nodeSysctlsReleasesCheck is the check that the commands which reconcile
// the node sysctls DaemonSets run before they change the cluster
var nodeSysctlsReleasesCheck = checkNodeSysctlsReleases

// checkNodeSysctlsReleases returns an error for every node sysctls release
// that CreateOrUpdateNodeSysctls would install or upgrade while its newest
// revision is left pending, telling the operator to clear it and re-run
// command. Nothing is checked when the cluster cannot be reached, as
// CreateOrUpdateNodeSysctls then changes nothing either.
func checkNodeSysctlsReleases(command string) error {
	if err := isKubernetesAvailable(); err != nil {
		common.LogDebug("kubernetes not available, skipping the node sysctls release check")
		return nil
	}

	scopes, err := resolveNodeSysctlScopes()
	if err != nil {
		return err
	}

	helmAgent, err := NewHelmAgent(NodeSysctlsNamespace, DeployLogPrinter)
	if err != nil {
		return fmt.Errorf("error creating helm agent: %w", err)
	}

	return pendingNodeSysctlsReleases(scopes, helmAgent.ReleaseState, command)
}

// pendingNodeSysctlsReleases returns an error for every scope whose release
// CreateOrUpdateNodeSysctls would install or upgrade, as its name is a valid
// release name and it has sysctls, when the release's newest revision is
// left pending. A scope without sysctls is not checked, as its release is
// uninstalled, which clears a pending revision.
func pendingNodeSysctlsReleases(scopes []nodeSysctlScope, releaseState func(releaseName string) (ReleaseState, error), command string) error {
	errs := []error{}
	for _, scope := range scopes {
		if chartutil.ValidateReleaseName(scope.ReleaseName) != nil || len(scope.Sysctls) == 0 {
			continue
		}

		state, err := releaseState(scope.ReleaseName)
		if err != nil {
			errs = append(errs, fmt.Errorf("Error reading the state of release %s: %w", scope.ReleaseName, err))
			continue
		}
		if state.LatestPending() {
			errs = append(errs, errors.New(pendingReleaseRerunHint(state.Latest, command)))
		}
	}
	return errors.Join(errs...)
}

// joinedNodeNeedsSysctls reports whether a node joining the cluster with a node
// profile needs the node sysctls DaemonSets reconciled. A profiled node is
// excluded from the global DaemonSet, so it only receives sysctls once its
// profile's DaemonSet exists, which is not the case for a profile created after
// the last reconcile. A node without a profile is covered by the global
// DaemonSet already.
func joinedNodeNeedsSysctls(profileName string, scopes []nodeSysctlScope) bool {
	if profileName == "" {
		return false
	}

	for _, scope := range scopes {
		if scope.ProfileName == profileName {
			return len(scope.Sysctls) > 0
		}
	}
	return false
}

// syncJoinedNodeSysctls reconciles the node sysctls DaemonSets when a node
// that joined the cluster with a node profile needs them
func syncJoinedNodeSysctls(ctx context.Context, profileName string) error {
	scopes, err := resolveNodeSysctlScopes()
	if err != nil {
		return err
	}
	if !joinedNodeNeedsSysctls(profileName, scopes) {
		return nil
	}

	common.LogInfo2Quiet("Applying node sysctls")
	return CreateOrUpdateNodeSysctls(ctx)
}

// installNodeSysctlsChart installs or upgrades the DaemonSet backing a single scope
func installNodeSysctlsChart(ctx context.Context, scope nodeSysctlScope) error {
	helmAgent, err := NewHelmAgent(NodeSysctlsNamespace, DeployLogPrinter)
	if err != nil {
		return fmt.Errorf("error creating helm agent: %w", err)
	}

	return installNodeSysctlsChartWith(ctx, helmAgent, scope)
}

// installNodeSysctlsChartWith renders the DaemonSet chart of a single scope and
// installs or upgrades its release with helmAgent
func installNodeSysctlsChartWith(ctx context.Context, helmAgent *HelmAgent, scope nodeSysctlScope) error {
	chartDir, err := os.MkdirTemp("", "dokku-node-sysctls-chart-")
	if err != nil {
		return fmt.Errorf("error creating chart directory: %w", err)
	}
	defer os.RemoveAll(chartDir)

	if err := os.MkdirAll(filepath.Join(chartDir, "templates"), os.FileMode(0755)); err != nil {
		return fmt.Errorf("error creating chart templates directory: %w", err)
	}

	chart := &Chart{
		ApiVersion: "v2",
		AppVersion: "1.0.0",
		Name:       scope.ReleaseName,
		Icon:       "https://dokku.com/assets/dokku-logo.svg",
		Version:    "0.0.1",
	}

	err = writeYaml(WriteYamlInput{
		Object: chart,
		Path:   filepath.Join(chartDir, "Chart.yaml"),
	})
	if err != nil {
		return fmt.Errorf("error writing chart: %w", err)
	}

	b, err := templates.ReadFile("templates/node-sysctls-chart/templates/daemonset.yaml")
	if err != nil {
		return fmt.Errorf("error reading node-sysctls template: %w", err)
	}

	filename := filepath.Join(chartDir, "templates", "daemonset.yaml")
	if err := os.WriteFile(filename, b, os.FileMode(0644)); err != nil {
		return fmt.Errorf("error writing node-sysctls template: %w", err)
	}

	if os.Getenv("DOKKU_TRACE") == "1" {
		common.CatFile(filename)
	}

	values := &NodeSysctlsValues{
		Global: NodeSysctlsGlobalValues{
			Image:       getComputedNodeSysctlsImage(),
			PauseImage:  getComputedNodeSysctlsPauseImage(),
			ProfileName: scope.ProfileName,
			ReleaseName: scope.ReleaseName,
			Sysctls:     scope.Sysctls,
		},
	}

	err = writeYaml(WriteYamlInput{
		Object: values,
		Path:   filepath.Join(chartDir, "values.yaml"),
	})
	if err != nil {
		return fmt.Errorf("error writing values: %w", err)
	}

	chartPath, err := filepath.Abs(chartDir)
	if err != nil {
		return fmt.Errorf("error getting chart path: %w", err)
	}

	common.LogVerboseQuiet(fmt.Sprintf("Applying node sysctls for %s", nodeSysctlsScopeLabel(scope.ProfileName)))
	err = installOrUpgradeChartUnlessPending(ctx, helmAgent, ChartInput{
		ChartPath:   chartPath,
		Namespace:   NodeSysctlsNamespace,
		ReleaseName: scope.ReleaseName,
		Wait:        false,
	})
	if err != nil {
		return fmt.Errorf("error installing node sysctls chart: %w", err)
	}

	return nil
}

// deleteNodeSysctlsRelease removes a node sysctls DaemonSet when its scope resolves
// to an empty set. The kernel values it wrote are not reverted; they persist on the
// affected nodes until those nodes reboot.
func deleteNodeSysctlsRelease(releaseName string) error {
	if err := chartutil.ValidateReleaseName(releaseName); err != nil {
		common.LogDebug(fmt.Sprintf("skipping node sysctls release deletion, helm could never have installed %s: %s", releaseName, err))
		return nil
	}

	helmAgent, err := NewHelmAgent(NodeSysctlsNamespace, DeployLogPrinter)
	if err != nil {
		return fmt.Errorf("error creating helm agent: %w", err)
	}

	exists, err := helmAgent.ChartExists(releaseName)
	if err != nil {
		return fmt.Errorf("error checking if node sysctls chart exists: %w", err)
	}

	if !exists {
		return nil
	}

	common.LogVerboseQuiet(fmt.Sprintf("Removing node sysctls release %s", releaseName))
	if err := helmAgent.UninstallChart(releaseName); err != nil {
		return fmt.Errorf("error uninstalling node sysctls chart: %w", err)
	}

	return nil
}

// deleteNodeSysctls removes the stored sysctls for a single node profile and,
// when the cluster was reachable as the command's guard found, its DaemonSet
func deleteNodeSysctls(profileName string, reachable bool, commandName string) error {
	if err := common.PropertyDelete("scheduler-k3s", "--global", getNodeSysctlsProperty(profileName)); err != nil {
		return fmt.Errorf("Unable to delete node sysctls: %w", err)
	}

	if !reachable {
		warnClusterUnreachable(commandName)
		return nil
	}

	return nodeSysctlsReleaseRemove(getNodeSysctlsReleaseName(profileName))
}

// nodeSysctlsScopeKey returns the key a report addresses a node sysctls scope by,
// matching the flag that scope is set and cleared with
func nodeSysctlsScopeKey(profileName string) string {
	if profileName == "" {
		return "--global"
	}

	return profileName
}

// nodeSysctlsScopeLabel returns a human readable name for a node sysctls scope
func nodeSysctlsScopeLabel(profileName string) string {
	if profileName == "" {
		return "unprofiled nodes"
	}

	return fmt.Sprintf("node profile %s", profileName)
}
