package nginxvhosts

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
	nginxconfig "github.com/dokku/nginx-config-parser"
)

// templatePropertyVars maps each nginx property that reaches the default template to the sigil variable it feeds
var templatePropertyVars = map[string]string{
	"access-log-format":       "NGINX_ACCESS_LOG_FORMAT",
	"access-log-path":         "NGINX_ACCESS_LOG_PATH",
	"bind-address-ipv4":       "NGINX_BIND_ADDRESS_IP4",
	"bind-address-ipv6":       "NGINX_BIND_ADDRESS_IP6",
	"client-body-timeout":     "CLIENT_BODY_TIMEOUT",
	"client-header-timeout":   "CLIENT_HEADER_TIMEOUT",
	"client-max-body-size":    "CLIENT_MAX_BODY_SIZE",
	"dns-resolver":            "NGINX_DNS_RESOLVER",
	"dns-resolver-timeout":    "NGINX_DNS_RESOLVER_TIMEOUT",
	"dns-zone":                "NGINX_DNS_ZONE",
	"error-log-path":          "NGINX_ERROR_LOG_PATH",
	"http2":                   "HTTP2_ENABLED",
	"http3":                   "HTTP3_ENABLED",
	"keepalive-timeout":       "KEEPALIVE_TIMEOUT",
	"lingering-timeout":       "LINGERING_TIMEOUT",
	"proxy-buffer-size":       "PROXY_BUFFER_SIZE",
	"proxy-buffering":         "PROXY_BUFFERING",
	"proxy-buffers":           "PROXY_BUFFERS",
	"proxy-busy-buffers-size": "PROXY_BUSY_BUFFERS_SIZE",
	"proxy-connect-timeout":   "PROXY_CONNECT_TIMEOUT",
	"proxy-http-version":      "PROXY_HTTP_VERSION",
	"proxy-keepalive":         "PROXY_KEEPALIVE",
	"proxy-read-timeout":      "PROXY_READ_TIMEOUT",
	"proxy-send-timeout":      "PROXY_SEND_TIMEOUT",
	"send-timeout":            "SEND_TIMEOUT",
	"underscore-in-headers":   "NGINX_UNDERSCORE_IN_HEADERS",
	"x-forwarded-for-value":   "PROXY_X_FORWARDED_FOR",
	"x-forwarded-port-value":  "PROXY_X_FORWARDED_PORT",
	"x-forwarded-proto-value": "PROXY_X_FORWARDED_PROTO",
	"x-forwarded-ssl":         "PROXY_X_FORWARDED_SSL",
}

// templateUnusedProperties are the nginx properties that do not reach the default template, with where they are used
var templateUnusedProperties = map[string]string{
	"allow-loopback":          "the app config check",
	"allow-regex-captures":    "the app config check",
	"allow-scripting":         "the app config check",
	"allow-unmapped-ports":    "the app config check",
	"allow-variable-paths":    "the app config check",
	"disable-custom-config":   "the choice of template",
	"hsts":                    "the hsts include file",
	"hsts-include-subdomains": "the hsts include file",
	"hsts-max-age":            "the hsts include file",
	"hsts-preload":            "the hsts include file",
	"nginx-conf-sigil-path":   "the choice of template",
	"nginx-service-command":   "the nginx service",
	"validation-image":        "the nginx -t container",
	"validator-policy":        "the app config check",
}

// templateFreeFormProperties are the properties whose values are only checked for the characters nginx_property.go refuses
var templateFreeFormProperties = map[string]bool{
	"x-forwarded-for-value":   true,
	"x-forwarded-port-value":  true,
	"x-forwarded-proto-value": true,
}

// templateEdgeValues are values each typed property accepts at the edges of its format
var templateEdgeValues = map[string][]string{
	"access-log-format":       {"combined", "a_B9"},
	"access-log-path":         {"off", "/dev/null", "/dev/stderr", "/var/log/nginx/a-b_c.log"},
	"bind-address-ipv4":       {"0.0.0.0", "127.0.0.1,10.0.0.1"},
	"bind-address-ipv6":       {"::1", "[::1],fe80::1"},
	"client-body-timeout":     {"0", "1ms", "999999d"},
	"client-header-timeout":   {"0", "999999d"},
	"client-max-body-size":    {"0", "1", "999999g"},
	"dns-resolver":            {"127.0.0.11", "[::1]:53", "8.8.8.8 1.1.1.1", "[fe80::1] 10.0.0.1:5353"},
	"dns-resolver-timeout":    {"0", "999999d"},
	"dns-zone":                {"docker", "a", "internal.example", "a-b.c0"},
	"error-log-path":          {"off", "/dev/stderr", "/var/log/nginx/a.log"},
	"http2":                   {"true", "false"},
	"http3":                   {"true", "false"},
	"keepalive-timeout":       {"0", "999999d"},
	"lingering-timeout":       {"0", "999999d"},
	"proxy-buffer-size":       {"0", "999999g"},
	"proxy-buffering":         {"on", "off"},
	"proxy-buffers":           {"0 0", "999 999k"},
	"proxy-busy-buffers-size": {"0", "999999g"},
	"proxy-connect-timeout":   {"0", "999999d"},
	"proxy-http-version":      {"1.0", "1.1", "2"},
	"proxy-keepalive":         {"0", "999999"},
	"proxy-read-timeout":      {"0", "999999d"},
	"proxy-send-timeout":      {"0", "999999d"},
	"send-timeout":            {"0", "999999d"},
	"underscore-in-headers":   {"on", "off"},
	"x-forwarded-ssl":         {"on", "off"},
}

// freeFormBaselines are ordinary values of the free-form properties, which the probes are compared with
var freeFormBaselines = map[string]string{
	"x-forwarded-for-value":   "$remote_addr",
	"x-forwarded-port-value":  "$server_port",
	"x-forwarded-proto-value": "$scheme",
}

// freeFormProbes are values that pass nginx_property.go's character check but could change the config around them
var freeFormProbes = []string{"#", "a #b", "$host", "$1", "a b", "a\tb", "a ssl", strings.Repeat("a", 4096)}

// validKeys reads the nginx properties nginx:set accepts from its subcommand
func validKeys(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("subcommands", "set"))
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`local VALID_KEYS=\(([^)]*)\)`).FindStringSubmatch(string(data))
	if match == nil {
		t.Fatal("VALID_KEYS not found in subcommands/set")
	}
	keys := []string{}
	for _, key := range strings.Fields(match[1]) {
		keys = append(keys, strings.Trim(key, `"`))
	}
	return keys
}

// directiveNames returns the names of every directive in a config, in order, with their nesting
func directiveNames(t *testing.T, config string) []string {
	t.Helper()
	path := writeFile(t, filepath.Join(t.TempDir(), "nginx.conf"), config, 0644)
	statements, err := nginxconfig.ParseFile(path)
	if err != nil {
		return []string{"unparseable: " + err.Error()}
	}
	names := []string{}
	var walk func(statements []*nginxconfig.Statement, prefix string)
	walk = func(statements []*nginxconfig.Statement, prefix string) {
		for _, statement := range statements {
			names = append(names, prefix+statement.Name())
			walk(statement.Block, prefix+statement.Name()+"/")
		}
	}
	walk(statements, "")
	return names
}

// TestTemplatePropertiesAreMapped checks that every nginx property is either mapped to a template variable or listed as not reaching the template
func TestTemplatePropertiesAreMapped(t *testing.T) {
	for _, key := range validKeys(t) {
		_, mapped := templatePropertyVars[key]
		_, unused := templateUnusedProperties[key]
		if mapped == unused {
			t.Errorf("property %s must be in exactly one of templatePropertyVars and templateUnusedProperties", key)
		}
		if mapped && !templateFreeFormProperties[key] && len(templateEdgeValues[key]) == 0 {
			t.Errorf("property %s has no edge values", key)
		}
	}
}

// TestTemplatePropertyProbes renders the default template with property values nginx:set accepts and checks that the
// config keeps the same directives and passes the dokku-app preset
func TestTemplatePropertyProbes(t *testing.T) {
	tp := newTestPolicy(t)
	tp.policy = withAppSockets(tp.policy)
	base := filepath.Dir(filepath.Dir(filepath.Dir(tp.confD)))
	baseVars := func() map[string]interface{} {
		vars := defaultVars()
		vars["DOKKU_ROOT"] = filepath.Join(base, "home")
		vars["DOKKU_LIB_ROOT"] = filepath.Join(base, "lib")
		vars["NGINX_ACCESS_LOG_PATH"] = filepath.Join(tp.logDir, "app-access.log")
		vars["NGINX_ERROR_LOG_PATH"] = filepath.Join(tp.logDir, "app-error.log")
		return vars
	}
	defaultNames := strings.Join(directiveNames(t, renderTemplate(t, baseVars())), " ")

	for key, variable := range templatePropertyVars {
		values := templateEdgeValues[key]
		expected := defaultNames
		if key == "dns-zone" {
			expected = strings.Join(directiveNames(t, renderTemplate(t, withDNSZone(baseVars(), "docker"))), " ")
		}
		if templateFreeFormProperties[key] {
			values = freeFormProbes
			vars := baseVars()
			vars[variable] = freeFormBaselines[key]
			expected = strings.Join(directiveNames(t, renderTemplate(t, vars)), " ")
		}
		for _, value := range values {
			if err := common.ValidateNginxPropertyValue(key, value); err != nil {
				if templateFreeFormProperties[key] {
					continue
				}
				t.Errorf("%s=%q: nginx:set refuses an edge value: %v", key, value, err)
				continue
			}
			vars := baseVars()
			if strings.HasSuffix(key, "-log-path") && strings.HasPrefix(value, "/var/log/nginx/") {
				value = filepath.Join(tp.logDir, filepath.Base(value))
			}
			if key == "bind-address-ipv6" {
				value = strings.NewReplacer("[", "", "]", "").Replace(value)
			}
			check := tp
			if strings.HasPrefix(key, "bind-address-") {
				check.policy.ListenAddresses = common.NginxListenAddresses(value)
			}
			vars[variable] = value
			if key == "dns-zone" {
				vars = withDNSZone(vars, value)
			}
			rendered := renderTemplate(t, vars)
			names := strings.Join(directiveNames(t, rendered), " ")
			if names != expected && (templateFreeFormProperties[key] || !templateChangesDirectives(key, value)) {
				t.Errorf("%s=%q changes the directives of the default template", key, shorten(value))
				continue
			}
			if err := check.checkConfig(t, rendered); err != nil {
				t.Errorf("%s=%q: the default template is refused: %v", key, shorten(value), err)
			}
		}
	}
}

// templateChangesDirectives returns whether a property value turns template directives on or off on purpose
func templateChangesDirectives(key string, value string) bool {
	switch key {
	case "access-log-format", "dns-resolver", "http2", "http3", "proxy-keepalive", "bind-address-ipv4", "bind-address-ipv6", "x-forwarded-ssl":
		return true
	case "access-log-path", "error-log-path":
		return value == "off"
	}
	return false
}

// withDNSZone turns on resolver mode and sets the upstream host name the way the nginx-vhosts plugin builds it from a dns-zone value,
// since the zone reaches the template only through DOKKU_APP_WEB_LISTENER_HOST
func withDNSZone(vars map[string]interface{}, zone string) map[string]interface{} {
	vars["NGINX_DNS_RESOLVER"] = "127.0.0.11"
	vars["NGINX_DNS_ZONE"] = zone
	vars["DOKKU_APP_WEB_LISTENER_HOST"] = "app.web.bridge." + zone
	return vars
}

// shorten returns a value cut to a length that fits a test message
func shorten(value string) string {
	if len(value) > 40 {
		return value[:40] + "..."
	}
	return value
}
