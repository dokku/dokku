package common

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestNginxVariablePrefix(t *testing.T) {
	cases := map[string]string{
		"app":     "dokku_app__",
		"a-b":     "dokku_a_hb__",
		"a.b":     "dokku_a_db__",
		"a_b":     "dokku_a_ub__",
		"a--b":    "dokku_a_h_hb__",
		"node-js": "dokku_node_hjs__",
	}
	for app, want := range cases {
		if got := NginxVariablePrefix(app); got != want {
			t.Errorf("NginxVariablePrefix(%q) = %q, want %q", app, got, want)
		}
	}
}

func TestNginxVariablePrefixIsNeverAPrefixOfAnother(t *testing.T) {
	apps := []string{"a", "a-b", "a-b-c", "a.b", "a_b", "a--b", "ab", "a-", "a-h", "a_h", "ahb", "a-hb", "b", "a-b_c", "a.b.c"}
	name := regexp.MustCompile(`^[a-z0-9_]+$`)
	for _, first := range apps {
		prefix := NginxVariablePrefix(first)
		if !name.MatchString(prefix) {
			t.Errorf("prefix %q of %q is not a valid variable name", prefix, first)
		}
		for _, second := range apps {
			if first == second {
				continue
			}
			if strings.HasPrefix(NginxVariablePrefix(second), prefix) {
				t.Errorf("prefix %q of %q starts the prefix %q of %q", prefix, first, NginxVariablePrefix(second), second)
			}
		}
	}
}

func TestNginxAppUpstreamNames(t *testing.T) {
	portMaps := []NginxPortMap{
		{Scheme: "http", HostPort: 80, ContainerPort: 5000},
		{Scheme: "https", HostPort: 443, ContainerPort: 5000},
		{Scheme: "grpc", HostPort: 50051, ContainerPort: 50051},
	}
	routes := []string{"worker|8080|/api|1", "worker|8080|/other|0", "|8080|/x|0"}
	got := NginxAppUpstreamNames("app", portMaps, routes)
	want := []string{"dokku_app_5000", "dokku_app_50051", "dokku_app_worker_8080"}
	if !slices.Equal(got, want) {
		t.Fatalf("NginxAppUpstreamNames = %v, want %v", got, want)
	}
}

func TestNginxSharedPortsFor(t *testing.T) {
	ports := NginxSharedPortsFor([]NginxPortMap{
		{Scheme: "http", HostPort: 80, ContainerPort: 5000},
		{Scheme: "https", HostPort: 443, ContainerPort: 5000},
		{Scheme: "https", HostPort: 443, ContainerPort: 5001},
		{Scheme: "grpcs", HostPort: 8443, ContainerPort: 50051},
		{Scheme: "grpc", HostPort: 50051, ContainerPort: 50051},
	})
	if !slices.Equal(ports.TLSPorts, []int{443, 8443}) {
		t.Errorf("TLSPorts = %v", ports.TLSPorts)
	}
	if !slices.Equal(ports.H2CPorts, []int{50051}) {
		t.Errorf("H2CPorts = %v", ports.H2CPorts)
	}
}

func TestNginxListenAddresses(t *testing.T) {
	got := NginxListenAddresses("127.0.0.1,10.0.0.2", "[::1],fd00::2", "", "::")
	want := []string{"10.0.0.2", "127.0.0.1", "::", "::1", "fd00::2"}
	if !slices.Equal(got, want) {
		t.Fatalf("NginxListenAddresses = %v, want %v", got, want)
	}
}

func TestNginxPresetMessageReplacer(t *testing.T) {
	replacer := NginxPresetMessageReplacer("nginx")
	cases := map[string]string{
		"server_name \"a\" is not in domains.allow, and":                           "server_name \"a\" is not in the app's domains, and",
		"its port is not in listen.tls_ports or listen.h2c_ports and":              "its port is not in the https, grpcs or grpc ports of any app and",
		"its port is not in listen.tls_ports and":                                  "its port is not in the https or grpcs ports of any app and",
		"may not use a port outside listen.ports":                                  "may not use a port outside the app's port mappings while the global allow-unmapped-ports nginx property is false",
		"which is not in listen.addresses:":                                        "which is not in the bind-address-ipv4 and bind-address-ipv6 nginx properties, or the loopback addresses 127.0.0.1 and ::1 while the global allow-loopback nginx property is true:",
		"the reserved prefix dokku_ in rules.reserved-name.prefixes":               "the reserved prefix dokku_ that dokku keeps for its own upstreams and zones",
		"does not start with dokku_a__ in rules.shared-variable-definition.prefix": "does not start with dokku_a__, the variable prefix of the app",
		"include path /etc/hostname is outside paths.include":                      "include path /etc/hostname is outside the allowed include paths, the nginx conf directory and the app's nginx.conf.d directory",
	}
	for message, want := range cases {
		if got := replacer.Replace(message); got != want {
			t.Errorf("Replace(%q) = %q, want %q", message, got, want)
		}
	}
}

func TestNginxHostPorts(t *testing.T) {
	got, err := NginxHostPorts([]NginxPortMap{
		{Scheme: "https", HostPort: 443, ContainerPort: 5000},
		{Scheme: "http", HostPort: 80, ContainerPort: 5000},
		{Scheme: "http", HostPort: 80, ContainerPort: 6000},
	})
	if err != nil || !slices.Equal(got, []int{80, 443}) {
		t.Errorf("NginxHostPorts() = %v, %v, want [80 443]", got, err)
	}
	if _, err := NginxHostPorts(nil); !errors.Is(err, ErrNginxNoHostPorts) {
		t.Errorf("NginxHostPorts(nil) error = %v, want ErrNginxNoHostPorts", err)
	}
}

func TestNginxServerNamesFor(t *testing.T) {
	got := NginxServerNamesFor("app.example.com\n", "www.app.example.com|app.example.com|301\n", false, "example.com\n")
	if !slices.Equal(got, []string{"app.example.com", "www.app.example.com"}) {
		t.Errorf("NginxServerNamesFor() with domains enabled = %v", got)
	}
	got = NginxServerNamesFor("", "", true, "example.com\n")
	if !slices.Equal(got, []string{"example.com"}) {
		t.Errorf("NginxServerNamesFor() with domains disabled = %v", got)
	}
}

func TestNginxListenScopeFor(t *testing.T) {
	portMaps := []NginxPortMap{{Scheme: "http", HostPort: 80, ContainerPort: 5000}}
	scope, err := NginxListenScopeFor("10.0.0.1", "::", portMaps, true, true)
	if err != nil || len(scope.Ports) != 0 || !slices.Equal(scope.MappedPorts, []int{80}) || !slices.Equal(scope.Addresses, []string{"10.0.0.1", "127.0.0.1", "::", "::1"}) {
		t.Errorf("NginxListenScopeFor(loopback, unmapped) = %+v, %v", scope, err)
	}
	scope, err = NginxListenScopeFor("10.0.0.1", "", portMaps, false, false)
	if err != nil || !slices.Equal(scope.Ports, []int{80}) || !slices.Equal(scope.Addresses, []string{"10.0.0.1"}) {
		t.Errorf("NginxListenScopeFor() = %+v, %v", scope, err)
	}
	if scope, err = NginxListenScopeFor("", "", nil, false, true); err != nil || len(scope.Ports) != 0 {
		t.Errorf("NginxListenScopeFor(no port maps, unmapped) = %+v, %v, want any port", scope, err)
	}
	if _, err = NginxListenScopeFor("", "", nil, true, false); !errors.Is(err, ErrNginxNoHostPorts) {
		t.Errorf("NginxListenScopeFor(no port maps) error = %v, want ErrNginxNoHostPorts", err)
	}
}
