package scheduler_k3s

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Masterminds/semver/v3"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// SystemChartValues describes a system chart release as seen by app charts
type SystemChartValues struct {
	// AppVersion is the release's app version as semver without a leading v,
	// empty when the release is missing or its app version is not semver
	AppVersion string `yaml:"app_version"`

	// Installed is whether a release for the chart exists
	Installed bool `yaml:"installed"`

	// Version is the release's chart version
	Version string `yaml:"version"`
}

// normalizeAppVersion strips a leading v from an app version and drops values
// that are not semver, so that templates can compare versions without the
// render failing on an unexpected value
func normalizeAppVersion(appVersion string) string {
	appVersion = strings.TrimPrefix(strings.TrimSpace(appVersion), "v")
	if appVersion == "" {
		return ""
	}

	if _, err := semver.StrictNewVersion(appVersion); err != nil {
		return ""
	}
	return appVersion
}

// systemChartValues describes every system chart for app charts, using the
// releases found for each chart keyed by release name
func systemChartValues(charts []HelmChart, releases map[string]Release) map[string]SystemChartValues {
	out := map[string]SystemChartValues{}
	for _, chart := range charts {
		release, ok := releases[chart.ReleaseName]
		if !ok || release.Name == "" {
			out[chart.ReleaseName] = SystemChartValues{Installed: false}
			continue
		}

		out[chart.ReleaseName] = SystemChartValues{
			AppVersion: normalizeAppVersion(release.AppVersion),
			Installed:  true,
			Version:    release.Version,
		}
	}
	return out
}

// getSystemChartValues reads the deployed release of every system chart, as a
// failed or pending revision is not serving
func getSystemChartValues() (map[string]SystemChartValues, error) {
	helmAgents := map[string]*HelmAgent{}
	releases := map[string]Release{}
	for _, chart := range HelmCharts {
		helmAgent, ok := helmAgents[chart.Namespace]
		if !ok {
			var err error
			helmAgent, err = NewHelmAgent(chart.Namespace, DevNullPrinter)
			if err != nil {
				return nil, fmt.Errorf("Error creating helm agent: %w", err)
			}
			helmAgents[chart.Namespace] = helmAgent
		}

		release, err := helmAgent.DeployedRevision(chart.ReleaseName)
		if err != nil {
			return nil, fmt.Errorf("Error getting deployed revision for %s: %w", chart.ReleaseName, err)
		}
		releases[chart.ReleaseName] = release
	}

	return systemChartValues(HelmCharts, releases), nil
}

// SystemRequirement is a cluster component an app deploy depends on. A
// requirement is met when any of its APIVersions is served and its
// IngressClass and StorageClass exist.
type SystemRequirement struct {
	// APIVersions are the group versions that satisfy the requirement
	APIVersions []string

	// Fix describes how to install the missing component
	Fix string

	// Gateway is the namespace and name of the Gateway that must exist
	Gateway string

	// GatewayKinds are the Gateway API kinds that must be served
	GatewayKinds []string

	// IngressClass is the IngressClass that must exist
	IngressClass string

	// Reason is why the app needs the component
	Reason string

	// StorageClass is the StorageClass that must exist
	StorageClass string
}

// key identifies a requirement so that duplicates are only reported once
func (r SystemRequirement) key() string {
	parts := []string{strings.Join(r.APIVersions, ","), r.IngressClass, r.StorageClass}
	if len(r.GatewayKinds) > 0 || r.Gateway != "" {
		parts = append(parts, strings.Join(r.GatewayKinds, ","), r.Gateway)
	}
	return strings.Join(parts, "|")
}

// installChartFix describes how to install a built-in chart that can be enabled
func installChartFix(chartName string) string {
	return fmt.Sprintf("Enable and install it with `dokku scheduler-k3s:charts:enable %s` and `dokku scheduler-k3s:ensure-charts`", chartName)
}

// systemChartRequirements lists the cluster components the rendered app
// chart depends on
func systemChartRequirements(values *AppValues, mounts []AppMountPair) []SystemRequirement {
	requirements := []SystemRequirement{}
	seen := map[string]bool{}
	add := func(requirement SystemRequirement) {
		if seen[requirement.key()] {
			return
		}
		seen[requirement.key()] = true
		requirements = append(requirements, requirement)
	}

	processNames := []string{}
	for processName := range values.Processes {
		processNames = append(processNames, processName)
	}
	sort.Strings(processNames)

	ingressClass := values.Global.Network.IngressClass
	for _, processName := range processNames {
		process := values.Processes[processName]
		routed := len(process.Web.Domains) > 0 || len(process.Web.Redirects) > 0
		if routed && ingressClass == "traefik" {
			add(SystemRequirement{
				APIVersions: []string{"traefik.io/v1alpha1", "traefik.containo.us/v1alpha1"},
				Reason:      "the app has domains and the ingress class is traefik",
				Fix:         "Install traefik with `dokku scheduler-k3s:ensure-charts`",
			})
		}
		if routed && ingressClass == "nginx" {
			add(SystemRequirement{
				IngressClass: "nginx",
				Reason:       "the app has domains and the ingress class is nginx",
				Fix:          "Install ingress-nginx with `dokku scheduler-k3s:ensure-charts`",
			})
		}

		if routed && isGatewayClass(ingressClass) {
			add(SystemRequirement{
				GatewayKinds: requiredGatewayKinds(ingressClass),
				Reason:       fmt.Sprintf("the app has domains and the ingress class is %s", ingressClass),
				Fix:          "Use a cluster that provides the Gateway API v1.7.0 CRDs or newer, such as k3s 1.37",
			})
			add(SystemRequirement{
				Gateway: gatewayNamespace(ingressClass) + "/" + GatewayName,
				Reason:  fmt.Sprintf("the app has domains and the ingress class is %s", ingressClass),
				Fix:     "Install it with `dokku scheduler-k3s:ensure-charts`",
			})
		}

		if routed && process.Web.TLS.Enabled && !process.Web.TLS.UseImportedCert {
			add(SystemRequirement{
				APIVersions: []string{"cert-manager.io/v1"},
				Reason:      "the app uses letsencrypt certificates",
				Fix:         installChartFix("cert-manager"),
			})
		}

		if process.Autoscaling.Enabled && process.Autoscaling.Type == "keda" {
			add(SystemRequirement{
				APIVersions: []string{"keda.sh/v1alpha1"},
				Reason:      "the app uses keda autoscaling",
				Fix:         installChartFix("keda"),
			})

			if process.Autoscaling.HttpTrigger.Type == "http" {
				add(SystemRequirement{
					APIVersions: []string{"http.keda.sh/v1alpha1"},
					Reason:      "the app uses an http autoscaling trigger",
					Fix:         installChartFix("keda-add-ons-http"),
				})
			}
		}
	}

	if values.Global.Issuer.Enabled {
		add(SystemRequirement{
			APIVersions: []string{"cert-manager.io/v1"},
			Reason:      "the app uses letsencrypt certificates",
			Fix:         installChartFix("cert-manager"),
		})
	}

	storageClasses := []string{}
	for _, mount := range mounts {
		if mount.Entry == nil || mount.Entry.StorageClass == "" {
			continue
		}
		storageClasses = append(storageClasses, mount.Entry.StorageClass)
	}
	sort.Strings(storageClasses)
	for _, storageClass := range storageClasses {
		add(SystemRequirement{
			StorageClass: storageClass,
			Reason:       fmt.Sprintf("the app mounts storage using the %s storage class", storageClass),
			Fix:          storageClassFix(storageClass),
		})
	}

	return requirements
}

// storageClassFix describes how to provide a missing storage class
func storageClassFix(storageClass string) string {
	if storageClass == "longhorn" {
		return installChartFix("longhorn")
	}
	return "Create the storage class or recreate the storage entry with an existing one"
}

// ServedClusterResources is what the cluster serves that app charts depend on
type ServedClusterResources struct {
	// APIVersions are the served group versions
	APIVersions map[string]bool

	// GatewayKinds are the served Gateway API kinds
	GatewayKinds map[string]bool

	// Gateways are the namespace and name of the existing Gateways
	Gateways map[string]bool

	// IngressClasses are the existing IngressClass names
	IngressClasses map[string]bool

	// StorageClasses are the existing StorageClass names
	StorageClasses map[string]bool
}

// unmetSystemRequirements returns the requirements the cluster does not satisfy
func unmetSystemRequirements(requirements []SystemRequirement, served ServedClusterResources) []SystemRequirement {
	unmet := []SystemRequirement{}
	for _, requirement := range requirements {
		met := true
		if len(requirement.APIVersions) > 0 {
			met = false
			for _, apiVersion := range requirement.APIVersions {
				if served.APIVersions[apiVersion] {
					met = true
					break
				}
			}
		}

		for _, kind := range requirement.GatewayKinds {
			if !served.GatewayKinds[kind] {
				met = false
			}
		}
		if requirement.Gateway != "" && !served.Gateways[requirement.Gateway] {
			met = false
		}
		if requirement.IngressClass != "" && !served.IngressClasses[requirement.IngressClass] {
			met = false
		}
		if requirement.StorageClass != "" && !served.StorageClasses[requirement.StorageClass] {
			met = false
		}

		if !met {
			unmet = append(unmet, requirement)
		}
	}
	return unmet
}

// missingDescription names what a requirement is missing
func (r SystemRequirement) missingDescription() string {
	parts := []string{}
	if len(r.APIVersions) > 0 {
		parts = append(parts, fmt.Sprintf("the %s API", strings.Join(r.APIVersions, " or ")))
	}
	if len(r.GatewayKinds) > 0 {
		parts = append(parts, fmt.Sprintf("%s in the %s API", strings.Join(r.GatewayKinds, " and "), GatewayAPIVersion))
	}
	if r.Gateway != "" {
		parts = append(parts, fmt.Sprintf("the %s Gateway", r.Gateway))
	}
	if r.IngressClass != "" {
		parts = append(parts, fmt.Sprintf("the %s IngressClass", r.IngressClass))
	}
	if r.StorageClass != "" {
		parts = append(parts, fmt.Sprintf("the %s StorageClass", r.StorageClass))
	}
	return strings.Join(parts, " and ")
}

// systemRequirementsError describes every unmet requirement in one error
func systemRequirementsError(appName string, unmet []SystemRequirement) error {
	if len(unmet) == 0 {
		return nil
	}

	lines := []string{fmt.Sprintf("Unable to deploy %s, the cluster is missing components the app needs:", appName)}
	for _, requirement := range unmet {
		lines = append(lines, fmt.Sprintf("- %s requires %s. %s", requirement.Reason, requirement.missingDescription(), requirement.Fix))
	}
	return fmt.Errorf("%s", strings.Join(lines, "\n"))
}

// servedClusterResources reads the API versions, ingress classes and storage
// classes the cluster serves
func servedClusterResources(ctx context.Context, clientset KubernetesClient) (ServedClusterResources, error) {
	served := ServedClusterResources{
		APIVersions:    map[string]bool{},
		GatewayKinds:   map[string]bool{},
		Gateways:       map[string]bool{},
		IngressClasses: map[string]bool{},
		StorageClasses: map[string]bool{},
	}

	groups, err := clientset.Client.Discovery().ServerGroups()
	if err != nil {
		return served, fmt.Errorf("Error listing served api groups: %w", err)
	}
	for _, group := range groups.Groups {
		for _, version := range group.Versions {
			served.APIVersions[version.GroupVersion] = true
		}
	}

	served.GatewayKinds, err = servedGatewayKinds(clientset)
	if err != nil {
		return served, err
	}
	if served.GatewayKinds["Gateway"] {
		gateways, err := clientset.DynamicClient.Resource(gatewayGVR).List(ctx, metav1.ListOptions{})
		if err != nil {
			return served, fmt.Errorf("Error listing gateways: %w", err)
		}
		for _, gateway := range gateways.Items {
			served.Gateways[gateway.GetNamespace()+"/"+gateway.GetName()] = true
		}
	}

	ingressClasses, err := clientset.Client.NetworkingV1().IngressClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return served, fmt.Errorf("Error listing ingress classes: %w", err)
	}
	for _, ingressClass := range ingressClasses.Items {
		served.IngressClasses[ingressClass.Name] = true
	}

	storageClasses, err := clientset.Client.StorageV1().StorageClasses().List(ctx, metav1.ListOptions{})
	if err != nil {
		return served, fmt.Errorf("Error listing storage classes: %w", err)
	}
	for _, storageClass := range storageClasses.Items {
		served.StorageClasses[storageClass.Name] = true
	}

	return served, nil
}

// checkSystemRequirements fails when the cluster is missing a component the
// app chart depends on, before helm installs anything
func checkSystemRequirements(ctx context.Context, clientset KubernetesClient, values *AppValues, mounts []AppMountPair) error {
	requirements := systemChartRequirements(values, mounts)
	if len(requirements) == 0 {
		return nil
	}

	served, err := servedClusterResources(ctx, clientset)
	if err != nil {
		return err
	}

	return systemRequirementsError(values.Global.AppName, unmetSystemRequirements(requirements, served))
}
