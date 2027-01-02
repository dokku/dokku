package common

import (
	"strings"
	"testing"
)

func TestValidateNginxPropertyValue(t *testing.T) {
	valid := map[string][]string{
		"access-log-format":       {"combined", "main_json"},
		"access-log-path":         {"off", "/var/log/nginx/app-access.log", "/dev/stdout"},
		"allow-scripting":         {"true", "false"},
		"bind-address-ipv4":       {"127.0.0.1", "0.0.0.0", "127.0.0.1,10.0.0.2"},
		"bind-address-ipv6":       {"::1", "::", "[::]", "::1,fd00::2", "[::1],[fd00::2]"},
		"client-body-timeout":     {"60s", "30", "1m"},
		"client-max-body-size":    {"1m", "10M", "0"},
		"disable-custom-config":   {"true", "false"},
		"dns-resolver":            {"127.0.0.1:1053", "8.8.8.8 1.1.1.1", "[::1]:53", "[fe80::1] 10.0.0.1:5353"},
		"dns-zone":                {"docker", "internal.example"},
		"error-log-path":          {"off", "/dev/stderr"},
		"hsts-max-age":            {"15724800"},
		"nginx-conf-sigil-path":   {"nginx.conf.sigil", "dokku/nginx.conf.sigil"},
		"nginx-service-command":   {"/usr/sbin/nginx-global"},
		"proxy-buffering":         {"on", "off"},
		"proxy-buffers":           {"8 8k", "16 16k"},
		"proxy-busy-buffers-size": {"16k"},
		"proxy-http-version":      {"1.1", "2"},
		"proxy-keepalive":         {"8"},
		"underscore-in-headers":   {"on", "off"},
		"validator-policy":        {"/etc/dokku/nginx-policy.yml", "/var/lib/dokku/config/nginx/policy.json"},
		"validation-image":        {"ubuntu:24.04", "dokku/dokku:0.38.34", "registry.example.com:5000/team/nginx:1.27", "nginx@sha256:" + strings.Repeat("a", 64)},
		"x-forwarded-for-value":   {"$remote_addr", "$proxy_add_x_forwarded_for"},
		"x-forwarded-port-value":  {"8080", "$server_port"},
		"x-forwarded-ssl":         {"on", "off"},
	}
	for key, values := range valid {
		for _, value := range append(values, "") {
			if err := ValidateNginxPropertyValue(key, value); err != nil {
				t.Errorf("expected %s=%q to be accepted, got %v", key, value, err)
			}
		}
	}

	invalid := map[string][]string{
		"access-log-format":       {"main; include /etc/passwd"},
		"access-log-path":         {"relative.log", "/var/log/app.log; error_log off"},
		"allow-scripting":         {"yes"},
		"bind-address-ipv4":       {"::1", "localhost", "127.0.0.1,", "127.0.0.1,localhost", "127.0.0.1;10.0.0.2", "127.0.0.1, 10.0.0.2"},
		"bind-address-ipv6":       {"127.0.0.1", "::1,", "::1,127.0.0.1", "::1, fd00::2"},
		"client-body-timeout":     {"60s;", "forever"},
		"client-max-body-size":    {"1m\n"},
		"disable-custom-config":   {"yes"},
		"dns-resolver":            {"127.0.0.1; include x", "127.0.0.1 #", strings.Repeat("a", 1025), "unix:/dev/log", "valid=10s", "127.0.0.1:99999", "127.0.0.1:", "[::1", "10.0.0.1 resolve=on", "a_b", "8.8.8.8 valid=30s", "127.0.0.1 ipv4=off", "127.0.0.1 status_zone=dns", "resolver.internal", "localhost:53", "::1", "0.0.0.0", "255.255.255.255:514", "224.0.0.251", "[::]:53", strings.TrimSpace(strings.Repeat("10.0.0.1 ", 120))},
		"dns-zone":                {"$host", "a b", "docker/x", "docker?", "user@docker", "-docker"},
		"hsts-max-age":            {"-1"},
		"nginx-conf-sigil-path":   {"/etc/nginx/nginx.conf", "../other/nginx.conf.sigil"},
		"nginx-service-command":   {"relative-command"},
		"validator-policy":        {"policy.yml", "/etc/dokku/../shadow", "/etc/dokku/policy yml", "/etc/dokku/policy.yml;"},
		"proxy-buffering":         {"yes"},
		"proxy-buffers":           {"8"},
		"proxy-busy-buffers-size": {"16k }"},
		"proxy-http-version":      {"3"},
		"underscore-in-headers":   {"true"},
		"validation-image":        {"--privileged", "Ubuntu:24.04", "ubuntu 24.04", "ubuntu:24.04;id", "-v/:/host"},
		"x-forwarded-for-value":   {"$remote_addr;\n  return 200", "a{b}", "a'b", "a\"b", "a\\b", "#", "a b", "a\tb"},
		"x-forwarded-ssl":         {"true"},
	}
	for key, values := range invalid {
		for _, value := range values {
			if err := ValidateNginxPropertyValue(key, value); err == nil {
				t.Errorf("expected %s=%q to be rejected", key, value)
			}
		}
	}
}

func TestValidateNginxLogPath(t *testing.T) {
	for _, value := range []string{"", "off", "/dev/null", "/dev/stdout", "/dev/stderr", "/var/log/nginx/app-access.log", "/var/log/nginx/apps/app.log"} {
		if err := ValidateNginxLogPath("access-log-path", value, "/var/log/nginx"); err != nil {
			t.Errorf("expected %q to be accepted, got %v", value, err)
		}
	}

	for _, value := range []string{"/var/log/nginx", "/var/log/nginx/", "/var/log/nginx/../app.log", "/var/log/nginx/./app.log", "/var/log/nginx-other/app.log", "/home/dokku/app/ENV", "relative.log", "/var/log/nginx/app.log;"} {
		if err := ValidateNginxLogPath("access-log-path", value, "/var/log/nginx"); err == nil {
			t.Errorf("expected %q to be rejected", value)
		}
	}
}

func TestValidateStoredNginxPropertyValue(t *testing.T) {
	kept := map[string][]string{
		"access-log-format":  {"json-combined"},
		"keepalive-timeout":  {"75s 60s"},
		"proxy-read-timeout": {"1h30m"},
		"http2":              {"on"},
		"dns-resolver":       {""},
	}
	for key, values := range kept {
		for _, value := range values {
			if err := ValidateStoredNginxPropertyValue(key, value); err != nil {
				t.Errorf("%s=%q: expected a stored value to be kept, got %v", key, value, err)
			}
		}
	}

	refused := map[string][]string{
		"access-log-format":       {"main; include /etc/passwd", "a#b"},
		"keepalive-timeout":       {"75s;", "1{"},
		"x-forwarded-for-value":   {"a b"},
		"dns-resolver":            {"unix:/dev/log", "resolver.internal"},
		"bind-address-ipv4":       {"0.0.0.0:80 default_server so_keepalive=1:2"},
		"bind-address-ipv6":       {"[::] ipv6only=off"},
		"dns-zone":                {"a b"},
		"nginx-conf-sigil-path":   {"/etc/nginx/nginx.conf"},
		"nginx-service-command":   {"nginx"},
		"validation-image":        {"Nginx Latest"},
		"dns-resolver-timeout":    {"5 s"},
		"proxy-buffer-size":       {strings.Repeat("a", 1025)},
		"x-forwarded-proto-value": {"$scheme\n"},
	}
	for key, values := range refused {
		for _, value := range values {
			if err := ValidateStoredNginxPropertyValue(key, value); err == nil {
				t.Errorf("%s=%q: expected a stored value to be refused", key, value)
			}
		}
	}
}
