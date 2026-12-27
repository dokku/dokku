package scheduler_k3s

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/Masterminds/semver/v3"
	"helm.sh/helm/v3/pkg/release"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

// upgradeMatrixPath is the list of cluster states upgrades are tested from,
// which the scheduler-k3s-upgrade-matrix bats files also read
const upgradeMatrixPath = "../../tests/unit/scheduler-k3s-upgrade-matrix.json"

// hookOnlyKubeVersions holds the published kubeVersion of each chart version
// that an upgrade only passes through because of a step hook, and that
// dependencies.json does not list
var hookOnlyKubeVersions = map[string]string{
	"cert-manager@v1.14.7": ">= 1.22.0-0",
	"cert-manager@v1.15.5": ">= 1.22.0-0",
	"cert-manager@v1.17.4": ">= 1.22.0-0",
	"longhorn@1.6.4":       ">=1.21.0-0",
	"longhorn@1.7.3":       ">=1.21.0-0",
	"longhorn@1.8.2":       ">=1.25.0-0",
	"longhorn@1.9.2":       ">=1.25.0-0",
	"longhorn@1.10.5":      ">=1.25.0-0",
	"longhorn@1.11.2":      ">=1.25.0-0",
}

// upgradeMatrixEntry is a cluster state to upgrade from
type upgradeMatrixEntry struct {
	// IngressClass is the ingress class of the cluster
	IngressClass string `json:"ingress_class"`

	// K3sVersion is the k3s release the cluster starts at
	K3sVersion string `json:"k3s_version"`

	// LetsencryptEmailStag is the email that creates the cluster-issuers release
	LetsencryptEmailStag string `json:"letsencrypt_email_stag"`

	// Name identifies the entry
	Name string `json:"name"`

	// Releases are the bundled charts installed in the cluster
	Releases []upgradeMatrixRelease `json:"releases"`
}

// upgradeMatrixRelease is a bundled chart installed in a cluster state
type upgradeMatrixRelease struct {
	// Namespace is the namespace of the release
	Namespace string `json:"namespace"`

	// ReleaseName is the name of the release
	ReleaseName string `json:"release_name"`

	// Set holds the extra helm values needed to install the version
	Set map[string]string `json:"set"`

	// Version is the installed chart version
	Version string `json:"version"`
}

// loadUpgradeMatrix reads the cluster states upgrades are tested from
func loadUpgradeMatrix(t *testing.T) []upgradeMatrixEntry {
	t.Helper()
	contents, err := os.ReadFile(upgradeMatrixPath)
	if err != nil {
		t.Fatalf("read upgrade matrix: %v", err)
	}

	entries := []upgradeMatrixEntry{}
	if err := json.Unmarshal(contents, &entries); err != nil {
		t.Fatalf("unmarshal upgrade matrix: %v", err)
	}
	if len(entries) == 0 {
		t.Fatalf("the upgrade matrix is empty")
	}
	return entries
}

// upgradeMatrixKubernetesPath returns the start version, the first release of
// each minor in between, and the pinned k3s version
func upgradeMatrixKubernetesPath(t *testing.T, start string) []string {
	t.Helper()
	from, err := parseK3sVersion(start)
	if err != nil {
		t.Fatalf("invalid k3s_version %q: %v", start, err)
	}
	to, err := parseK3sVersion(DefaultK3sVersion)
	if err != nil {
		t.Fatalf("invalid pinned k3s version %q: %v", DefaultK3sVersion, err)
	}
	if !from.LessThan(to) {
		t.Fatalf("k3s_version %s is not below the pinned %s", start, DefaultK3sVersion)
	}

	path := []string{start}
	for minor := from.Minor() + 1; minor < to.Minor(); minor++ {
		path = append(path, fmt.Sprintf("v%d.%d.0+k3s1", from.Major(), minor))
	}
	return append(path, DefaultK3sVersion)
}

// assertNoSkippedMinor fails when a chart moves past a minor version
func assertNoSkippedMinor(t *testing.T, releaseName string, versions []string) {
	t.Helper()
	for i := 1; i < len(versions); i++ {
		from, err := semver.NewVersion(versions[i-1])
		if err != nil {
			t.Fatalf("invalid %s version %q: %v", releaseName, versions[i-1], err)
		}
		to, err := semver.NewVersion(versions[i])
		if err != nil {
			t.Fatalf("invalid %s version %q: %v", releaseName, versions[i], err)
		}
		nextMajor := to.Major() == from.Major()+1 && to.Minor() == 0
		if !nextMajor && (to.Major() != from.Major() || to.Minor() > from.Minor()+1) {
			t.Errorf("%s skips a minor version from %s to %s", releaseName, versions[i-1], versions[i])
		}
	}
}

func TestUpgradeMatrix(t *testing.T) {
	charts := map[string]HelmChart{}
	for _, chart := range HelmCharts {
		charts[chart.ReleaseName] = chart
	}

	names := map[string]bool{}
	for _, entry := range loadUpgradeMatrix(t) {
		if entry.Name == "" || names[entry.Name] {
			t.Errorf("entry name %q is empty or repeated", entry.Name)
		}
		names[entry.Name] = true

		t.Run(entry.Name, func(t *testing.T) {
			if err := validateIngressClass(entry.IngressClass); err != nil {
				t.Fatalf("invalid ingress_class: %v", err)
			}
			if err := validateLetsencryptEmail(entry.LetsencryptEmailStag); err != nil {
				t.Fatalf("invalid letsencrypt_email_stag: %v", err)
			}

			installed := map[string]Release{}
			versions := map[string][]string{}
			for _, entryRelease := range entry.Releases {
				chart, ok := charts[entryRelease.ReleaseName]
				if !ok {
					t.Fatalf("%s is not a bundled chart", entryRelease.ReleaseName)
				}
				if entryRelease.Namespace != chart.Namespace {
					t.Fatalf("%s is in namespace %q, want %q", entryRelease.ReleaseName, entryRelease.Namespace, chart.Namespace)
				}
				installed[entryRelease.ReleaseName] = Release{
					Deployed:  true,
					Name:      entryRelease.ReleaseName,
					Namespace: entryRelease.Namespace,
					Status:    release.StatusDeployed,
					Version:   entryRelease.Version,
				}
				versions[entryRelease.ReleaseName] = []string{entryRelease.Version}
			}

			input := planFixture(HelmCharts, "", installed, hookOnlyKubeVersions)
			input.IngressClass = entry.IngressClass
			input.Clientset = KubernetesClient{DynamicClient: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(
				runtime.NewScheme(),
				map[schema.GroupVersionResource]string{customResourceDefinitionGVR: "CustomResourceDefinitionList"},
			)}

			pathPlans, err := planChartPathPlans(context.Background(), input, upgradeMatrixKubernetesPath(t, entry.K3sVersion))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			for _, plans := range pathPlans {
				for _, plan := range plans {
					if !chartSelectedByIngressClass(plan.Chart, entry.IngressClass) {
						t.Errorf("%s is planned but not selected by ingress class %s", plan.Chart.ReleaseName, entry.IngressClass)
					}
					for _, step := range chartUpgradeSteps(plan) {
						versions[plan.Chart.ReleaseName] = append(versions[plan.Chart.ReleaseName], step.Version)
					}
				}
			}

			for releaseName := range installed {
				reached := versions[releaseName]
				if got := reached[len(reached)-1]; got != charts[releaseName].Version {
					t.Errorf("%s ends at %s, want %s", releaseName, got, charts[releaseName].Version)
				}
			}
			for _, releaseName := range []string{"cert-manager", "longhorn"} {
				assertNoSkippedMinor(t, releaseName, versions[releaseName])
			}
		})
	}
}
