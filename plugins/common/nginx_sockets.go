package common

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// NginxReservedNamePrefix is the prefix of the upstream and shared memory zone names dokku renders for apps
const NginxReservedNamePrefix = "dokku_"

// NginxPortMap is one port mapping of an app, as the ports-get trigger prints it
type NginxPortMap struct {
	// Scheme is the scheme of the port mapping, such as http, https, grpc or grpcs
	Scheme string `json:"scheme"`

	// HostPort is the port the proxy listens on
	HostPort int `json:"host_port"`

	// ContainerPort is the port on the container
	ContainerPort int `json:"container_port"`
}

// NginxSharedPorts holds the ports every app's proxy config shares
type NginxSharedPorts struct {
	// TLSPorts are the ports any app uses for https or grpcs
	TLSPorts []int

	// H2CPorts are the ports any app uses for grpc
	H2CPorts []int
}

// NginxVariablePrefix returns the prefix every variable an app's nginx config defines for the whole http block must start
// with. App names may hold "-", "." and "_", and nginx variable names may only hold "_" of those, so each is written as "_"
// followed by a letter, and the prefix ends in "__", which no written name holds. No app's prefix is then the start of
// another app's prefix.
func NginxVariablePrefix(appName string) string {
	var b strings.Builder
	b.WriteString(NginxReservedNamePrefix)
	for _, r := range appName {
		switch r {
		case '-':
			b.WriteString("_h")
		case '.':
			b.WriteString("_d")
		case '_':
			b.WriteString("_u")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteString("__")
	return b.String()
}

// NginxAppUpstreamNames returns the upstream names the default nginx template renders for an app: one for each container
// port of its port maps, and one for each process type and port of its proxy routes
func NginxAppUpstreamNames(appName string, portMaps []NginxPortMap, routes []string) []string {
	names := []string{}
	for _, portMap := range portMaps {
		names = append(names, fmt.Sprintf("%s%s_%d", NginxReservedNamePrefix, appName, portMap.ContainerPort))
	}
	for _, route := range routes {
		fields := strings.Split(route, "|")
		if len(fields) < 2 || fields[0] == "" || fields[1] == "" {
			continue
		}
		names = append(names, fmt.Sprintf("%s%s_%s_%s", NginxReservedNamePrefix, appName, fields[0], fields[1]))
	}
	return sortedUnique(names)
}

// ErrNginxNoHostPorts is returned for an app without port maps, since an empty list of ports would let its config
// listen on any port
var ErrNginxNoHostPorts = errors.New("the app has no port mappings, so the ports its config may listen on are not known")

// NginxHostPorts returns the host ports of the given port maps, the only ports an app's nginx config may listen on. It
// fails for an app without port maps rather than returning an empty list, which would allow every port
func NginxHostPorts(portMaps []NginxPortMap) ([]int, error) {
	ports := []int{}
	for _, portMap := range portMaps {
		if portMap.HostPort > 0 && portMap.HostPort <= 65535 {
			ports = append(ports, portMap.HostPort)
		}
	}
	if len(ports) == 0 {
		return nil, ErrNginxNoHostPorts
	}
	slices.Sort(ports)
	return slices.Compact(ports), nil
}

// NginxSharedPortsFor returns the ports the given port maps use for TLS and for plain HTTP/2
func NginxSharedPortsFor(portMaps []NginxPortMap) NginxSharedPorts {
	tlsPorts := []int{}
	h2cPorts := []int{}
	for _, portMap := range portMaps {
		switch portMap.Scheme {
		case "https", "grpcs":
			tlsPorts = append(tlsPorts, portMap.HostPort)
		case "grpc":
			h2cPorts = append(h2cPorts, portMap.HostPort)
		}
	}
	slices.Sort(tlsPorts)
	slices.Sort(h2cPorts)
	return NginxSharedPorts{TLSPorts: slices.Compact(tlsPorts), H2CPorts: slices.Compact(h2cPorts)}
}

// NginxListenAddresses returns the addresses in comma-separated bind address property values, without brackets
func NginxListenAddresses(values ...string) []string {
	addresses := []string{}
	for _, value := range values {
		for _, address := range strings.Split(value, ",") {
			address = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(address), "["), "]")
			if address != "" {
				addresses = append(addresses, address)
			}
		}
	}
	return sortedUnique(addresses)
}

// NginxLoopbackAddresses are the loopback addresses the allow-loopback property lets an app's config listen on.
// nginx-config-validator matches listen addresses exactly and refuses host names, so the rest of 127.0.0.0/8 and
// localhost stay refused.
var NginxLoopbackAddresses = []string{"127.0.0.1", "::1"}

// NginxListenScope holds the addresses and ports an app's config may listen on
type NginxListenScope struct {
	// Addresses are the explicit addresses listen may name, besides the wildcard addresses
	Addresses []string

	// Ports are the ports listen may use. Empty allows any port.
	Ports []int

	// MappedPorts are the host ports of the app's port mappings, added to the ports a validator-policy file lists
	MappedPorts []int
}

// NginxListenScopeFor returns the addresses and ports an app's config may listen on. allowLoopback adds the loopback
// addresses to the bind addresses, and allowUnmappedPorts allows any port. Without allowUnmappedPorts, it fails for an
// app without port maps rather than allowing every port.
func NginxListenScopeFor(bindAddressIPv4 string, bindAddressIPv6 string, portMaps []NginxPortMap, allowLoopback bool, allowUnmappedPorts bool) (NginxListenScope, error) {
	mapped, err := NginxHostPorts(portMaps)
	if err != nil && !(allowUnmappedPorts && errors.Is(err, ErrNginxNoHostPorts)) {
		return NginxListenScope{}, err
	}

	scope := NginxListenScope{
		Addresses:   NginxListenAddresses(bindAddressIPv4, bindAddressIPv6),
		MappedPorts: mapped,
	}
	if allowLoopback {
		scope.Addresses = sortedUnique(append(scope.Addresses, NginxLoopbackAddresses...))
	}
	if !allowUnmappedPorts {
		scope.Ports = mapped
	}
	return scope, nil
}

// NginxAppPortMaps returns an app's port maps from the ports-get trigger
func NginxAppPortMaps(appName string) ([]NginxPortMap, error) {
	result, err := CallPlugnTrigger(PlugnTriggerInput{
		Trigger: "ports-get",
		Args:    []string{appName, "json"},
	})
	if err != nil {
		return nil, fmt.Errorf("unable to list the port maps of %s: %w", appName, err)
	}

	output := result.StdoutContents()
	portMaps := []NginxPortMap{}
	if output == "" {
		return portMaps, nil
	}
	if err := json.Unmarshal([]byte(output), &portMaps); err != nil {
		return nil, fmt.Errorf("unable to parse the port maps of %s: %w", appName, err)
	}
	return portMaps, nil
}

// NginxAllSharedPorts returns the ports any app uses for TLS and for plain HTTP/2
func NginxAllSharedPorts() (NginxSharedPorts, error) {
	apps, err := UnfilteredDokkuApps()
	if err != nil && !errors.Is(err, NoAppsExist) {
		return NginxSharedPorts{}, err
	}

	portMaps := []NginxPortMap{}
	for _, appName := range apps {
		appPortMaps, err := NginxAppPortMaps(appName)
		if err != nil {
			LogWarn(fmt.Sprintf("Skipping the ports of %s in the nginx config check: %s", appName, err.Error()))
			continue
		}
		portMaps = append(portMaps, appPortMaps...)
	}
	return NginxSharedPortsFor(portMaps), nil
}

// NginxAppUpstreams returns the upstream names the default nginx template renders for an app
func NginxAppUpstreams(appName string) ([]string, error) {
	portMaps, err := NginxAppPortMaps(appName)
	if err != nil {
		return nil, err
	}

	result, err := CallPlugnTrigger(PlugnTriggerInput{
		Trigger: "proxy-routes-list",
		Args:    []string{appName},
	})
	if err != nil {
		return nil, fmt.Errorf("unable to list the proxy routes of %s: %w", appName, err)
	}

	return NginxAppUpstreamNames(appName, portMaps, nonEmptyLines(result.StdoutContents())), nil
}

// NginxAppServerNames returns every server name dokku renders for an app: its domains, the sources of its redirects, and
// the global domains when the app's own domains are disabled
func NginxAppServerNames(appName string) ([]string, error) {
	result, err := CallPlugnTrigger(PlugnTriggerInput{
		Trigger: "domains-list",
		Args:    []string{appName},
	})
	if err != nil {
		return nil, fmt.Errorf("unable to list the domains of %s: %w", appName, err)
	}
	domains := result.StdoutContents()

	result, err = CallPlugnTrigger(PlugnTriggerInput{
		Trigger: "proxy-redirects-list",
		Args:    []string{appName},
	})
	if err != nil {
		return nil, fmt.Errorf("unable to list the redirects of %s: %w", appName, err)
	}
	redirects := result.StdoutContents()

	globalDomains := ""
	domainsDisabled := PropertyGet("domains", appName, "disabled") == "true"
	if domainsDisabled {
		data, err := os.ReadFile(filepath.Join(MustGetEnv("DOKKU_ROOT"), "VHOST"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("unable to read the global domains: %w", err)
		}
		globalDomains = string(data)
	}

	return NginxServerNamesFor(domains, redirects, domainsDisabled, globalDomains), nil
}

// NginxServerNamesFor returns the server names dokku renders for an app from the output of the domains-list and
// proxy-redirects-list triggers, adding the global domains only when the app's own domains are disabled
func NginxServerNamesFor(domains string, redirects string, domainsDisabled bool, globalDomains string) []string {
	names := nonEmptyLines(domains)
	for _, line := range nonEmptyLines(redirects) {
		source, _, _ := strings.Cut(line, "|")
		if source != "" {
			names = append(names, source)
		}
	}
	if domainsDisabled {
		names = append(names, nonEmptyLines(globalDomains)...)
	}
	return sortedUnique(names)
}

// nonEmptyLines returns the trimmed lines of a text that are not empty
func nonEmptyLines(text string) []string {
	lines := []string{}
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// sortedUnique returns a sorted copy of a list without repeated entries
func sortedUnique(values []string) []string {
	values = slices.Clone(values)
	slices.Sort(values)
	return slices.Compact(values)
}

// NginxPresetMessageReplacer returns a replacer that names what dokku fills in for the policy settings that nginx-config-validator
// messages refer to, for a proxy plugin such as nginx or openresty
func NginxPresetMessageReplacer(plugin string) *strings.Replacer {
	return strings.NewReplacer(
		"domains.allow", "the app's domains",
		"listen.tls_ports or listen.h2c_ports", "the https, grpcs or grpc ports of any app",
		"listen.tls_ports", "the https or grpcs ports of any app",
		"a port outside listen.ports", fmt.Sprintf("a port outside the app's port mappings while the global allow-unmapped-ports %s property is false", plugin),
		"listen.addresses", fmt.Sprintf("the bind-address-ipv4 and bind-address-ipv6 %s properties, or the loopback addresses 127.0.0.1 and ::1 while the global allow-loopback %s property is true", plugin, plugin),
		" in rules.reserved-name.prefixes and is not in rules.reserved-name.allowed", " that dokku keeps for its own upstreams and zones, and is not an upstream name dokku renders for the app",
		" in rules.reserved-name.prefixes", " that dokku keeps for its own upstreams and zones",
		" in rules.shared-variable-definition.prefix", ", the variable prefix of the app",
		"outside paths.include", "outside the allowed include paths, the nginx conf directory and the app's nginx.conf.d directory",
	)
}
