package scheduler_k3s

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/dokku/dokku/plugins/common"
	"github.com/ryanuber/columnize"
	"helm.sh/helm/v3/pkg/chartutil"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// CommandAnnotationsSet sets, clears or replaces scheduler-k3s annotations for an app
func CommandAnnotationsSet(input MetadataSetInput) error {
	return commandMetadataSet(annotationsField, input)
}

// CommandAnnotationsClear clears scheduler-k3s annotations for an app
func CommandAnnotationsClear(input MetadataClearInput) error {
	return commandMetadataClear(annotationsField, input)
}

// NodeSysctlsSetInput captures the inputs accepted by node-sysctls:set.
// Key/Value and Pairs are mutually exclusive: Pairs is populated only under
// --replace, where the positional arguments are key=value pairs rather than a
// single sysctl name and value.
type NodeSysctlsSetInput struct {
	ProfileName string
	Key         string
	Value       string
	Pairs       []string
	Replace     bool
}

// CommandNodeSysctlsSet sets, clears or replaces node-level kernel sysctls for a scope.
// When the cluster can be reached, the change is refused before anything is
// written while another command that changes the cluster runs or an upgrade
// Job of scheduler-k3s:upgrade is unfinished.
func CommandNodeSysctlsSet(input NodeSysctlsSetInput) error {
	if err := verifyNodeSysctlsScope(input.ProfileName); err != nil {
		return err
	}

	commandName := "scheduler-k3s:node-sysctls:set"
	property := getNodeSysctlsProperty(input.ProfileName)
	if input.Replace {
		if len(input.Pairs) == 0 {
			return fmt.Errorf("Must specify at least one key=value pair, use scheduler-k3s:node-sysctls:clear to remove all sysctls")
		}

		parsed, err := parseMetadataPairs(input.Pairs)
		if err != nil {
			return err
		}

		return applyNodeSysctlsChange(commandName, func() error {
			removed, err := removedSysctlNames(property, parsed)
			if err != nil {
				return err
			}

			if err := common.PropertyMapWrite("scheduler-k3s", "--global", property, parsed); err != nil {
				return fmt.Errorf("Unable to write property map: %w", err)
			}

			warnUnmanagedSysctls(removed)
			return nil
		})
	}

	if input.Key == "" {
		return fmt.Errorf("Missing sysctl name")
	}

	return applyNodeSysctlsChange(commandName, func() error {
		if input.Value == "" {
			if err := common.PropertyMapDelete("scheduler-k3s", "--global", property, input.Key); err != nil {
				return fmt.Errorf("Unable to delete property map entry: %w", err)
			}

			warnUnmanagedSysctls([]string{input.Key})
			return nil
		}

		if err := common.PropertyMapSet("scheduler-k3s", "--global", property, input.Key, input.Value); err != nil {
			return fmt.Errorf("Unable to set property map entry: %w", err)
		}
		return nil
	})
}

// CommandNodeSysctlsClear clears every node-level kernel sysctl for a scope,
// with the same checks as CommandNodeSysctlsSet
func CommandNodeSysctlsClear(profileName string) error {
	if err := verifyNodeSysctlsScope(profileName); err != nil {
		return err
	}

	property := getNodeSysctlsProperty(profileName)
	return applyNodeSysctlsChange("scheduler-k3s:node-sysctls:clear", func() error {
		removed, err := removedSysctlNames(property, map[string]string{})
		if err != nil {
			return err
		}

		if err := common.PropertyDelete("scheduler-k3s", "--global", property); err != nil {
			return fmt.Errorf("Unable to delete property: %w", err)
		}

		warnUnmanagedSysctls(removed)
		return nil
	})
}

// verifyNodeSysctlsScope returns an error when a profile-scoped command names a profile
// that does not exist or cannot back a helm release.
func verifyNodeSysctlsScope(profileName string) error {
	if profileName == "" {
		return nil
	}

	if err := verifyNodeProfileExists(profileName); err != nil {
		return err
	}

	return verifyNodeProfileSysctlsSupported(profileName)
}

// removedSysctlNames returns the sysctls a scope currently manages that the next
// stored map no longer will, so they can be warned about before the write happens.
func removedSysctlNames(property string, next map[string]string) ([]string, error) {
	current, err := common.PropertyMapGet("scheduler-k3s", "--global", property)
	if err != nil {
		return nil, fmt.Errorf("Unable to get property map: %w", err)
	}

	removed := []string{}
	for key := range current {
		if _, ok := next[key]; !ok {
			removed = append(removed, key)
		}
	}

	sort.Strings(removed)
	return removed, nil
}

// warnUnmanagedSysctls notes that dokku has stopped managing a sysctl. The last
// value written stays on affected nodes until they reboot, which is how sysctl -w
// behaves everywhere else.
func warnUnmanagedSysctls(names []string) {
	for _, name := range names {
		common.LogWarn(fmt.Sprintf("Removing %s stops dokku managing it, but does not restore the previous value on affected nodes until they reboot", name))
	}
}

// NodeSysctlsReportInput captures the inputs accepted by node-sysctls:report.
// Global and ProfileName are mutually exclusive, and naming neither reports every
// scope rather than the global one.
type NodeSysctlsReportInput struct {
	Format      string
	Global      bool
	ProfileName string
	Stored      bool
}

// CommandNodeSysctlsReport displays the configured node-level kernel sysctls. A named
// profile only has to exist to be reported on, unlike one being written to: a profile
// whose legacy name cannot back a helm release still resolves to a scope, and the map
// it stores is worth reading back even though nothing applies it.
func CommandNodeSysctlsReport(input NodeSysctlsReportInput) error {
	if input.Format != "stdout" && input.Format != "json" {
		return fmt.Errorf("Invalid format: %s", input.Format)
	}

	if input.ProfileName != "" {
		if err := verifyNodeProfileExists(input.ProfileName); err != nil {
			return err
		}
	}

	scopes, err := resolveNodeSysctlScopes()
	if err != nil {
		return err
	}

	scopes = filterNodeSysctlScopes(scopes, input.Global, input.ProfileName)

	if input.Format == "json" {
		output := map[string]map[string]string{}
		for _, scope := range scopes {
			entries := map[string]string{}
			for _, sysctl := range scope.reportSysctls(input.Stored) {
				entries[sysctl.Name] = sysctl.Value
			}
			output[nodeSysctlsScopeKey(scope.ProfileName)] = entries
		}

		b, err := json.Marshal(output)
		if err != nil {
			return fmt.Errorf("Unable to marshal json: %w", err)
		}

		fmt.Println(string(b))
		return nil
	}

	lines := []string{"scope|sysctl|value"}
	for _, scope := range scopes {
		scopeName := nodeSysctlsScopeKey(scope.ProfileName)
		for _, sysctl := range scope.reportSysctls(input.Stored) {
			lines = append(lines, fmt.Sprintf("%s|%s|%s", scopeName, sysctl.Name, sysctl.Value))
		}
	}

	fmt.Println(columnize.SimpleFormat(lines))
	return nil
}

// verifyNodeProfileExists returns an error when a node profile has not been created
func verifyNodeProfileExists(profileName string) error {
	properties := common.PropertyGetDefault("scheduler-k3s", "--global", fmt.Sprintf("node-profile-%s.json", profileName), "")
	if properties == "" {
		return fmt.Errorf("Node profile %s not found", profileName)
	}

	return nil
}

// verifyNodeProfileSysctlsSupported returns an error when a node profile is stored under a
// name dokku cannot derive a node sysctls release name from. Such a profile predates the
// validation in profiles:add and must be recreated before it can carry node sysctls.
func verifyNodeProfileSysctlsSupported(profileName string) error {
	if err := chartutil.ValidateReleaseName(getNodeSysctlsReleaseName(profileName)); err != nil {
		return fmt.Errorf("Node profile %s cannot carry node sysctls, recreate it with a name of at most %d lowercase alphanumeric characters and dashes: %w", profileName, maxNodeProfileNameLength, err)
	}

	return nil
}

// CommandAutoscalingAuthSet sets, clears or replaces a scheduler-k3s autoscaling keda trigger authentication object for an app
func CommandAutoscalingAuthSet(appName string, trigger string, metadata map[string]string, global bool, replace bool) error {
	if global {
		appName = "--global"
	}

	if appName != "--global" {
		if err := common.VerifyAppName(appName); err != nil {
			return err
		}
	}

	if err := validateTriggerAuthType(trigger); err != nil {
		return err
	}

	for key := range metadata {
		if err := validateTriggerAuthMetadataKey(key); err != nil {
			return err
		}
	}

	if replace && len(metadata) == 0 {
		return fmt.Errorf("Must specify at least one --metadata flag, omit --replace to remove all metadata for the trigger")
	}

	err := common.PropertyLock("scheduler-k3s", appName, func(p *common.LockedProperties) error {
		if len(metadata) == 0 || replace {
			if err := deleteTriggerAuthProperties(p, appName, trigger); err != nil {
				return err
			}
		}

		for key, value := range metadata {
			if err := p.Write(fmt.Sprintf("%s%s.%s", TriggerAuthPropertyPrefix, trigger, key), value); err != nil {
				return fmt.Errorf("Unable to set property: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	if len(metadata) == 0 {
		if appName == "--global" {
			helmAgent, err := NewHelmAgent("keda", DeployLogPrinter)
			if err != nil {
				return fmt.Errorf("Unable to create helm agent: %w", err)
			}

			releaseName := fmt.Sprintf("keda-cluster-trigger-authentications-%s", trigger)
			if err := helmAgent.UninstallChart(releaseName); err != nil {
				return fmt.Errorf("Unable to uninstall chart: %w", err)
			}
		}

		return nil
	}

	common.LogInfo1("Trigger authentication settings saved")
	common.LogVerbose("Resources will be created or updated on next deploy")

	if appName == "--global" {
		err := applyKedaClusterTriggerAuthentications(context.Background(), trigger, metadata)
		if err != nil {
			return fmt.Errorf("Unable to install chart: %w", err)
		}
	}

	return nil
}

// deleteTriggerAuthProperties removes every stored metadata key for one
// trigger. The caller must hold the app's scheduler-k3s property lock.
func deleteTriggerAuthProperties(p *common.LockedProperties, appName string, trigger string) error {
	properties, err := common.PropertyGetAllByPrefix("scheduler-k3s", appName, fmt.Sprintf("%s%s.", TriggerAuthPropertyPrefix, trigger))
	if err != nil {
		return fmt.Errorf("Unable to get property list: %w", err)
	}

	for key := range properties {
		if err := p.Delete(key); err != nil {
			return fmt.Errorf("Unable to delete property: %w", err)
		}
	}

	return nil
}

// CommandAutoscalingAuthReport displays a scheduler-k3s autoscaling keda trigger authentication report for one or more apps
func CommandAutoscalingAuthReport(appName string, format string, includeMetadata bool, infoFlag string) error {
	if len(appName) == 0 {
		apps, err := common.DokkuApps()
		if err != nil {
			if errors.Is(err, common.NoAppsExist) {
				common.LogWarn(err.Error())
				return nil
			}
			return err
		}
		for _, app := range apps {
			if err := ReportAutoscalingAuthSingleApp(app, format, includeMetadata, infoFlag); err != nil {
				return err
			}
		}
		return nil
	}

	return ReportAutoscalingAuthSingleApp(appName, format, includeMetadata, infoFlag)
}

// CommandAnnotationsReport displays a scheduler-k3s annotations report for one or more apps
func CommandAnnotationsReport(appName string, format string, processType string, resourceType string, infoFlag string) error {
	if len(appName) == 0 {
		apps, err := common.DokkuApps()
		if err != nil {
			if errors.Is(err, common.NoAppsExist) {
				common.LogWarn(err.Error())
				return nil
			}
			return err
		}
		for _, app := range apps {
			if err := ReportAnnotationsSingleApp(app, format, processType, resourceType, infoFlag); err != nil {
				return err
			}
		}
		return nil
	}

	return ReportAnnotationsSingleApp(appName, format, processType, resourceType, infoFlag)
}

// CommandLabelsReport displays a scheduler-k3s labels report for one or more apps
func CommandLabelsReport(appName string, format string, processType string, resourceType string, infoFlag string) error {
	if len(appName) == 0 {
		apps, err := common.DokkuApps()
		if err != nil {
			if errors.Is(err, common.NoAppsExist) {
				common.LogWarn(err.Error())
				return nil
			}
			return err
		}
		for _, app := range apps {
			if err := ReportLabelsSingleApp(app, format, processType, resourceType, infoFlag); err != nil {
				return err
			}
		}
		return nil
	}

	return ReportLabelsSingleApp(appName, format, processType, resourceType, infoFlag)
}

// InitializeInput contains the options for scheduler-k3s:initialize
type InitializeInput struct {
	// IngressClass is the ingress class used for all outbound traffic
	IngressClass string

	// K3sVersion is the k3s release to install, defaulting to DefaultK3sVersion
	K3sVersion string

	// KubeletArgs is a list of key=value kubelet arguments
	KubeletArgs []string

	// ServerIP is the IP address of the dokku server node
	ServerIP string

	// SkipVersionCheck skips checking that the k3s release exists
	SkipVersionCheck bool

	// TaintScheduling is whether to taint the node against app workloads
	TaintScheduling bool
}

// CommandInitialize initializes a k3s cluster on the dokku server
func CommandInitialize(input InitializeInput) error {
	ignoreBrokenPipe()

	ingressClass := input.IngressClass
	serverIP := input.ServerIP
	taintScheduling := input.TaintScheduling
	kubeletArgs := input.KubeletArgs
	if _, ok := ingressClassDefinitions[ingressClass]; !ok {
		return fmt.Errorf("Invalid ingress-class: %s, expected one of: %s", ingressClass, strings.Join(ingressClassNames(), ", "))
	}

	releaseLock, err := acquireInitializeLock(isK3sInstalled, acquireClusterLock)
	if err != nil {
		return err
	}
	defer releaseLock()

	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP,
		syscall.SIGINT,
		syscall.SIGQUIT,
		syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
	}()

	k3sVersion := input.K3sVersion
	if k3sVersion == "" {
		k3sVersion = DefaultK3sVersion
	}

	if err := validateK3sVersion(ctx, newVersionChecker(), k3sVersion, input.SkipVersionCheck); err != nil {
		return err
	}

	if err := checkGatewayKubernetesVersion(ingressClass, k3sVersion); err != nil {
		return fmt.Errorf("%w. Pass '--ingress-class nginx' or '--ingress-class traefik' to install this version", err)
	}

	if err := checkInitializeChartCompatibility(HelmCharts, k3sVersion, ingressClass, func(chart HelmChart) string {
		return common.PropertyGet("scheduler-k3s", "--global", chartEnabledProperty(chart.ReleaseName))
	}); err != nil {
		return err
	}

	if err := checkInitializeChartConfiguration(HelmCharts, ingressClass, func(chart HelmChart) string {
		return common.PropertyGet("scheduler-k3s", "--global", chartEnabledProperty(chart.ReleaseName))
	}, func(chart HelmChart) (map[string]string, error) {
		return common.PropertyMapGet("scheduler-k3s", "--global", "chart-overrides."+chart.ReleaseName)
	}); err != nil {
		return err
	}

	if serverIP == "" {
		var err error
		serverIP, err = getServerIP()
		if err != nil {
			return fmt.Errorf("Unable to get server ip address: %w", err)
		}

		common.LogVerboseQuiet(fmt.Sprintf("Using server ip address: %s", serverIP))
	}

	token := getGlobalGlobalToken()
	if err := validateClusterToken(token); err != nil {
		return err
	}

	common.LogInfo1Quiet("Initializing k3s")

	common.LogInfo2Quiet("Updating apt")
	err = retryExecCommand(ctx, "update apt", common.ExecCommandInput{
		Command: "apt-get",
		Args: []string{
			"update",
		},
		StreamStdio: true,
	})
	if err != nil {
		return fmt.Errorf("Unable to call apt-get update command: %w", err)
	}

	common.LogInfo2Quiet("Installing k3s dependencies")
	err = retryExecCommand(ctx, "install k3s dependencies", common.ExecCommandInput{
		Command: "apt-get",
		Args: []string{
			"-y",
			"install",
			"ca-certificates",
			"curl",
			"open-iscsi",
			"nfs-common",
			"wireguard",
		},
		StreamStdio: true,
	})
	if err != nil {
		return fmt.Errorf("Unable to call apt-get install command: %w", err)
	}

	common.LogInfo2Quiet("Downloading k3s installer")
	f, err := os.CreateTemp("", "sample")
	if err != nil {
		return fmt.Errorf("Unable to create temporary file for k3s installer: %w", err)
	}
	defer os.Remove(f.Name())

	if err := f.Close(); err != nil {
		return fmt.Errorf("Unable to close k3s installer file: %w", err)
	}

	err = downloadToFile(ctx, DownloadToFileInput{
		Description: "k3s installer",
		URL:         "https://get.k3s.io",
		Filename:    f.Name(),
		Mode:        os.FileMode(0755),
	})
	if err != nil {
		return err
	}

	if len(token) == 0 {
		token, err = generateClusterToken()
		if err != nil {
			return err
		}
		if err := common.PropertyWrite("scheduler-k3s", "--global", "token", token); err != nil {
			return fmt.Errorf("Unable to set k3s token: %w", err)
		}
	}

	nodeName := serverIP
	n := 5
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Errorf("Unable to generate random node name: %w", err)
	}
	nodeName = strings.ReplaceAll(strings.ToLower(fmt.Sprintf("ip-%s-%s", nodeName, fmt.Sprintf("%X", b))), ".", "-")

	common.CommandPropertySet("scheduler-k3s", "--global", "ingress-class", ingressClass, DefaultProperties, GlobalProperties)

	args := initializeInstallerArgs(InitializeInstallerArgsInput{
		IngressClass:    ingressClass,
		K3sVersion:      k3sVersion,
		KubeletArgs:     kubeletArgs,
		NodeName:        nodeName,
		TaintScheduling: taintScheduling,
	})

	if err := createKubeconfigFolder(filepath.Dir(KubeConfigPath)); err != nil {
		return err
	}

	common.LogInfo2Quiet(fmt.Sprintf("Running k3s installer for %s", k3sVersion))
	err = retryExecCommand(ctx, "run k3s installer", common.ExecCommandInput{
		Command:     "sh",
		Args:        privateInstallerArgs(f.Name(), args),
		Env:         k3sInstallerEnv(k3sVersion, token),
		StreamStdio: true,
	})
	if err != nil {
		return fmt.Errorf("Unable to call k3s installer command: %w", err)
	}

	clientset, err := NewKubernetesClient()
	if err != nil {
		return fmt.Errorf("Unable to create kubernetes client: %w", err)
	}

	common.LogInfo2Quiet("Waiting for node to exist")
	nodes, err := waitForNodeToExist(ctx, WaitForNodeToExistInput{
		Clientset:  clientset,
		NodeName:   nodeName,
		RetryCount: 120,
	})
	if err != nil {
		return fmt.Errorf("Error waiting for pod to exist: %w", err)
	}
	if len(nodes) == 0 {
		return fmt.Errorf("Unable to find node after initializing cluster, node will not be annotated/labeled appropriately access registry secrets")
	}

	if err := applyKubernetesManifests(ctx, clientset, nil); err != nil {
		return err
	}

	for key, value := range ServerLabels {
		common.LogInfo2Quiet(fmt.Sprintf("Labeling node %s=%s", key, value))
		err = clientset.LabelNode(ctx, LabelNodeInput{
			Name:  nodeName,
			Key:   key,
			Value: value,
		})
		if err != nil {
			return fmt.Errorf("Unable to patch node: %w", err)
		}
	}

	common.LogInfo2Quiet("Installing helper commands")
	err = installHelperCommands(ctx)
	if err != nil {
		return fmt.Errorf("Unable to install helper commands: %w", err)
	}

	err = withGatewayKinds(ingressClass, func() error {
		wait := newGatewayWaitInput(ctx, clientset, ingressClass)
		wait.Action = "installed"
		wait.K3sVersion = k3sVersion
		wait.RerunCommand = upgradeCommand(k3sVersion)
		return waitForGatewayKinds(ctx, wait)
	}, func() error {
		common.LogInfo2Quiet("Installing helm charts")
		err := installHelmCharts(ctx, clientset, InstallHelmChartsInput{
			ForceInstall: true,
			IngressClass: ingressClass,
		})
		if err != nil {
			return fmt.Errorf("Unable to install helm charts: %w", err)
		}

		common.LogInfo2Quiet("Applying node sysctls")
		if err := CreateOrUpdateNodeSysctls(ctx); err != nil {
			return fmt.Errorf("Unable to apply node sysctls: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	common.LogVerboseQuiet("Done")

	return nil
}

// checkInitializeChartCompatibility returns an error naming every chart that
// initialize would install, as it is enabled and selected by the ingress
// class, when no known version of the chart supports the Kubernetes version of
// the k3s release, so initialize fails before installing k3s
func checkInitializeChartCompatibility(charts []HelmChart, k3sVersion string, ingressClass string, enabledProperty func(chart HelmChart) string) error {
	problems := []string{}
	for _, chart := range charts {
		enabledState, err := resolveChartEnabled(chart, enabledProperty(chart), false)
		if err != nil {
			return err
		}
		if !enabledState.Enabled || !chartSelectedByIngressClass(chart, ingressClass) {
			continue
		}

		target, err := resolveChartTarget(chart, k3sVersion)
		if err != nil {
			return err
		}
		if !target.Compatible() {
			problems = append(problems, fmt.Sprintf("Chart %s requires Kubernetes %s", chart.ReleaseName, target.LowestKubeVersion))
		}
	}

	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("k3s %s is not supported by every chart to install:\n  %s\nPass a newer release with '--k3s-version', or disable the chart with 'dokku scheduler-k3s:charts:disable' where possible", k3sVersion, strings.Join(problems, "\n  "))
}

// acquireInitializeLock takes the cluster lock for initialize with acquire,
// refusing when isInstalled reports k3s as installed, both before taking the
// lock and again once it is held, as another initialize may have installed
// k3s and released the lock in between. The lock is released when the second
// check refuses.
func acquireInitializeLock(isInstalled func() error, acquire func(commandName string) (func(), error)) (func(), error) {
	if err := isInstalled(); err == nil {
		return nil, fmt.Errorf("k3s already installed, cannot re-initialize k3s")
	}

	release, err := acquire("scheduler-k3s:initialize")
	if err != nil {
		return nil, err
	}

	if err := isInstalled(); err == nil {
		release()
		return nil, fmt.Errorf("k3s already installed, cannot re-initialize k3s")
	}
	return release, nil
}

// checkInitializeChartConfiguration returns an error naming every chart that
// initialize would install, as it is enabled and selected by the ingress
// class, whose installation would fail on the fresh cluster: a chart that
// requires a chart that is not enabled or not selected by the ingress class,
// and a chart whose chart overrides cannot be applied. This lets initialize
// fail before installing k3s rather than after.
func checkInitializeChartConfiguration(charts []HelmChart, ingressClass string, enabledProperty func(chart HelmChart) string, overrides func(chart HelmChart) (map[string]string, error)) error {
	installed := map[string]bool{}
	for _, chart := range charts {
		enabledState, err := resolveChartEnabled(chart, enabledProperty(chart), false)
		if err != nil {
			return err
		}
		installed[chart.ReleaseName] = enabledState.Enabled && chartSelectedByIngressClass(chart, ingressClass)
	}

	known := map[string]bool{}
	for _, chart := range charts {
		known[chart.ReleaseName] = true
	}

	problems := []string{}
	for _, chart := range charts {
		if !installed[chart.ReleaseName] {
			continue
		}

		for _, required := range chart.Requires {
			if !known[required] {
				problems = append(problems, fmt.Sprintf("Chart %s is required but is not a known chart", required))
				continue
			}
			if !installed[required] {
				problems = append(problems, fmt.Sprintf("Chart %s requires chart %s, which is not enabled. Run 'scheduler-k3s:charts:enable %s', or 'scheduler-k3s:charts:disable %s'", chart.ReleaseName, required, required, chart.ReleaseName))
			}
		}

		chartOverrides, err := overrides(chart)
		if err != nil {
			return fmt.Errorf("Unable to read chart overrides for %s: %w", chart.ReleaseName, err)
		}
		if err := applyChartOverrides(map[string]interface{}{}, chartOverrides); err != nil {
			problems = append(problems, fmt.Sprintf("Chart %s has invalid chart overrides, fix them with 'scheduler-k3s:charts:set': %v", chart.ReleaseName, err))
		}
	}

	if len(problems) == 0 {
		return nil
	}
	return fmt.Errorf("The charts to install would fail to install:\n  %s", strings.Join(problems, "\n  "))
}

// ChartsSetInput captures the inputs accepted by charts:set.
// Property/Value and ChartName/Pairs are mutually exclusive: ChartName and
// Pairs are populated only under --replace, where the positional arguments are
// a chart name followed by property=value pairs rather than a single
// <chart-name>.<property> argument and value.
type ChartsSetInput struct {
	ChartName string
	Property  string
	Value     string
	Pairs     []string
	Replace   bool
}

// CommandChartsClear clears every chart-specific helm value for a chart
func CommandChartsClear(chartName string) error {
	if chartName == "" {
		return fmt.Errorf("Missing chart name")
	}

	chart, err := getHelmChart(chartName)
	if err != nil {
		return err
	}

	common.LogInfo2Quiet(fmt.Sprintf("Clearing chart overrides for %s", chart.ReleaseName))
	if err := common.PropertyDelete("scheduler-k3s", "--global", "chart-overrides."+chart.ReleaseName); err != nil {
		return fmt.Errorf("Unable to delete property: %w", err)
	}
	return nil
}

// CommandChartsSet sets, clears or replaces chart-specific helm values for the scheduler
func CommandChartsSet(input ChartsSetInput) error {
	if input.Replace {
		return replaceChartOverrides(input.ChartName, input.Pairs)
	}

	propertyArg := input.Property
	if propertyArg == "" {
		return fmt.Errorf("Invalid property, expected format: <chart-name>.<property>")
	}

	dotIndex := strings.Index(propertyArg, ".")
	if dotIndex <= 0 || dotIndex == len(propertyArg)-1 {
		return fmt.Errorf("Invalid property, expected format: <chart-name>.<property>")
	}

	chartName := propertyArg[:dotIndex]
	chartProperty := propertyArg[dotIndex+1:]
	if _, err := getHelmChart(chartName); err != nil {
		return err
	}

	key := fmt.Sprintf("chart.%s.%s", chartName, chartProperty)
	mapProperty := "chart-overrides." + chartName
	if input.Value != "" {
		common.LogInfo2Quiet(fmt.Sprintf("Setting %s to %s", key, input.Value))
		if err := common.PropertyMapSet("scheduler-k3s", "--global", mapProperty, chartProperty, input.Value); err != nil {
			return fmt.Errorf("Unable to write property: %w", err)
		}
		return nil
	}

	common.LogInfo2Quiet(fmt.Sprintf("Unsetting %s", key))
	if err := common.PropertyMapDelete("scheduler-k3s", "--global", mapProperty, chartProperty); err != nil {
		return fmt.Errorf("Unable to delete property: %w", err)
	}
	return nil
}

// replaceChartOverrides replaces every chart-specific helm value for a chart in a single write
func replaceChartOverrides(chartName string, pairs []string) error {
	if chartName == "" {
		return fmt.Errorf("Missing chart name")
	}

	chart, err := getHelmChart(chartName)
	if err != nil {
		return err
	}

	if len(pairs) == 0 {
		return fmt.Errorf("Must specify at least one key=value pair, use scheduler-k3s:charts:clear to remove all chart overrides")
	}

	parsed, err := parseMetadataPairs(pairs)
	if err != nil {
		return err
	}

	common.LogInfo2Quiet(fmt.Sprintf("Replacing chart overrides for %s", chart.ReleaseName))
	if err := common.PropertyMapWrite("scheduler-k3s", "--global", "chart-overrides."+chart.ReleaseName, parsed); err != nil {
		return fmt.Errorf("Unable to write property map: %w", err)
	}
	return nil
}

// CommandChartsReport displays a scheduler-k3s chart override report
func CommandChartsReport(chartName string, format string, infoFlag string) error {
	if format != "stdout" && format != "json" {
		return fmt.Errorf("Invalid format: %s", format)
	}

	if format == "json" && infoFlag != "" {
		return fmt.Errorf("--format flag cannot be specified when specifying an info flag")
	}

	charts := []HelmChart{}
	if chartName != "" {
		chart, err := getHelmChart(chartName)
		if err != nil {
			return err
		}
		charts = append(charts, chart)
	} else {
		charts = append(charts, HelmCharts...)
	}

	overridesByChart := map[string]map[string]string{}
	flatOverrides := map[string]string{}
	flagToValue := map[string]string{}
	for _, chart := range charts {
		chartOverrides, err := common.PropertyMapGet("scheduler-k3s", "--global", "chart-overrides."+chart.ReleaseName)
		if err != nil {
			return fmt.Errorf("Unable to get chart properties: %w", err)
		}

		for overrideKey, value := range chartOverrides {
			flatKey := chart.ReleaseName + "." + overrideKey
			flatOverrides[flatKey] = value
			flagToValue["--scheduler-k3s-charts-"+flatKey] = value
		}
		overridesByChart[chart.ReleaseName] = chartOverrides
	}

	if infoFlag != "" {
		value, ok := flagToValue[infoFlag]
		if !ok {
			validFlags := []string{}
			for flag := range flagToValue {
				validFlags = append(validFlags, flag)
			}
			sort.Strings(validFlags)
			return fmt.Errorf("Invalid flag passed, valid flags: %s", strings.Join(validFlags, ", "))
		}
		fmt.Println(value)
		return nil
	}

	if format == "json" {
		b, err := json.Marshal(flatOverrides)
		if err != nil {
			return fmt.Errorf("Unable to marshal json: %w", err)
		}
		fmt.Println(string(b))
		return nil
	}

	length := 31
	for _, overrides := range overridesByChart {
		for key := range overrides {
			label := fmt.Sprintf("Chart property %s:", key)
			if len(label) > length {
				length = len(label)
			}
		}
	}

	for _, chart := range charts {
		common.LogInfo2Quiet(fmt.Sprintf("%s chart information", chart.ReleaseName))

		releaseState := chartReleaseStateForReport(chart)
		enabledState, err := chartReportEnabledState(chart, common.PropertyGet("scheduler-k3s", "--global", chartEnabledProperty(chart.ReleaseName)), releaseState.Deployed.Name != "", getComputedIngressClass())
		if err != nil {
			return err
		}
		common.LogVerbose(fmt.Sprintf("%s%t (%s)", common.RightPad("Chart enabled:", length, " "), enabledState.Enabled, enabledState.Source))
		common.LogVerbose(fmt.Sprintf("%s%s", common.RightPad("Chart release status:", length, " "), chartReleaseStatusForReport(releaseState)))

		overrideKeys := []string{}
		for key := range overridesByChart[chart.ReleaseName] {
			overrideKeys = append(overrideKeys, key)
		}
		sort.Strings(overrideKeys)

		for _, key := range overrideKeys {
			label := fmt.Sprintf("Chart property %s:", key)
			common.LogVerbose(fmt.Sprintf("%s%s", common.RightPad(label, length, " "), overridesByChart[chart.ReleaseName][key]))
		}
	}

	return nil
}

// CommandClusterAdd adds a server to the k3s cluster
func CommandClusterAdd(profileName string, role string, remoteHost string, serverIP string, allowUknownHosts bool, taintScheduling bool, kubeletArgs []string) error {
	ignoreBrokenPipe()

	if err := isK3sInstalled(); err != nil {
		return fmt.Errorf("k3s not installed, cannot add node to cluster: %w", err)
	}

	releaseLock, err := acquireClusterLock("scheduler-k3s:cluster:add")
	if err != nil {
		return err
	}
	defer releaseLock()

	clientset, err := NewKubernetesClient()
	if err != nil {
		return fmt.Errorf("Unable to create kubernetes client: %w", err)
	}

	if err := clientset.Ping(); err != nil {
		return fmt.Errorf("kubernetes api not available, cannot add node to cluster: %w", err)
	}

	incomingProfile := NodeProfile{}

	if profileName != "" {
		properties := common.PropertyGetDefault("scheduler-k3s", "--global", fmt.Sprintf("node-profile-%s.json", profileName), "")
		if properties == "" {
			return fmt.Errorf("Node profile %s not found", profileName)
		}

		err = json.Unmarshal([]byte(properties), &incomingProfile)
		if err != nil {
			return fmt.Errorf("Unable to unmarshal node profile: %w", err)
		}
	}

	incomingProfile.Role = resolveClusterAddRole(role, incomingProfile.Role)

	if allowUknownHosts {
		incomingProfile.AllowUknownHosts = allowUknownHosts
	}

	if taintScheduling {
		incomingProfile.TaintScheduling = taintScheduling
	}

	if len(kubeletArgs) > 0 {
		incomingProfile.KubeletArgs = kubeletArgs
	}

	if incomingProfile.Role != "server" && incomingProfile.Role != "worker" {
		return fmt.Errorf("Invalid role: %s", incomingProfile.Role)
	}

	token := getGlobalGlobalToken()
	if len(token) == 0 {
		return fmt.Errorf("Missing k3s token")
	}
	if err := validateClusterToken(token); err != nil {
		return err
	}

	if incomingProfile.TaintScheduling && incomingProfile.Role == "worker" {
		return fmt.Errorf("Taint scheduling can only be used on the server role")
	}

	if serverIP == "" {
		var err error
		serverIP, err = getServerIP()
		if err != nil {
			return fmt.Errorf("Unable to get server ip address: %w", err)
		}

		common.LogVerboseQuiet(fmt.Sprintf("Using server ip address: %s", serverIP))
	}

	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP,
		syscall.SIGINT,
		syscall.SIGQUIT,
		syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
	}()

	if err := clusterAddPreflight(ctx, clientset, remoteHost, incomingProfile.AllowUknownHosts, common.CallSshCommandWithContext); err != nil {
		return err
	}

	k3sVersionCmd, err := common.CallExecCommand(common.ExecCommandInput{
		Command: "k3s",
		Args:    []string{"--version"},
	})
	if err != nil {
		return fmt.Errorf("Unable to call k3s version command: %w", err)
	}
	if k3sVersionCmd.ExitCode != 0 {
		return fmt.Errorf("Invalid exit code from k3s --version command: %d", k3sVersionCmd.ExitCode)
	}

	k3sVersionLine := strings.Split(string(k3sVersionCmd.Stdout), "\n")[0]
	k3sVersionParts := strings.Split(k3sVersionLine, " ")
	if len(k3sVersionParts) != 4 || k3sVersionParts[2] == "" {
		return fmt.Errorf("Unable to get k3s version from k3s --version: %s", k3sVersionCmd.Stdout)
	}
	k3sVersion := k3sVersionParts[2]
	common.LogDebug(fmt.Sprintf("k3s version: %s", k3sVersion))

	common.LogInfo1(fmt.Sprintf("Joining %s to k3s cluster as %s", remoteHost, incomingProfile.Role))
	common.LogInfo2Quiet("Updating apt")
	err = retrySshCommand(ctx, "update apt", common.SshCommandInput{
		Command: "apt-get",
		Args: []string{
			"update",
		},
		AllowUknownHosts: incomingProfile.AllowUknownHosts,
		RemoteHost:       remoteHost,
		StreamStdio:      true,
		Sudo:             true,
	})
	if err != nil {
		return fmt.Errorf("Unable to call apt-get update command over ssh: %w", err)
	}

	common.LogInfo2Quiet("Installing k3s dependencies")
	err = retrySshCommand(ctx, "install k3s dependencies", common.SshCommandInput{
		Command: "apt-get",
		Args: []string{
			"-y",
			"install",
			"ca-certificates",
			"curl",
			"open-iscsi",
			"nfs-common",
			"wireguard",
		},
		AllowUknownHosts: incomingProfile.AllowUknownHosts,
		RemoteHost:       remoteHost,
		StreamStdio:      true,
		Sudo:             true,
	})
	if err != nil {
		return fmt.Errorf("Unable to call apt-get install command over ssh: %w", err)
	}

	installerFolder, err := createInstallerFolder(ctx, remoteHost, incomingProfile.AllowUknownHosts, common.CallSshCommandWithContext)
	if err != nil {
		return err
	}
	defer removeInstallerFolder(installerFolder, remoteHost, incomingProfile.AllowUknownHosts, common.CallSshCommandWithContext)
	installerPath := installerFolder + "/k3s-installer.sh"
	executorPath := installerFolder + "/k3s-installer-executor.sh"

	common.LogInfo2Quiet("Downloading k3s installer")
	err = retrySshCommand(ctx, "download k3s installer", common.SshCommandInput{
		Command: "curl",
		Args: []string{
			"-fsSL",
			"-o " + installerPath,
			"https://get.k3s.io",
		},
		AllowUknownHosts: incomingProfile.AllowUknownHosts,
		RemoteHost:       remoteHost,
		StreamStdio:      true,
	})
	if err != nil {
		return fmt.Errorf("Unable to call curl command over ssh: %w", err)
	}

	common.LogInfo2Quiet("Setting k3s installer permissions")
	chmodCmd, err := common.CallSshCommand(common.SshCommandInput{
		Command: "chmod",
		Args: []string{
			"0755",
			installerPath,
		},
		AllowUknownHosts: incomingProfile.AllowUknownHosts,
		RemoteHost:       remoteHost,
		StreamStdio:      true,
	})
	if err != nil {
		return fmt.Errorf("Unable to call chmod command over ssh: %w", err)
	}
	if chmodCmd.ExitCode != 0 {
		return fmt.Errorf("Invalid exit code from chmod command over ssh: %d", chmodCmd.ExitCode)
	}

	common.LogInfo2Quiet("Ensuring compatible k3s version for node")
	lowestNodeVersion, err := clientset.GetLowestNodeVersion(ctx, GetLowestNodeVersionInput{
		LabelSelector: "node-role.kubernetes.io/control-plane=true",
		OnlyReady:     true,
	})
	if err != nil {
		return fmt.Errorf("Unable to get lowest node version: %w", err)
	}

	tmpFile, err := os.CreateTemp("", "k3s-installer-*.sh")
	if err != nil {
		return fmt.Errorf("failed to create temporary file: %w", err)
	}
	defer os.Remove(tmpFile.Name())

	if _, err := tmpFile.WriteString(installerExecutorScript(installerPath, lowestNodeVersion, token)); err != nil {
		return fmt.Errorf("failed to write to temporary file: %w", err)
	}
	tmpFile.Close()

	sftpCopyCmd, err := common.CallSftpCopy(common.SftpCopyInput{
		AllowUknownHosts: incomingProfile.AllowUknownHosts,
		DestinationPath:  executorPath,
		RemoteHost:       remoteHost,
		SourcePath:       tmpFile.Name(),
	})
	if err != nil {
		return fmt.Errorf("Unable to copy installer script via sftp: %w", err)
	}
	if sftpCopyCmd.ExitErr != nil {
		return fmt.Errorf("Unable to copy installer script via sftp: %w", sftpCopyCmd.ExitErr)
	}

	chmodExecutorCmd, err := common.CallSshCommand(common.SshCommandInput{
		Command: "chmod",
		Args: []string{
			"0755",
			executorPath,
		},
		AllowUknownHosts: incomingProfile.AllowUknownHosts,
		RemoteHost:       remoteHost,
		StreamStdio:      true,
	})
	if err != nil {
		return fmt.Errorf("Unable to make installer script executable via ssh: %w", err)
	}
	if chmodExecutorCmd.ExitCode != 0 {
		return fmt.Errorf("Invalid exit code from chmod command via ssh: %d", chmodExecutorCmd.ExitCode)
	}

	u, err := url.Parse(remoteHost)
	if err != nil {
		return fmt.Errorf("failed to parse remote host: %w", err)
	}

	nodeName := u.Hostname()
	n := 5
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return fmt.Errorf("Unable to generate random node name: %w", err)
	}
	nodeName = strings.ReplaceAll(strings.ToLower(fmt.Sprintf("ip-%s-%s", nodeName, fmt.Sprintf("%X", b))), ".", "-")

	args := clusterAddInstallerArgs(JoinInstallerArgsInput{
		K3sVersion:      lowestNodeVersion,
		KubeletArgs:     incomingProfile.KubeletArgs,
		NodeName:        nodeName,
		Role:            incomingProfile.Role,
		ServerIP:        serverIP,
		TaintScheduling: incomingProfile.TaintScheduling,
	})

	common.LogInfo2Quiet(fmt.Sprintf("Adding %s k3s cluster", nodeName))
	err = retrySshCommand(ctx, "run k3s installer", common.SshCommandInput{
		Command:          executorPath,
		Args:             args,
		AllowUknownHosts: incomingProfile.AllowUknownHosts,
		RemoteHost:       remoteHost,
		StreamStdio:      true,
		Sudo:             true,
	})
	if err != nil {
		return fmt.Errorf("Unable to call k3s installer command over ssh: %w", err)
	}

	common.LogInfo2Quiet("Waiting for node to exist")
	nodes, err := waitForNodeToExist(ctx, WaitForNodeToExistInput{
		Clientset:  clientset,
		NodeName:   nodeName,
		RetryCount: 120,
	})
	if err != nil {
		return fmt.Errorf("Error waiting for pod to exist: %w", err)
	}
	if len(nodes) == 0 {
		return fmt.Errorf("Unable to find node after joining cluster, node will not be annotated/labeled appropriately access registry secrets")
	}

	err = markJoinedNode(ctx, clientset, markJoinedNodeInput{
		AllowUnknownHosts: incomingProfile.AllowUknownHosts,
		Labels:            nodeLabels(incomingProfile.Role, profileName),
		NodeName:          nodes[0].Name,
		RemoteHost:        remoteHost,
	})
	if err != nil {
		return err
	}

	if err := syncJoinedNodeSysctls(ctx, profileName); err != nil {
		common.LogWarn(fmt.Sprintf("Unable to apply node sysctls to node %s, run 'dokku scheduler-k3s:ensure-charts' to apply them: %v", nodes[0].Name, err))
	}

	common.LogVerboseQuiet("Done")
	return nil
}

// sshRunner runs a command over ssh, as common.CallSshCommandWithContext does
type sshRunner func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error)

// resolveClusterAddRole returns the role a node joins the cluster with: the
// --role flag when set, then the role of the node profile, then worker
func resolveClusterAddRole(flagRole string, profileRole string) string {
	if flagRole != "" {
		return flagRole
	}
	if profileRole != "" {
		return profileRole
	}
	return "worker"
}

// clusterAddPreflight refuses to add a node while a k3s upgrade is in
// progress, as a node joining mid-upgrade is never upgraded by it, and when
// the remote host already runs k3s, as installing again would register the
// host a second time under a new node name
func clusterAddPreflight(ctx context.Context, clientset KubernetesClient, remoteHost string, allowUnknownHosts bool, run sshRunner) error {
	if err := ensureNoUpgradeInProgress(ctx, clientset); err != nil {
		return err
	}

	return ensureK3sNotInstalled(ctx, remoteHost, allowUnknownHosts, run)
}

// ensureNoUpgradeInProgress returns an error when a dokku k3s upgrade Plan
// exists, which is only the case while an upgrade is in progress. A missing
// Plan CRD means no upgrade is in progress.
func ensureNoUpgradeInProgress(ctx context.Context, clientset KubernetesClient) error {
	plans, err := clientset.ListUpgradePlans(ctx)
	if errors.Is(err, errPlanCRDNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("Unable to check for a k3s upgrade in progress: %w", err)
	}

	for _, plan := range dokkuUpgradePlans(plans) {
		if isDokkuUpgradePlanName(plan.Name) {
			return fmt.Errorf("A k3s upgrade is in progress (upgrade Plan %s/%s exists), and a node added now would not be upgraded by it. Finish the upgrade by re-running 'dokku scheduler-k3s:upgrade' first", upgradeNamespace, plan.Name)
		}
	}
	return nil
}

// k3sInstallCheckScript prints present when the k3s binary exists and absent
// otherwise, so a check can tell an existing install from an ssh or sudo error
var k3sInstallCheckScript = fmt.Sprintf("if [ -e %s ]; then echo present; else echo absent; fi", k3sBinaryPath)

// ensureK3sNotInstalled checks over ssh, with the same settings the k3s
// installer uses, that k3s is not already installed on a remote host. The
// check decides on the last line of stdout of a successful command, so
// warnings that sudo or a login profile print do not fail it, and anything
// else is an ssh or sudo error
func ensureK3sNotInstalled(ctx context.Context, remoteHost string, allowUnknownHosts bool, run sshRunner) error {
	result, err := run(ctx, common.SshCommandInput{
		Command:          "sh",
		Args:             []string{"-c", "'" + k3sInstallCheckScript + "'"},
		AllowUknownHosts: allowUnknownHosts,
		RemoteHost:       remoteHost,
		Sudo:             true,
	})
	if err == nil && result.ExitCode == 0 {
		switch lastOutputLine(result.Stdout) {
		case "present":
			return fmt.Errorf("k3s is already installed on %s. Remove the node it runs with 'dokku scheduler-k3s:cluster:remove', or uninstall k3s there with %s or %s, before adding it again", remoteHost, k3sUninstallScriptPath, k3sAgentUninstallScriptPath)
		case "absent":
			return nil
		}
	}

	return fmt.Errorf("Unable to check for an existing k3s install on %s over ssh: %s", remoteHost, sshFailureDetail(result, err))
}

// sshFailureDetail describes why a command run over ssh did not give the
// expected result
func sshFailureDetail(result common.SshResult, err error) string {
	detail := fmt.Sprintf("exit code %d", result.ExitCode)
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		detail = strings.TrimSpace(err.Error())
	} else if stderr := strings.TrimSpace(result.Stderr); stderr != "" {
		detail = stderr
	} else if err == nil && result.ExitCode == 0 {
		detail = fmt.Sprintf("unexpected output %q", strings.TrimSpace(result.Stdout))
	}
	return detail
}

// installerFolderPattern matches the folder createInstallerFolder asks for
var installerFolderPattern = regexp.MustCompile(`^/tmp/dokku-k3s-installer\.[A-Za-z0-9]{10}$`)

// createInstallerFolder creates a new folder on a remote host for the k3s
// installer files, which only the ssh user and root can access, and returns its
// path. The path is the last line of stdout, as a login profile can print more.
func createInstallerFolder(ctx context.Context, remoteHost string, allowUnknownHosts bool, run sshRunner) (string, error) {
	result, err := run(ctx, common.SshCommandInput{
		Command:          "mktemp",
		Args:             []string{"-d", "/tmp/dokku-k3s-installer.XXXXXXXXXX"},
		AllowUknownHosts: allowUnknownHosts,
		RemoteHost:       remoteHost,
	})
	if err == nil && result.ExitCode == 0 {
		if folder := lastOutputLine(result.Stdout); installerFolderPattern.MatchString(folder) {
			return folder, nil
		}
	}
	return "", fmt.Errorf("Unable to create a folder for the k3s installer on %s over ssh: %s", remoteHost, sshFailureDetail(result, err))
}

// removeInstallerFolder removes the folder made by createInstallerFolder. It
// does not use the context of the command, so that it also runs after an
// interrupt, and only warns on failure, as the node may have joined already.
func removeInstallerFolder(folder string, remoteHost string, allowUnknownHosts bool, run sshRunner) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	result, err := run(ctx, common.SshCommandInput{
		Command:          "rm",
		Args:             []string{"-rf", folder},
		AllowUknownHosts: allowUnknownHosts,
		RemoteHost:       remoteHost,
	})
	if err != nil || result.ExitCode != 0 {
		common.LogWarn(fmt.Sprintf("Unable to remove %s on %s: %s", folder, remoteHost, sshFailureDetail(result, err)))
	}
}

// installerExecutorScript returns the script that runs the k3s installer at the
// given path for a k3s version and cluster join token. The token is set before
// tracing is turned on, so that it is not printed. The umask is the one
// privateInstallerArgs sets.
func installerExecutorScript(installerPath string, version string, token string) string {
	return fmt.Sprintf(`#!/usr/bin/env bash
umask 077
export K3S_TOKEN=%s
set -x
export INSTALL_K3S_VERSION=%s

%s "$@"`, shellQuote(token), version, installerPath)
}

// privateInstallerArgs returns the arguments with which sh runs the k3s
// installer at the given path with a umask of 077. The installer creates the
// file it keeps the cluster token in before it restricts the mode of the file.
func privateInstallerArgs(installerPath string, args []string) []string {
	return append([]string{"-c", `umask 077; exec "$0" "$@"`, installerPath}, args...)
}

// createKubeconfigFolder creates the folder k3s writes its kubeconfig to. Files
// created in it get the group of the folder, which lets the dokku user read the
// kubeconfig. Not every k3s release has an option to set that group. A parent
// folder that does not exist yet is made accessible whichever umask is set.
func createKubeconfigFolder(folder string) error {
	parent := filepath.Dir(folder)
	if !common.DirectoryExists(parent) {
		if err := os.MkdirAll(parent, 0755); err != nil {
			return fmt.Errorf("Unable to create k3s config folder: %w", err)
		}
		if err := os.Chmod(parent, 0755); err != nil {
			return fmt.Errorf("Unable to set permissions on k3s config folder: %w", err)
		}
	}
	if err := os.MkdirAll(folder, 0755); err != nil {
		return fmt.Errorf("Unable to create k3s config folder: %w", err)
	}

	err := common.SetPermissions(common.SetPermissionInput{
		Filename: folder,
		Mode:     os.ModeSetgid | 0755,
		Username: "root",
	})
	if err != nil {
		return fmt.Errorf("Unable to set permissions on k3s config folder: %w", err)
	}

	return nil
}

// generateClusterToken returns a new random cluster join token
func generateClusterToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("Unable to generate random k3s token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// validateClusterToken refuses a cluster join token that the k3s installer does
// not store as it is: it drops backslashes, and collapses or trims whitespace
func validateClusterToken(token string) error {
	if strings.Contains(token, `\`) || strings.Join(strings.Fields(token), " ") != token {
		return errors.New("The k3s token contains a backslash or extra whitespace, which the k3s installer does not support. On an existing cluster, change the token on every node first, as described in the k3s scheduler documentation. Otherwise, set another one with 'dokku scheduler-k3s:set --global token'")
	}
	return nil
}

// lastOutputLine returns the last non-empty line of command output, trimmed
func lastOutputLine(output string) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// markJoinedNodeInput is the input for markJoinedNode
type markJoinedNodeInput struct {
	// AllowUnknownHosts is whether ssh to the node's host accepts an unknown host key
	AllowUnknownHosts bool

	// Labels are the labels set on the node
	Labels map[string]string

	// NodeName is the name of the node
	NodeName string

	// RemoteHost is the ssh address of the node's host
	RemoteHost string
}

// markJoinedNode annotates a node that joined the cluster with its ssh
// connection information, then labels it. The annotations come first, so that
// a node whose labelling fails is still known to be managed by Dokku and can
// be removed with scheduler-k3s:cluster:remove.
func markJoinedNode(ctx context.Context, clientset KubernetesClient, input markJoinedNodeInput) error {
	common.LogInfo2Quiet("Annotating node with connection information")
	err := clientset.AnnotateNode(ctx, AnnotateNodeInput{
		Name:  input.NodeName,
		Key:   remoteHostAnnotation,
		Value: input.RemoteHost,
	})
	if err != nil {
		return fmt.Errorf("Unable to patch node: %w", err)
	}

	err = clientset.AnnotateNode(ctx, AnnotateNodeInput{
		Name:  input.NodeName,
		Key:   InsecureAllowUnknownHostsAnnotation,
		Value: strconv.FormatBool(input.AllowUnknownHosts),
	})
	if err != nil {
		return fmt.Errorf("Unable to patch node: %w", err)
	}

	keys := make([]string, 0, len(input.Labels))
	for key := range input.Labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		common.LogInfo2Quiet(fmt.Sprintf("Labeling node %s=%s", key, input.Labels[key]))
		err = clientset.LabelNode(ctx, LabelNodeInput{
			Name:  input.NodeName,
			Key:   key,
			Value: input.Labels[key],
		})
		if err != nil {
			return fmt.Errorf("Unable to patch node: %w", err)
		}
	}
	return nil
}

// CommandClusterList lists the nodes in the k3s cluster
func CommandClusterList(format string) error {
	if format != "stdout" && format != "json" {
		return fmt.Errorf("Invalid format: %s", format)
	}

	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP,
		syscall.SIGINT,
		syscall.SIGQUIT,
		syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
	}()

	clientset, err := NewKubernetesClient()
	if err != nil {
		return fmt.Errorf("Unable to create kubernetes client: %w", err)
	}

	if err := clientset.Ping(); err != nil {
		return fmt.Errorf("kubernetes api not available, cannot list cluster nodes: %w", err)
	}

	nodes, err := clientset.ListNodes(ctx, ListNodesInput{})
	if err != nil {
		return fmt.Errorf("Unable to list nodes: %w", err)
	}

	output := []Node{}
	for _, node := range nodes {
		output = append(output, kubernetesNodeToNode(node))
	}

	if format == "stdout" {
		lines := []string{"name|ready|roles|version"}
		for _, node := range output {
			lines = append(lines, node.String())
		}

		columnized := columnize.SimpleFormat(lines)
		fmt.Println(columnized)
		return nil
	}

	b, err := json.Marshal(output)
	if err != nil {
		return fmt.Errorf("Unable to marshal json: %w", err)
	}

	fmt.Println(string(b))
	return nil
}

// CommandClusterRemove removes a node from the k3s cluster
func CommandClusterRemove(nodeName string, force bool, allowUnknownHosts bool) error {
	ignoreBrokenPipe()

	if err := isK3sInstalled(); err != nil {
		return fmt.Errorf("k3s not installed, cannot remove node from cluster: %w", err)
	}

	releaseLock, err := acquireClusterLock("scheduler-k3s:cluster:remove")
	if err != nil {
		return err
	}
	defer releaseLock()

	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP,
		syscall.SIGINT,
		syscall.SIGQUIT,
		syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
	}()

	common.LogInfo1Quiet(fmt.Sprintf("Removing %s from k3s cluster", nodeName))
	clientset, err := NewKubernetesClient()
	if err != nil {
		return fmt.Errorf("Unable to create kubernetes client: %w", err)
	}

	if err := clientset.Ping(); err != nil {
		return fmt.Errorf("kubernetes api not available: %w", err)
	}

	return clusterRemove(ctx, clientset, clusterRemoveInput{
		AllowUnknownHosts: allowUnknownHosts,
		Force:             force,
		LocalAddresses:    localInterfaceAddresses,
		NodeName:          nodeName,
		RunSsh:            common.CallSshCommandWithContext,
	})
}

// clusterRemoveInput is the input for clusterRemove
type clusterRemoveInput struct {
	// AllowUnknownHosts is whether ssh to the node's host accepts an unknown host key
	AllowUnknownHosts bool

	// Force removes the node even when it cannot be drained, skipping the k3s uninstall over ssh
	Force bool

	// LocalAddresses returns the addresses of this host
	LocalAddresses func() ([]string, error)

	// NodeName is the name of the node to remove
	NodeName string

	// RunSsh runs a command over ssh
	RunSsh sshRunner
}

// clusterRemove drains a node, deletes it from the cluster and uninstalls
// k3s from its host over ssh. A node without the remote host annotation, such
// as one left by an interrupted cluster:add, and a node whose host is shared
// with another node are only removed with --force, which skips the uninstall.
// The removal is refused while an upgrade Job of scheduler-k3s:upgrade is
// still running, unless --force is set
func clusterRemove(ctx context.Context, clientset KubernetesClient, input clusterRemoveInput) error {
	nodeName := input.NodeName
	force := input.Force

	if err := checkClusterChangeBlockedByUpgrade(ctx, clientset, "scheduler-k3s:cluster:remove", force); err != nil {
		return err
	}

	common.LogVerboseQuiet("Getting node remote connection information")
	node, err := clientset.GetNode(ctx, GetNodeInput{
		Name: nodeName,
	})
	if err != nil {
		return fmt.Errorf("Unable to get node: %w", err)
	}

	common.LogVerboseQuiet("Checking if node is a remote node managed by Dokku")
	if node.RemoteHost == "" {
		if !force {
			return fmt.Errorf("Node %s is not a remote node managed by Dokku. Pass --force to remove it from the cluster without uninstalling k3s from its host, such as a node left by an interrupted scheduler-k3s:cluster:add", nodeName)
		}

		local, err := isLocalNode(ctx, clientset, nodeName, input.LocalAddresses)
		if err != nil {
			return err
		}
		if local {
			return fmt.Errorf("Node %s runs on this host, so it cannot be removed", nodeName)
		}

		common.LogWarn(fmt.Sprintf("Node %s has no %s annotation, so k3s is not uninstalled from its host. Remove k3s from that host by hand, as the node may otherwise re-register itself", nodeName, remoteHostAnnotation))
		return drainAndDeleteNode(ctx, clientset, nodeName, force)
	}

	sharedWith, err := nodesSharingRemoteHost(ctx, clientset, nodeName, node.RemoteHost)
	if err != nil {
		return err
	}
	if len(sharedWith) > 0 {
		if !force {
			return fmt.Errorf("Nodes %s use the same remote host %s as node %s, so uninstalling k3s there would also remove them. Pass --force to remove %s from the cluster without uninstalling k3s", strings.Join(sharedWith, ", "), node.RemoteHost, nodeName, nodeName)
		}
		common.LogWarn(fmt.Sprintf("Nodes %s use the same remote host %s, so k3s is not uninstalled there", strings.Join(sharedWith, ", "), node.RemoteHost))
	}

	allowUnknownHosts := resolveAllowUnknownHosts(input.AllowUnknownHosts, node)
	if !force {
		common.LogVerboseQuiet("Checking ssh access to remote host")
		if err := clusterRemoveSshPreflight(ctx, node.RemoteHost, allowUnknownHosts, input.RunSsh); err != nil {
			return err
		}
	}

	if err := drainAndDeleteNode(ctx, clientset, nodeName, force); err != nil {
		return err
	}

	reRegisterNote := fmt.Sprintf("Remove k3s from %s by hand, as the node may re-register itself (schedulable) until k3s is stopped there", node.RemoteHost)
	if force {
		if len(sharedWith) == 0 {
			common.LogWarn(fmt.Sprintf("Skipping k3s uninstall due to --force. %s", reRegisterNote))
		}
		common.LogVerboseQuiet("Done")
		return nil
	}

	common.LogVerboseQuiet("Uninstalling k3s on remote host")
	removeCmd, err := input.RunSsh(ctx, common.SshCommandInput{
		Command:          k3sUninstallScriptPath,
		Args:             []string{},
		AllowUknownHosts: allowUnknownHosts,
		RemoteHost:       node.RemoteHost,
		StreamStdio:      true,
		Sudo:             true,
	})
	if err != nil {
		return fmt.Errorf("Unable to call k3s uninstall command over ssh. %s: %w", reRegisterNote, err)
	}

	if removeCmd.ExitCode != 0 {
		return fmt.Errorf("Invalid exit code from k3s uninstall command over ssh: %d. %s", removeCmd.ExitCode, reRegisterNote)
	}

	common.LogVerboseQuiet("Deleting re-registered node from k3s cluster")
	if err := deleteNodeIgnoringNotFound(ctx, clientset, nodeName); err != nil {
		return fmt.Errorf("Unable to delete node: %w", err)
	}

	common.LogVerboseQuiet("Done")

	return nil
}

// drainAndDeleteNode drains a node and deletes it from the cluster. A forced
// removal continues when the drain fails, when pods on the node mount
// hostPath PersistentVolumes that are not pinned to it, and when hostPath
// PersistentVolumes are pinned to it.
func drainAndDeleteNode(ctx context.Context, clientset KubernetesClient, nodeName string, force bool) error {
	if err := checkNodeHostPathVolumes(ctx, clientset, nodeName, force); err != nil {
		return err
	}

	common.LogVerboseQuiet("Cordoning and draining node")
	err := clientset.DrainNode(ctx, clusterRemoveDrainInput(nodeName, force))
	if err != nil {
		if !force {
			return fmt.Errorf("Unable to drain node, pass --force to remove it anyway: %w", err)
		}
		common.LogWarn(fmt.Sprintf("Unable to drain node, continuing due to --force: %v", err))
	}

	common.LogVerboseQuiet("Deleting node from k3s cluster")
	if err := deleteNodeIgnoringNotFound(ctx, clientset, nodeName); err != nil {
		return fmt.Errorf("Unable to delete node: %w", err)
	}
	return nil
}

// checkNodeHostPathVolumes refuses to remove a node, unless force is set, while
// pods on it mount hostPath PersistentVolumes that are not pinned to a node,
// as a drain would start those pods on another node with an empty directory,
// or while bound hostPath PersistentVolumes are pinned to it or, when not
// shared between nodes, have a node affinity selecting it among other nodes,
// as their data may stay on its host. A forced removal warns instead.
func checkNodeHostPathVolumes(ctx context.Context, clientset KubernetesClient, nodeName string, force bool) error {
	common.LogVerboseQuiet("Checking for hostPath volumes on node")
	node, err := clientset.GetNode(ctx, GetNodeInput{Name: nodeName})
	if err != nil {
		err = fmt.Errorf("Unable to get node: %w", err)
	}
	var pods []corev1.Pod
	if err == nil {
		pods, err = clientset.ListPods(ctx, ListPodsInput{})
		if err != nil {
			err = fmt.Errorf("Unable to list pods: %w", err)
		}
	}
	var pvs []corev1.PersistentVolume
	if err == nil {
		pvs, err = clientset.ListPersistentVolumes(ctx)
		if err != nil {
			err = fmt.Errorf("Unable to list persistent volumes: %w", err)
		}
	}
	if err != nil {
		if !force {
			return fmt.Errorf("Unable to check node %s for hostPath volumes, pass --force to remove it anyway: %w", nodeName, err)
		}
		common.LogWarn(fmt.Sprintf("Unable to check node %s for hostPath volumes, continuing due to --force: %v", nodeName, err))
		return nil
	}

	hostname := nodeName
	if value := node.Labels["kubernetes.io/hostname"]; value != "" {
		hostname = value
	}

	problems := []string{}
	if unpinned := nodeHostPathBlockers(nodeName, pods, pvs); len(unpinned) > 0 {
		problems = append(problems, fmt.Sprintf("Pods on node %s mount hostPath PersistentVolumes that are not pinned to a node, so draining the node would start them on another node with an empty directory:\n  %s\nRedeploy the apps first so their volumes are pinned to the node", nodeName, strings.Join(unpinned, "\n  ")))
	}
	if pinned := nodePinnedHostPathBlockers(nodeName, hostname, pvs); len(pinned) > 0 {
		problems = append(problems, fmt.Sprintf("Bound hostPath PersistentVolumes are pinned to node %s or may hold data on it, so their data would stay on its host and pods mounting them could not use it from another node:\n  %s\nMove the data to another node and recreate the storage entries first", nodeName, strings.Join(pinned, "\n  ")))
	}
	unselected := slices.DeleteFunc(slices.Clone(pvs), func(pv corev1.PersistentVolume) bool {
		return persistentVolumeAffinitySelectsNode(pv, nodeName, hostname)
	})
	if unknown := nodeUnknownAffinityHostPathBlockers(nodeName, pods, unselected); len(unknown) > 0 {
		problems = append(problems, fmt.Sprintf("Pods on node %s mount hostPath PersistentVolumes whose node affinity does not name a single node, so draining the node could start them on another node with an empty directory:\n  %s\nMove the data to another node and recreate the storage entries first", nodeName, strings.Join(unknown, "\n  ")))
	}
	if len(problems) == 0 {
		return nil
	}

	if !force {
		return fmt.Errorf("%s\nPass --force to remove the node anyway", strings.Join(problems, "\n"))
	}
	common.LogWarn(fmt.Sprintf("%s\nContinuing due to --force", strings.Join(problems, "\n")))
	return nil
}

// nodePinnedHostPathBlockers returns a line for each hostPath
// PersistentVolume bound to a claim whose required node affinity pins it to
// the node alone, by its kubernetes.io/hostname label or its name, and for
// each bound hostPath PersistentVolume that is not shared between nodes and
// whose required node affinity selects the node by its
// kubernetes.io/hostname label or its name among other nodes, as its data may
// be on the node's host, whether or not a pod mounts it
func nodePinnedHostPathBlockers(nodeName string, hostname string, pvs []corev1.PersistentVolume) []string {
	blockers := []string{}
	for _, pv := range pvs {
		if !boundHostPathPersistentVolume(pv) {
			continue
		}
		line := fmt.Sprintf("hostPath PersistentVolume %s, bound to claim %s/%s", pv.Name, pv.Spec.ClaimRef.Namespace, pv.Spec.ClaimRef.Name)
		if persistentVolumePinnedToNode(pv, nodeName, hostname) {
			blockers = append(blockers, line+", is pinned to the node")
			continue
		}
		if !hostPathShared(pv) && persistentVolumeAffinitySelectsNode(pv, nodeName, hostname) {
			blockers = append(blockers, line+", may hold data on the node, as its node affinity selects the node among others")
		}
	}
	sort.Strings(blockers)
	return blockers
}

// boundHostPathPersistentVolume reports whether a PersistentVolume is a
// hostPath volume bound to a claim, and not released or failed
func boundHostPathPersistentVolume(pv corev1.PersistentVolume) bool {
	return pv.Spec.HostPath != nil && pv.Spec.ClaimRef != nil && pv.Status.Phase != corev1.VolumeReleased && pv.Status.Phase != corev1.VolumeFailed
}

// nodeNameRequirement is a requirement of a node selector term that names a
// single node, by its kubernetes.io/hostname label or its metadata.name field
type nodeNameRequirement struct {
	// Key is kubernetes.io/hostname or metadata.name
	Key string

	// Value is the hostname label or node name
	Value string
}

// matchesNode reports whether the requirement names the node with the given
// name and kubernetes.io/hostname label
func (r nodeNameRequirement) matchesNode(nodeName string, hostname string) bool {
	if r.Key == "kubernetes.io/hostname" {
		return r.Value == hostname
	}
	return r.Value == nodeName
}

// persistentVolumePinnedToNode reports whether a PersistentVolume's required
// node affinity names a single node, as persistentVolumeAffinityNamesNode
// requires, and that node is this one: a requirement every term shares is a
// kubernetes.io/hostname In expression naming hostname or a metadata.name In
// field naming nodeName
func persistentVolumePinnedToNode(pv corev1.PersistentVolume, nodeName string, hostname string) bool {
	for _, requirement := range persistentVolumeSharedNodeNames(pv) {
		if requirement.matchesNode(nodeName, hostname) {
			return true
		}
	}
	return false
}

// persistentVolumeAffinityNamesNode reports whether a PersistentVolume's
// required node affinity keeps its pods on a single node, as the pinning of
// hostPath volumes does: every term has the same kubernetes.io/hostname In
// expression or the same metadata.name In field with a single value. A
// hostname label and a node name are not compared with each other, as the
// hostname label of one node may be the name of another. An affinity listing
// several nodes, or one whose terms allow other nodes, lets a pod move to a
// node without its data.
func persistentVolumeAffinityNamesNode(pv corev1.PersistentVolume) bool {
	return len(persistentVolumeSharedNodeNames(pv)) > 0
}

// persistentVolumeSharedNodeNames returns the single-node requirements that
// every term of a PersistentVolume's required node affinity has
func persistentVolumeSharedNodeNames(pv corev1.PersistentVolume) []nodeNameRequirement {
	if pv.Spec.NodeAffinity == nil || pv.Spec.NodeAffinity.Required == nil {
		return nil
	}
	terms := pv.Spec.NodeAffinity.Required.NodeSelectorTerms
	if len(terms) == 0 {
		return nil
	}

	shared := nodeSelectorTermNodeNames(terms[0])
	for _, term := range terms[1:] {
		inTerm := nodeSelectorTermNodeNames(term)
		shared = slices.DeleteFunc(shared, func(requirement nodeNameRequirement) bool {
			return !slices.Contains(inTerm, requirement)
		})
	}
	return shared
}

// nodeSelectorTermNodeNames returns the requirements of a node selector term
// that name a single node: kubernetes.io/hostname In expressions and
// metadata.name In fields with exactly one value
func nodeSelectorTermNodeNames(term corev1.NodeSelectorTerm) []nodeNameRequirement {
	requirements := []nodeNameRequirement{}
	for _, expression := range term.MatchExpressions {
		if expression.Key == "kubernetes.io/hostname" && expression.Operator == corev1.NodeSelectorOpIn && len(expression.Values) == 1 {
			requirements = append(requirements, nodeNameRequirement{Key: expression.Key, Value: expression.Values[0]})
		}
	}
	for _, field := range term.MatchFields {
		if field.Key == "metadata.name" && field.Operator == corev1.NodeSelectorOpIn && len(field.Values) == 1 {
			requirements = append(requirements, nodeNameRequirement{Key: field.Key, Value: field.Values[0]})
		}
	}
	return requirements
}

// persistentVolumeAffinitySelectsNode reports whether any term of a
// PersistentVolume's required node affinity has a kubernetes.io/hostname In
// expression listing hostname or a metadata.name In field listing nodeName,
// with any number of values
func persistentVolumeAffinitySelectsNode(pv corev1.PersistentVolume, nodeName string, hostname string) bool {
	if pv.Spec.NodeAffinity == nil || pv.Spec.NodeAffinity.Required == nil {
		return false
	}
	for _, term := range pv.Spec.NodeAffinity.Required.NodeSelectorTerms {
		for _, expression := range term.MatchExpressions {
			if expression.Key == "kubernetes.io/hostname" && expression.Operator == corev1.NodeSelectorOpIn && slices.Contains(expression.Values, hostname) {
				return true
			}
		}
		for _, field := range term.MatchFields {
			if field.Key == "metadata.name" && field.Operator == corev1.NodeSelectorOpIn && slices.Contains(field.Values, nodeName) {
				return true
			}
		}
	}
	return false
}

// unknownAffinityHostPathClaims returns the names of the bound hostPath
// PersistentVolumes that have a node affinity that does not name a single
// node, such as one selecting a custom node label or listing several nodes,
// keyed by the namespace and name of their claim. Such a volume is never pinned, and its pods may be started on
// any node the affinity selects. ReadWriteMany and ReadOnlyMany volumes are
// left out, as their path is expected to be shared between nodes.
func unknownAffinityHostPathClaims(pvs []corev1.PersistentVolume) map[string]string {
	claims := map[string]string{}
	for _, pv := range pvs {
		if !boundHostPathPersistentVolume(pv) || pv.Spec.NodeAffinity == nil || persistentVolumeAffinityNamesNode(pv) {
			continue
		}
		if hostPathShared(pv) {
			continue
		}
		claims[pv.Spec.ClaimRef.Namespace+"/"+pv.Spec.ClaimRef.Name] = pv.Name
	}
	return claims
}

// nodeUnknownAffinityHostPathBlockers returns a line for each hostPath
// PersistentVolume whose node affinity does not name a single node and that is
// mounted by a pod on the node that a drain evicts
func nodeUnknownAffinityHostPathBlockers(nodeName string, pods []corev1.Pod, pvs []corev1.PersistentVolume) []string {
	return nodePodClaimBlockers(nodeName, pods, unknownAffinityHostPathClaims(pvs))
}

// nodeHostPathBlockers returns a line for each hostPath PersistentVolume that
// is not pinned to a node and is mounted by a pod on the node that a drain
// evicts, skipping finished pods, mirror pods and DaemonSet pods
func nodeHostPathBlockers(nodeName string, pods []corev1.Pod, pvs []corev1.PersistentVolume) []string {
	return nodePodClaimBlockers(nodeName, pods, unpinnedHostPathClaims(pvs))
}

// nodePodClaimBlockers returns a line for each PersistentVolume in claims,
// keyed by the namespace and name of its claim, that is mounted by a pod on
// the node that a drain evicts, skipping finished pods, mirror pods and
// DaemonSet pods
func nodePodClaimBlockers(nodeName string, pods []corev1.Pod, claims map[string]string) []string {
	blockers := []string{}
	if len(claims) == 0 {
		return blockers
	}

	for _, pod := range pods {
		if pod.Spec.NodeName != nodeName || pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
			continue
		}
		if _, mirror := pod.Annotations[corev1.MirrorPodAnnotationKey]; mirror {
			continue
		}
		if controller := metav1.GetControllerOf(&pod); controller != nil && controller.Kind == "DaemonSet" {
			continue
		}

		for _, pvName := range podUnpinnedHostPathVolumes(pod, claims) {
			blockers = append(blockers, fmt.Sprintf("pod %s/%s mounts hostPath PersistentVolume %s", pod.Namespace, pod.Name, pvName))
		}
	}
	sort.Strings(blockers)
	return blockers
}

// nodesSharingRemoteHost returns the names of the nodes other than nodeName
// whose remote host annotation is remoteHost
func nodesSharingRemoteHost(ctx context.Context, clientset KubernetesClient, nodeName string, remoteHost string) ([]string, error) {
	nodes, err := clientset.ListNodes(ctx, ListNodesInput{})
	if err != nil {
		return nil, fmt.Errorf("Unable to list nodes: %w", err)
	}

	names := []string{}
	for _, node := range nodes {
		if node.Name != nodeName && node.Annotations[remoteHostAnnotation] == remoteHost {
			names = append(names, node.Name)
		}
	}
	sort.Strings(names)
	return names, nil
}

// isLocalNode returns whether one of a node's addresses belongs to this host
func isLocalNode(ctx context.Context, clientset KubernetesClient, nodeName string, localAddresses func() ([]string, error)) (bool, error) {
	node, err := clientset.Client.CoreV1().Nodes().Get(ctx, nodeName, metav1.GetOptions{})
	if err != nil {
		return false, fmt.Errorf("Unable to get node: %w", err)
	}

	addresses, err := localAddresses()
	if err != nil {
		return false, fmt.Errorf("Unable to list the addresses of this host: %w", err)
	}
	local := map[string]bool{}
	for _, address := range addresses {
		local[address] = true
	}

	for _, address := range node.Status.Addresses {
		if (address.Type == corev1.NodeInternalIP || address.Type == corev1.NodeExternalIP) && local[address.Address] {
			return true, nil
		}
	}
	return false, nil
}

// localInterfaceAddresses returns the IP addresses of this host's network interfaces
func localInterfaceAddresses() ([]string, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}

	addresses := []string{}
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok {
			addresses = append(addresses, ipNet.IP.String())
		}
	}
	return addresses, nil
}

const (
	// remoteHostAnnotation is the node annotation holding the ssh address of
	// the host a node added with cluster:add runs on
	remoteHostAnnotation = "dokku.com/remote-host"

	// k3sBinaryPath is the k3s binary the k3s installer leaves on a node
	k3sBinaryPath = "/usr/local/bin/k3s"

	// k3sUninstallScriptPath is the script the k3s installer leaves on a node
	// to uninstall k3s
	k3sUninstallScriptPath = "/usr/local/bin/k3s-uninstall.sh"

	// k3sAgentUninstallScriptPath is the script the k3s installer leaves on an
	// agent node to uninstall k3s
	k3sAgentUninstallScriptPath = "/usr/local/bin/k3s-agent-uninstall.sh"

	// forceDrainSkipWaitForDeleteTimeoutSeconds is how long a pod may have
	// been terminating before a forced drain stops waiting for it, as pods on
	// a NotReady node never finish terminating
	forceDrainSkipWaitForDeleteTimeoutSeconds = 1
)

// clusterRemoveDrainInput returns the drain cluster:remove runs. A forced drain does not
// uncordon the node on failure, deletes pods instead of evicting them so that a
// PodDisruptionBudget refusing evictions does not hold the drain until it times out, and
// stops waiting for pods that have been terminating for longer than
// forceDrainSkipWaitForDeleteTimeoutSeconds, as pods on a NotReady node never finish
// terminating.
func clusterRemoveDrainInput(nodeName string, force bool) DrainNodeInput {
	input := DrainNodeInput{
		Name:              nodeName,
		Force:             force,
		UncordonOnFailure: !force,
	}
	if force {
		input.DisableEviction = true
		input.SkipWaitForDeleteTimeoutSeconds = forceDrainSkipWaitForDeleteTimeoutSeconds
	}
	return input
}

// clusterRemoveSshPreflight checks, with the same ssh settings the k3s
// uninstall uses, that the uninstall script can be run with sudo on a node's
// remote host, so that an ssh failure stops cluster:remove before the node is
// cordoned, drained or deleted
func clusterRemoveSshPreflight(ctx context.Context, remoteHost string, allowUnknownHosts bool, run func(ctx context.Context, input common.SshCommandInput) (common.SshResult, error)) error {
	result, err := run(ctx, common.SshCommandInput{
		Command:          "test",
		Args:             []string{"-x", k3sUninstallScriptPath},
		AllowUknownHosts: allowUnknownHosts,
		RemoteHost:       remoteHost,
		Sudo:             true,
	})
	if err == nil && result.ExitCode == 0 {
		return nil
	}

	detail := fmt.Sprintf("exit code %d", result.ExitCode)
	if err != nil && strings.TrimSpace(err.Error()) != "" {
		detail = strings.TrimSpace(err.Error())
	}

	hint := "Pass --force to remove the node without uninstalling k3s from it"
	if !allowUnknownHosts {
		hint = "Pass --insecure-allow-unknown-hosts if the host key is not yet known, or --force to remove the node without uninstalling k3s from it"
	}

	return fmt.Errorf("Unable to run %s with sudo on %s over ssh, so the node was not changed (%s). %s", k3sUninstallScriptPath, remoteHost, detail, hint)
}

// deleteNodeIgnoringNotFound deletes a node, treating a node that no longer exists as deleted
func deleteNodeIgnoringNotFound(ctx context.Context, clientset KubernetesClient, nodeName string) error {
	err := clientset.DeleteNode(ctx, DeleteNodeInput{
		Name: nodeName,
	})
	if err != nil && !k8serrors.IsNotFound(err) {
		return err
	}

	return nil
}

// CommandEnsureCharts ensures that the required helm charts are installed
func CommandEnsureCharts(forceInstall bool, forceChartNames []string, allowDowngrade bool) error {
	ignoreBrokenPipe()

	if err := validateEnsureChartsFlags(forceInstall, forceChartNames, allowDowngrade); err != nil {
		return err
	}

	releaseLock, err := acquireClusterLock("scheduler-k3s:ensure-charts")
	if err != nil {
		return err
	}
	defer releaseLock()

	ctx, cancel := context.WithCancel(context.Background())
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP,
		syscall.SIGINT,
		syscall.SIGQUIT,
		syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
	}()

	clientset, err := NewKubernetesClient()
	if err != nil {
		return fmt.Errorf("Unable to create kubernetes client: %w", err)
	}

	return ensureCharts(ctx, clientset, func() error {
		ingressClass := getComputedIngressClass()

		common.LogInfo2Quiet("Installing helm charts")
		err := installHelmCharts(ctx, clientset, InstallHelmChartsInput{
			AllowDowngrade:  allowDowngrade,
			ForceChartNames: forceChartNames,
			ForceInstall:    forceInstall,
			IngressClass:    ingressClass,
			LogDecisions:    true,
		})
		if err != nil {
			return fmt.Errorf("Unable to install helm charts: %w", err)
		}

		if err := reapplyClusterIssuers(ctx); err != nil {
			return err
		}

		if err := applyKubernetesManifests(ctx, clientset, nil); err != nil {
			return err
		}

		common.LogInfo2Quiet("Applying node sysctls")
		if err := CreateOrUpdateNodeSysctls(ctx); err != nil {
			return fmt.Errorf("Unable to apply node sysctls: %w", rerunPendingReleaseError(err, "scheduler-k3s:ensure-charts"))
		}

		common.LogInfo2Quiet("Done")
		return nil
	})
}

// ensureCharts runs install, the chart, manifest and sysctl changes of
// scheduler-k3s:ensure-charts, unless an upgrade Job of
// scheduler-k3s:upgrade is still running or a node sysctls release that
// install would upgrade is left pending, as it would fail only after every
// chart changed
func ensureCharts(ctx context.Context, clientset KubernetesClient, install func() error) error {
	if err := checkClusterChangeBlockedByUpgrade(ctx, clientset, "scheduler-k3s:ensure-charts", false); err != nil {
		return err
	}
	if err := nodeSysctlsReleasesCheck("scheduler-k3s:ensure-charts"); err != nil {
		return err
	}
	return install()
}

// checkClusterChangeBlockedByUpgrade refuses a cluster change while
// scheduler-k3s:upgrade has an unfinished upgrade Job, as the API server
// restarts during it and would interrupt the change, unless force is set,
// which warns instead. As for deploys, a failure to list the Jobs is logged
// as a warning rather than refusing the change.
func checkClusterChangeBlockedByUpgrade(ctx context.Context, clientset KubernetesClient, command string, force bool) error {
	jobs, err := clientset.ListUpgradePlanJobs(ctx)
	if err != nil {
		common.LogWarn(fmt.Sprintf("Unable to check for an active k3s upgrade: %v", err))
		return nil
	}

	active := deployBlockedByUpgrade(jobs)
	if len(active) == 0 {
		return nil
	}

	if !force {
		return fmt.Errorf("%s is refused while k3s is being upgraded (active upgrade jobs: %s). Wait for the upgrade to finish, or re-run 'dokku scheduler-k3s:upgrade' to complete it", command, strings.Join(active, ", "))
	}
	common.LogWarn(fmt.Sprintf("k3s is being upgraded (active upgrade jobs: %s), continuing due to --force", strings.Join(active, ", ")))
	return nil
}

// validateEnsureChartsFlags checks that every chart named with --charts is a
// known chart, and that --allow-downgrade comes with --force or --charts
func validateEnsureChartsFlags(forceInstall bool, forceChartNames []string, allowDowngrade bool) error {
	for _, chartName := range forceChartNames {
		if _, err := getHelmChart(chartName); err != nil {
			return err
		}
	}

	if allowDowngrade && !forceInstall && len(forceChartNames) == 0 {
		return errors.New("The --allow-downgrade flag requires --force or --charts")
	}
	return nil
}

// CommandUpgrade upgrades k3s on every node of a dokku-managed k3s cluster
func CommandUpgrade(input UpgradeInput) error {
	ignoreBrokenPipe()

	releaseLock, err := acquireClusterLock("scheduler-k3s:upgrade")
	if err != nil {
		return err
	}
	defer releaseLock()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP,
		syscall.SIGINT,
		syscall.SIGQUIT,
		syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		select {
		case <-signals:
			common.LogWarn("The upgrade has been cancelled. Re-run 'dokku scheduler-k3s:upgrade' to resume it")
			cancel()
		case <-ctx.Done():
		}
	}()

	return runK3sUpgrade(ctx, input)
}

// CommandLabelsSet sets, clears or replaces scheduler-k3s labels for an app
func CommandLabelsSet(input MetadataSetInput) error {
	return commandMetadataSet(labelsField, input)
}

// CommandLabelsClear clears scheduler-k3s labels for an app
func CommandLabelsClear(input MetadataClearInput) error {
	return commandMetadataClear(labelsField, input)
}

// CommandProfilesAdd adds a node profile to the k3s cluster
func CommandProfilesAdd(profileName string, role string, allowUknownHosts bool, taintScheduling bool, kubeletArgs []string) error {
	if role != "server" && role != "worker" {
		return fmt.Errorf("Invalid role: %s", role)
	}

	if err := validateNodeProfileName(profileName); err != nil {
		return err
	}

	profile := NodeProfile{
		Name:             profileName,
		Role:             role,
		AllowUknownHosts: allowUknownHosts,
		TaintScheduling:  taintScheduling,
		KubeletArgs:      kubeletArgs,
	}

	data, err := json.Marshal(profile)
	if err != nil {
		return fmt.Errorf("Unable to marshal node profile to json: %w", err)
	}

	if err := common.PropertyWrite("scheduler-k3s", "--global", fmt.Sprintf("node-profile-%s.json", profileName), string(data)); err != nil {
		return fmt.Errorf("Unable to write node profile: %w", err)
	}

	common.LogInfo1(fmt.Sprintf("Node profile %s added", profileName))

	return nil
}

// CommandProfilesList lists the node profiles in the k3s cluster
func CommandProfilesList(format string) error {
	if format != "stdout" && format != "json" {
		return fmt.Errorf("Invalid format: %s", format)
	}

	properties, err := common.PropertyGetAllByPrefix("scheduler-k3s", "--global", "node-profile-")
	if err != nil {
		return fmt.Errorf("Unable to get node profiles: %w", err)
	}

	output := []NodeProfile{}
	for property, data := range properties {
		if !strings.HasSuffix(property, ".json") {
			continue
		}

		var profile NodeProfile
		err := json.Unmarshal([]byte(data), &profile)
		if err != nil {
			return fmt.Errorf("Unable to unmarshal node profile: %w", err)
		}

		output = append(output, profile)
	}

	if format == "stdout" {
		lines := []string{"name|role"}
		for _, profile := range output {
			lines = append(lines, fmt.Sprintf("%s|%s", profile.Name, profile.Role))
		}

		columnized := columnize.SimpleFormat(lines)
		fmt.Println(columnized)
		return nil
	}

	b, err := json.Marshal(output)
	if err != nil {
		return fmt.Errorf("Unable to marshal json: %w", err)
	}

	fmt.Println(string(b))

	return nil
}

// CommandProfilesRemove removes a node profile from the k3s cluster
func CommandProfilesRemove(profileName string) error {
	if err := validateStoredNodeProfileName(profileName); err != nil {
		return err
	}

	commandName := "scheduler-k3s:profiles:remove"
	releaseLock, err := profilesRemoveChangeGuard.Lock(commandName)
	if err != nil {
		return err
	}
	defer releaseLock()

	reachable, err := profilesRemoveChangeGuard.refuseDuringUpgrade(context.Background(), commandName)
	if err != nil {
		return err
	}
	if !reachable && common.FileExists(getComputedKubeconfigPath()) {
		return fmt.Errorf("Unable to reach the kubernetes cluster to remove the node sysctls of node profile %s, re-run %s once the cluster can be reached", profileName, commandName)
	}

	if err := verifyNodeProfileUnused(context.Background(), profileName); err != nil {
		return err
	}

	if err := common.PropertyDelete("scheduler-k3s", "--global", fmt.Sprintf("node-profile-%s.json", profileName)); err != nil {
		return fmt.Errorf("Unable to delete node profile: %w", err)
	}

	if err := deleteNodeSysctls(profileName, reachable, commandName); err != nil {
		return err
	}

	common.LogInfo1(fmt.Sprintf("Node profile %s removed", profileName))
	return nil
}

// verifyNodeProfileUnused returns an error naming the nodes that still carry the node profile
// label. The check is skipped when no kubeconfig exists, as there is then no cluster whose nodes
// could carry the label, and fails when the kubernetes api cannot be reached.
func verifyNodeProfileUnused(ctx context.Context, profileName string) error {
	return checkNodeProfileUnused(ctx, profileName, getComputedKubeconfigPath(), NewKubernetesClient)
}

// checkNodeProfileUnused implements verifyNodeProfileUnused against the kubeconfig at
// kubeconfigPath, creating the client with newClient
func checkNodeProfileUnused(ctx context.Context, profileName string, kubeconfigPath string, newClient func() (KubernetesClient, error)) error {
	if !common.FileExists(kubeconfigPath) {
		common.LogDebug("kubeconfig not found, skipping node profile usage check")
		return nil
	}

	clientset, err := newClient()
	if err != nil {
		return fmt.Errorf("Unable to create kubernetes client: %w", err)
	}

	nodes, err := clientset.ListNodes(ctx, ListNodesInput{
		LabelSelector: fmt.Sprintf("%s=%s", NodeProfileLabel, profileName),
	})
	if err != nil {
		return fmt.Errorf("Unable to list nodes using node profile %s: %w", profileName, err)
	}

	if len(nodes) == 0 {
		return nil
	}

	names := make([]string, 0, len(nodes))
	for _, node := range nodes {
		names = append(names, node.Name)
	}
	sort.Strings(names)

	return fmt.Errorf("Node profile %s is still used by nodes, remove them with scheduler-k3s:cluster:remove first: %s", profileName, strings.Join(names, ", "))
}

// CommandReport displays a scheduler-k3s report for one or more apps
func CommandReport(appName string, format string, infoFlag string) error {
	if len(appName) == 0 {
		apps, err := common.DokkuApps()
		if err != nil {
			if errors.Is(err, common.NoAppsExist) {
				common.LogWarn(err.Error())
				return nil
			}
			return err
		}
		for _, appName := range apps {
			if err := ReportSingleApp(appName, format, infoFlag); err != nil {
				return err
			}
		}
		return nil
	}

	return ReportSingleApp(appName, format, infoFlag)
}

// CommandSet set or clear a scheduler-k3s property for an app
func CommandSet(appName string, property string, value string) error {
	validProperties := DefaultProperties
	globalProperties := GlobalProperties
	if strings.HasPrefix(property, "chart.") {
		common.LogWarn("scheduler-k3s:set chart.* properties are deprecated; use scheduler-k3s:charts:set <chart>.<property> instead")

		if appName != "--global" {
			return fmt.Errorf("Chart properties can only be set globally")
		}

		chartParts := strings.SplitN(property, ".", 3)
		if len(chartParts) != 3 {
			return fmt.Errorf("Invalid chart property, expected format: chart.$CHART_NAME.$PROPERTY: %s", property)
		}

		if chartParts[1] == "" {
			return fmt.Errorf("Invalid chart property, missing chart name")
		}

		chartName := chartParts[1]
		chartProperty := chartParts[2]
		chartFound := false
		for _, chart := range HelmCharts {
			if chart.ReleaseName == chartName {
				chartFound = true
				break
			}
		}
		if !chartFound {
			return fmt.Errorf("Invalid chart property, no matching chart found: %s", property)
		}

		mapProperty := "chart-overrides." + chartName
		if value != "" {
			common.LogInfo2Quiet(fmt.Sprintf("Setting %s to %s", property, value))
			if err := common.PropertyMapSet("scheduler-k3s", "--global", mapProperty, chartProperty, value); err != nil {
				return fmt.Errorf("Unable to write property: %w", err)
			}
			return nil
		}

		common.LogInfo2Quiet(fmt.Sprintf("Unsetting %s", property))
		if err := common.PropertyMapDelete("scheduler-k3s", "--global", mapProperty, chartProperty); err != nil {
			return fmt.Errorf("Unable to delete property: %w", err)
		}
		return nil
	}

	if globalOnlyProperties[property] && appName != "--global" {
		return fmt.Errorf("Property %s can only be set globally", property)
	}

	switch property {
	case "allow-snippet-annotations", "allow-unrestricted-kustomize":
		if err := validateBooleanProperty(property, value); err != nil {
			return err
		}
	case "kustomize-root-path":
		if err := validateKustomizeRootPath(value); err != nil {
			return err
		}
	case "cert-issuer-kind":
		normalized, err := normalizeCertIssuerKind(value)
		if err != nil {
			return err
		}
		value = normalized
	case "cert-issuer-name":
		if err := validateCertIssuerName(value); err != nil {
			return err
		}
	case "letsencrypt-server":
		if err := validateLetsencryptServer(value); err != nil {
			return err
		}
	case "upgrade-concurrency", "upgrade-drain", "upgrade-window-days", "upgrade-window-end-time", "upgrade-window-start-time", "upgrade-window-time-zone":
		normalized, err := validateUpgradeProperty(property, value)
		if err != nil {
			return err
		}
		value = normalized
	}

	if err := validatePropertyValue(property, value); err != nil {
		return err
	}

	common.CommandPropertySet("scheduler-k3s", appName, property, value, validProperties, globalProperties)

	letsencryptProperties := map[string]bool{
		"letsencrypt-email-prod": true,
		"letsencrypt-email-stag": true,
		"letsencrypt-server":     true,
	}
	if appName == "--global" && letsencryptProperties[property] {
		return applyClusterIssuers(context.Background())
	}

	return nil
}

// CommandShowKubeconfig displays the kubeconfig file contents
func CommandShowKubeconfig() error {
	kubeconfigPath := getComputedKubeconfigPath()
	if !common.FileExists(kubeconfigPath) {
		return fmt.Errorf("Kubeconfig file does not exist: %s", kubeconfigPath)
	}

	b, err := os.ReadFile(kubeconfigPath)
	if err != nil {
		return fmt.Errorf("Unable to read kubeconfig file: %w", err)
	}

	fmt.Println(string(b))

	return nil
}

func CommandUninstall() error {
	if err := isK3sInstalled(); err != nil {
		return fmt.Errorf("k3s not installed, cannot uninstall: %w", err)
	}

	common.LogInfo1("Uninstalling k3s")
	uninstallerCmd, err := common.CallExecCommand(common.ExecCommandInput{
		Command:     "/usr/local/bin/k3s-uninstall.sh",
		StreamStdio: true,
	})
	if err != nil {
		return fmt.Errorf("Unable to call k3s uninstaller command: %w", err)
	}
	if uninstallerCmd.ExitCode != 0 {
		return fmt.Errorf("Invalid exit code from k3s uninstaller command: %d", uninstallerCmd.ExitCode)
	}

	common.LogInfo2Quiet("Removing k3s dependencies")
	return uninstallHelperCommands(context.Background())
}
