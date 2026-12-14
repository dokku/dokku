package common

import "testing"

func TestValidateNginxPropertyValue(t *testing.T) {
	valid := map[string][]string{
		"access-log-format":       {"combined", "main_json"},
		"access-log-path":         {"off", "/var/log/nginx/app-access.log", "/dev/stdout"},
		"bind-address-ipv4":       {"127.0.0.1", "0.0.0.0"},
		"bind-address-ipv6":       {"::1", "::", "[::]"},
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
		"bind-address-ipv4":       {"::1", "localhost"},
		"bind-address-ipv6":       {"127.0.0.1"},
		"client-body-timeout":     {"60s;", "forever"},
		"client-max-body-size":    {"1m\n"},
		"disable-custom-config":   {"yes"},
		"dns-resolver":            {"127.0.0.1; include x"},
		"hsts-max-age":            {"-1"},
		"nginx-conf-sigil-path":   {"/etc/nginx/nginx.conf", "../other/nginx.conf.sigil"},
		"nginx-service-command":   {"relative-command"},
		"proxy-buffering":         {"yes"},
		"proxy-buffers":           {"8"},
		"proxy-busy-buffers-size": {"16k }"},
		"proxy-http-version":      {"3"},
		"underscore-in-headers":   {"true"},
		"x-forwarded-for-value":   {"$remote_addr;\n  return 200", "a{b}", "a'b", "a\"b", "a\\b"},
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
