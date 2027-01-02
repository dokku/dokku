package nginxvhosts

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gliderlabs/sigil"
	_ "github.com/gliderlabs/sigil/builtin"
)

func templatePath(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Join(filepath.Dir(file), "templates", "nginx.conf.sigil")
}

func defaultVars() map[string]interface{} {
	return map[string]interface{}{
		"APP":                              "app",
		"DOKKU_ROOT":                       "/home/dokku",
		"DOKKU_LIB_ROOT":                   "/var/lib/dokku",
		"NOSSL_SERVER_NAME":                "app.example.com",
		"SSL_SERVER_NAME":                  "",
		"SSL_INUSE":                        "",
		"APP_SSL_PATH":                     "/home/dokku/app/tls",
		"DOKKU_APP_WEB_LISTENERS":          "127.0.0.1:5000",
		"DOKKU_APP_WEB_LISTENER_HOST":      "app.web.bridge.docker",
		"PROXY_PORT_MAP":                   "http:80:5000",
		"PROXY_UPSTREAM_PORTS":             "5000",
		"PROXY_PORT":                       "80",
		"PROXY_SSL_PORT":                   "443",
		"PROXY_KEEPALIVE":                  "",
		"NGINX_BIND_ADDRESS_IP4":           "",
		"NGINX_BIND_ADDRESS_IP6":           "::",
		"NGINX_DNS_RESOLVER":               "",
		"NGINX_DNS_RESOLVER_TIMEOUT":       "5s",
		"NGINX_DNS_ZONE":                   "docker",
		"NGINX_UPSTREAM_RESOLVE_SUPPORTED": "true",
		"NGINX_VARIABLE_PREFIX":            "dokku_app__",
		"NGINX_ACCESS_LOG_PATH":            "/var/log/nginx/app-access.log",
		"NGINX_ACCESS_LOG_FORMAT":          "",
		"NGINX_ERROR_LOG_PATH":             "/var/log/nginx/app-error.log",
		"NGINX_UNDERSCORE_IN_HEADERS":      "off",
		"CLIENT_BODY_TIMEOUT":              "60s",
		"CLIENT_HEADER_TIMEOUT":            "60s",
		"CLIENT_MAX_BODY_SIZE":             "1m",
		"KEEPALIVE_TIMEOUT":                "75s",
		"LINGERING_TIMEOUT":                "5s",
		"SEND_TIMEOUT":                     "60s",
		"PROXY_HTTP_VERSION":               "1.1",
		"PROXY_CONNECT_TIMEOUT":            "60s",
		"PROXY_READ_TIMEOUT":               "60s",
		"PROXY_SEND_TIMEOUT":               "60s",
		"PROXY_BUFFER_SIZE":                "4k",
		"PROXY_BUFFERING":                  "on",
		"PROXY_BUFFERS":                    "8 4k",
		"PROXY_BUSY_BUFFERS_SIZE":          "8k",
		"PROXY_X_FORWARDED_FOR":            "$remote_addr",
		"PROXY_X_FORWARDED_PORT":           "$server_port",
		"PROXY_X_FORWARDED_PROTO":          "$scheme",
		"PROXY_X_FORWARDED_SSL":            "",
		"HTTP2_DIRECTIVE_SUPPORTED":        "true",
		"HTTP2_ENABLED":                    "true",
		"HTTP3_ENABLED":                    "false",
		"HTTP3_SUPPORTED":                  "false",
		"PROXY_ROUTES":                     "",
		"PROXY_ROUTE_LISTENERS":            "",
		"PROXY_REDIRECTS":                  "",
	}
}

func renderTemplate(t *testing.T, vars map[string]interface{}) string {
	t.Helper()
	data, err := os.ReadFile(templatePath(t))
	if err != nil {
		t.Fatalf("read template: %v", err)
	}
	buf, err := sigil.Execute(data, vars, "nginx.conf.sigil")
	if err != nil {
		t.Fatalf("sigil.Execute: %v", err)
	}
	return buf.String()
}

func mustContain(t *testing.T, out, needle string) {
	t.Helper()
	if !strings.Contains(out, needle) {
		t.Errorf("expected output to contain %q\n--- output ---\n%s", needle, out)
	}
}

func mustNotContain(t *testing.T, out, needle string) {
	t.Helper()
	if strings.Contains(out, needle) {
		t.Errorf("expected output NOT to contain %q\n--- output ---\n%s", needle, out)
	}
}

func TestTemplate_HTTPOnlyBasicProxy(t *testing.T) {
	out := renderTemplate(t, defaultVars())
	mustContain(t, out, "listen      [::]:80;")
	mustContain(t, out, "proxy_pass  http://dokku_app_5000;")
	mustContain(t, out, "upstream dokku_app_5000 {")
	mustNotContain(t, out, "resolver ")
	mustNotContain(t, out, "$request_uri;")
	mustContain(t, out, "error_page 500 501 502 503")
	mustContain(t, out, "server_name app.example.com;")
	mustNotContain(t, out, "ssl_certificate")
	mustNotContain(t, out, "return 301 https")
	mustNotContain(t, out, "http2_push_preload")
}

func TestTemplate_ResolverTimeoutOverride(t *testing.T) {
	v := defaultVars()
	v["NGINX_DNS_RESOLVER"] = "127.0.0.1:1053"
	v["NGINX_DNS_RESOLVER_TIMEOUT"] = "2s"
	out := renderTemplate(t, v)
	mustContain(t, out, "resolver_timeout 2s;")
	mustNotContain(t, out, "resolver_timeout 5s;")
}

func TestTemplate_HTTPOnlyBasicProxyWithResolver(t *testing.T) {
	v := defaultVars()
	v["NGINX_DNS_RESOLVER"] = "127.0.0.1:1053"
	out := renderTemplate(t, v)
	mustContain(t, out, "listen      [::]:80;")
	mustContain(t, out, "upstream dokku_app_5000 {")
	mustContain(t, out, "zone dokku_app_5000 64k;")
	mustContain(t, out, "resolver 127.0.0.1:1053 valid=10s ipv6=off;")
	mustContain(t, out, "resolver_timeout 5s;")
	mustContain(t, out, "server app.web.bridge.docker:5000 resolve;")
	mustContain(t, out, "proxy_pass  http://dokku_app_5000;")
	mustNotContain(t, out, "$request_uri;")
	mustNotContain(t, out, "set $")
	mustNotContain(t, out, "server 10.0.0.1:5000;")
}

func TestTemplate_HTTPSEmitsPushPreloadWhenSupported(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "https:443:5000"
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	v["HTTP2_PUSH_SUPPORTED"] = "true"
	out := renderTemplate(t, v)
	mustContain(t, out, "http2_push_preload on;")
}

func TestTemplate_HTTPSOmitsPushPreloadWhenUnsupported(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "https:443:5000"
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	v["HTTP2_PUSH_SUPPORTED"] = "false"
	out := renderTemplate(t, v)
	mustNotContain(t, out, "http2_push_preload")
}

func TestTemplate_HTTPRedirectsToHTTPSWhenSSLInUse(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "http:80:5000 https:443:5000"
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	out := renderTemplate(t, v)

	port80, _, ok := strings.Cut(out, "listen      [::]:443")
	if !ok {
		t.Fatalf("expected an https server block in output:\n%s", out)
	}
	mustContain(t, port80, "return 301 https://$host:443$request_uri;")
	mustContain(t, port80, "include /home/dokku/app/nginx.conf.d/*.conf;")
	mustNotContain(t, port80, "proxy_pass  http://dokku_app_5000;")

	mustContain(t, out, "ssl_certificate           /home/dokku/app/tls/server.crt;")
	mustContain(t, out, "proxy_pass  http://dokku_app_5000;")
}

func TestTemplate_HTTPSWithHTTP2Directive(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "https:443:5000"
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	v["HTTP2_DIRECTIVE_SUPPORTED"] = "true"
	out := renderTemplate(t, v)
	mustContain(t, out, "listen      [::]:443 ssl;")
	mustContain(t, out, "http2 on;")
	mustNotContain(t, out, "listen      [::]:443 ssl http2;")
}

func TestTemplate_HTTPSWithHTTP2Parameter(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "https:443:5000"
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	v["HTTP2_DIRECTIVE_SUPPORTED"] = "false"
	out := renderTemplate(t, v)
	mustContain(t, out, "listen      [::]:443 ssl http2;")
	mustNotContain(t, out, "http2 on;")
}

func TestTemplate_HTTPSWithHTTP2DisabledDirectiveSupported(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "https:443:5000"
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	v["HTTP2_DIRECTIVE_SUPPORTED"] = "true"
	v["HTTP2_ENABLED"] = "false"
	out := renderTemplate(t, v)
	mustContain(t, out, "listen      [::]:443 ssl;")
	mustNotContain(t, out, "http2")
}

func TestTemplate_HTTPSWithHTTP2DisabledDirectiveUnsupported(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "https:443:5000"
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	v["HTTP2_DIRECTIVE_SUPPORTED"] = "false"
	v["HTTP2_ENABLED"] = "false"
	out := renderTemplate(t, v)
	mustContain(t, out, "listen      [::]:443 ssl;")
	mustNotContain(t, out, "http2")
}

func TestTemplate_HTTPSOmitsPushPreloadWhenHTTP2Disabled(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "https:443:5000"
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	v["HTTP2_DIRECTIVE_SUPPORTED"] = "false"
	v["HTTP2_PUSH_SUPPORTED"] = "true"
	v["HTTP2_ENABLED"] = "false"
	out := renderTemplate(t, v)
	mustNotContain(t, out, "http2_push_preload")
}

func TestTemplate_GRPCKeepsHTTP2WhenHTTP2Disabled(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "grpcs:443:50051"
	v["PROXY_UPSTREAM_PORTS"] = "50051"
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	v["HTTP2_ENABLED"] = "false"
	out := renderTemplate(t, v)
	mustContain(t, out, "http2 on;")
	mustContain(t, out, "grpc_pass  grpc://dokku_app_50051;")
}

func http3Vars(portMap string) map[string]interface{} {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = portMap
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	v["HTTP3_ENABLED"] = "true"
	v["HTTP3_SUPPORTED"] = "true"
	return v
}

func TestTemplate_HTTPSWithHTTP3(t *testing.T) {
	out := renderTemplate(t, http3Vars("http:80:5000 https:443:5000"))
	mustContain(t, out, "listen      [::]:443 quic;")
	mustContain(t, out, "listen      443 quic;")
	mustContain(t, out, "http3 on;")
	mustContain(t, out, `add_header Alt-Svc 'h3=":443"; ma=86400' always;`)
	mustContain(t, out, "listen      [::]:443 ssl;")
	mustNotContain(t, out, "reuseport")
	if strings.Count(out, "quic;") != 2 {
		t.Errorf("expected quic listeners only on the https server\n--- output ---\n%s", out)
	}
}

func TestTemplate_HTTPSWithHTTP3CustomPortAndBindAddress(t *testing.T) {
	v := http3Vars("https:8443:5000")
	v["NGINX_BIND_ADDRESS_IP4"] = "10.0.0.1"
	v["NGINX_BIND_ADDRESS_IP6"] = "fd00::1"
	out := renderTemplate(t, v)
	mustContain(t, out, "listen      [fd00::1]:8443 quic;")
	mustContain(t, out, "listen      10.0.0.1:8443 quic;")
	mustContain(t, out, `add_header Alt-Svc 'h3=":8443"; ma=86400' always;`)
}

func TestTemplate_HTTPSWithHTTP3AndHTTP2Disabled(t *testing.T) {
	v := http3Vars("https:443:5000")
	v["HTTP2_ENABLED"] = "false"
	out := renderTemplate(t, v)
	mustContain(t, out, "listen      [::]:443 quic;")
	mustNotContain(t, out, "http2")
}

func TestTemplate_HTTPSWithHTTP3Disabled(t *testing.T) {
	v := http3Vars("https:443:5000")
	v["HTTP3_ENABLED"] = "false"
	out := renderTemplate(t, v)
	mustNotContain(t, out, "quic")
	mustNotContain(t, out, "http3")
	mustNotContain(t, out, "Alt-Svc")
}

func TestTemplate_HTTPSWithHTTP3Unsupported(t *testing.T) {
	v := http3Vars("https:443:5000")
	v["HTTP3_SUPPORTED"] = "false"
	out := renderTemplate(t, v)
	mustNotContain(t, out, "quic")
	mustNotContain(t, out, "http3")
	mustNotContain(t, out, "Alt-Svc")
}

func TestTemplate_GRPCSIgnoresHTTP3(t *testing.T) {
	v := http3Vars("grpcs:443:50051")
	v["PROXY_UPSTREAM_PORTS"] = "50051"
	out := renderTemplate(t, v)
	mustContain(t, out, "grpc_pass  grpc://dokku_app_50051;")
	mustNotContain(t, out, "quic")
	mustNotContain(t, out, "Alt-Svc")
}

func TestDokkuConfTemplate_IncludesHTTP3ListenersBeforeApps(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(file), "templates", "dokku.conf.sigil"))
	if err != nil {
		t.Fatalf("read template: %v", err)
	}
	vars := map[string]interface{}{
		"DOKKU_ROOT":     "/home/dokku",
		"DOKKU_LIB_ROOT": "/var/lib/dokku",
		"NGINX_ROOT":     "/etc/nginx",
	}
	buf, err := sigil.Execute(data, vars, "dokku.conf.sigil")
	if err != nil {
		t.Fatalf("sigil.Execute: %v", err)
	}
	out := buf.String()
	listenersInclude := "include /var/lib/dokku/data/nginx-vhosts/http3/*.conf;"
	appInclude := "include /home/dokku/*/nginx.conf;"
	mustContain(t, out, listenersInclude)
	mustContain(t, out, appInclude)
	if strings.Index(out, listenersInclude) > strings.Index(out, appInclude) {
		t.Errorf("expected the http3 listener include before the app include\n--- output ---\n%s", out)
	}
}

func TestTemplate_NoWebListenersReturns502(t *testing.T) {
	v := defaultVars()
	v["DOKKU_APP_WEB_LISTENERS"] = ""
	out := renderTemplate(t, v)
	mustContain(t, out, "return 502;")
	mustNotContain(t, out, "$request_uri;")
	mustNotContain(t, out, "proxy_pass  http://dokku_app_5000;")
}

func TestTemplate_GRPCNoSSL(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "grpc:50051:50051"
	v["PROXY_UPSTREAM_PORTS"] = "50051"
	out := renderTemplate(t, v)
	mustContain(t, out, "grpc_pass  grpc://dokku_app_50051;")
	mustContain(t, out, "http2")
	mustNotContain(t, out, "ssl_certificate")
}

func TestTemplate_GRPCNoSSLWithResolver(t *testing.T) {
	v := defaultVars()
	v["NGINX_DNS_RESOLVER"] = "127.0.0.1:1053"
	v["PROXY_PORT_MAP"] = "grpc:50051:50051"
	v["PROXY_UPSTREAM_PORTS"] = "50051"
	out := renderTemplate(t, v)
	mustContain(t, out, "resolver 127.0.0.1:1053 valid=10s ipv6=off;")
	mustContain(t, out, "server app.web.bridge.docker:50051 resolve;")
	mustContain(t, out, "grpc_pass  grpc://dokku_app_50051;")
	mustNotContain(t, out, "$request_uri")
}

func TestTemplate_GRPCNoSSLWithResolverOnOlderNginx(t *testing.T) {
	v := defaultVars()
	v["NGINX_DNS_RESOLVER"] = "127.0.0.1:1053"
	v["NGINX_UPSTREAM_RESOLVE_SUPPORTED"] = "false"
	v["PROXY_PORT_MAP"] = "grpc:50051:50051"
	v["PROXY_UPSTREAM_PORTS"] = "50051"
	out := renderTemplate(t, v)
	mustContain(t, out, "resolver 127.0.0.1:1053 valid=10s ipv6=off;")
	mustContain(t, out, "set $dokku_app__upstream_port 50051;")
	mustContain(t, out, "grpc_pass grpc://app.web.bridge.docker:$dokku_app__upstream_port;")
	mustNotContain(t, out, "upstream dokku_app_50051 {")
	mustNotContain(t, out, " resolve;")
}

func TestTemplate_GRPCS(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "grpcs:443:50051"
	v["PROXY_UPSTREAM_PORTS"] = "50051"
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	out := renderTemplate(t, v)
	mustContain(t, out, "ssl_certificate           /home/dokku/app/tls/server.crt;")
	mustContain(t, out, "grpc_pass  grpc://dokku_app_50051;")
}

func TestTemplate_GRPCSkippedWithoutListeners(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "grpc:50051:50051"
	v["PROXY_UPSTREAM_PORTS"] = "50051"
	v["DOKKU_APP_WEB_LISTENERS"] = ""
	out := renderTemplate(t, v)
	mustNotContain(t, out, "grpc_pass")
	mustNotContain(t, out, "server {")
}

func TestTemplate_BindAddressIPv4(t *testing.T) {
	v := defaultVars()
	v["NGINX_BIND_ADDRESS_IP4"] = "127.0.0.1"
	out := renderTemplate(t, v)
	mustContain(t, out, "listen      127.0.0.1:80;")

	v2 := defaultVars()
	out2 := renderTemplate(t, v2)
	mustNotContain(t, out2, "listen      127.0.0.1")
	mustNotContain(t, out2, ":80;\n  listen      :80;")
}

func TestTemplate_BindAddressLists(t *testing.T) {
	v := defaultVars()
	v["NGINX_BIND_ADDRESS_IP4"] = "127.0.0.1,10.0.0.2"
	v["NGINX_BIND_ADDRESS_IP6"] = "::1,fd00::2"
	out := renderTemplate(t, v)
	mustContain(t, out, "listen      127.0.0.1:80;")
	mustContain(t, out, "listen      10.0.0.2:80;")
	mustContain(t, out, "listen      [::1]:80;")
	mustContain(t, out, "listen      [fd00::2]:80;")
	mustNotContain(t, out, "listen      80;")
	mustNotContain(t, out, "127.0.0.1,10.0.0.2")

	v2 := http3Vars("https:443:5000")
	v2["NGINX_BIND_ADDRESS_IP4"] = "127.0.0.1,10.0.0.2"
	out2 := renderTemplate(t, v2)
	mustContain(t, out2, "listen      127.0.0.1:443 quic;")
	mustContain(t, out2, "listen      10.0.0.2:443 quic;")
}

func TestTemplate_UpstreamBlock(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "http:80:5000 http:8080:5001"
	v["PROXY_UPSTREAM_PORTS"] = "5000 5001"
	v["DOKKU_APP_WEB_LISTENERS"] = "10.0.0.1:5000 10.0.0.2:5000"
	out := renderTemplate(t, v)
	mustContain(t, out, "upstream dokku_app_5000 {")
	mustContain(t, out, "upstream dokku_app_5001 {")
	mustContain(t, out, "server 10.0.0.1:5000;")
	mustContain(t, out, "server 10.0.0.2:5000;")
	mustContain(t, out, "server 10.0.0.1:5001;")
	mustContain(t, out, "server 10.0.0.2:5001;")
}

func TestTemplate_UpstreamResolvesInResolverMode(t *testing.T) {
	v := defaultVars()
	v["NGINX_DNS_RESOLVER"] = "127.0.0.1:1053"
	v["PROXY_PORT_MAP"] = "http:80:5000 http:8080:5001"
	v["PROXY_UPSTREAM_PORTS"] = "5000 5001"
	v["DOKKU_APP_WEB_LISTENERS"] = "10.0.0.1:5000 10.0.0.2:5000"
	v["PROXY_KEEPALIVE"] = "16"
	out := renderTemplate(t, v)
	mustContain(t, out, "upstream dokku_app_5000 {")
	mustContain(t, out, "upstream dokku_app_5001 {")
	mustContain(t, out, "zone dokku_app_5001 64k;")
	mustContain(t, out, "server app.web.bridge.docker:5000 resolve;")
	mustContain(t, out, "server app.web.bridge.docker:5001 resolve;")
	mustContain(t, out, "keepalive 16;")
	mustNotContain(t, out, "server 10.0.0.1:5000;")
	mustNotContain(t, out, "server 10.0.0.2:5000;")
}

func TestTemplate_ResolverOnOlderNginx(t *testing.T) {
	v := defaultVars()
	v["NGINX_DNS_RESOLVER"] = "127.0.0.1:1053"
	v["NGINX_UPSTREAM_RESOLVE_SUPPORTED"] = "false"
	v["PROXY_PORT_MAP"] = "http:80:5000 http:8080:5001"
	v["PROXY_UPSTREAM_PORTS"] = "5000 5001"
	v["DOKKU_APP_WEB_LISTENERS"] = "10.0.0.1:5000"
	v["PROXY_KEEPALIVE"] = "16"
	v["PROXY_ROUTE_LISTENERS"] = "worker|5002|10.0.0.3:5002"
	out := renderTemplate(t, v)
	mustContain(t, out, "resolver 127.0.0.1:1053 valid=10s ipv6=off;")
	mustContain(t, out, "resolver_timeout 5s;")
	mustContain(t, out, "set $dokku_app__upstream_port 5000;")
	mustContain(t, out, "set $dokku_app__upstream_port 5001;")
	mustContain(t, out, "proxy_pass http://app.web.bridge.docker:$dokku_app__upstream_port;")
	mustNotContain(t, out, "upstream dokku_app_5000 {")
	mustNotContain(t, out, "upstream dokku_app_5001 {")
	mustNotContain(t, out, "zone dokku_app_")
	mustNotContain(t, out, " resolve;")
	mustNotContain(t, out, "server 10.0.0.1:5000;")
	mustContain(t, out, "upstream dokku_app_worker_5002 {")
	mustContain(t, out, "server 10.0.0.3:5002;")
	mustContain(t, out, "keepalive 16;")
}

func TestTemplate_UpstreamWithKeepalive(t *testing.T) {
	v := defaultVars()
	v["PROXY_KEEPALIVE"] = "16"
	out := renderTemplate(t, v)
	mustContain(t, out, "keepalive 16;")

	v2 := defaultVars()
	out2 := renderTemplate(t, v2)
	mustNotContain(t, out2, "keepalive 16;")
}

func TestTemplate_AccessLogFormat(t *testing.T) {
	v := defaultVars()
	v["NGINX_ACCESS_LOG_FORMAT"] = "json"
	v["NGINX_ACCESS_LOG_PATH"] = "/var/log/nginx/app-access.log"
	out := renderTemplate(t, v)
	mustContain(t, out, "access_log  /var/log/nginx/app-access.log json;")

	v2 := defaultVars()
	v2["NGINX_ACCESS_LOG_FORMAT"] = "json"
	v2["NGINX_ACCESS_LOG_PATH"] = "off"
	out2 := renderTemplate(t, v2)
	mustContain(t, out2, "access_log  off;")
	mustNotContain(t, out2, "access_log  off json;")
}

func TestTemplate_XForwardedSSL(t *testing.T) {
	v := defaultVars()
	v["PROXY_X_FORWARDED_SSL"] = "on"
	out := renderTemplate(t, v)
	mustContain(t, out, "proxy_set_header X-Forwarded-Ssl on;")

	v2 := defaultVars()
	out2 := renderTemplate(t, v2)
	mustNotContain(t, out2, "X-Forwarded-Ssl")
}

func TestTemplate_RouteLocationAndUpstream(t *testing.T) {
	v := defaultVars()
	v["PROXY_ROUTES"] = "api|5001|/api/v0|0"
	v["PROXY_ROUTE_LISTENERS"] = "api|5001|10.0.0.3:5001,10.0.0.4:5001"
	out := renderTemplate(t, v)
	mustContain(t, out, "location /api/v0 {")
	mustContain(t, out, "proxy_pass http://dokku_app_api_5001;")
	mustNotContain(t, out, "proxy_pass http://dokku_app_api_5001/;")
	mustContain(t, out, "upstream dokku_app_api_5001 {")
	mustContain(t, out, "server 10.0.0.3:5001;")
	mustContain(t, out, "server 10.0.0.4:5001;")
}

func TestTemplate_RouteUpstreamRenderedInResolverMode(t *testing.T) {
	v := defaultVars()
	v["NGINX_DNS_RESOLVER"] = "127.0.0.1:1053"
	v["PROXY_ROUTES"] = "api|5001|/api/v0|0"
	v["PROXY_ROUTE_LISTENERS"] = "api|5001|10.0.0.3:5001"
	out := renderTemplate(t, v)
	mustContain(t, out, "proxy_pass  http://dokku_app_5000;")
	mustContain(t, out, "server app.web.bridge.docker:5000 resolve;")
	mustContain(t, out, "proxy_pass http://dokku_app_api_5001;")
	mustContain(t, out, "upstream dokku_app_api_5001 {")
	mustContain(t, out, "server 10.0.0.3:5001;")
}

func TestTemplate_RouteStripPrefix(t *testing.T) {
	v := defaultVars()
	v["PROXY_ROUTES"] = "api|5001|/api/v0|1"
	v["PROXY_ROUTE_LISTENERS"] = "api|5001|10.0.0.3:5001"
	out := renderTemplate(t, v)
	mustContain(t, out, "proxy_pass http://dokku_app_api_5001/;")
}

func TestTemplate_RouteOmittedOnRedirect(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "http:80:5000 https:443:5000"
	v["SSL_INUSE"] = "true"
	v["SSL_SERVER_NAME"] = "app.example.com"
	v["PROXY_ROUTES"] = "api|5001|/api/v0|0"
	v["PROXY_ROUTE_LISTENERS"] = "api|5001|10.0.0.3:5001"
	out := renderTemplate(t, v)

	port80, port443, ok := strings.Cut(out, "listen      [::]:443")
	if !ok {
		t.Fatalf("expected an https server block in output:\n%s", out)
	}
	mustNotContain(t, port80, "location /api/v0")
	mustContain(t, port443, "location /api/v0 {")
}

func TestTemplate_NoRoutesRendersNoRouteBlocks(t *testing.T) {
	out := renderTemplate(t, defaultVars())
	mustNotContain(t, out, "upstream dokku_app_api_")
	mustNotContain(t, out, "location /api/v0")
}

func TestTemplate_NginxConfDIncludeAlways(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(map[string]interface{})
	}{
		{"http", func(v map[string]interface{}) {}},
		{"http_redirect", func(v map[string]interface{}) {
			v["PROXY_PORT_MAP"] = "http:80:5000 https:443:5000"
			v["SSL_INUSE"] = "true"
			v["SSL_SERVER_NAME"] = "app.example.com"
		}},
		{"grpc", func(v map[string]interface{}) {
			v["PROXY_PORT_MAP"] = "grpc:50051:50051"
			v["PROXY_UPSTREAM_PORTS"] = "50051"
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := defaultVars()
			tc.mutate(v)
			out := renderTemplate(t, v)
			mustContain(t, out, "include /home/dokku/app/nginx.conf.d/*.conf;")
		})
	}
}

func TestTemplate_NoRedirectsRendersNoRedirectBlocks(t *testing.T) {
	out := renderTemplate(t, defaultVars())
	mustNotContain(t, out, "$request_uri;")
	if strings.Count(out, "server {") != 1 {
		t.Errorf("expected a single server block\n--- output ---\n%s", out)
	}
}

func TestTemplate_RedirectHTTP(t *testing.T) {
	v := defaultVars()
	v["PROXY_REDIRECTS"] = "www.example.com|app.example.com|301|false"
	out := renderTemplate(t, v)
	mustContain(t, out, "server_name www.example.com;")
	mustContain(t, out, "return 301 $scheme://app.example.com$request_uri;")
	mustContain(t, out, "server_name app.example.com;")
	if strings.Count(out, "server {") != 2 {
		t.Errorf("expected an app and a redirect server block\n--- output ---\n%s", out)
	}
}

func TestTemplate_RedirectMultipleWithCodes(t *testing.T) {
	v := defaultVars()
	v["PROXY_REDIRECTS"] = "old.example.com|app.example.com|308|false www.example.com|app.example.com|302|false"
	out := renderTemplate(t, v)
	mustContain(t, out, "server_name old.example.com;")
	mustContain(t, out, "return 308 $scheme://app.example.com$request_uri;")
	mustContain(t, out, "server_name www.example.com;")
	mustContain(t, out, "return 302 $scheme://app.example.com$request_uri;")
}

func TestTemplate_RedirectHTTPSWhenCertCoversSource(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "http:80:5000 https:443:5000"
	v["SSL_INUSE"] = "true"
	v["PROXY_REDIRECTS"] = "www.example.com|app.example.com|301|true"
	out := renderTemplate(t, v)
	if strings.Count(out, "server_name www.example.com;") != 2 {
		t.Errorf("expected http and https redirect blocks\n--- output ---\n%s", out)
	}
	if strings.Count(out, "return 301 $scheme://app.example.com$request_uri;") != 2 {
		t.Errorf("expected two redirect returns\n--- output ---\n%s", out)
	}
	if strings.Count(out, "ssl_certificate           /home/dokku/app/tls/server.crt;") != 2 {
		t.Errorf("expected the app cert on the app and redirect https blocks\n--- output ---\n%s", out)
	}
}

func TestTemplate_RedirectSkipsHTTPSWhenCertDoesNotCoverSource(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "http:80:5000 https:443:5000"
	v["SSL_INUSE"] = "true"
	v["PROXY_REDIRECTS"] = "www.example.com|app.example.com|301|false"
	out := renderTemplate(t, v)
	if strings.Count(out, "server_name www.example.com;") != 1 {
		t.Errorf("expected only an http redirect block\n--- output ---\n%s", out)
	}
	if strings.Count(out, "ssl_certificate           /home/dokku/app/tls/server.crt;") != 1 {
		t.Errorf("expected the app cert only on the app https block\n--- output ---\n%s", out)
	}
}

func TestTemplate_RedirectIncludesNginxConfD(t *testing.T) {
	v := defaultVars()
	v["PROXY_REDIRECTS"] = "www.example.com|app.example.com|301|false"
	out := renderTemplate(t, v)
	if strings.Count(out, "include /home/dokku/app/nginx.conf.d/*.conf;") != 2 {
		t.Errorf("expected nginx.conf.d include in the app and redirect blocks\n--- output ---\n%s", out)
	}
}

func TestTemplate_RedirectOmittedForGRPC(t *testing.T) {
	v := defaultVars()
	v["PROXY_PORT_MAP"] = "grpc:50051:50051"
	v["PROXY_REDIRECTS"] = "www.example.com|app.example.com|301|false"
	out := renderTemplate(t, v)
	mustNotContain(t, out, "server_name www.example.com;")
}
