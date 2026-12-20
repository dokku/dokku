package scheduler_k3s

import (
	"strings"

	"github.com/dokku/dokku/plugins/common"
)

// TriggerBackupAppExport exports the app's scheduler-k3s properties into the backup scope dir.
func TriggerBackupAppExport(appName string, scopeDir string) error {
	return common.BackupPropertyExport("scheduler-k3s", appName, scopeDir, "")
}

// TriggerBackupAppImport restores the app's scheduler-k3s properties from the backup scope dir.
func TriggerBackupAppImport(appName string, scopeDir string) error {
	return common.BackupPropertyImport("scheduler-k3s", appName, scopeDir)
}

// TriggerBackupGlobalExport exports the global scheduler-k3s properties into
// the backup scope dir. Pending chart hooks are left out, and an optional chart
// that is enabled only because it is installed is exported as explicitly
// enabled, so the restored host manages the same charts. The ingress-class of
// a host with a cluster is always exported, as the default can differ between
// dokku versions.
func TriggerBackupGlobalExport(scopeDir string) error {
	properties, err := common.PropertyGetAll("scheduler-k3s", "--global")
	if err != nil {
		return err
	}

	properties = backupGlobalProperties(properties, HelmCharts, func(chart HelmChart) bool {
		return chartReleaseStateForReport(chart).Deployed.Name != ""
	})
	return common.BackupPropertyExportValues("scheduler-k3s", "--global", scopeDir, "", backupIngressClass(properties))
}

// backupIngressClass adds the ingress-class in use to the properties to
// export, when this host has a cluster that relies on the default
func backupIngressClass(properties map[string]string) map[string]string {
	if properties["ingress-class"] == "" && kubeconfigExists() {
		properties["ingress-class"] = getComputedIngressClass()
	}
	return properties
}

// TriggerBackupGlobalImport restores the global scheduler-k3s properties from
// the backup scope dir. A backup without an ingress-class may come from a
// dokku version that defaulted to nginx, so nginx is recorded, unless this
// host already has an ingress-class or a cluster.
func TriggerBackupGlobalImport(scopeDir string) error {
	if err := common.BackupPropertyImport("scheduler-k3s", "--global", scopeDir); err != nil {
		return err
	}

	if !common.FileExists(common.BackupRecipePath("scheduler-k3s", scopeDir)) {
		return nil
	}
	if getGlobalIngressClass() != "" || kubeconfigExists() {
		return nil
	}
	return common.PropertyWrite("scheduler-k3s", "--global", "ingress-class", IngressClassNginx)
}

// backupGlobalProperties returns the global properties to export. It drops
// the pending chart hooks, which belong to the source cluster's helm
// releases, and records an explicit chart-enabled value for each optional
// chart that has no property but is installed.
func backupGlobalProperties(properties map[string]string, charts []HelmChart, installed func(HelmChart) bool) map[string]string {
	exported := make(map[string]string, len(properties))
	for key, value := range properties {
		if strings.HasPrefix(key, chartPendingHooksPropertyPrefix) {
			continue
		}
		exported[key] = value
	}

	for _, chart := range charts {
		if chart.DefaultEnabled || isIngressClassChart(chart.ReleaseName) {
			continue
		}

		property := chartEnabledProperty(chart.ReleaseName)
		if _, ok := exported[property]; ok {
			continue
		}

		if installed(chart) {
			exported[property] = "true"
		}
	}

	return exported
}
