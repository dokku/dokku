package scheduler_k3s

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

// dependenciesJSON is the pinned set of k3s, helm chart and manifest versions
// that the scheduler-k3s plugin installs. It is kept in a data file so that
// automated version bumps only need to edit json.
//
//go:embed dependencies.json
var dependenciesJSON []byte

// Dependencies is the parsed form of dependencies.json
type Dependencies struct {
	// K3s is the pinned k3s release
	K3s K3sDependency `json:"k3s"`

	// Charts is the ordered list of helm charts installed into the cluster
	Charts []HelmChart `json:"charts"`

	// Manifests is the ordered list of plain manifest bundles applied to the cluster
	Manifests []ManifestDependency `json:"manifests"`
}

// K3sDependency is the pinned k3s release
type K3sDependency struct {
	// Version is the k3s release passed to the installer as INSTALL_K3S_VERSION
	Version string `json:"version"`
}

// ManifestDependency is a versioned bundle of manifests published by a single
// upstream repository
type ManifestDependency struct {
	// Name is the name of the manifest bundle
	Name string `json:"name"`

	// Repo is the GitHub repository the manifests are released from
	Repo string `json:"repo"`

	// Version is the pinned release of the manifests
	Version string `json:"version"`

	// URLs are the manifest files to apply, in order
	URLs []string `json:"urls"`

	// K3sOnly is whether the bundle is only applied to clusters where every
	// node runs k3s
	K3sOnly bool `json:"k3s_only,omitempty"`
}

// Manifest is a single manifest file applied to the cluster
type Manifest struct {
	// Name is the name of the manifest bundle the file belongs to
	Name string

	// Version is the pinned release of the manifest bundle
	Version string

	// Path is the url of the manifest file
	Path string

	// K3sOnly is whether the bundle is only applied to clusters where every
	// node runs k3s
	K3sOnly bool
}

// HelmChart is a helm chart installed into the cluster by dokku
type HelmChart struct {
	// ChartPath is the name of the chart within its repository
	ChartPath string `json:"chart_path"`

	// CRDGroups limits the CRDs dokku applies for the chart to these API
	// groups, when set, for a chart that bundles CRDs owned by something else
	CRDGroups []string `json:"crd_groups,omitempty"`

	// CreateNamespace is whether dokku creates the release namespace
	CreateNamespace bool `json:"create_namespace"`

	// DefaultEnabled is whether the chart is installed when an operator has
	// neither enabled nor disabled it and it is not already installed
	DefaultEnabled bool `json:"default_enabled"`

	// Fallbacks are older chart versions, newest first, installed when the
	// cluster's Kubernetes version is below the range for Version
	Fallbacks []HelmChartVersion `json:"fallbacks"`

	// KubeVersion is the Kubernetes version range Version is installed on
	KubeVersion string `json:"kube_version"`

	// Namespace is the namespace the release is installed into
	Namespace string `json:"namespace"`

	// ReleaseName is the name of the helm release
	ReleaseName string `json:"release_name"`

	// RepoURL is the url of the helm repository, or the oci:// url of the
	// registry path that holds the chart
	RepoURL string `json:"repo_url"`

	// Requires are the release names of charts that must be enabled, and
	// deployed or installed in the same run, for this chart to be installed
	Requires []string `json:"requires,omitempty"`

	// Timeout is how long each install or upgrade of the chart may take,
	// defaulting to defaultChartTimeout when empty
	Timeout string `json:"timeout,omitempty"`

	// UpgradeCRDs is whether the chart's CRDs are applied before each upgrade.
	// Helm only creates CRDs on install and never updates them.
	UpgradeCRDs bool `json:"upgrade_crds,omitempty"`

	// Version is the pinned chart version
	Version string `json:"version"`
}

// defaultChartTimeout is how long a chart install or upgrade may take when
// the chart does not set a timeout
const defaultChartTimeout = "300s"

// HelmChartVersion is a chart version along with the Kubernetes version range
// it is installed on
type HelmChartVersion struct {
	// KubeVersion is the Kubernetes version range the chart version is installed on
	KubeVersion string `json:"kube_version"`

	// Version is the chart version
	Version string `json:"version"`
}

var (
	// DefaultK3sVersion is the k3s release installed by scheduler-k3s:initialize
	DefaultK3sVersion string

	// HelmCharts is the ordered list of helm charts installed into the cluster
	HelmCharts []HelmChart

	// KubernetesManifests is the ordered list of manifest files applied to the cluster
	KubernetesManifests []Manifest
)

func init() {
	dependencies, err := parseDependencies(dependenciesJSON)
	if err != nil {
		panic(err)
	}

	DefaultK3sVersion = dependencies.K3s.Version
	HelmCharts = dependencies.Charts
	KubernetesManifests = expandManifests(dependencies.Manifests)
}

// parseDependencies parses the contents of dependencies.json
func parseDependencies(data []byte) (Dependencies, error) {
	dependencies := Dependencies{}
	if err := json.Unmarshal(data, &dependencies); err != nil {
		return dependencies, fmt.Errorf("Unable to parse scheduler-k3s dependencies: %w", err)
	}

	return dependencies, nil
}

// expandManifests flattens manifest bundles into one Manifest per file,
// preserving the order the files must be applied in
func expandManifests(bundles []ManifestDependency) []Manifest {
	manifests := []Manifest{}
	for _, bundle := range bundles {
		for _, url := range bundle.URLs {
			manifests = append(manifests, Manifest{
				Name:    bundle.Name,
				Version: bundle.Version,
				Path:    url,
				K3sOnly: bundle.K3sOnly,
			})
		}
	}

	return manifests
}
