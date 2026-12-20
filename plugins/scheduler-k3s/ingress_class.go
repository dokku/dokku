package scheduler_k3s

import (
	"fmt"
	"slices"
	"sort"
)

const (
	// IngressClassNginx serves apps with Ingress resources through ingress-nginx
	IngressClassNginx = "nginx"

	// IngressClassTraefik serves apps with IngressRoute resources through Traefik
	IngressClassTraefik = "traefik"

	// IngressClassTraefikGateway serves apps with Gateway API resources through Traefik
	IngressClassTraefikGateway = "traefik-gateway"

	// IngressClassNginxGateway serves apps with Gateway API resources through
	// NGINX Gateway Fabric
	IngressClassNginxGateway = "nginx-gateway"

	// IngressClassEnvoyGateway serves apps with Gateway API resources through
	// Envoy Gateway
	IngressClassEnvoyGateway = "envoy-gateway"
)

// GatewayDefinition describes the Gateway of a Gateway API ingress class
type GatewayDefinition struct {
	// ControllerName is the controller of the GatewayClass, empty when the
	// controller's own chart creates it
	ControllerName string

	// HTTPPort is the port of the HTTP listeners
	HTTPPort int32

	// HTTPSPort is the port of the HTTPS listeners
	HTTPSPort int32
}

// IngressClassDefinition describes how a built-in ingress class is served
type IngressClassDefinition struct {
	// Chart is the release name of the chart that serves the class
	Chart string

	// Gateway describes the Gateway apps attach to, nil when the class does
	// not use the Gateway API
	Gateway *GatewayDefinition
}

// ingressClassDefinitions are the built-in ingress classes, keyed by the value
// of the ingress-class property. Any other value is a custom class, served by
// something dokku does not manage. Traefik matches listeners to its entry
// points by container port, so its listeners do not use ports 80 and 443.
var ingressClassDefinitions = map[string]IngressClassDefinition{
	IngressClassNginx:   {Chart: "ingress-nginx"},
	IngressClassTraefik: {Chart: "traefik"},
	IngressClassTraefikGateway: {
		Chart:   "traefik",
		Gateway: &GatewayDefinition{ControllerName: "traefik.io/gateway-controller", HTTPPort: 8000, HTTPSPort: 8443},
	},
	IngressClassNginxGateway: {
		Chart:   "nginx-gateway-fabric",
		Gateway: &GatewayDefinition{HTTPPort: 80, HTTPSPort: 443},
	},
	IngressClassEnvoyGateway: {
		Chart:   "envoy-gateway",
		Gateway: &GatewayDefinition{ControllerName: "gateway.envoyproxy.io/gatewayclass-controller", HTTPPort: 80, HTTPSPort: 443},
	},
}

// isGatewayClass reports whether an ingress class uses the Gateway API
func isGatewayClass(ingressClass string) bool {
	return ingressClassDefinitions[ingressClass].Gateway != nil
}

// ingressClassNames returns the built-in ingress classes in sorted order
func ingressClassNames() []string {
	names := make([]string, 0, len(ingressClassDefinitions))
	for name := range ingressClassDefinitions {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// isIngressClassChart reports whether a chart is installed because of the
// ingress-class property rather than the enable/disable toggle
func isIngressClassChart(releaseName string) bool {
	for _, definition := range ingressClassDefinitions {
		if definition.Chart == releaseName {
			return true
		}
	}
	return false
}

// isGatewayOnlyChart reports whether a chart only serves Gateway API ingress classes
func isGatewayOnlyChart(releaseName string) bool {
	gateway := false
	for _, definition := range ingressClassDefinitions {
		if definition.Chart != releaseName {
			continue
		}
		if definition.Gateway == nil {
			return false
		}
		gateway = true
	}
	return gateway
}

// chartSelectedByIngressClass reports whether the ingress-class property
// leaves a chart to be installed, which is every chart except the ingress
// charts that ingressClass does not select. A custom class selects every
// chart except those that only serve Gateway API classes.
func chartSelectedByIngressClass(chart HelmChart, ingressClass string) bool {
	if !isIngressClassChart(chart.ReleaseName) {
		return true
	}

	definition, ok := ingressClassDefinitions[ingressClass]
	if !ok {
		return !isGatewayOnlyChart(chart.ReleaseName)
	}
	return chart.ReleaseName == definition.Chart
}

// selectedIngressChart returns the chart that serves ingressClass, when it is
// a built-in class whose chart is in charts
func selectedIngressChart(ingressClass string, charts []HelmChart) (HelmChart, bool) {
	definition, ok := ingressClassDefinitions[ingressClass]
	if !ok {
		return HelmChart{}, false
	}

	index := slices.IndexFunc(charts, func(chart HelmChart) bool {
		return chart.ReleaseName == definition.Chart
	})
	if index == -1 {
		return HelmChart{}, false
	}
	return charts[index], true
}

// otherIngressCharts returns the ingress charts that ingressClass does not
// select, in chart order, when chart is the ingress chart it does select
func otherIngressCharts(chart HelmChart, ingressClass string, charts []HelmChart) []HelmChart {
	definition, ok := ingressClassDefinitions[ingressClass]
	if !ok || chart.ReleaseName != definition.Chart {
		return nil
	}

	others := []HelmChart{}
	for _, candidate := range charts {
		if isIngressClassChart(candidate.ReleaseName) && candidate.ReleaseName != definition.Chart {
			others = append(others, candidate)
		}
	}
	return others
}

// installedOtherIngressCharts returns the charts of otherIngressCharts whose
// release exists, whatever its status
func installedOtherIngressCharts(input PlanChartInstallsInput, chart HelmChart) ([]HelmChart, error) {
	installed := []HelmChart{}
	for _, other := range otherIngressCharts(chart, input.IngressClass, input.Charts) {
		state, err := input.ReleaseState(other)
		if err != nil {
			return nil, fmt.Errorf("Unable to get release state for %s: %w", other.ReleaseName, err)
		}
		if state.Latest.Name != "" || state.Deployed.Name != "" {
			installed = append(installed, other)
		}
	}
	return installed, nil
}
