package scheduler_k3s

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	// gatewayBlockLabel is the label recording which block of hostnames a
	// ListenerSet holds
	gatewayBlockLabel = "dokku.com/gateway-block"

	// maxGatewayBlockHostnames is how many listeners a ListenerSet can hold
	maxGatewayBlockHostnames = 64

	// maxGatewayRouteRules is how many rules an HTTPRoute can hold
	maxGatewayRouteRules = 16

	// maxGatewayNameLength is the length every generated name is kept within,
	// so that it is also a valid label value
	maxGatewayNameLength = 63

	// maxGatewayPathLength is the longest path an HTTPRoute can match
	maxGatewayPathLength = 1024
)

var (
	gatewayGVR      = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gateways"}
	gatewayClassGVR = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gatewayclasses"}
	listenerSetGVR  = schema.GroupVersionResource{Group: "gateway.networking.k8s.io", Version: "v1", Resource: "listenersets"}

	invalidPercentEncodingRE = regexp.MustCompile(`%(?:$|[^0-9a-fA-F]|[0-9a-fA-F](?:$|[^0-9a-fA-F]))`)
)

// GlobalGateway is the Gateway the app's ListenerSets attach to
type GlobalGateway struct {
	// HTTPPort is the port HTTP listeners use
	HTTPPort int32 `yaml:"http_port"`

	// HTTPSPort is the port HTTPS listeners use
	HTTPSPort int32 `yaml:"https_port"`

	// Name is the name of the Gateway
	Name string `yaml:"name"`

	// Namespace is the namespace of the Gateway
	Namespace string `yaml:"namespace"`
}

// ProcessGateway holds the Gateway API resources of a web process
type ProcessGateway struct {
	// BackendPort is the service port requests without a path route go to,
	// zero when the process has no port mappings
	BackendPort int32 `yaml:"backend_port"`

	// Blocks are the groups of hostnames that share ListenerSets and a certificate
	Blocks []GatewayBlock `yaml:"blocks,omitempty"`

	// Redirects are the routes of the domain redirects
	Redirects []GatewayRedirect `yaml:"redirects,omitempty"`

	// Routes are the routes of the domains
	Routes []GatewayDomainRoute `yaml:"routes,omitempty"`
}

// GatewayBlock is a group of hostnames that share ListenerSets and a certificate
type GatewayBlock struct {
	// Certificate is the name of the block's Certificate
	Certificate string `yaml:"certificate"`

	// HTTPListenerSet is the name of the ListenerSet with the HTTP listeners
	HTTPListenerSet string `yaml:"http_listener_set"`

	// HTTPSListenerSet is the name of the ListenerSet with the HTTPS listeners
	HTTPSListenerSet string `yaml:"https_listener_set"`

	// Listeners are the listeners of the block, one for each hostname
	Listeners []GatewayListener `yaml:"listeners"`

	// Number is the number of the block, starting at 1
	Number int `yaml:"number"`

	// Secret is the name of the Secret the block's Certificate is stored in
	Secret string `yaml:"secret"`
}

// GatewayListener is a listener for a single hostname
type GatewayListener struct {
	// Hostname is the hostname the listener accepts
	Hostname string `yaml:"hostname"`

	// Name is the name of the listener
	Name string `yaml:"name"`
}

// GatewayListenerRef identifies the HTTP and HTTPS listeners of a hostname
type GatewayListenerRef struct {
	// HTTPListenerSet is the ListenerSet holding the HTTP listener
	HTTPListenerSet string `yaml:"http_listener_set"`

	// HTTPSListenerSet is the ListenerSet holding the HTTPS listener
	HTTPSListenerSet string `yaml:"https_listener_set"`

	// Listener is the name of the listener in both ListenerSets
	Listener string `yaml:"listener"`
}

// GatewayDomainRoute holds the HTTPRoutes of a domain
type GatewayDomainRoute struct {
	GatewayListenerRef `yaml:",inline"`

	// Hostname is the domain
	Hostname string `yaml:"hostname"`

	// HTTPSRedirect is the name of the HTTPRoute that redirects to https
	HTTPSRedirect string `yaml:"https_redirect"`

	// Parts are the HTTPRoutes serving the domain
	Parts []GatewayRoutePart `yaml:"parts,omitempty"`
}

// GatewayRoutePart is a single HTTPRoute serving a domain
type GatewayRoutePart struct {
	// Name is the name of the HTTPRoute
	Name string `yaml:"name"`

	// Rules are the rules of the HTTPRoute
	Rules []GatewayRouteRule `yaml:"rules"`
}

// GatewayRouteRule is a single rule of an HTTPRoute
type GatewayRouteRule struct {
	// CatchAll is whether the rule serves every path without a path route
	CatchAll bool `yaml:"catch_all"`

	// Path is the path prefix the rule matches
	Path string `yaml:"path"`

	// Port is the service port requests go to
	Port int32 `yaml:"port"`

	// Process is the process type requests go to
	Process string `yaml:"process"`

	// StripPrefix is whether the matched prefix is removed from requests
	StripPrefix bool `yaml:"strip_prefix"`
}

// GatewayRedirect is the HTTPRoute of a domain redirect
type GatewayRedirect struct {
	GatewayListenerRef `yaml:",inline"`

	// Code is the http status code used for the redirect
	Code int `yaml:"code"`

	// Destination is the hostname requests are redirected to
	Destination string `yaml:"destination"`

	// Name is the name of the HTTPRoute
	Name string `yaml:"name"`

	// Source is the hostname that is redirected
	Source string `yaml:"source"`
}

// globalGateway returns the Gateway of an ingress class, nil when the class
// does not use Gateway API
func globalGateway(ingressClass string) *GlobalGateway {
	if !isGatewayClass(ingressClass) {
		return nil
	}

	gateway := ingressClassDefinitions[ingressClass].Gateway
	return &GlobalGateway{
		HTTPPort:  gateway.HTTPPort,
		HTTPSPort: gateway.HTTPSPort,
		Name:      GatewayName,
		Namespace: gatewayNamespace(ingressClass),
	}
}

// hashedName returns base followed by a short hash of key, with base
// truncated to keep the name within maxGatewayNameLength. The hash keeps
// names apart whose base is equal, as different hostnames can share a slug.
func hashedName(base string, key string) string {
	sum := sha256.Sum256([]byte(key))
	hash := hex.EncodeToString(sum[:])[:8]
	if limit := maxGatewayNameLength - len(hash) - 1; len(base) > limit {
		base = base[:limit]
	}
	return strings.TrimRight(base, "-.") + "-" + hash
}

// gatewayListenerName returns the name of the listener of a hostname
func gatewayListenerName(hostname string) string {
	return hashedName(domainSlug(hostname), hostname)
}

// gatewayRouteName returns the name of an HTTPRoute of a hostname. The kind
// tells the HTTPRoutes of one hostname apart.
func gatewayRouteName(appName string, processType string, hostname string, kind string) string {
	base := fmt.Sprintf("%s-%s-%s", appName, processType, domainSlug(hostname))
	return hashedName(base, strings.Join([]string{appName, processType, hostname, kind}, "|"))
}

// assignGatewayBlocks assigns every hostname to a block. A hostname keeps the
// block it has in existing, and any other hostname goes into the first block
// with room, so that changing one hostname never moves another to a
// certificate that does not cover it yet.
func assignGatewayBlocks(hostnames []string, existing map[string]int) map[string]int {
	assigned := map[string]int{}
	sizes := map[int]int{}
	for _, hostname := range hostnames {
		block := existing[hostname]
		if block < 1 || sizes[block] >= maxGatewayBlockHostnames {
			continue
		}
		assigned[hostname] = block
		sizes[block]++
	}

	for _, hostname := range hostnames {
		if _, ok := assigned[hostname]; ok {
			continue
		}
		block := 1
		for sizes[block] >= maxGatewayBlockHostnames {
			block++
		}
		assigned[hostname] = block
		sizes[block]++
	}
	return assigned
}

// newGatewayBlock returns an empty block of a process. The first block uses
// the certificate and secret names of the other ingress classes, so that
// switching the class does not issue the certificate again.
func newGatewayBlock(appName string, processType string, number int) GatewayBlock {
	name := fmt.Sprintf("%s-%s", appName, processType)
	if number > 1 {
		name = fmt.Sprintf("%s-%d", name, number)
	}
	return GatewayBlock{
		Certificate:      name,
		HTTPListenerSet:  name + "-http",
		HTTPSListenerSet: name + "-https",
		Number:           number,
		Secret:           "tls-" + name,
	}
}

// gatewayBackendPort returns the service port of the port mapping the other
// ingress classes use as the primary port, zero without port mappings
func gatewayBackendPort(portMaps []ProcessPortMap) int32 {
	preferences := []func(portMap ProcessPortMap) bool{
		func(portMap ProcessPortMap) bool { return strings.HasPrefix(portMap.Name, "https-443-") },
		func(portMap ProcessPortMap) bool { return strings.HasPrefix(portMap.Name, "http-80-") },
		func(portMap ProcessPortMap) bool { return portMap.Scheme == "https" },
		func(portMap ProcessPortMap) bool { return portMap.Scheme == "http" },
		func(portMap ProcessPortMap) bool { return true },
	}
	for _, preferred := range preferences {
		if i := slices.IndexFunc(portMaps, preferred); i >= 0 {
			return portMaps[i].HostPort
		}
	}
	return 0
}

// BuildProcessGatewayInput is the input for buildProcessGateway
type BuildProcessGatewayInput struct {
	// AppName is the name of the app
	AppName string

	// ExistingBlocks are the blocks of the hostnames already in the cluster
	ExistingBlocks map[string]int

	// ProcessType is the process type requests go to
	ProcessType string

	// Routes are the path routes of the app
	Routes []GlobalRoute

	// Web is the web configuration of the process
	Web ProcessWeb
}

// buildProcessGateway returns the Gateway API resources of a web process
func buildProcessGateway(input BuildProcessGatewayInput) *ProcessGateway {
	gateway := &ProcessGateway{BackendPort: gatewayBackendPort(input.Web.PortMaps)}

	hostnames := []string{}
	for _, domain := range input.Web.Domains {
		hostnames = append(hostnames, domain.Name)
	}
	redirects := input.Web.Redirects
	if gateway.BackendPort == 0 {
		redirects = nil
	}
	for _, redirect := range redirects {
		hostnames = append(hostnames, redirect.Source)
	}

	assigned := assignGatewayBlocks(hostnames, input.ExistingBlocks)
	blocks := map[int]*GatewayBlock{}
	numbers := []int{}
	refs := map[string]GatewayListenerRef{}
	for _, hostname := range hostnames {
		number := assigned[hostname]
		if blocks[number] == nil {
			block := newGatewayBlock(input.AppName, input.ProcessType, number)
			blocks[number] = &block
			numbers = append(numbers, number)
		}
		listener := GatewayListener{Hostname: hostname, Name: gatewayListenerName(hostname)}
		blocks[number].Listeners = append(blocks[number].Listeners, listener)
		refs[hostname] = GatewayListenerRef{
			HTTPListenerSet:  blocks[number].HTTPListenerSet,
			HTTPSListenerSet: blocks[number].HTTPSListenerSet,
			Listener:         listener.Name,
		}
	}
	slices.Sort(numbers)
	for _, number := range numbers {
		gateway.Blocks = append(gateway.Blocks, *blocks[number])
	}

	rules := []GatewayRouteRule{}
	for _, route := range input.Routes {
		rules = append(rules, GatewayRouteRule{
			Path:        route.Path,
			Port:        route.Port,
			Process:     route.Process,
			StripPrefix: route.StripPrefix,
		})
	}
	if gateway.BackendPort != 0 {
		rules = append(rules, GatewayRouteRule{
			CatchAll: true,
			Path:     "/",
			Port:     gateway.BackendPort,
			Process:  input.ProcessType,
		})
	}

	for _, domain := range input.Web.Domains {
		route := GatewayDomainRoute{
			GatewayListenerRef: refs[domain.Name],
			Hostname:           domain.Name,
			HTTPSRedirect:      gatewayRouteName(input.AppName, input.ProcessType, domain.Name, "https-redirect"),
		}
		for i, chunk := range slices.Collect(slices.Chunk(rules, maxGatewayRouteRules)) {
			route.Parts = append(route.Parts, GatewayRoutePart{
				Name:  gatewayRouteName(input.AppName, input.ProcessType, domain.Name, fmt.Sprintf("serve-%d", i+1)),
				Rules: chunk,
			})
		}
		gateway.Routes = append(gateway.Routes, route)
	}

	for _, redirect := range redirects {
		gateway.Redirects = append(gateway.Redirects, GatewayRedirect{
			GatewayListenerRef: refs[redirect.Source],
			Code:               redirect.Code,
			Destination:        redirect.Destination,
			Name:               gatewayRouteName(input.AppName, input.ProcessType, redirect.Source, "redirect"),
			Source:             redirect.Source,
		})
	}
	return gateway
}

// existingGatewayBlocks returns the block of every hostname in the app's
// ListenerSets, or none when the cluster does not serve ListenerSets
func existingGatewayBlocks(ctx context.Context, clientset KubernetesClient, appName string, namespace string) (map[string]int, error) {
	response, err := clientset.DynamicClient.Resource(listenerSetGVR).Namespace(namespace).List(ctx, metav1.ListOptions{
		LabelSelector: fmt.Sprintf("app.kubernetes.io/part-of=%s,%s", appName, gatewayBlockLabel),
	})
	if k8serrors.IsNotFound(err) {
		return map[string]int{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Error listing listener sets: %w", err)
	}

	blocks := map[string]int{}
	for _, listenerSet := range response.Items {
		number, err := strconv.Atoi(listenerSet.GetLabels()[gatewayBlockLabel])
		if err != nil || number < 1 {
			continue
		}
		listeners, _, _ := unstructured.NestedSlice(listenerSet.Object, "spec", "listeners")
		for _, entry := range listeners {
			listener, _ := entry.(map[string]interface{})
			hostname, _ := listener["hostname"].(string)
			if hostname == "" {
				continue
			}
			if current, ok := blocks[hostname]; !ok || number < current {
				blocks[hostname] = number
			}
		}
	}
	return blocks, nil
}

// validateGatewayPath returns an error for a route path that an HTTPRoute
// does not accept
func validateGatewayPath(path string) error {
	if len(path) > maxGatewayPathLength {
		return fmt.Errorf("it is longer than %d characters", maxGatewayPathLength)
	}
	for _, segment := range strings.Split(path, "/") {
		if segment == "." || segment == ".." {
			return fmt.Errorf("it contains the path segment %q", segment)
		}
	}
	if strings.Contains(strings.ToLower(path), "%2f") {
		return errors.New("it contains an encoded slash")
	}
	if invalidPercentEncodingRE.MatchString(path) {
		return errors.New("it contains a % that is not followed by two hexadecimal digits")
	}
	return nil
}

// checkGatewayRoutePaths returns an error for every route path that the
// ingress class cannot serve
func checkGatewayRoutePaths(ingressClass string, routes []GlobalRoute) error {
	if !isGatewayClass(ingressClass) {
		return nil
	}

	errs := []error{}
	for _, route := range routes {
		if err := validateGatewayPath(route.Path); err != nil {
			errs = append(errs, fmt.Errorf("Route path %s cannot be used with the %s ingress-class, as %w", route.Path, ingressClass, err))
		}
	}
	return errors.Join(errs...)
}

// validateAppGatewayRoutes checks that the app's route paths can be served by
// the configured ingress class
func validateAppGatewayRoutes(appName string) error {
	ingressClass := getComputedIngressClass()
	if !isGatewayClass(ingressClass) {
		return nil
	}

	routes, err := GetAppRoutes(appName)
	if err != nil {
		return fmt.Errorf("Error getting app routes: %w", err)
	}
	return checkGatewayRoutePaths(ingressClass, routes)
}
