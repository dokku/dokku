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
)

// ingressClassCharts are the charts whose installation is controlled by the
// ingress-class property rather than the enable/disable toggle
var ingressClassCharts = []string{"ingress-nginx", "traefik"}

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
	return nil
}

// chartInstalledForReport reports whether a chart's release has a deployed
// revision, returning
// false when the cluster cannot be reached so that reports still render
// without a running cluster
func chartInstalledForReport(chart HelmChart) bool {
	if !common.FileExists(getComputedKubeconfigPath()) {
		return false
	}

	helmAgent, err := NewHelmAgent(chart.Namespace, DevNullPrinter)
	if err != nil {
		return false
	}

	revision, err := helmAgent.DeployedRevision(chart.ReleaseName)
	if err != nil {
		return false
	}

	return revision.Name != ""
}
