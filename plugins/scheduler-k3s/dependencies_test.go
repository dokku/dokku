package scheduler_k3s

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Masterminds/semver/v3"
)

func TestDependenciesParse(t *testing.T) {
	dependencies, err := parseDependencies(dependenciesJSON)
	if err != nil {
		t.Fatalf("unexpected error parsing dependencies.json: %v", err)
	}

	if len(dependencies.Charts) == 0 {
		t.Fatalf("expected at least one chart")
	}

	if _, err := parseK3sVersion(dependencies.K3s.Version); err != nil {
		t.Errorf("k3s version %q is not a k3s release tag: %v", dependencies.K3s.Version, err)
	}

	if DefaultK3sVersion != dependencies.K3s.Version {
		t.Errorf("DefaultK3sVersion = %q, want %q", DefaultK3sVersion, dependencies.K3s.Version)
	}
}

func TestDependenciesParseRejectsInvalidJSON(t *testing.T) {
	if _, err := parseDependencies([]byte("{")); err == nil {
		t.Fatalf("expected an error parsing invalid json")
	}
}

func TestDependenciesCharts(t *testing.T) {
	seen := map[string]bool{}
	for _, chart := range HelmCharts {
		t.Run(chart.ReleaseName, func(t *testing.T) {
			if chart.ReleaseName == "" || chart.ChartPath == "" || chart.Namespace == "" || chart.RepoURL == "" {
				t.Fatalf("chart is missing required fields: %+v", chart)
			}

			if seen[chart.ReleaseName] {
				t.Fatalf("duplicate chart release name %q", chart.ReleaseName)
			}
			seen[chart.ReleaseName] = true

			if !strings.HasPrefix(chart.RepoURL, "https://") && !strings.HasPrefix(chart.RepoURL, "oci://") {
				t.Errorf("repo url %q must use https or oci", chart.RepoURL)
			}

			if _, err := semver.NewVersion(chart.Version); err != nil {
				t.Errorf("version %q is not valid semver: %v", chart.Version, err)
			}

			if chart.Timeout != "" {
				if _, err := time.ParseDuration(chart.Timeout); err != nil {
					t.Errorf("timeout %q is not a valid duration: %v", chart.Timeout, err)
				}
			}

			if _, err := templates.ReadFile(fmt.Sprintf("templates/helm-config/%s.yaml", chart.ReleaseName)); err != nil {
				t.Errorf("missing values file for chart: %v", err)
			}
		})
	}
}

func TestDependenciesChartHooksMatchCharts(t *testing.T) {
	for releaseName, hooks := range ChartHooks {
		var chart *HelmChart
		for i := range HelmCharts {
			if HelmCharts[i].ReleaseName == releaseName {
				chart = &HelmCharts[i]
			}
		}
		if chart == nil {
			t.Errorf("chart hooks registered for unknown chart %q", releaseName)
			continue
		}

		pinned, err := semver.NewVersion(chart.Version)
		if err != nil {
			t.Fatalf("invalid pinned version %q for %s: %v", chart.Version, releaseName, err)
		}

		for _, hook := range hooks {
			hookVersion, err := semver.NewVersion(hook.TargetVersion)
			if err != nil {
				t.Errorf("invalid hook version %q for %s: %v", hook.TargetVersion, releaseName, err)
				continue
			}
			if hookVersion.GreaterThan(pinned) {
				t.Errorf("hook version %s for %s is newer than the pinned version %s", hook.TargetVersion, releaseName, chart.Version)
			}
		}
	}
}

func TestDependenciesManifests(t *testing.T) {
	if len(KubernetesManifests) == 0 {
		t.Fatalf("expected at least one manifest")
	}

	for _, manifest := range KubernetesManifests {
		if !strings.HasPrefix(manifest.Path, "https://") {
			t.Errorf("manifest url %q must use https", manifest.Path)
		}
		if !strings.Contains(manifest.Path, "v"+manifest.Version) {
			t.Errorf("manifest url %q does not reference version %s", manifest.Path, manifest.Version)
		}
		if manifest.Name == "system-upgrade-controller" && !manifest.K3sOnly {
			t.Errorf("manifest url %q of system-upgrade-controller is not k3s_only", manifest.Path)
		}
	}
}

func TestExpandManifests(t *testing.T) {
	manifests := expandManifests([]ManifestDependency{
		{Name: "first", Version: "1.0.0", URLs: []string{"https://example.com/a.yaml", "https://example.com/b.yaml"}},
		{Name: "second", Version: "2.0.0", URLs: []string{"https://example.com/c.yaml"}, K3sOnly: true},
	})

	want := []Manifest{
		{Name: "first", Version: "1.0.0", Path: "https://example.com/a.yaml"},
		{Name: "first", Version: "1.0.0", Path: "https://example.com/b.yaml"},
		{Name: "second", Version: "2.0.0", Path: "https://example.com/c.yaml", K3sOnly: true},
	}

	if len(manifests) != len(want) {
		t.Fatalf("got %d manifests, want %d", len(manifests), len(want))
	}
	for i := range want {
		if manifests[i] != want[i] {
			t.Errorf("manifest %d = %+v, want %+v", i, manifests[i], want[i])
		}
	}
}

func TestK3sInstallerEnv(t *testing.T) {
	env := k3sInstallerEnv("v1.36.7+k3s1", "sometoken")
	if got := env["INSTALL_K3S_VERSION"]; got != "v1.36.7+k3s1" {
		t.Errorf("INSTALL_K3S_VERSION = %q, want %q", got, "v1.36.7+k3s1")
	}
	if got := env["K3S_TOKEN"]; got != "sometoken" {
		t.Errorf("K3S_TOKEN = %q, want %q", got, "sometoken")
	}
	if len(env) != 2 {
		t.Errorf("expected only INSTALL_K3S_VERSION and K3S_TOKEN to be set, got %v", env)
	}
}

func TestDependenciesKubeVersions(t *testing.T) {
	kubeVersionPattern := regexp.MustCompile(`^>=1\.\d+\.0-0$`)
	floor := semver.MustParse("1.26.0")

	for _, chart := range HelmCharts {
		t.Run(chart.ReleaseName, func(t *testing.T) {
			versions := chartVersions(chart)
			var previousVersion *semver.Version
			var previousMinimum *semver.Version
			for _, candidate := range versions {
				if !kubeVersionPattern.MatchString(candidate.KubeVersion) {
					t.Fatalf("%s kube_version %q must look like >=1.NN.0-0", candidate.Version, candidate.KubeVersion)
				}

				version, err := semver.NewVersion(candidate.Version)
				if err != nil {
					t.Fatalf("version %q is not valid semver: %v", candidate.Version, err)
				}

				minimum := semver.MustParse(strings.TrimPrefix(strings.TrimSuffix(candidate.KubeVersion, "-0"), ">="))
				if previousVersion != nil {
					if !version.LessThan(previousVersion) {
						t.Errorf("fallback %s must be older than %s", version, previousVersion)
					}
					if !minimum.LessThan(previousMinimum) {
						t.Errorf("fallback %s requires Kubernetes %s, which does not extend support below %s", version, minimum, previousMinimum)
					}
				}
				previousVersion = version
				previousMinimum = minimum
			}

			if !isGatewayOnlyChart(chart.ReleaseName) && previousMinimum.GreaterThan(floor) {
				t.Errorf("oldest version requires Kubernetes %s, above the supported floor of %s", previousMinimum, floor)
			}
		})
	}
}

func TestDependenciesChartRequirementsExist(t *testing.T) {
	positions := map[string]int{}
	for i, chart := range HelmCharts {
		positions[chart.ReleaseName] = i
	}

	for i, chart := range HelmCharts {
		for _, required := range chart.Requires {
			position, ok := positions[required]
			if !ok {
				t.Errorf("chart %s requires unknown chart %q", chart.ReleaseName, required)
				continue
			}
			if required == chart.ReleaseName {
				t.Errorf("chart %s requires itself", chart.ReleaseName)
			}
			if position > i {
				t.Errorf("chart %s requires %s, which is installed after it", chart.ReleaseName, required)
			}
		}
	}
}

func TestDependenciesKedaAddOnsHttpRequiresKeda(t *testing.T) {
	chart, err := getHelmChart("keda-add-ons-http")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(chart.Requires) != 1 || chart.Requires[0] != "keda" {
		t.Errorf("keda-add-ons-http requires %v, want [keda]", chart.Requires)
	}
}
