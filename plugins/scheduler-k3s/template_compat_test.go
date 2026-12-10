package scheduler_k3s

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
)

// capabilitiesWith returns helm's default capabilities with extra served API versions
func capabilitiesWith(apiVersions ...string) *chartutil.Capabilities {
	versions := append(chartutil.VersionSet{}, chartutil.DefaultCapabilities.APIVersions...)
	versions = append(versions, apiVersions...)
	return &chartutil.Capabilities{
		APIVersions: versions,
		HelmVersion: chartutil.DefaultCapabilities.HelmVersion,
		KubeVersion: chartutil.DefaultCapabilities.KubeVersion,
	}
}

// renderAppTemplate renders a single app chart template alongside the helpers
// and returns its decoded documents
func renderAppTemplate(t *testing.T, templateName string, values map[string]interface{}, capabilities *chartutil.Capabilities) []map[string]interface{} {
	t.Helper()

	chartDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(chartDir, "templates"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(chartDir, "Chart.yaml"), []byte("apiVersion: v2\nname: test\nversion: 0.0.1\n"), 0o644); err != nil {
		t.Fatalf("write Chart.yaml: %v", err)
	}

	for _, name := range []string{templateName + ".yaml", "_helpers.tpl"} {
		contents, err := templates.ReadFile("templates/chart/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(chartDir, "templates", name), contents, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	loaded, err := loader.Load(chartDir)
	if err != nil {
		t.Fatalf("load chart: %v", err)
	}

	renderValues, err := chartutil.ToRenderValues(loaded, values, chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, capabilities)
	if err != nil {
		t.Fatalf("ToRenderValues: %v", err)
	}

	rendered, err := engine.Render(loaded, renderValues)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	manifest := rendered["test/templates/"+templateName+".yaml"]
	docs := []map[string]interface{}{}
	decoder := yaml.NewDecoder(strings.NewReader(manifest))
	for {
		var doc map[string]interface{}
		if err := decoder.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatalf("yaml decode failed: %v\nrendered:\n%s", err, manifest)
		}
		if doc != nil {
			docs = append(docs, doc)
		}
	}
	return docs
}

// withTraefikAppVersion records an installed traefik release in the values
func withTraefikAppVersion(values map[string]interface{}, appVersion string) map[string]interface{} {
	global := values["global"].(map[string]interface{})
	global["system_charts"] = map[string]interface{}{
		"traefik": map[string]interface{}{
			"installed":   true,
			"version":     "irrelevant",
			"app_version": appVersion,
		},
	}
	return values
}

// webOf returns the web section of the web process in ingress route values
func webOf(values map[string]interface{}) map[string]interface{} {
	return values["processes"].(map[string]interface{})["web"].(map[string]interface{})["web"].(map[string]interface{})
}

func TestIngressRouteWildcardFollowsInstalledTraefikVersion(t *testing.T) {
	cases := []struct {
		name       string
		appVersion string
		installed  bool
		want       string
	}{
		{name: "traefik v2", appVersion: "2.10.6", installed: true, want: "HostRegexp(`{subdomain:[^.]+}.example.com`)"},
		{name: "traefik v3.0", appVersion: "3.0.0", installed: true, want: "HostRegexp(`^[^.]+\\.example\\.com$`)"},
		{name: "traefik v3.8", appVersion: "3.8.0", installed: true, want: "HostRegexp(`^[^.]+\\.example\\.com$`)"},
		{name: "traefik prerelease", appVersion: "3.0.0-rc1", installed: true, want: "HostRegexp(`^[^.]+\\.example\\.com$`)"},
		{name: "unknown app version", appVersion: "", installed: true, want: "HostRegexp(`^[^.]+\\.example\\.com$`)"},
		{name: "traefik not installed", appVersion: "2.10.6", installed: false, want: "HostRegexp(`^[^.]+\\.example\\.com$`)"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			values := withTraefikAppVersion(testIngressRouteValues(false), tc.appVersion)
			values["global"].(map[string]interface{})["system_charts"].(map[string]interface{})["traefik"].(map[string]interface{})["installed"] = tc.installed
			webOf(values)["domains"] = []interface{}{map[string]interface{}{"name": "*.example.com"}}

			docs := renderAppTemplate(t, "ingress-route", values, nil)
			routes := findDocByName(t, docs, "myapp-web-http-80-5000")["spec"].(map[string]interface{})["routes"].([]interface{})
			if got := routes[0].(map[string]interface{})["match"]; got != tc.want {
				t.Fatalf("match = %#v, want %q", got, tc.want)
			}
		})
	}
}

func TestIngressRouteWildcardUsesV2SyntaxWhenOnlyV2CRDsAreServed(t *testing.T) {
	values := testIngressRouteValues(false)
	webOf(values)["domains"] = []interface{}{map[string]interface{}{"name": "*.example.com"}}

	docs := renderAppTemplate(t, "ingress-route", values, capabilitiesWith("traefik.containo.us/v1alpha1"))
	routes := findDocByName(t, docs, "myapp-web-http-80-5000")["spec"].(map[string]interface{})["routes"].([]interface{})
	want := "HostRegexp(`{subdomain:[^.]+}.example.com`)"
	if got := routes[0].(map[string]interface{})["match"]; got != want {
		t.Fatalf("match = %#v, want %q", got, want)
	}
}

func TestIngressRoutePathRoutesMatchWildcardDomains(t *testing.T) {
	cases := []struct {
		appVersion string
		want       string
	}{
		{appVersion: "2.10.6", want: "HostRegexp(`{subdomain:[^.]+}.example.com`) && PathPrefix(`/api`)"},
		{appVersion: "3.8.0", want: "HostRegexp(`^[^.]+\\.example\\.com$`) && PathPrefix(`/api`)"},
	}

	for _, tc := range cases {
		t.Run(tc.appVersion, func(t *testing.T) {
			values := withTraefikAppVersion(testIngressRouteValues(false), tc.appVersion)
			webOf(values)["domains"] = []interface{}{map[string]interface{}{"name": "*.example.com"}}
			priorities := wildcardRoutePriorities([]GlobalRoute{{Path: "/api"}})
			values["global"].(map[string]interface{})["network"].(map[string]interface{})["routes"] = []interface{}{
				map[string]interface{}{"path": "/api", "process": "api", "port": 5000, "slug": "api", "priority": priorities[0]},
			}

			docs := renderAppTemplate(t, "ingress-route", values, nil)
			routes := findDocByName(t, docs, "myapp-web-http-80-5000")["spec"].(map[string]interface{})["routes"].([]interface{})
			if got := routes[0].(map[string]interface{})["match"]; got != tc.want {
				t.Fatalf("match = %#v, want %q", got, tc.want)
			}
			if got := routes[0].(map[string]interface{})["priority"]; got != priorities[0] {
				t.Fatalf("priority = %#v, want %d", got, priorities[0])
			}
			if priorities[0] >= len("Host(`app.example.com`)") {
				t.Fatalf("priority %d is not below the exact-host rule length", priorities[0])
			}
		})
	}
}

func TestTraefikTemplatesPickServedAPIVersion(t *testing.T) {
	cases := []struct {
		name         string
		capabilities *chartutil.Capabilities
		want         string
	}{
		{name: "no traefik CRDs served", capabilities: nil, want: "traefik.io/v1alpha1"},
		{name: "traefik.io served", capabilities: capabilitiesWith("traefik.io/v1alpha1"), want: "traefik.io/v1alpha1"},
		{name: "only traefik.containo.us served", capabilities: capabilitiesWith("traefik.containo.us/v1alpha1"), want: "traefik.containo.us/v1alpha1"},
		{name: "both groups served", capabilities: capabilitiesWith("traefik.containo.us/v1alpha1", "traefik.io/v1alpha1"), want: "traefik.io/v1alpha1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for _, templateName := range []string{"ingress-route", "compression-middleware", "https-redirect-middleware"} {
				values := testIngressRouteValues(true)
				docs := renderAppTemplate(t, templateName, values, tc.capabilities)
				if len(docs) == 0 {
					t.Fatalf("%s rendered no documents", templateName)
				}
				for _, doc := range docs {
					if doc["apiVersion"] != tc.want {
						t.Errorf("%s apiVersion = %v, want %s", templateName, doc["apiVersion"], tc.want)
					}
				}
			}
		})
	}
}

// ingressRouteValues returns nginx ingress values with a single path route
func ingressRouteValues(path string) map[string]interface{} {
	values := testIngressRouteValues(false)
	global := values["global"].(map[string]interface{})
	global["network"] = map[string]interface{}{
		"ingress_class": "nginx",
		"routes": []interface{}{
			map[string]interface{}{"path": path, "process": "api", "port": 5000, "slug": "api"},
		},
	}
	webOf(values)["domains"] = []interface{}{map[string]interface{}{"name": "app.example.com", "slug": "app-example-com"}}
	return values
}

func TestIngressRoutePathTypeFollowsPathCharacters(t *testing.T) {
	cases := []struct {
		path string
		want string
	}{
		{path: "/api", want: "Prefix"},
		{path: "/api/v1.2_beta-3", want: "Prefix"},
		{path: "/~user", want: "ImplementationSpecific"},
		{path: "/api@v1", want: "ImplementationSpecific"},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			docs := renderAppTemplate(t, "ingress", ingressRouteValues(tc.path), nil)
			found := false
			for _, doc := range docs {
				rules := doc["spec"].(map[string]interface{})["rules"].([]interface{})
				paths := rules[0].(map[string]interface{})["http"].(map[string]interface{})["paths"].([]interface{})
				for _, entry := range paths {
					path := entry.(map[string]interface{})
					if path["path"] != tc.path {
						continue
					}
					found = true
					if path["pathType"] != tc.want {
						t.Errorf("pathType = %v, want %s", path["pathType"], tc.want)
					}
				}
			}
			if !found {
				t.Fatalf("path %s was not rendered", tc.path)
			}
		})
	}
}

// certificateValues returns values that render a letsencrypt certificate
func certificateValues() map[string]interface{} {
	values := testIngressRouteValues(true)
	webOf(values)["tls"] = map[string]interface{}{
		"enabled":           true,
		"use_imported_cert": false,
		"issuer_name":       "letsencrypt-prod",
	}
	return values
}

func TestCertificateSetsRotationExplicitly(t *testing.T) {
	docs := renderAppTemplate(t, "certificate", certificateValues(), capabilitiesWith("cert-manager.io/v1"))
	if len(docs) != 1 {
		t.Fatalf("expected 1 certificate, got %d", len(docs))
	}

	spec := docs[0]["spec"].(map[string]interface{})
	if got := spec["privateKey"].(map[string]interface{})["rotationPolicy"]; got != "Always" {
		t.Errorf("rotationPolicy = %v, want Always", got)
	}
	if got := spec["revisionHistoryLimit"]; got != 1 {
		t.Errorf("revisionHistoryLimit = %v, want 1", got)
	}
}

func TestCertManagerTemplatesRenderNothingWithoutCertManager(t *testing.T) {
	if docs := renderAppTemplate(t, "certificate", certificateValues(), nil); len(docs) != 0 {
		t.Errorf("expected no certificate without cert-manager, got %d documents", len(docs))
	}

	values := certificateValues()
	values["global"].(map[string]interface{})["issuer"] = map[string]interface{}{
		"enabled":       true,
		"name":          "issuer",
		"email":         "admin@example.com",
		"server":        "https://acme.example.com",
		"ingress_class": "nginx",
	}
	if docs := renderAppTemplate(t, "issuer", values, nil); len(docs) != 0 {
		t.Errorf("expected no issuer without cert-manager, got %d documents", len(docs))
	}
	if docs := renderAppTemplate(t, "issuer", values, capabilitiesWith("cert-manager.io/v1")); len(docs) != 1 {
		t.Errorf("expected an issuer with cert-manager, got %d documents", len(docs))
	}
}

// scaledObjectValues returns values rendering a keda ScaledObject
func scaledObjectValues(hpaName string) map[string]interface{} {
	autoscaling := map[string]interface{}{
		"enabled":                  true,
		"type":                     "keda",
		"min_replicas":             1,
		"max_replicas":             3,
		"cooldown_period_seconds":  300,
		"polling_interval_seconds": 30,
		"triggers": []interface{}{
			map[string]interface{}{"name": "cpu", "type": "cpu", "metricType": "Utilization", "metadata": map[string]interface{}{"value": "50"}},
		},
	}
	if hpaName != "" {
		autoscaling["hpa_name"] = hpaName
	}

	return map[string]interface{}{
		"global": map[string]interface{}{
			"app_name":      "myapp",
			"namespace":     "myns",
			"deployment_id": "1",
		},
		"processes": map[string]interface{}{
			"web": map[string]interface{}{
				"replicas":    1,
				"autoscaling": autoscaling,
			},
		},
	}
}

func TestScaledObjectRendersHPANameOverride(t *testing.T) {
	keda := capabilitiesWith("keda.sh/v1alpha1")

	docs := renderAppTemplate(t, "keda-scaled-object", scaledObjectValues(""), keda)
	if len(docs) != 1 {
		t.Fatalf("expected 1 scaled object, got %d", len(docs))
	}
	spec := docs[0]["spec"].(map[string]interface{})
	if _, ok := spec["advanced"]; ok {
		t.Errorf("expected no advanced section without an hpa name, got %#v", spec["advanced"])
	}
	trigger := spec["triggers"].([]interface{})[0].(map[string]interface{})
	if trigger["metricType"] != "Utilization" {
		t.Errorf("metricType = %v, want Utilization", trigger["metricType"])
	}

	docs = renderAppTemplate(t, "keda-scaled-object", scaledObjectValues("keda-hpa-short-abcdef12"), keda)
	spec = docs[0]["spec"].(map[string]interface{})
	name := spec["advanced"].(map[string]interface{})["horizontalPodAutoscalerConfig"].(map[string]interface{})["name"]
	if name != "keda-hpa-short-abcdef12" {
		t.Errorf("hpa name = %v", name)
	}
}

// cronJobValues returns the values for a single cron process
func cronJobValues() map[string]interface{} {
	return map[string]interface{}{
		"global": map[string]interface{}{
			"app_name":      "demo",
			"deployment_id": "1",
			"namespace":     "default",
			"image": map[string]interface{}{
				"name": "dokku/demo:latest",
				"type": "dockerfile",
			},
		},
		"processes": map[string]interface{}{
			"cron-task": map[string]interface{}{
				"args": []interface{}{"echo", "hi"},
				"cron": map[string]interface{}{
					"concurrency_policy": "Allow",
					"hash":               "abc",
					"id":                 "task",
					"schedule":           "* * * * *",
					"suffix":             "abc",
					"suspend":            false,
				},
			},
		},
	}
}

func TestCronJobRetriesDisruptedPods(t *testing.T) {
	docs := renderAppTemplate(t, "cron-job", cronJobValues(), nil)
	if len(docs) != 1 {
		t.Fatalf("expected 1 cron job, got %d", len(docs))
	}

	spec := docs[0]["spec"].(map[string]interface{})
	if got := spec["startingDeadlineSeconds"]; got != 300 {
		t.Errorf("startingDeadlineSeconds = %v, want 300", got)
	}

	jobSpec := spec["jobTemplate"].(map[string]interface{})["spec"].(map[string]interface{})
	if got := jobSpec["backoffLimit"]; got != 0 {
		t.Errorf("backoffLimit = %v, want 0", got)
	}
	policy, ok := jobSpec["podFailurePolicy"].(map[string]interface{})
	if !ok {
		t.Fatalf("expected a podFailurePolicy, got %#v", jobSpec["podFailurePolicy"])
	}
	rule := policy["rules"].([]interface{})[0].(map[string]interface{})
	if rule["action"] != "Ignore" {
		t.Errorf("podFailurePolicy action = %v, want Ignore", rule["action"])
	}
	condition := rule["onPodConditions"].([]interface{})[0].(map[string]interface{})
	if condition["type"] != "DisruptionTarget" || condition["status"] != "True" {
		t.Errorf("podFailurePolicy condition = %#v, want DisruptionTarget True", condition)
	}
}

func TestRunJobRetriesDisruptedPodsOnlyWhenDetached(t *testing.T) {
	base := Job{
		AppName:               "demo",
		Command:               []string{"echo", "hi"},
		Image:                 "dokku/demo:latest",
		Namespace:             "default",
		ProcessType:           "run",
		ActiveDeadlineSeconds: 60,
	}

	attached, err := templateKubernetesJob(base)
	if err != nil {
		t.Fatalf("templateKubernetesJob: %v", err)
	}
	if attached.Spec.PodFailurePolicy != nil {
		t.Errorf("attached run job has a podFailurePolicy: %#v", attached.Spec.PodFailurePolicy)
	}

	detachedInput := base
	detachedInput.RetryOnDisruption = true
	detached, err := templateKubernetesJob(detachedInput)
	if err != nil {
		t.Fatalf("templateKubernetesJob: %v", err)
	}
	if detached.Spec.PodFailurePolicy == nil || len(detached.Spec.PodFailurePolicy.Rules) != 1 {
		t.Fatalf("detached run job missing podFailurePolicy: %#v", detached.Spec.PodFailurePolicy)
	}
	rule := detached.Spec.PodFailurePolicy.Rules[0]
	if rule.Action != "Ignore" || len(rule.OnPodConditions) != 1 || rule.OnPodConditions[0].Type != "DisruptionTarget" || rule.OnPodConditions[0].Status != "True" {
		t.Errorf("unexpected podFailurePolicy rule: %#v", rule)
	}
}
