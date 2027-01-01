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
		"dns-resolver":            {"127.0.0.1:1053", "8.8.8.8 valid=30s"},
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
		"dns-resolver":            {"127.0.0.1; include x", "127.0.0.1 #", strings.Repeat("a", 1025)},
		"hsts-max-age":            {"-1"},
		"nginx-conf-sigil-path":   {"/etc/nginx/nginx.conf", "../other/nginx.conf.sigil"},
		"nginx-service-command":   {"relative-command"},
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

func TestIsDisallowedNginxDirective(t *testing.T) {
	for _, name := range []string{"perl_modules", "perl_require", "init_by_lua_block", "init_by_lua_file", "load_module", "ssl_engine"} {
		if !IsDisallowedNginxDirective(name) {
			t.Errorf("expected %s to be disallowed", name)
		}
	}

	for _, name := range []string{"location", "proxy_pass", "add_header", "content_by_lua_block", "client_max_body_size"} {
		if IsDisallowedNginxDirective(name) {
			t.Errorf("expected %s to be allowed", name)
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

func TestIsScriptingNginxDirective(t *testing.T) {
	for _, name := range []string{"content_by_lua_block", "access_by_lua_file", "set_by_lua", "header_filter_by_lua_block", "js_content", "js_set", "js_import"} {
		if !IsScriptingNginxDirective(name) {
			t.Errorf("expected %s to be a scripting directive", name)
		}
	}

	for _, name := range []string{"location", "proxy_pass", "lua_shared_dict", "root"} {
		if IsScriptingNginxDirective(name) {
			t.Errorf("expected %s not to be a scripting directive", name)
		}
	}
}

func TestNginxDirectiveTargetsUnixSocket(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		parent   string
		expected bool
	}{
		{"proxy_pass", []string{"http://unix:/var/run/docker.sock:/"}, "location", true},
		{"fastcgi_pass", []string{"unix:/run/php/php-fpm.sock"}, "location", true},
		{"uwsgi_pass", []string{"UNIX:/tmp/app.sock"}, "location", true},
		{"server", []string{"unix:/tmp/app.sock"}, "upstream", true},
		{"proxy_pass", []string{"http://127.0.0.1:5000"}, "location", false},
		{"server", []string{"unix:/tmp/app.sock"}, "http", false},
		{"add_header", []string{"X-Socket", "unix:/tmp/app.sock"}, "server", false},
	}

	for _, c := range cases {
		if actual := NginxDirectiveTargetsUnixSocket(c.name, c.args, c.parent); actual != c.expected {
			t.Errorf("expected %s %v in %s to return %v", c.name, c.args, c.parent, c.expected)
		}
	}
}

func TestNginxVariables(t *testing.T) {
	names := NginxVariables("/srv/$host/${uri}/$1.html")
	expected := []string{"host", "uri", "1"}
	if len(names) != len(expected) {
		t.Fatalf("expected %v, got %v", expected, names)
	}
	for i := range expected {
		if names[i] != expected[i] {
			t.Fatalf("expected %v, got %v", expected, names)
		}
	}

	for _, name := range []string{"host", "uri", "document_uri", "1", "9"} {
		if !IsSafeNginxPathVariable(name) {
			t.Errorf("expected %s to be safe", name)
		}
	}

	for _, name := range []string{"arg_p", "request_uri", "http_host", "args", "server_name", "10"} {
		if IsSafeNginxPathVariable(name) {
			t.Errorf("expected %s not to be safe", name)
		}
	}
}

func TestNginxUriArgs(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		expected int
	}{
		{"rewrite", []string{"^", "/$arg_p", "break"}, 1},
		{"rewrite", []string{"^", "https://$host$request_uri?", "permanent"}, 0},
		{"rewrite", []string{"^", "$scheme://$host$request_uri"}, 0},
		{"rewrite", []string{"^/(.*)$", "/x/$request_uri", "redirect"}, 0},
		{"error_page", []string{"404", "/$arg_p"}, 1},
		{"error_page", []string{"404", "https://example.com/$request_uri"}, 0},
		{"try_files", []string{"$uri", "/index.html"}, 2},
		{"return", []string{"301", "/$arg_p"}, 0},
	}

	for _, c := range cases {
		if actual := len(NginxUriArgs(c.name, c.args)); actual != c.expected {
			t.Errorf("expected %s %v to have %d uri args, got %d", c.name, c.args, c.expected, actual)
		}
	}
}
