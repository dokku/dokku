package scheduler_k3s

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	"helm.sh/helm/v3/pkg/chart/loader"
	"helm.sh/helm/v3/pkg/chartutil"
	"helm.sh/helm/v3/pkg/engine"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
)

// gatewayAPIVersions are the optional API versions served in template tests
var gatewayAPIVersions = []string{"cert-manager.io/v1", "http.keda.sh/v1alpha1", "keda.sh/v1alpha1"}

// gatewayTestApp describes the app rendered by gatewayTestValues
type gatewayTestApp struct {
	domains   []string
	existing  map[string]int
	keda      bool
	redirects []ProcessRedirect
	routes    []GlobalRoute
	tls       ProcessTls
}

// gatewayTestValues returns the chart values of an app on an ingress class
func gatewayTestValues(ingressClass string, app gatewayTestApp) *AppValues {
	web := ProcessWeb{
		PortMaps:  []ProcessPortMap{{ContainerPort: 5000, HostPort: 80, Name: "http-80-5000", Protocol: PortmapProtocol_TCP, Scheme: "http"}},
		Redirects: app.redirects,
		TLS:       app.tls,
	}
	for _, domain := range app.domains {
		web.Domains = append(web.Domains, ProcessDomains{Name: domain, Slug: domainSlug(domain)})
	}
	if app.tls.Enabled {
		web.PortMaps = append(web.PortMaps, ProcessPortMap{ContainerPort: 5000, HostPort: 443, Name: "https-443-5000", Protocol: PortmapProtocol_TCP, Scheme: "https"})
	}
	if isGatewayClass(ingressClass) {
		web.Gateway = buildProcessGateway(BuildProcessGatewayInput{
			AppName:        "node-js-app",
			ExistingBlocks: app.existing,
			ProcessType:    "web",
			Routes:         app.routes,
			Web:            web,
		})
	}

	process := ProcessValues{ProcessType: ProcessType_Web, Replicas: 1, Web: web}
	if app.keda {
		process.Autoscaling = ProcessAutoscaling{Enabled: true, MinReplicas: 1, MaxReplicas: 2, Type: "keda"}
		process.Autoscaling.HttpTrigger.Type = "http"
		process.Autoscaling.HttpTrigger.Metadata = map[string]string{"scale_by": "concurrency"}
	}

	return &AppValues{
		Global: GlobalValues{
			AppName:   "node-js-app",
			Issuer:    AppIssuer{Enabled: true, Email: "a@example.com", Gateway: isGatewayClass(ingressClass), IngressClass: ingressClass, Name: "node-js-app-letsencrypt-prod", Server: LetsencryptServerProd},
			Namespace: "default",
			Network:   GlobalNetwork{Gateway: globalGateway(ingressClass), IngressClass: ingressClass, PrimaryPort: 5000, PrimaryServicePort: 80, Routes: app.routes},
		},
		Processes: map[string]ProcessValues{"web": process},
	}
}

// renderWebChart renders every template of a web process as a deploy writes
// them, and returns the documents keyed by kind
func renderWebChart(t *testing.T, values *AppValues) map[string][]map[string]interface{} {
	t.Helper()

	chartDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(chartDir, "templates"), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(chartDir, "Chart.yaml"), []byte("apiVersion: v2\nname: test\nversion: 0.0.1\n"), 0o644); err != nil {
		t.Fatalf("write Chart.yaml: %v", err)
	}
	if err := writeYaml(WriteYamlInput{Object: values, Path: filepath.Join(chartDir, "values.yaml")}); err != nil {
		t.Fatalf("write values: %v", err)
	}
	for _, name := range []string{"_helpers.tpl", "service.yaml", "certificate.yaml", "issuer.yaml", "ingress.yaml", "ingress-route.yaml", "compression-middleware.yaml", "https-redirect-middleware.yaml", "redirect-ingress.yaml", "strip-prefix-middleware.yaml", "keda-http-scaled-object.yaml", "keda-interceptor-proxy-service.yaml", "listener-set.yaml", "http-route.yaml", "redirect-http-route.yaml", "backend-traffic-policy.yaml", "keda-reference-grant.yaml"} {
		b, err := templates.ReadFile("templates/chart/" + name)
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(chartDir, "templates", name), b, 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}

	loaded, err := loader.Load(chartDir)
	if err != nil {
		t.Fatalf("load chart: %v", err)
	}
	caps := chartutil.DefaultCapabilities.Copy()
	caps.APIVersions = append(caps.APIVersions, gatewayAPIVersions...)
	renderValues, err := chartutil.ToRenderValues(loaded, nil, chartutil.ReleaseOptions{Name: "node-js-app", Namespace: "default"}, caps)
	if err != nil {
		t.Fatalf("ToRenderValues: %v", err)
	}
	rendered, err := engine.Render(loaded, renderValues)
	if err != nil {
		t.Fatalf("render: %v", err)
	}

	docs := map[string][]map[string]interface{}{}
	names := []string{}
	for name := range rendered {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		decoder := yaml.NewDecoder(strings.NewReader(rendered[name]))
		for {
			var doc map[string]interface{}
			err := decoder.Decode(&doc)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatalf("decode %s: %v\n%s", name, err, rendered[name])
			}
			if doc != nil {
				kind := doc["kind"].(string)
				docs[kind] = append(docs[kind], doc)
			}
		}
	}
	return docs
}

// field returns the value at a path of map keys and list indexes
func field(t *testing.T, value interface{}, path ...interface{}) interface{} {
	t.Helper()
	for _, key := range path {
		switch key := key.(type) {
		case string:
			m, ok := value.(map[string]interface{})
			if !ok {
				t.Fatalf("%v: %v is not a map", path, value)
			}
			value = m[key]
		case int:
			list, ok := value.([]interface{})
			if !ok || len(list) <= key {
				t.Fatalf("%v: %v has no entry %d", path, value, key)
			}
			value = list[key]
		}
	}
	return value
}

// routesFor returns the HTTPRoutes for a hostname
func routesFor(t *testing.T, docs map[string][]map[string]interface{}, hostname string) []map[string]interface{} {
	t.Helper()
	routes := []map[string]interface{}{}
	for _, route := range docs["HTTPRoute"] {
		if field(t, route, "spec", "hostnames", 0) == hostname {
			routes = append(routes, route)
		}
	}
	return routes
}

func TestGatewayTemplates(t *testing.T) {
	for _, ingressClass := range []string{"traefik-gateway", "nginx-gateway", "envoy-gateway"} {
		gateway := globalGateway(ingressClass)

		t.Run(ingressClass+" without tls", func(t *testing.T) {
			docs := renderWebChart(t, gatewayTestValues(ingressClass, gatewayTestApp{domains: []string{"app.example.com"}}))
			for _, kind := range []string{"Ingress", "IngressRoute", "Certificate", "ReferenceGrant"} {
				if len(docs[kind]) != 0 {
					t.Errorf("unexpected %s", kind)
				}
			}
			if len(docs["ListenerSet"]) != 1 || len(docs["HTTPRoute"]) != 1 {
				t.Fatalf("got %d ListenerSets and %d HTTPRoutes, want 1 and 1", len(docs["ListenerSet"]), len(docs["HTTPRoute"]))
			}

			listenerSet := docs["ListenerSet"][0]
			if got := field(t, listenerSet, "spec", "parentRef", "namespace"); got != gateway.Namespace {
				t.Errorf("parentRef namespace = %v, want %s", got, gateway.Namespace)
			}
			if got := field(t, listenerSet, "spec", "listeners", 0, "port"); got != int(gateway.HTTPPort) {
				t.Errorf("port = %v, want %d", got, gateway.HTTPPort)
			}
			if got := field(t, listenerSet, "metadata", "labels", gatewayBlockLabel); got != "1" {
				t.Errorf("block label = %v, want 1", got)
			}

			route := docs["HTTPRoute"][0]
			if got := field(t, route, "spec", "parentRefs", 0, "name"); got != field(t, listenerSet, "metadata", "name") {
				t.Errorf("route attaches to %v", got)
			}
			if got := field(t, route, "spec", "parentRefs", 0, "sectionName"); got != field(t, listenerSet, "spec", "listeners", 0, "name") {
				t.Errorf("sectionName = %v", got)
			}
			if got := field(t, route, "spec", "rules", 0, "backendRefs", 0, "port"); got != 80 {
				t.Errorf("backend port = %v, want 80", got)
			}

			middlewares, policies := 0, 0
			switch ingressClass {
			case "traefik-gateway":
				middlewares = 1
				if got := field(t, route, "spec", "rules", 0, "filters", 0, "extensionRef", "name"); got != "node-js-app-web-compression" {
					t.Errorf("extensionRef = %v", got)
				}
			case "envoy-gateway":
				policies = 1
			}
			if len(docs["Middleware"]) != middlewares || len(docs["BackendTrafficPolicy"]) != policies {
				t.Errorf("got %d Middlewares and %d BackendTrafficPolicies, want %d and %d", len(docs["Middleware"]), len(docs["BackendTrafficPolicy"]), middlewares, policies)
			}
			if policies == 1 && field(t, docs["BackendTrafficPolicy"][0], "spec", "timeout", "http", "requestTimeout") != "0s" {
				t.Errorf("requests are limited to envoy's default timeout")
			}
		})

		t.Run(ingressClass+" with a letsencrypt certificate", func(t *testing.T) {
			docs := renderWebChart(t, gatewayTestValues(ingressClass, gatewayTestApp{
				domains: []string{"app.example.com"},
				tls:     ProcessTls{Enabled: true, IssuerKind: "Issuer", IssuerName: "node-js-app-letsencrypt-prod"},
			}))
			if len(docs["ListenerSet"]) != 2 || len(docs["HTTPRoute"]) != 2 || len(docs["Certificate"]) != 1 {
				t.Fatalf("got %d ListenerSets, %d HTTPRoutes and %d Certificates", len(docs["ListenerSet"]), len(docs["HTTPRoute"]), len(docs["Certificate"]))
			}

			certificate := docs["Certificate"][0]
			if got := field(t, certificate, "metadata", "name"); got != "node-js-app-web" {
				t.Errorf("certificate = %v", got)
			}
			if got := field(t, certificate, "spec", "secretName"); got != "tls-node-js-app-web" {
				t.Errorf("secret = %v", got)
			}
			if got := field(t, certificate, "metadata", "annotations", "acme.cert-manager.io/http01-parentrefname"); got != "node-js-app-web-http" {
				t.Errorf("challenge parentRef = %v", got)
			}
			if got := field(t, certificate, "metadata", "annotations", "acme.cert-manager.io/http01-parentrefkind"); got != "ListenerSet" {
				t.Errorf("challenge parentRef kind = %v", got)
			}

			solver := field(t, docs["Issuer"][0], "spec", "acme", "solvers", 0, "http01").(map[string]interface{})
			if _, ok := solver["gatewayHTTPRoute"]; !ok || solver["ingress"] != nil {
				t.Errorf("solver = %v", solver)
			}

			for _, listenerSet := range docs["ListenerSet"] {
				if field(t, listenerSet, "metadata", "name") != "node-js-app-web-https" {
					continue
				}
				if got := field(t, listenerSet, "spec", "listeners", 0, "port"); got != int(gateway.HTTPSPort) {
					t.Errorf("https port = %v", got)
				}
				if got := field(t, listenerSet, "spec", "listeners", 0, "tls", "certificateRefs", 0, "name"); got != "tls-node-js-app-web" {
					t.Errorf("certificateRef = %v", got)
				}
			}

			for _, route := range docs["HTTPRoute"] {
				filters, _ := field(t, route, "spec", "rules", 0).(map[string]interface{})["filters"].([]interface{})
				redirects := len(filters) > 0 && field(t, filters, 0, "type") == "RequestRedirect"
				want := "node-js-app-web-https"
				if redirects {
					want = "node-js-app-web-http"
					if got := field(t, filters, 0, "requestRedirect", "statusCode"); got != 301 {
						t.Errorf("https redirect code = %v", got)
					}
				}
				if got := field(t, route, "spec", "parentRefs", 0, "name"); got != want {
					t.Errorf("redirect %t attaches to %v, want %s", redirects, got, want)
				}
			}
		})

		t.Run(ingressClass+" with an imported certificate", func(t *testing.T) {
			docs := renderWebChart(t, gatewayTestValues(ingressClass, gatewayTestApp{
				domains: numberedDomains(65),
				tls:     ProcessTls{Enabled: true, UseImportedCert: true},
			}))
			if len(docs["Certificate"]) != 0 || len(docs["ListenerSet"]) != 4 {
				t.Fatalf("got %d Certificates and %d ListenerSets, want 0 and 4", len(docs["Certificate"]), len(docs["ListenerSet"]))
			}
			for _, listenerSet := range docs["ListenerSet"] {
				if field(t, listenerSet, "spec", "listeners", 0, "protocol") != "HTTPS" {
					continue
				}
				if got := field(t, listenerSet, "spec", "listeners", 0, "tls", "certificateRefs", 0, "name"); got != "tls-node-js-app" {
					t.Errorf("certificateRef = %v", got)
				}
			}
		})

		t.Run(ingressClass+" keeps a wildcard off the listener of a redirect", func(t *testing.T) {
			for _, code := range []int{301, 302, 303, 307, 308} {
				docs := renderWebChart(t, gatewayTestValues(ingressClass, gatewayTestApp{
					domains:   []string{"*.example.com"},
					redirects: []ProcessRedirect{{Source: "www.example.com", Destination: "example.com", Code: code}},
					tls:       ProcessTls{Enabled: true, IssuerKind: "Issuer", IssuerName: "x"},
				}))
				for _, hostname := range []string{"*.example.com", "www.example.com"} {
					for _, route := range routesFor(t, docs, hostname) {
						for _, parentRef := range field(t, route, "spec", "parentRefs").([]interface{}) {
							if got := field(t, parentRef, "sectionName"); got != gatewayListenerName(hostname) {
								t.Errorf("route for %s attaches to listener %v", hostname, got)
							}
						}
					}
				}

				redirects := routesFor(t, docs, "www.example.com")
				if len(redirects) != 1 || len(field(t, redirects[0], "spec", "parentRefs").([]interface{})) != 2 {
					t.Fatalf("unexpected redirect routes: %v", redirects)
				}
				redirect := field(t, redirects[0], "spec", "rules", 0, "filters", 0, "requestRedirect")
				if field(t, redirect, "statusCode") != code || field(t, redirect, "hostname") != "example.com" || field(t, redirect, "scheme") != "https" {
					t.Errorf("redirect = %v", redirect)
				}
			}
		})

		t.Run(ingressClass+" with path routes", func(t *testing.T) {
			docs := renderWebChart(t, gatewayTestValues(ingressClass, gatewayTestApp{
				domains: []string{"app.example.com"},
				routes:  []GlobalRoute{{Path: "/api/v1", Port: 3000, Process: "api", StripPrefix: true}, {Path: "/docs", Port: 4000, Process: "docs"}},
			}))
			rules := field(t, docs["HTTPRoute"][0], "spec", "rules").([]interface{})
			if len(rules) != 3 {
				t.Fatalf("got %d rules, want 3", len(rules))
			}
			filters := field(t, rules, 0, "filters").([]interface{})
			rewrite := filters[len(filters)-1]
			if field(t, rewrite, "urlRewrite", "path", "replacePrefixMatch") != "/" {
				t.Errorf("strip-prefix filter = %v", rewrite)
			}
			if field(t, rules, 0, "backendRefs", 0, "name") != "node-js-app-api" || field(t, rules, 0, "backendRefs", 0, "port") != 3000 {
				t.Errorf("api backend = %v", field(t, rules, 0, "backendRefs"))
			}
			if field(t, rules, 2, "matches", 0, "path", "value") != "/" || field(t, rules, 2, "backendRefs", 0, "name") != "node-js-app-web" {
				t.Errorf("catch-all = %v", rules[2])
			}
		})

		t.Run(ingressClass+" with http autoscaling", func(t *testing.T) {
			docs := renderWebChart(t, gatewayTestValues(ingressClass, gatewayTestApp{
				domains: []string{"app.example.com"},
				keda:    true,
				routes:  []GlobalRoute{{Path: "/api", Port: 3000, Process: "api"}},
			}))
			if len(docs["ReferenceGrant"]) != 1 {
				t.Fatalf("got %d ReferenceGrants, want 1", len(docs["ReferenceGrant"]))
			}
			if got := field(t, docs["ReferenceGrant"][0], "metadata", "namespace"); got != "keda" {
				t.Errorf("grant namespace = %v", got)
			}
			for _, service := range docs["Service"] {
				if field(t, service, "spec", "type") == "ExternalName" {
					t.Errorf("unexpected ExternalName service")
				}
			}
			rules := field(t, docs["HTTPRoute"][0], "spec", "rules")
			if got := field(t, rules, 1, "backendRefs", 0, "namespace"); got != "keda" {
				t.Errorf("catch-all backend namespace = %v", got)
			}
			if got := field(t, rules, 0, "backendRefs", 0, "name"); got != "node-js-app-api" {
				t.Errorf("path route backend = %v", got)
			}
		})
	}
}

func TestOtherIngressClassesRenderNoGatewayResources(t *testing.T) {
	app := gatewayTestApp{
		domains:   []string{"app.example.com"},
		keda:      true,
		redirects: []ProcessRedirect{{Source: "www.example.com", Destination: "app.example.com", Code: 301, Slug: "www-example-com"}},
		tls:       ProcessTls{Enabled: true, IssuerKind: "Issuer", IssuerName: "x"},
	}
	for ingressClass, kind := range map[string]string{"nginx": "Ingress", "traefik": "IngressRoute"} {
		docs := renderWebChart(t, gatewayTestValues(ingressClass, app))
		if len(docs[kind]) == 0 {
			t.Errorf("%s renders no %s", ingressClass, kind)
		}
		for _, unexpected := range []string{"ListenerSet", "HTTPRoute", "ReferenceGrant", "BackendTrafficPolicy"} {
			if len(docs[unexpected]) != 0 {
				t.Errorf("%s renders %s", ingressClass, unexpected)
			}
		}
		annotations := field(t, docs["Certificate"][0], "metadata", "annotations").(map[string]interface{})
		if len(annotations) != 1 {
			t.Errorf("%s certificate annotations = %v", ingressClass, annotations)
		}
		if got := field(t, docs["Certificate"][0], "spec", "dnsNames").([]interface{}); len(got) != 2 {
			t.Errorf("%s certificate names = %v", ingressClass, got)
		}
		if got := field(t, docs["Issuer"][0], "spec", "acme", "solvers", 0, "http01", "ingress", "class"); got != ingressClass {
			t.Errorf("%s solver class = %v", ingressClass, got)
		}
	}
}

func TestClusterIssuerSolver(t *testing.T) {
	for _, ingressClass := range ingressClassNames() {
		docs := renderTemplateDocuments(t, "templates/chart", "cluster-issuer.yaml", map[string]interface{}{
			"cluster_issuers": map[string]interface{}{"letsencrypt-prod": map[string]interface{}{"email": "a@example.com", "enabled": true, "gateway": isGatewayClass(ingressClass), "ingress_class": ingressClass, "name": "letsencrypt-prod", "server": LetsencryptServerProd}},
		}, nil)
		solver := field(t, docs[0], "spec", "acme", "solvers", 0, "http01").(map[string]interface{})
		_, usesGateway := solver["gatewayHTTPRoute"]
		if usesGateway != isGatewayClass(ingressClass) {
			t.Errorf("%s solver = %v", ingressClass, solver)
		}
	}
}

func TestGatewayRouteRuleLimit(t *testing.T) {
	for routeCount, want := range map[int]int{0: 1, 15: 1, 16: 2} {
		routes := []GlobalRoute{}
		for i := range routeCount {
			routes = append(routes, GlobalRoute{Path: fmt.Sprintf("/p%d", i), Port: 3000, Process: "api"})
		}
		docs := renderWebChart(t, gatewayTestValues("nginx-gateway", gatewayTestApp{domains: []string{"app.example.com"}, routes: routes}))
		if len(docs["HTTPRoute"]) != want {
			t.Errorf("%d path routes give %d HTTPRoutes, want %d", routeCount, len(docs["HTTPRoute"]), want)
		}
	}
}

func TestGatewayNames(t *testing.T) {
	if gatewayListenerName("a.b.com") == gatewayListenerName("a-b.com") {
		t.Errorf("a.b.com and a-b.com share a listener name")
	}
	if gatewayRouteName("app", "web", "a.b.com", "serve-1") == gatewayRouteName("app", "web", "a-b.com", "serve-1") {
		t.Errorf("a.b.com and a-b.com share a route name")
	}
	if gatewayRouteName("app", "web", "a.b.com", "serve-1") == gatewayRouteName("app", "web", "a.b.com", "https-redirect") {
		t.Errorf("the routes of one hostname share a name")
	}

	long := strings.Repeat("a", 62) + "." + strings.Repeat("b", 62) + "." + strings.Repeat("c", 62) + "." + strings.Repeat("d", 60) + ".co"
	valid := regexp.MustCompile(`^[a-z0-9]([-a-z0-9.]*[a-z0-9])?$`)
	for _, name := range []string{gatewayListenerName(long), gatewayListenerName("*." + long), gatewayRouteName("node-js-app", "web", long, "serve-1")} {
		if len(name) > 63 || !valid.MatchString(name) {
			t.Errorf("invalid name %q of length %d", name, len(name))
		}
	}
}

// numberedDomains returns count domains
func numberedDomains(count int) []string {
	domains := []string{}
	for i := range count {
		domains = append(domains, fmt.Sprintf("d%03d.example.com", i))
	}
	return domains
}

func TestGatewayBlocks(t *testing.T) {
	blocksOf := func(domains []string, existing map[string]int) []GatewayBlock {
		return gatewayTestValues("nginx-gateway", gatewayTestApp{domains: domains, existing: existing}).Processes["web"].Web.Gateway.Blocks
	}

	if blocks := blocksOf(numberedDomains(64), nil); len(blocks) != 1 {
		t.Errorf("64 hostnames give %d blocks, want 1", len(blocks))
	}
	blocks := blocksOf(numberedDomains(65), nil)
	if len(blocks) != 2 {
		t.Fatalf("65 hostnames give %d blocks, want 2", len(blocks))
	}
	if blocks[0].Certificate != "node-js-app-web" || blocks[0].Secret != "tls-node-js-app-web" || blocks[1].Certificate != "node-js-app-web-2" || blocks[1].Secret != "tls-node-js-app-web-2" {
		t.Errorf("unexpected names: %+v", blocks)
	}

	existing := assignGatewayBlocks(numberedDomains(65), nil)
	t.Run("a hostname that sorts first moves no other", func(t *testing.T) {
		assigned := assignGatewayBlocks(append([]string{"aaa.example.com"}, numberedDomains(65)...), existing)
		for hostname, block := range existing {
			if assigned[hostname] != block {
				t.Errorf("%s moved from block %d to %d", hostname, block, assigned[hostname])
			}
		}
		if assigned["aaa.example.com"] != 2 {
			t.Errorf("the new hostname is in block %d, want 2", assigned["aaa.example.com"])
		}
	})

	t.Run("an emptied first block leaves the second", func(t *testing.T) {
		remaining := blocksOf([]string{"d064.example.com"}, existing)
		if len(remaining) != 1 || remaining[0].Number != 2 || remaining[0].Certificate != "node-js-app-web-2" {
			t.Fatalf("unexpected blocks: %+v", remaining)
		}
		refilled := assignGatewayBlocks([]string{"d064.example.com", "new.example.com"}, map[string]int{"d064.example.com": 2})
		if refilled["d064.example.com"] != 2 || refilled["new.example.com"] != 1 {
			t.Errorf("unexpected blocks: %v", refilled)
		}
	})
}

// listenerSetClient returns a client holding the given ListenerSets
func listenerSetClient(objects ...runtime.Object) KubernetesClient {
	return KubernetesClient{DynamicClient: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{listenerSetGVR: "ListenerSetList"}, objects...)}
}

func TestExistingGatewayBlocks(t *testing.T) {
	listenerSet := func(app string, name string, block string, hostname string) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]interface{}{
			"apiVersion": "gateway.networking.k8s.io/v1",
			"kind":       "ListenerSet",
			"metadata":   map[string]interface{}{"name": name, "namespace": "default", "labels": map[string]interface{}{"app.kubernetes.io/part-of": app, gatewayBlockLabel: block}},
			"spec":       map[string]interface{}{"listeners": []interface{}{map[string]interface{}{"name": "x", "hostname": hostname}}},
		}}
	}

	blocks, err := existingGatewayBlocks(context.Background(), listenerSetClient(
		listenerSet("app", "app-web-http", "1", "a.example.com"),
		listenerSet("app", "app-web-2-http", "2", "b.example.com"),
		listenerSet("other", "other-web-http", "1", "c.example.com"),
	), "app", "default")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(blocks) != 2 || blocks["a.example.com"] != 1 || blocks["b.example.com"] != 2 {
		t.Errorf("unexpected blocks: %v", blocks)
	}

	blocks, err = existingGatewayBlocks(context.Background(), listenerSetClient(), "app", "default")
	if err != nil || len(blocks) != 0 {
		t.Errorf("blocks = %v, error = %v", blocks, err)
	}
}

func TestCheckGatewayRoutePaths(t *testing.T) {
	for _, path := range []string{"/a/../b", "/a/.", "/..", "/a%2Fb", "/a%2fb", "/a%zz", "/a%2", "/a%", "/" + strings.Repeat("a", 1024)} {
		routes := []GlobalRoute{{Path: path}}
		for _, ingressClass := range ingressClassNames() {
			err := checkGatewayRoutePaths(ingressClass, routes)
			if isGatewayClass(ingressClass) && (err == nil || !strings.Contains(err.Error(), path)) {
				t.Errorf("%s accepts %s: %v", ingressClass, path, err)
			}
			if !isGatewayClass(ingressClass) && err != nil {
				t.Errorf("%s refuses %s: %v", ingressClass, path, err)
			}
		}
	}
	for _, path := range []string{"/a%20b", "/api/v1.2", "/a..b", "/~user"} {
		for _, ingressClass := range ingressClassNames() {
			if err := checkGatewayRoutePaths(ingressClass, []GlobalRoute{{Path: path}}); err != nil {
				t.Errorf("%s refuses %s: %v", ingressClass, path, err)
			}
		}
	}
}

func TestKustomizeLocksGatewayResources(t *testing.T) {
	object := func(kind string, spec map[string]interface{}) *unstructured.Unstructured {
		return &unstructured.Unstructured{Object: map[string]interface{}{"apiVersion": "example/v1", "kind": kind, "metadata": map[string]interface{}{"name": "x", "namespace": "default"}, "spec": spec}}
	}
	rules := func(path string, filter string) []interface{} {
		return []interface{}{map[string]interface{}{"matches": []interface{}{map[string]interface{}{"path": path}}, "filters": []interface{}{filter}}}
	}

	cases := []struct {
		name    string
		kind    string
		before  map[string]interface{}
		after   map[string]interface{}
		allowed bool
	}{
		{name: "listeners", kind: "ListenerSet", before: map[string]interface{}{"listeners": []interface{}{"a"}}, after: map[string]interface{}{"listeners": []interface{}{"b"}}},
		{name: "parent gateway", kind: "ListenerSet", before: map[string]interface{}{"parentRef": "a"}, after: map[string]interface{}{"parentRef": "b"}},
		{name: "hostnames", kind: "HTTPRoute", before: map[string]interface{}{"hostnames": []interface{}{"a"}}, after: map[string]interface{}{"hostnames": []interface{}{"b"}}},
		{name: "route parents", kind: "HTTPRoute", before: map[string]interface{}{"parentRefs": []interface{}{"a"}}, after: map[string]interface{}{"parentRefs": []interface{}{"b"}}},
		{name: "matches", kind: "HTTPRoute", before: map[string]interface{}{"rules": rules("/", "a")}, after: map[string]interface{}{"rules": rules("/b", "a")}},
		{name: "filters", kind: "HTTPRoute", before: map[string]interface{}{"rules": rules("/", "a")}, after: map[string]interface{}{"rules": rules("/", "b")}, allowed: true},
		{name: "grants", kind: "ReferenceGrant", before: map[string]interface{}{"from": []interface{}{"a"}}, after: map[string]interface{}{"from": []interface{}{"b"}}},
		{name: "policy targets", kind: "BackendTrafficPolicy", before: map[string]interface{}{"targetSelectors": []interface{}{"a"}}, after: map[string]interface{}{"targetSelectors": []interface{}{"b"}}},
		{name: "policy settings", kind: "BackendTrafficPolicy", before: map[string]interface{}{"compressor": "a"}, after: map[string]interface{}{"compressor": "b"}, allowed: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			errs := validateKustomizeChangedObject(KustomizeValidationInput{AppName: "app", Namespace: "default"}, object(tc.kind, tc.before), object(tc.kind, tc.after), podReferences{})
			if (len(errs) == 0) != tc.allowed {
				t.Errorf("errors = %v, want allowed %t", errs, tc.allowed)
			}
		})
	}
}

func TestGatewayMetadataResourceTypes(t *testing.T) {
	values := gatewayTestValues("traefik-gateway", gatewayTestApp{domains: []string{"app.example.com"}})
	values.Global.Annotations.HTTPRouteAnnotations = map[string]string{"example.com/global": "a"}
	values.Global.Labels.ListenerSetLabels = map[string]string{"global": "b"}
	process := values.Processes["web"]
	process.Annotations.ListenerSetAnnotations = map[string]string{"example.com/process": "c"}
	process.Labels.HTTPRouteLabels = map[string]string{"process": "d"}
	values.Processes["web"] = process

	docs := renderWebChart(t, values)
	if got := field(t, docs["HTTPRoute"][0], "metadata", "annotations", "example.com/global"); got != "a" {
		t.Errorf("global httproute annotation = %v", got)
	}
	if got := field(t, docs["HTTPRoute"][0], "metadata", "labels", "process"); got != "d" {
		t.Errorf("httproute label = %v", got)
	}
	if got := field(t, docs["ListenerSet"][0], "metadata", "annotations", "example.com/process"); got != "c" {
		t.Errorf("listenerset annotation = %v", got)
	}
	if got := field(t, docs["ListenerSet"][0], "metadata", "labels", "global"); got != "b" {
		t.Errorf("global listenerset label = %v", got)
	}

	for _, resourceType := range []string{"httproute", "listenerset"} {
		if !slices.Contains(AnnotationResourceTypes, resourceType) || !slices.Contains(LabelResourceTypes, resourceType) {
			t.Errorf("%s is not a supported resource type", resourceType)
		}
	}
}
