package proxy

import "testing"

func TestValidateLabel(t *testing.T) {
	tests := []struct {
		name      string
		proxyType string
		key       string
		value     string
		wantErr   bool
	}{
		{"caddy directive", "caddy", "caddy.header", "X-Frame-Options DENY", false},
		{"caddy named matcher", "caddy", "caddy.@api.path", "/api/*", false},
		{"caddy placeholder", "caddy", "caddy.reverse_proxy", "{{upstreams 5000}}", false},
		{"caddy site", "caddy", "caddy", "other.example.com", true},
		{"caddy extra site", "caddy", "caddy_1", "other.example.com", true},
		{"caddy extra site directive", "caddy", "caddy_1.reverse_proxy", "{{upstreams 5000}}", true},
		{"caddy single quote", "caddy", "caddy.header", "x' --privileged -v /:/host '", true},
		{"caddy newline", "caddy", "caddy.header", "x\ncaddy=other.example.com", true},
		{"caddy tab", "caddy", "caddy.header", "x\ty", true},
		{"caddy key with space", "caddy", "caddy.header x", "y", true},
		{"caddy key with equals", "caddy", "caddy.a=b", "y", true},
		{"caddy key with quote", "caddy", "caddy.a'", "y", true},
		{"caddy reverse proxy to unix socket", "caddy", "caddy.reverse_proxy", "unix//var/run/docker.sock", true},
		{"caddy h2c unix socket", "caddy", "caddy.reverse_proxy", "unix+h2c//var/run/docker.sock", true},
		{"caddy route unix socket", "caddy", "caddy.route.1_reverse_proxy", "UNIX//var/run/docker.sock", true},
		{"caddy root", "caddy", "caddy.root", "* /data", true},
		{"caddy file server", "caddy", "caddy.file_server", "browse", true},
		{"caddy ordered file server", "caddy", "caddy.handle_path.0_file_server", "", true},
		{"caddy indexed root", "caddy", "caddy.root_1", "* /etc", true},
		{"caddy import", "caddy", "caddy.import", "snippet", true},
		{"caddy templates", "caddy", "caddy.templates", "", true},
		{"caddy php fastcgi", "caddy", "caddy.php_fastcgi", "127.0.0.1:9000", true},
		{"caddy ordered reverse proxy", "caddy", "caddy.route.0_reverse_proxy", "{{upstreams 5000}}", false},
		{"caddy rootless key", "caddy", "caddy.header.rooted", "1", false},
		{"other proxy key", "caddy", "traefik.enable", "true", true},
		{"dokku key", "caddy", "com.dokku.app-name", "other", true},
		{"traefik enable", "traefik", "traefik.enable", "true", false},
		{"traefik docker network", "traefik", "traefik.docker.network", "bridge", false},
		{"traefik own router middlewares", "traefik", "traefik.http.routers.app-web-https.middlewares", "app-web-https@docker", false},
		{"traefik own middleware", "traefik", "traefik.http.middlewares.app-web-https.headers.customrequestheaders.X-Test", "1", false},
		{"traefik own service", "traefik", "traefik.http.services.app-web-http.loadbalancer.server.port", "5000", false},
		{"traefik own redirect", "traefik", "traefik.http.middlewares.app-redirect-0-https.redirectregex.permanent", "false", false},
		{"traefik regex value with backslash", "traefik", "traefik.http.middlewares.app-web-https.redirectregex.regex", `^https://www\.(.*)`, false},
		{"traefik own router rule", "traefik", "traefik.http.routers.app-web-https.rule", "Host(`other.example.com`)", true},
		{"traefik own router priority", "traefik", "traefik.http.routers.app-web-https.priority", "1000", true},
		{"traefik own router tls domains", "traefik", "traefik.http.routers.app-web-https.tls.domains[0].main", "other.example.com", true},
		{"traefik other app router", "traefik", "traefik.http.routers.app-api-web-http.middlewares", "x", true},
		{"traefik new router", "traefik", "traefik.http.routers.x.rule", "Host(`other.example.com`)", true},
		{"traefik worker router", "traefik", "traefik.http.routers.app-worker-http.service", "x", true},
		{"traefik tcp router", "traefik", "traefik.tcp.routers.app-web-https.rule", "HostSNI(`*`)", true},
		{"traefik udp", "traefik", "traefik.udp.services.app-web-http.loadbalancer.server.port", "53", true},
		{"traefik name only", "traefik", "traefik.http.routers.app-web-http", "x", true},
		{"traefik api service", "traefik", "traefik.http.routers.app-web-https.service", "api@internal", true},
		{"traefik dashboard service", "traefik", "traefik.http.routers.app-web-http.service", "Dashboard@Internal", true},
		{"traefik noop service", "traefik", "traefik.http.routers.app-redirect-0-https.service", "noop@internal", false},
		{"haproxy own property", "haproxy", "haproxy.app-web.balance", "roundrobin", false},
		{"haproxy host", "haproxy", "haproxy.app-web.host", "other.example.com", true},
		{"haproxy port", "haproxy", "haproxy.app-web.port", "443", true},
		{"haproxy redirect", "haproxy", "haproxy.app-web.redirect", `{"other.example.com":"x"}`, true},
		{"haproxy other definition", "haproxy", "haproxy.other-web.balance", "roundrobin", true},
		{"haproxy definition only", "haproxy", "haproxy.app-web.", "x", true},
		{"openresty property", "openresty", "openresty.client-max-body-size", "10m", false},
		{"openresty domains", "openresty", "openresty.domains", "other.example.com", true},
		{"openresty include", "openresty", "openresty.include-http-x.conf", "eA==", true},
		{"openresty route", "openresty", "openresty.route.0.path", "/", true},
		{"openresty redirect", "openresty", "openresty.redirect.0.source", "other.example.com", true},
		{"openresty semicolon", "openresty", "openresty.client-max-body-size", "1m; lua_code_cache off", true},
		{"openresty brace", "openresty", "openresty.client-max-body-size", "1m }", true},
		{"openresty backslash", "openresty", "openresty.client-max-body-size", `1m\`, true},
		{"openresty double quote", "openresty", "openresty.client-max-body-size", `1m"`, true},
		{"unknown proxy", "nginx", "nginx.x", "y", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateLabel(tt.proxyType, "app", tt.key, tt.value)
			if tt.wantErr && err == nil {
				t.Errorf("ValidateLabel(%q, %q, %q) expected an error", tt.proxyType, tt.key, tt.value)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("ValidateLabel(%q, %q, %q) unexpected error: %v", tt.proxyType, tt.key, tt.value, err)
			}
		})
	}
}

func TestLabelProxyType(t *testing.T) {
	tests := map[string]string{
		"caddy":                     "caddy",
		"caddy_1":                   "caddy",
		"caddy.reverse_proxy":       "caddy",
		"traefik.enable":            "traefik",
		"haproxy.app-web.host":      "haproxy",
		"openresty.domains":         "openresty",
		"com.dokku.app-name":        "",
		"org.opencontainers.source": "",
		"traefikx":                  "",
	}

	for key, want := range tests {
		if got := LabelProxyType(key); got != want {
			t.Errorf("LabelProxyType(%q) = %q, want %q", key, got, want)
		}
	}
}
