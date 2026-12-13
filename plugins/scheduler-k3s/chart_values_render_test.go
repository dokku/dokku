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

// multiLineValue is a value spanning several lines that also holds yaml
// document markers, mapping indicators and comments
const multiLineValue = "first: line # note\n---\napiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: other\n  namespace: other\n"

// renderTemplateDocuments renders a single template from the given chart
// template directory with the given values and decodes every yaml document it
// produces
func renderTemplateDocuments(t *testing.T, templateDir string, templateName string, values map[string]interface{}, apiVersions []string) []map[string]interface{} {
	t.Helper()

	chartDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(chartDir, "templates"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(chartDir, "Chart.yaml"), []byte("apiVersion: v2\nname: test\nversion: 0.0.1\n"), 0o644); err != nil {
		t.Fatalf("write Chart.yaml: %v", err)
	}

	files := []string{templateName}
	if templateDir == "templates/chart" {
		files = append(files, "_helpers.tpl")
	}
	for _, file := range files {
		b, err := templates.ReadFile(templateDir + "/" + file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		if err := os.WriteFile(filepath.Join(chartDir, "templates", file), b, 0o644); err != nil {
			t.Fatalf("write %s: %v", file, err)
		}
	}

	loaded, err := loader.Load(chartDir)
	if err != nil {
		t.Fatalf("load chart: %v", err)
	}

	caps := chartutil.DefaultCapabilities.Copy()
	caps.APIVersions = append(caps.APIVersions, apiVersions...)
	renderValues, err := chartutil.ToRenderValues(loaded, values, chartutil.ReleaseOptions{Name: "test", Namespace: "default"}, caps)
	if err != nil {
		t.Fatalf("ToRenderValues: %v", err)
	}

	rendered, err := engine.Render(loaded, renderValues)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	manifest := rendered["test/templates/"+templateName]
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

// singleDocument returns the only rendered document, failing unless exactly
// one document of the given kind was rendered
func singleDocument(t *testing.T, docs []map[string]interface{}, kind string) map[string]interface{} {
	t.Helper()

	if len(docs) != 1 {
		t.Fatalf("expected a single %s document, got %d: %v", kind, len(docs), docs)
	}
	if docs[0]["kind"] != kind {
		t.Fatalf("expected kind %s, got %v", kind, docs[0]["kind"])
	}
	return docs[0]
}

// nestedValue walks a decoded document along the given keys and list indexes
func nestedValue(t *testing.T, node interface{}, path ...interface{}) interface{} {
	t.Helper()

	for _, step := range path {
		switch key := step.(type) {
		case string:
			m, ok := node.(map[string]interface{})
			if !ok {
				t.Fatalf("expected a map at %q, got %T", key, node)
			}
			node = m[key]
		case int:
			l, ok := node.([]interface{})
			if !ok || key >= len(l) {
				t.Fatalf("expected a list with index %d, got %v", key, node)
			}
			node = l[key]
		}
	}
	return node
}

// chartTestGlobal returns the global values shared by the app chart tests
func chartTestGlobal() map[string]interface{} {
	return map[string]interface{}{
		"app_name":      "myapp",
		"deployment_id": "1",
		"namespace":     "myapp",
		"image": map[string]interface{}{
			"name":        "myapp:latest",
			"type":        "dockerfile",
			"working_dir": "/srv/app: x\n---\nkind: ConfigMap",
		},
		"network": map[string]interface{}{
			"primary_port":         5000,
			"primary_service_port": 80,
		},
	}
}

func TestDeploymentArgsPreserveValues(t *testing.T) {
	args := []interface{}{"sh", "-c", multiLineValue, "{not: a map}", "- item", "*alias", "123"}
	docs := renderTemplateDocuments(t, "templates/chart", "deployment.yaml", map[string]interface{}{
		"global": chartTestGlobal(),
		"processes": map[string]interface{}{
			"worker": map[string]interface{}{
				"args":     args,
				"replicas": 1,
			},
		},
	}, nil)

	doc := singleDocument(t, docs, "Deployment")
	container := nestedValue(t, doc, "spec", "template", "spec", "containers", 0)
	rendered := nestedValue(t, container, "args").([]interface{})
	if len(rendered) != len(args) {
		t.Fatalf("expected %d args, got %d: %v", len(args), len(rendered), rendered)
	}
	for i, arg := range args {
		if rendered[i] != arg {
			t.Errorf("arg %d: expected %q, got %#v", i, arg, rendered[i])
		}
	}
	if workingDir := nestedValue(t, container, "workingDir"); workingDir != "/srv/app: x\n---\nkind: ConfigMap" {
		t.Errorf("unexpected workingDir %#v", workingDir)
	}
}

func TestCronJobArgsPreserveValues(t *testing.T) {
	args := []interface{}{"echo", multiLineValue, "true"}
	docs := renderTemplateDocuments(t, "templates/chart", "cron-job.yaml", map[string]interface{}{
		"global": chartTestGlobal(),
		"processes": map[string]interface{}{
			"cron-abcde": map[string]interface{}{
				"args": args,
				"cron": map[string]interface{}{
					"id":                 "abcde",
					"hash":               "0123456789abcdef",
					"schedule":           "5 5 5 5 5",
					"suffix":             "abcde",
					"suspend":            false,
					"concurrency_policy": "Allow",
				},
			},
		},
	}, nil)

	doc := singleDocument(t, docs, "CronJob")
	container := nestedValue(t, doc, "spec", "jobTemplate", "spec", "template", "spec", "containers", 0)
	rendered := nestedValue(t, container, "args").([]interface{})
	if len(rendered) != len(args) {
		t.Fatalf("expected %d args, got %d: %v", len(args), len(rendered), rendered)
	}
	for i, arg := range args {
		if rendered[i] != arg {
			t.Errorf("arg %d: expected %q, got %#v", i, arg, rendered[i])
		}
	}
	if workingDir := nestedValue(t, container, "workingDir"); workingDir != "/srv/app: x\n---\nkind: ConfigMap" {
		t.Errorf("unexpected workingDir %#v", workingDir)
	}
}

// httpScaledObjectValues returns app chart values with a single http
// autoscaling trigger holding the given metadata
func httpScaledObjectValues(metadata map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{
		"global": chartTestGlobal(),
		"processes": map[string]interface{}{
			"web": map[string]interface{}{
				"autoscaling": map[string]interface{}{
					"enabled":      true,
					"type":         "keda",
					"min_replicas": 1,
					"max_replicas": 2,
					"http_trigger": map[string]interface{}{
						"type":     "http",
						"metadata": metadata,
					},
				},
				"web": map[string]interface{}{
					"domains":   []interface{}{map[string]interface{}{"name": "myapp.example.com", "slug": "myapp-example-com"}},
					"port_maps": []interface{}{},
				},
			},
		},
	}
}

func TestHttpScaledObjectRendersTypedMetadata(t *testing.T) {
	docs := renderTemplateDocuments(t, "templates/chart", "keda-http-scaled-object.yaml", httpScaledObjectValues(map[string]interface{}{
		"scale_by":                         "request_rate",
		"scaledown_period_seconds":         "300",
		"request_rate_granularity_seconds": "2",
		"request_rate_target_value":        "100",
		"request_rate_window_seconds":      "60",
	}), []string{"http.keda.sh/v1alpha1"})

	doc := singleDocument(t, docs, "HTTPScaledObject")
	if got := nestedValue(t, doc, "spec", "scaledownPeriod"); got != 300 {
		t.Errorf("expected scaledownPeriod 300, got %#v", got)
	}
	requestRate := nestedValue(t, doc, "spec", "scalingMetric", "requestRate")
	if got := nestedValue(t, requestRate, "granularity"); got != "2s" {
		t.Errorf("expected granularity 2s, got %#v", got)
	}
	if got := nestedValue(t, requestRate, "targetValue"); got != 100 {
		t.Errorf("expected targetValue 100, got %#v", got)
	}
	if got := nestedValue(t, requestRate, "window"); got != "60s" {
		t.Errorf("expected window 60s, got %#v", got)
	}
}

func TestHttpScaledObjectRendersSingleDocument(t *testing.T) {
	docs := renderTemplateDocuments(t, "templates/chart", "keda-http-scaled-object.yaml", httpScaledObjectValues(map[string]interface{}{
		"scale_by":                 "concurrency",
		"scaledown_period_seconds": "300\n" + multiLineValue,
		"concurrency_target_value": "100\n" + multiLineValue,
	}), []string{"http.keda.sh/v1alpha1"})

	singleDocument(t, docs, "HTTPScaledObject")
}

func TestIngressRouteQuotesRouteValues(t *testing.T) {
	values := testIngressRouteValues(false)
	network := values["global"].(map[string]interface{})["network"].(map[string]interface{})
	network["routes"] = []interface{}{
		map[string]interface{}{
			"path":    "/api\n" + multiLineValue,
			"process": "api",
			"port":    5000,
			"slug":    "api",
		},
	}
	portMap := values["processes"].(map[string]interface{})["web"].(map[string]interface{})["web"].(map[string]interface{})["port_maps"].([]interface{})[0].(map[string]interface{})
	portMap["name"] = "http-80-5000\n" + multiLineValue

	docs := renderTemplateDocuments(t, "templates/chart", "ingress-route.yaml", values, nil)
	doc := singleDocument(t, docs, "IngressRoute")
	match := nestedValue(t, doc, "spec", "routes", 0, "match")
	if match != "Host(`app.example.com`) && PathPrefix(`/api\n"+multiLineValue+"`)" {
		t.Errorf("unexpected match %#v", match)
	}
}

func TestIssuerQuotesValues(t *testing.T) {
	docs := renderTemplateDocuments(t, "templates/chart", "issuer.yaml", map[string]interface{}{
		"global": map[string]interface{}{
			"app_name":  "myapp",
			"namespace": "myapp",
			"issuer": map[string]interface{}{
				"enabled":       true,
				"email":         "user@example.com\n" + multiLineValue,
				"ingress_class": "nginx\n" + multiLineValue,
				"name":          "myapp-letsencrypt-prod",
				"server":        "https://acme-v02.api.letsencrypt.org/directory",
			},
		},
	}, []string{"cert-manager.io/v1"})

	doc := singleDocument(t, docs, "Issuer")
	if got := nestedValue(t, doc, "spec", "acme", "email"); got != "user@example.com\n"+multiLineValue {
		t.Errorf("unexpected email %#v", got)
	}
}

func TestServiceQuotesPortName(t *testing.T) {
	docs := renderTemplateDocuments(t, "templates/chart", "service.yaml", map[string]interface{}{
		"global": chartTestGlobal(),
		"processes": map[string]interface{}{
			"web": map[string]interface{}{
				"web": map[string]interface{}{
					"domains": []interface{}{},
					"port_maps": []interface{}{
						map[string]interface{}{
							"name":           "http-80-5000\n" + multiLineValue,
							"scheme":         "http",
							"host_port":      80,
							"container_port": 5000,
							"protocol":       "TCP",
						},
					},
				},
			},
		},
	}, nil)

	doc := singleDocument(t, docs, "Service")
	if got := nestedValue(t, doc, "spec", "ports", 0, "name"); got != "http-80-5000\n"+multiLineValue {
		t.Errorf("unexpected port name %#v", got)
	}
}

func TestTriggerAuthenticationQuotesValues(t *testing.T) {
	docs := renderTemplateDocuments(t, "templates/chart", "keda-trigger-authentication.yaml", map[string]interface{}{
		"global": map[string]interface{}{
			"app_name":  "myapp",
			"namespace": "myapp",
			"keda": map[string]interface{}{
				"authentications": map[string]interface{}{
					"prometheus": map[string]interface{}{
						"name":    "myapp-prometheus",
						"type":    "prometheus\n" + multiLineValue,
						"kind":    "TriggerAuthentication",
						"secrets": map[string]interface{}{"key\n" + multiLineValue: "dmFsdWU="},
					},
				},
			},
		},
	}, []string{"keda.sh/v1alpha1"})

	singleDocument(t, docs, "TriggerAuthentication")
}

func TestStoragePersistentVolumeQuotesValues(t *testing.T) {
	docs := renderTemplateDocuments(t, "templates/storage-chart/templates", "persistent-volume.yaml", map[string]interface{}{
		"global": map[string]interface{}{
			"entry_name": "data",
			"namespace":  "myapp",
			"size":       "1Gi\n" + multiLineValue,
			"host_path":  "/var/data\n" + multiLineValue,
		},
	}, nil)

	doc := singleDocument(t, docs, "PersistentVolume")
	if got := nestedValue(t, doc, "spec", "capacity", "storage"); got != "1Gi\n"+multiLineValue {
		t.Errorf("unexpected size %#v", got)
	}
	if got := nestedValue(t, doc, "spec", "hostPath", "path"); got != "/var/data\n"+multiLineValue {
		t.Errorf("unexpected host path %#v", got)
	}
}

func TestStoragePersistentVolumeClaimQuotesValues(t *testing.T) {
	docs := renderTemplateDocuments(t, "templates/storage-chart/templates", "persistent-volume-claim.yaml", map[string]interface{}{
		"global": map[string]interface{}{
			"entry_name":    "data",
			"namespace":     "myapp",
			"size":          "1Gi\n" + multiLineValue,
			"storage_class": "local-path\n" + multiLineValue,
		},
	}, nil)

	doc := singleDocument(t, docs, "PersistentVolumeClaim")
	if got := nestedValue(t, doc, "spec", "resources", "requests", "storage"); got != "1Gi\n"+multiLineValue {
		t.Errorf("unexpected size %#v", got)
	}
}
