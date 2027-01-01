package nginxvhosts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dokku/nginx-config-validator/presets"
)

// testPolicy holds a policy pointing at temporary directories along with those directories
type testPolicy struct {
	policy   presets.DokkuApp
	confRoot string
	confD    string
	logDir   string
	cacheDir string
	serveDir string
	mountDir string
	outside  string
}

// newTestPolicy creates temporary directories and a policy that uses them
func newTestPolicy(t *testing.T) testPolicy {
	t.Helper()
	return newTestPolicyAt(t, t.TempDir())
}

// newTestPolicyAt creates the directories of a test policy under base and a policy that uses them
func newTestPolicyAt(t *testing.T, base string) testPolicy {
	t.Helper()
	tp := testPolicy{
		confRoot: filepath.Join(base, "etc-nginx"),
		confD:    filepath.Join(base, "home", "app", "nginx.conf.d"),
		logDir:   filepath.Join(base, "log"),
		cacheDir: filepath.Join(base, "cache"),
		serveDir: filepath.Join(base, "lib", "data", "nginx-vhosts", "dokku-errors"),
		mountDir: filepath.Join(base, "lib", "data", "storage", "app-static"),
		outside:  filepath.Join(base, "outside"),
	}
	for _, dir := range []string{tp.confRoot, tp.confD, tp.logDir, tp.cacheDir, tp.serveDir, tp.mountDir, tp.outside} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}

	tp.policy = presets.DokkuApp{
		ConfRoot:    tp.confRoot,
		IncludeDirs: []string{tp.confRoot, tp.confD},
		LogDir:      tp.logDir,
		CacheDirs:   []string{tp.cacheDir},
		ServeDirs:   []string{tp.serveDir, tp.mountDir},
	}
	return tp
}

// writeFile writes a file and returns its path
func writeFile(t *testing.T, path string, contents string, mode os.FileMode) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

// checkConfig writes a config into a temporary file and checks it against the policy
func (tp testPolicy) checkConfig(t *testing.T, contents string) error {
	t.Helper()
	path := writeFile(t, filepath.Join(t.TempDir(), "nginx.conf"), contents, 0644)
	return checkAppConfig(tp.policy, path)
}

func TestCheckAppConfigDefaultTemplate(t *testing.T) {
	tp := newTestPolicy(t)
	base := filepath.Dir(filepath.Dir(filepath.Dir(tp.confD)))
	tlsDir := filepath.Join(base, "home", "app", "tls")
	if err := os.MkdirAll(tlsDir, 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeFile(t, filepath.Join(tlsDir, "server.crt"), "crt", 0644)
	writeFile(t, filepath.Join(tlsDir, "server.key"), "key", 0644)
	writeFile(t, filepath.Join(tp.confD, "extra.conf"), "add_header X-Extra 1;\n", 0644)

	vars := defaultVars()
	vars["DOKKU_ROOT"] = filepath.Join(base, "home")
	vars["DOKKU_LIB_ROOT"] = filepath.Join(base, "lib")
	vars["APP"] = "app"
	vars["APP_SSL_PATH"] = tlsDir
	vars["SSL_INUSE"] = "true"
	vars["SSL_SERVER_NAME"] = "app.example.com"
	vars["PROXY_PORT_MAP"] = "http:80:5000 https:443:5000"
	vars["NGINX_ACCESS_LOG_PATH"] = filepath.Join(tp.logDir, "app-access.log")
	vars["NGINX_ERROR_LOG_PATH"] = filepath.Join(tp.logDir, "app-error.log")

	rendered := renderTemplate(t, vars)
	if err := tp.checkConfig(t, rendered); err != nil {
		t.Fatalf("expected the default template to pass, got: %v", err)
	}
}

func TestCheckAppConfigAllowed(t *testing.T) {
	tp := newTestPolicy(t)
	tp.policy.AllowVariablePaths = true
	for name, config := range allowedAppConfigs(t, tp) {
		t.Run(name, func(t *testing.T) {
			if err := tp.checkConfig(t, config); err != nil {
				t.Fatalf("expected config to pass, got: %v", err)
			}
		})
	}
}

// allowedAppConfigs writes the files the allowed configs refer to and returns the configs, by name
func allowedAppConfigs(t *testing.T, tp testPolicy) map[string]string {
	t.Helper()
	writeFile(t, filepath.Join(tp.confRoot, "mime.types"), "types { text/html html; }\n", 0644)
	writeFile(t, filepath.Join(tp.confD, "a.conf"), "add_header X-A 1;\n", 0644)
	readable := writeFile(t, filepath.Join(tp.outside, "server.crt"), "crt", 0644)

	return map[string]string{
		"include from conf root":          "include " + filepath.Join(tp.confRoot, "mime.types") + ";",
		"relative include":                "include mime.types;",
		"glob include":                    "server { include " + tp.confD + "/*.conf; }",
		"glob include without matches":    "server { include " + tp.confD + "/*.missing; }",
		"readable certificate":            "server { ssl_certificate " + readable + "; }",
		"inline certificate":              "server { ssl_certificate data:abc; }",
		"log in log dir":                  "server { access_log " + filepath.Join(tp.logDir, "app.log") + " combined; }",
		"log with variable in log dir":    "server { access_log " + tp.logDir + "/$host.log; }",
		"log off":                         "server { access_log off; error_log /dev/null; }",
		"log to syslog":                   "server { error_log syslog:server=unix:/dev/log; }",
		"cache in cache dir":              "proxy_cache_path " + filepath.Join(tp.cacheDir, "app") + " levels=1:2 keys_zone=app:10m;",
		"temp in cache dir":               "server { client_body_temp_path " + filepath.Join(tp.cacheDir, "body") + " 1 2; }",
		"auth basic file":                 "server { auth_basic_user_file /etc/shadow; }",
		"root in serve dir":               "server { root " + tp.serveDir + "; }",
		"alias in mount dir":              "server { location /static/ { alias " + tp.mountDir + "/; autoindex on; } }",
		"root with host variable":         "server { root " + tp.mountDir + "/$host; }",
		"store in mount dir":              "server { location / { proxy_store " + tp.mountDir + "/$uri; proxy_pass http://127.0.0.1:5000; } }",
		"store on":                        "server { location / { proxy_store on; } }",
		"rewrite with uri":                "server { rewrite ^ /$uri break; }",
		"redirect with dots":              "server { return 302 /../x; }",
		"redirect with any capture":       "server { rewrite ^/old(.*)$ /new$1 permanent; }",
		"try files":                       "server { try_files $uri $uri/ /index.html =404; }",
		"error page":                      "server { error_page 404 /404.html; error_page 500 =200 @fallback; }",
		"proxy to loopback":               "upstream app { server 127.0.0.1:5000; } server { location / { proxy_pass http://app; } }",
		"if regex without capture use":    "server { if ($http_user_agent ~* bot) { return 403; } }",
		"map body":                        "map $host $x { default /etc/shadow; access_log /tmp/x; }",
		"location with absolute uri arg":  "server { location /etc/shadow { return 301 /etc/shadow; } }",
		"query string after a uri":        "server { rewrite ^/a$ /b?x=1 break; add_before_body /header.html; return 302 /next?a=../b; }",
		"proxy redirect to a uri":         "server { location / { proxy_pass http://127.0.0.1:5000; proxy_redirect /old/ /new/; } }",
		"alias with a variable and slash": "server { location /x/ { alias " + tp.mountDir + "/$host/; } }",
		"alias with matching slashes":     "server { location /static/ { alias " + tp.mountDir + "/static/; } }",
		"alias of a file without slashes": "server { location /favicon.ico { alias " + tp.mountDir + "/favicon.ico; } }",
		"exact location alias":            "server { location = /robots.txt { alias " + tp.mountDir + "/robots.txt; } }",
	}
}

func TestCheckAppConfigRejected(t *testing.T) {
	tp := newTestPolicy(t)
	tp.policy.AllowVariablePaths = true
	for name, config := range rejectedAppConfigs(t, tp) {
		t.Run(name, func(t *testing.T) {
			err := tp.checkConfig(t, config)
			if err == nil {
				t.Fatalf("expected config to be rejected: %s", config)
			}
			t.Log(err)
		})
	}
}

// rejectedAppConfigs writes the files and links the rejected configs refer to and returns the configs, by name
func rejectedAppConfigs(t *testing.T, tp testPolicy) map[string]string {
	t.Helper()
	outsideConf := writeFile(t, filepath.Join(tp.outside, "evil.conf"), "add_header X 1;\n", 0644)
	writeFile(t, filepath.Join(tp.confD, "nested.conf"), "access_log /etc/cron.d/x;\n", 0644)
	if err := os.Symlink(outsideConf, filepath.Join(tp.confRoot, "link.conf")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := os.Symlink(tp.outside, filepath.Join(tp.cacheDir, "linked")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	return map[string]string{
		"certificate with variable":        "server { ssl_certificate /etc/$ssl_server_name.crt; }",
		"alias with uri capture":           "server { location ~ ^/s/([a-z0-9_-]+)$ { alias " + tp.mountDir + "/$1; } }",
		"alias with file name capture":     "server { location ~* ^/i/([a-z0-9_-]+\\.(?:png|jpg))$ { alias " + tp.mountDir + "/$1; } }",
		"alias with two captures":          "server { location ~ ^/s/([a-z]+)/([0-9]+)$ { alias " + tp.mountDir + "/$1/$2; } }",
		"if capture from host":             "server { if ($host ~ ^([a-z0-9-]+)\\.example\\.com$) { set $x 1; } root " + tp.mountDir + "/$1; }",
		"rewrite with a capture":           "server { rewrite ^/old/([a-z0-9_-]+)$ /new/$1 last; }",
		"include outside allowed dirs":     "server { include " + outsideConf + "; }",
		"include traversing out":           "server { include " + tp.confRoot + "/../outside/evil.conf; }",
		"relative include traversing":      "server { include ../outside/evil.conf; }",
		"include symlink out":              "server { include " + filepath.Join(tp.confRoot, "link.conf") + "; }",
		"glob include outside":             "server { include " + tp.outside + "/*.conf; }",
		"missing include":                  "server { include " + filepath.Join(tp.confRoot, "missing.conf") + "; }",
		"nested include contents":          "server { include " + tp.confD + "/*.conf; }",
		"include in map body":              "map $host $x { include " + outsideConf + "; }",
		"unreadable certificate key":       "server { ssl_certificate_key " + filepath.Join(tp.outside, "missing.key") + "; }",
		"engine certificate key":           "server { ssl_certificate_key engine:pkcs11:id; }",
		"unreadable js import":             "js_import main from " + filepath.Join(tp.outside, "missing.js") + ";",
		"log outside log dir":              "server { access_log /etc/cron.d/x; }",
		"error log outside log dir":        "error_log /etc/cron.d/x warn;",
		"log traversing out":               "server { access_log " + tp.logDir + "/../outside/x.log; }",
		"relative log":                     "server { access_log logs/x.log; }",
		"variable log outside log dir":     "server { access_log /etc/$host; }",
		"log with request variable":        "server { access_log " + tp.logDir + "/$arg_p; }",
		"log dir itself":                   "server { error_log " + tp.logDir + "; }",
		"cache outside cache dir":          "proxy_cache_path /etc/sudoers.d keys_zone=x:1m;",
		"cache dir itself":                 "proxy_cache_path " + tp.cacheDir + " keys_zone=x:1m;",
		"cache through symlink":            "proxy_cache_path " + filepath.Join(tp.cacheDir, "linked", "x") + " keys_zone=x:1m;",
		"temp outside cache dir":           "server { proxy_temp_path /root; }",
		"relative cache":                   "proxy_cache_path cache keys_zone=x:1m;",
		"perl module":                      "perl_modules /tmp;",
		"perl require":                     "perl_require x.pm;",
		"init lua block":                   "init_by_lua_block { os.execute(\"id\") }",
		"init lua file":                    "init_by_lua_file /tmp/x.lua;",
		"load module":                      "load_module /tmp/x.so;",
		"unterminated block":               "server {",
		"rejected directive in location":   "server { location / { access_log /etc/x; } }",
		"log path outside log dir":         "server { access_log /srv/logs/app-access.log; }",
		"root outside serve dirs":          "server { root /etc; }",
		"alias of log dir":                 "server { location /l/ { alias " + tp.logDir + "/; autoindex on; } }",
		"alias outside serve dirs":         "server { location / { alias /root/; } }",
		"relative root":                    "server { root html; }",
		"root traversing out":              "server { root " + tp.serveDir + "/../../../../outside; }",
		"root with dot segment":            "server { root " + tp.serveDir + "/./x; }",
		"root with request variable":       "server { root " + tp.mountDir + "/$arg_p; }",
		"root with only variable":          "server { root $document_root; }",
		"alias with request variable":      "server { location / { alias " + tp.mountDir + "/$request_uri; } }",
		"store outside serve dirs":         "server { location / { proxy_store /etc/$uri; } }",
		"rewrite with request variable":    "server { rewrite ^ /$arg_p break; root " + tp.serveDir + "; }",
		"try files with request variable":  "server { try_files /$arg_p =404; }",
		"error page with request variable": "server { error_page 404 /$arg_p; }",
		"capture from request variable":    "server { if ($args ~ p=(.*)) { set $x 1; } root " + tp.mountDir + "/$1; }",
		"worker lua":                       "server { location / { content_by_lua_block { local t = { a = \"}\" } ngx.say(t.a) } } }",
		"worker lua file":                  "server { location / { content_by_lua_file /root/app.lua; } }",
		"njs handler":                      "server { location / { js_content main.handler; } }",
		"proxy to unix socket":             "server { location / { proxy_pass http://unix:/var/run/docker.sock:/; } }",
		"fastcgi to unix socket":           "server { location / { fastcgi_pass unix:/run/php/php-fpm.sock; } }",
		"upstream unix socket":             "upstream app { server unix:/var/run/docker.sock; }",
		"log after a dollar brace":         "server { default_type ${;error_log /etc/cron.d/x; }",
		"log after a brace in a word":      "server { default_type a}; access_log /etc/cron.d/x; }",
		"capture with spaced parens":       "server { if ( $args ~ p=(.*) ) { set $x 1; } root " + tp.mountDir + "/$1; }",
		"scripting directive quoted":       "server { location / { \"content_by_lua_block\" { ngx.say(1) } } }",
		"glob include with a class":        "server { include " + tp.confD + "/[a].conf; }",
		"log path with a nul byte":         "server { error_log \"/etc/cron.d/x\x00/../../../" + tp.logDir + "/a\"; }",
		"access log with a nul byte":       "server { access_log /etc/cron.d/x\x00/../../../" + tp.logDir + "/a; }",
		"cache path with a nul byte":       "proxy_cache_path \"/etc/x\x00/../../" + tp.cacheDir + "/a\" keys_zone=a:1m;",
		"try files with parent segments":   "server { try_files /../../../../../../../../etc/passwd =404; }",
		"rewrite with parent segments":     "server { rewrite ^ /../../../../../../../etc/passwd break; }",
		"error page with parent segments":  "server { error_page 404 /../../../../../../etc/passwd; }",
		"try files with encoded segments":  "server { try_files /%2E%2e/etc/passwd =404; }",
		"capture that rebuilds parents":    "server { location ~ ^/(..)x/(..)x/(.*)$ { alias " + tp.mountDir + "/$1/$2/$3; } }",
		"capture from mid segment":         "server { location ~ ^/s(.*)$ { alias " + tp.mountDir + "/$1; } }",
		"if capture that rebuilds parents": "server { if ($uri ~ ^/(..)x/(..)x/(.*)$) { set $a 1; } root " + tp.mountDir + "/$1/$2/$3; }",
		"capture that can hold slashes":    "server { location ~ ^/s/(.*)$ { alias " + tp.mountDir + "/$1; } }",
		"capture that can be dots":         "server { location ~ ^/s/([a-z.]+)$ { alias " + tp.mountDir + "/$1; } }",
		"capture from host can be a dot":   "server { if ($host ~ ^(.+)$) { set $x 1; } root " + tp.mountDir + "/$1$1; }",
		"whole match capture":              "server { location ~ ^/s/[a-z]+$ { alias " + tp.mountDir + "/$0; } }",
		"whole match of a safe regex":      "server { location ~ [a-z]+$ { alias " + tp.mountDir + "/$0; } }",
		"capture with no regex":            "server { location /s/ { alias " + tp.mountDir + "/$1; } }",
		"capture also set unsafely":        "server { location ~ ^/a/([a-z]+)$ { alias " + tp.mountDir + "/$1; } location ~ ^/b/(.*)$ { return 200; } }",
		"capture next to a literal dot":    "server { location ~ ^/s/([a-z]*)$ { alias " + tp.mountDir + "/.$1; } }",
		"regex go cannot read":             "server { location ~ ^/s/(?=a)([a-z]+)$ { alias " + tp.mountDir + "/$1; } }",
		"named capture":                    "server { location ~ ^/s/(?<p>[a-z]+)$ { alias " + tp.mountDir + "/$1; } }",
		"try files with a slash capture":   "server { location ~ ^/(.*)$ { try_files /$1 =404; } }",
		"rewrite with a slash capture":     "server { rewrite ^/old/(.*)$ /new/$1 last; }",
		"dots next to uri in alias":        "server { location / { alias " + tp.mountDir + "/..$uri; } }",
		"dots next to uri in rewrite":      "server { rewrite ^ /..$uri break; }",
		"dots next to uri in try files":    "server { try_files /..$uri =404; }",
		"dots next to host in root":        "server { root " + tp.mountDir + "/..$host; }",
		"dots next to host in log":         "server { access_log " + tp.logDir + "/..$host; }",
		"server name in root":              "server { server_name /..; root " + tp.mountDir + "/$server_name; }",
		"map regex overwrites captures":    "map $arg_p $m { ~^(.*)$ 1; } server { location ~ ^/([a-z]+)$ { set $d $m; alias " + tp.mountDir + "/$1; } }",
		"caseless map regex":               "map $arg_p $m { ~*^(.*)$ 1; } server { location ~ ^/([a-z]+)$ { set $d $m; alias " + tp.mountDir + "/$1; } }",
		"negated if sets captures":         "server { if ($arg_p !~ \"^(.*)$\") { set $x 1; } location ~ ^/([a-z]+)$ { alias " + tp.mountDir + "/$1; } }",
		"negated if on uri sets captures":  "server { if ($uri !~ ^/a/(.*)$) { set $x 1; } location ~ ^/([a-z]+)$ { alias " + tp.mountDir + "/$1; } }",
		"word boundary inside a group":     "server { location ~ ^/a(\\b\\.\\.)/ { alias " + tp.mountDir + "/$1; } }",
		"backreference past nine":          "server { location ~ ^/a(()()()()()()()()()(\\.)\\11)/ { alias " + tp.mountDir + "/$1; } }",
		"brace quantifier with no minimum": "server { location ~ \"^/a(\\.{,2})/\" { alias " + tp.mountDir + "/$1; } }",
		"spaced brace quantifier":          "server { location ~ \"^/a(\\.{ 2 })/\" { alias " + tp.mountDir + "/$1; } }",
		"second server name regex":         "server { server_name ~^(ok)(ok)$ ~^x(\\.)y(\\.)z$; root " + tp.mountDir + "/$1$2/; }",
		"alias slash with bare prefix":     "server { location /x { alias " + tp.mountDir + "/; } }",
		"alias bare with slash prefix":     "server { location /x/ { alias " + tp.mountDir + "; } }",
		"alias of serve dir without slash": "server { location /x { alias " + tp.mountDir + "; } }",
		"include with a nul byte":          "server { include \"" + outsideConf + "\x00*\"; }",
		"add before body with dots":        "server { root " + tp.mountDir + "; location / { add_before_body /../../../../etc/passwd; } }",
		"add after body with dots":         "server { location / { add_after_body /a/%2e%2e/b; } }",
		"auth request with dots":           "server { location / { auth_request /../x; } }",
		"mirror with dots":                 "server { location / { mirror /../x; } }",
		"query hides dot segment":          "server { rewrite ^ /..? break; }",
		"query hides dots next to uri":     "server { rewrite ^ $uri/..? break; }",
		"server name with a slash":         "server { server_name /..; root " + tp.mountDir + "; }",
		"server name slash in log path":    "server { server_name /../../evil/host; access_log " + tp.logDir + "/$host; }",
		"proxy redirect sets captures":     "server { location ~ ^/([a-z]+)$ { proxy_pass http://127.0.0.1:5000; proxy_redirect ~^(.*)$ /$1; alias " + tp.mountDir + "/$1; } }",
		"proxy cookie path sets captures":  "server { location ~ ^/s/([a-z]+)$ { alias " + tp.mountDir + "/$1; } location /p { proxy_pass http://127.0.0.1:5000; proxy_cookie_path ~^/(.*)$ /; } }",
		"captures in log after redirect":   "server { location ~ ^/([a-z]+)$ { proxy_pass http://127.0.0.1:5000; proxy_redirect ~^(.*)$ /$1; access_log " + tp.logDir + "/$1.log; } }",
		"alias ends in an empty variable":  "server { location /x { alias " + tp.mountDir + "/$host; } }",
		"alias ends in an empty capture":   "server { if ($uri ~ \"^/y([a-z]*)$\") { set $z 1; } location /x { alias " + tp.mountDir + "/$1; } }",
	}
}

func TestCheckAppConfigUnreadableInclude(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read files regardless of mode")
	}

	tp := newTestPolicy(t)
	path := writeFile(t, filepath.Join(tp.confRoot, "secret.conf"), "secret", 0000)
	if err := tp.checkConfig(t, "server { include "+path+"; }"); err == nil {
		t.Fatal("expected an unreadable include to be rejected")
	}
}

func TestCheckAppConfigErrorDoesNotContainFileContents(t *testing.T) {
	tp := newTestPolicy(t)
	path := writeFile(t, filepath.Join(tp.outside, "value.conf"), "protectedvalue:abc\n", 0644)
	err := tp.checkConfig(t, "server { include "+path+"; }")
	if err == nil {
		t.Fatal("expected config to be rejected")
	}
	if strings.Contains(err.Error(), "protectedvalue") {
		t.Fatalf("error contains file contents: %v", err)
	}
}

func TestCheckAppConfigIncludeCycle(t *testing.T) {
	tp := newTestPolicy(t)
	a := filepath.Join(tp.confD, "a.conf")
	b := filepath.Join(tp.confD, "b.conf")
	writeFile(t, a, "include "+b+";\n", 0644)
	writeFile(t, b, "include "+a+";\n", 0644)
	if err := tp.checkConfig(t, "include "+a+";"); err == nil || !strings.Contains(err.Error(), "include cycle") {
		t.Fatalf("expected an include cycle to be refused, got: %v", err)
	}
}

func TestCheckAppConfigAllowScripting(t *testing.T) {
	tp := newTestPolicy(t)
	tp.policy.AllowScripting = true

	configs := map[string]string{
		"worker lua":      "server { location / { content_by_lua_block { ngx.say(1) } } }",
		"worker lua file": "server { location / { access_by_lua_file /etc/nginx/app.lua; } }",
		"njs handler":     "server { location / { js_content main.handler; } }",
	}
	for name, config := range configs {
		t.Run(name, func(t *testing.T) {
			if err := tp.checkConfig(t, config); err != nil {
				t.Fatalf("expected config to pass, got: %v", err)
			}
		})
	}

	if err := tp.checkConfig(t, "init_by_lua_block { ngx.say(1) }"); err == nil {
		t.Fatal("expected init_by_lua_block to be rejected even when scripting is allowed")
	}
}

func TestCheckAppConfigServePathSymlink(t *testing.T) {
	tp := newTestPolicy(t)
	link := filepath.Join(tp.mountDir, "linked")
	if err := os.Symlink(tp.logDir, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	if err := tp.checkConfig(t, "server { location / { alias "+link+"/; } }"); err == nil {
		t.Fatal("expected a serve path through a symlink out of the serve dirs to be rejected")
	}
}

func TestParseMountHostPaths(t *testing.T) {
	output := `[{"entry":{"name":"a","host_path":"/var/lib/dokku/data/storage/a"},"attachment":{}},{"entry":{"name":"b","host_path":"named-volume"}},{"entry":{"name":"c","host_path":"/srv/c/"}}]`
	paths, err := parseMountHostPaths(output)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := []string{"/var/lib/dokku/data/storage/a", "/srv/c"}
	if strings.Join(paths, ",") != strings.Join(expected, ",") {
		t.Fatalf("expected %v, got %v", expected, paths)
	}

	paths, err = parseMountHostPaths("\n")
	if err != nil || len(paths) != 0 {
		t.Fatalf("expected no paths for empty output, got %v (%v)", paths, err)
	}
}

func TestCheckAppConfigVariablePathsNeedTheProperty(t *testing.T) {
	tp := newTestPolicy(t)

	allowed := map[string]string{
		"static root":        "server { root " + tp.serveDir + "; }",
		"static error page":  "server { error_page 404 /404.html; location = /404.html { root " + tp.serveDir + "; internal; } }",
		"static try files":   "server { try_files /index.html =404; }",
		"static alias":       "server { location /static/ { alias " + tp.mountDir + "/static/; } }",
		"log with host":      "server { access_log " + tp.logDir + "/$host.log; }",
		"redirect with uri":  "server { rewrite ^/old(.*)$ /new$1 permanent; return 301 https://$host$request_uri; }",
		"proxy with request": "server { location / { proxy_pass http://127.0.0.1:5000$request_uri; } }",
	}
	for name, config := range allowed {
		t.Run("allowed "+name, func(t *testing.T) {
			if err := tp.checkConfig(t, config); err != nil {
				t.Fatalf("expected config to pass without allow-variable-paths, got: %v", err)
			}
		})
	}

	rejected := map[string]string{
		"root with host":           "server { root " + tp.mountDir + "/$host; }",
		"try files with uri":       "server { try_files $uri $uri/ /index.html; }",
		"alias with safe capture":  "server { location ~ ^/s/([a-z]+)$ { alias " + tp.mountDir + "/$1; } }",
		"rewrite with uri":         "server { rewrite ^ /x$uri break; }",
		"error page with variable": "server { error_page 404 /$host.html; }",
	}
	for name, config := range rejected {
		t.Run("rejected "+name, func(t *testing.T) {
			err := tp.checkConfig(t, config)
			if err == nil || !strings.Contains(err.Error(), "allow-variable-paths") {
				t.Fatalf("expected config to be rejected for needing allow-variable-paths, got: %v", err)
			}
		})
	}
}

func TestCheckAppConfigCaptureMessageNamesTheProperty(t *testing.T) {
	tp := newTestPolicy(t)
	tp.policy.AllowVariablePaths = true
	err := tp.checkConfig(t, "server { location ~ ^/s/([a-z]+)$ { alias "+tp.mountDir+"/$1; } }")
	if err == nil || !strings.Contains(err.Error(), "may not use $1") {
		t.Fatalf("expected a capture in a path to be rejected, got: %v", err)
	}
	if strings.Contains(err.Error(), "allow.") || !strings.Contains(err.Error(), "global allow-regex-captures nginx property") {
		t.Fatalf("expected the message to name the allow-regex-captures property and no validator policy setting, got: %v", err)
	}
}

func TestCheckAppConfigAllowRegexCaptures(t *testing.T) {
	tp := newTestPolicy(t)
	tp.policy.AllowVariablePaths = true
	tp.policy.AllowFragmentCaptures = true

	if err := tp.checkConfig(t, "server { location ~ ^/s/([a-z]+)$ { alias "+tp.mountDir+"/$1; } }"); err != nil {
		t.Fatalf("expected a safe capture to pass with allow-regex-captures, got: %v", err)
	}

	if err := tp.checkConfig(t, "server { location ~ ^/s/(.*)$ { alias "+tp.mountDir+"/$1; } }"); err == nil {
		t.Fatal("expected a capture that can hold a / to be rejected even with allow-regex-captures")
	}

	tp.policy.AllowVariablePaths = false
	if err := tp.checkConfig(t, "server { location ~ ^/s/([a-z]+)$ { alias "+tp.mountDir+"/$1; } }"); err == nil || !strings.Contains(err.Error(), "allow-variable-paths") {
		t.Fatalf("expected a capture to still need allow-variable-paths, got: %v", err)
	}
}

func TestCheckAppConfigTimeout(t *testing.T) {
	tp := newTestPolicy(t)
	previous := checkTimeout
	checkTimeout = time.Nanosecond
	t.Cleanup(func() { checkTimeout = previous })

	if err := tp.checkConfig(t, "server { listen 80; }"); err == nil {
		t.Fatal("expected a check that runs out of time to fail")
	}
}

func TestCheckAppConfigByteLimit(t *testing.T) {
	tp := newTestPolicy(t)
	config := "server { listen 80; }\n"
	if err := tp.checkConfig(t, config+strings.Repeat("# padding\n", int(checkMaxBytes)/10)); err == nil {
		t.Fatal("expected a config over the byte limit to be refused")
	}
	if err := tp.checkConfig(t, config); err != nil {
		t.Fatalf("expected a small config to be allowed, got: %v", err)
	}
}
