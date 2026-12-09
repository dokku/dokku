package scheduler_k3s

import (
	"fmt"
	"slices"
	"strconv"

	"github.com/dokku/dokku/plugins/common"
)

// chartEnabledPropertyPrefix prefixes the global property recording whether an
// operator explicitly enabled or disabled a built-in chart
const chartEnabledPropertyPrefix = "chart-enabled."

// ChartEnabledSource describes where a chart's enabled state came from
type ChartEnabledSource string

const (
	// ChartEnabledSourceProperty means an operator explicitly enabled or disabled the chart
	ChartEnabledSourceProperty ChartEnabledSource = "property"

	// ChartEnabledSourceInstalled means the chart is enabled because its release already exists
	ChartEnabledSourceInstalled ChartEnabledSource = "installed"

	// ChartEnabledSourceDefault means the chart uses its default_enabled value
	ChartEnabledSourceDefault ChartEnabledSource = "default"

	// ChartEnabledSourceIngressClass means the chart is an ingress chart that
	// the ingress-class property does not select
	ChartEnabledSourceIngressClass ChartEnabledSource = "ingress-class"
)

// ingressClassCharts are the charts whose installation is controlled by the
// ingress-class property rather than the enable/disable toggle
var ingressClassCharts = []string{"ingress-nginx", "traefik"}

// chartSelectedByIngressClass reports whether the ingress-class property
// leaves a chart to be installed, which is every chart except the ingress
// chart that ingressClass does not select
func chartSelectedByIngressClass(chart HelmChart, ingressClass string) bool {
	selected, ok := ingressChartPaths[ingressClass]
	if !ok || !slices.Contains(ingressClassCharts, chart.ChartPath) {
		return true
	}
	return chart.ChartPath == selected
}

// ChartEnabledState is the resolved enabled state of a chart
type ChartEnabledState struct {
	// Enabled is whether dokku installs and upgrades the chart
	Enabled bool

	// Source is where the enabled state came from
	Source ChartEnabledSource
}

// chartEnabledProperty returns the global property name holding the explicit
// enabled state for a chart
func chartEnabledProperty(releaseName string) string {
	return chartEnabledPropertyPrefix + releaseName
}

// resolveChartEnabled decides whether a chart is enabled. An explicit property
// value wins. Otherwise a chart that is already installed stays managed, so
// clusters that predate a chart becoming optional keep receiving upgrades.
// Otherwise the chart's default applies.
func resolveChartEnabled(chart HelmChart, propertyValue string, installed bool) (ChartEnabledState, error) {
	if propertyValue != "" {
		enabled, err := strconv.ParseBool(propertyValue)
		if err != nil {
			return ChartEnabledState{}, fmt.Errorf("Invalid %s value %q: %w", chartEnabledProperty(chart.ReleaseName), propertyValue, err)
		}
		return ChartEnabledState{Enabled: enabled, Source: ChartEnabledSourceProperty}, nil
	}

	if installed {
		return ChartEnabledState{Enabled: true, Source: ChartEnabledSourceInstalled}, nil
	}

	return ChartEnabledState{Enabled: chart.DefaultEnabled, Source: ChartEnabledSourceDefault}, nil
}

// chartReportEnabledState resolves the enabled state shown by charts:report.
// It follows resolveChartEnabled, except that the ingress chart the
// ingress-class property does not select is reported as disabled, as chart
// installation skips it.
func chartReportEnabledState(chart HelmChart, propertyValue string, installed bool, ingressClass string) (ChartEnabledState, error) {
	state, err := resolveChartEnabled(chart, propertyValue, installed)
	if err != nil || !state.Enabled {
		return state, err
	}

	if !chartSelectedByIngressClass(chart, ingressClass) {
		return ChartEnabledState{Enabled: false, Source: ChartEnabledSourceIngressClass}, nil
	}

	return state, nil
}

// chartDependents returns the release names of the charts that require
// releaseName, in chart order
func chartDependents(releaseName string, charts []HelmChart) []string {
	dependents := []string{}
	for _, chart := range charts {
		if slices.Contains(chart.Requires, releaseName) {
			dependents = append(dependents, chart.ReleaseName)
		}
	}
	return dependents
}

// chartEnabled resolves the enabled state of a chart from the global property
// store and the deployed revision of its helm release. A release with no
// deployed revision, such as one whose only install failed, is not installed.
func chartEnabled(chart HelmChart, deployedRevision Release) (ChartEnabledState, error) {
	propertyValue := common.PropertyGet("scheduler-k3s", "--global", chartEnabledProperty(chart.ReleaseName))
	return resolveChartEnabled(chart, propertyValue, deployedRevision.Name != "")
}

// validateChartToggle returns an error when a chart cannot be enabled or disabled
func validateChartToggle(chartName string) (HelmChart, error) {
	if chartName == "" {
		return HelmChart{}, fmt.Errorf("Missing chart name")
	}

	chart, err := getHelmChart(chartName)
	if err != nil {
		return HelmChart{}, err
	}

	if slices.Contains(ingressClassCharts, chart.ReleaseName) {
		return HelmChart{}, fmt.Errorf("The %s chart is controlled by the ingress-class property and cannot be enabled or disabled", chart.ReleaseName)
	}

	return chart, nil
}

// CommandChartsEnable enables a built-in chart so that ensure-charts installs it
func CommandChartsEnable(chartName string) error {
	chart, err := validateChartToggle(chartName)
	if err != nil {
		return err
	}

	common.LogInfo2Quiet(fmt.Sprintf("Enabling chart %s", chart.ReleaseName))
	if err := common.PropertyWrite("scheduler-k3s", "--global", chartEnabledProperty(chart.ReleaseName), "true"); err != nil {
		return fmt.Errorf("Unable to write property: %w", err)
	}

	common.LogVerbose("Run scheduler-k3s:ensure-charts to install the chart")
	return nil
}

// CommandChartsDisable disables a built-in chart so that ensure-charts stops
// installing and upgrading it. An installed release is left in place.
func CommandChartsDisable(chartName string) error {
	chart, err := validateChartToggle(chartName)
	if err != nil {
		return err
	}

	common.LogInfo2Quiet(fmt.Sprintf("Disabling chart %s", chart.ReleaseName))
	if err := common.PropertyWrite("scheduler-k3s", "--global", chartEnabledProperty(chart.ReleaseName), "false"); err != nil {
		return fmt.Errorf("Unable to write property: %w", err)
	}

	common.LogVerbose("An installed release is not removed, and dokku will no longer upgrade it")
	for _, dependent := range chartDependents(chart.ReleaseName, HelmCharts) {
		common.LogWarn(fmt.Sprintf("Chart %s requires %s, and ensure-charts will fail to install or upgrade it while %s is disabled. Disable %s as well with 'scheduler-k3s:charts:disable %s'", dependent, chart.ReleaseName, chart.ReleaseName, dependent, dependent))
	}
	return nil
}

// chartReleaseStateForReport returns the deployed and newest revisions of a
// chart's release, returning an empty state when the cluster cannot be
// reached so that reports still render without a running cluster
func chartReleaseStateForReport(chart HelmChart) ReleaseState {
	if !common.FileExists(getComputedKubeconfigPath()) {
		return ReleaseState{}
	}

	helmAgent, err := NewHelmAgent(chart.Namespace, DevNullPrinter)
	if err != nil {
		return ReleaseState{}
	}

	state, err := helmAgent.ReleaseState(chart.ReleaseName)
	if err != nil {
		return ReleaseState{}
	}

	return state
}

// chartReleaseStatusForReport returns the status of the newest revision of a
// chart's release, such as deployed, failed or pending-upgrade, or an empty
// string when the release does not exist
func chartReleaseStatusForReport(state ReleaseState) string {
	if state.Latest.Name == "" {
		return ""
	}
	return string(state.Latest.Status)
}
