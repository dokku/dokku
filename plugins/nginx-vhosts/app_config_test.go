package nginxvhosts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// testPolicy holds a policy pointing at temporary directories along with those directories
type testPolicy struct {
	policy   appConfigPolicy
	confRoot string
	confD    string
	logDir   string
	cacheDir string
	outside  string
}

// newTestPolicy creates temporary directories and a policy that uses them
func newTestPolicy(t *testing.T) testPolicy {
	t.Helper()
	base := t.TempDir()
	tp := testPolicy{
		confRoot: filepath.Join(base, "etc-nginx"),
		confD:    filepath.Join(base, "home", "app", "nginx.conf.d"),
		logDir:   filepath.Join(base, "log"),
		cacheDir: filepath.Join(base, "cache"),
		outside:  filepath.Join(base, "outside"),
	}
	for _, dir := range []string{tp.confRoot, tp.confD, tp.logDir, tp.cacheDir, tp.outside} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}

	tp.policy = appConfigPolicy{
		ConfRoot:    tp.confRoot,
		IncludeDirs: []string{tp.confRoot, tp.confD},
		LogDir:      tp.logDir,
		LogPaths:    []string{"/srv/logs/app-access.log"},
		CacheDirs:   []string{tp.cacheDir},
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
	return tp.policy.check(path)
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
	writeFile(t, filepath.Join(tp.confRoot, "mime.types"), "types { text/html html; }\n", 0644)
	writeFile(t, filepath.Join(tp.confD, "a.conf"), "add_header X-A 1;\n", 0644)
	readable := writeFile(t, filepath.Join(tp.outside, "server.crt"), "crt", 0644)

	configs := map[string]string{
		"include from conf root":         "include " + filepath.Join(tp.confRoot, "mime.types") + ";",
		"relative include":               "include mime.types;",
		"glob include":                   "server { include " + tp.confD + "/*.conf; }",
		"glob include without matches":   "server { include " + tp.confD + "/*.missing; }",
		"readable certificate":           "server { ssl_certificate " + readable + "; }",
		"certificate with variable":      "server { ssl_certificate /etc/$ssl_server_name.crt; }",
		"inline certificate":             "server { ssl_certificate data:abc; }",
		"log in log dir":                 "server { access_log " + filepath.Join(tp.logDir, "app.log") + " combined; }",
		"log with variable in log dir":   "server { access_log " + tp.logDir + "/$host.log; }",
		"configured log path":            "server { access_log /srv/logs/app-access.log; }",
		"log off":                        "server { access_log off; error_log /dev/null; }",
		"log to syslog":                  "server { error_log syslog:server=unix:/dev/log; }",
		"cache in cache dir":             "proxy_cache_path " + filepath.Join(tp.cacheDir, "app") + " levels=1:2 keys_zone=app:10m;",
		"temp in cache dir":              "server { client_body_temp_path " + filepath.Join(tp.cacheDir, "body") + " 1 2; }",
		"worker read paths":              "server { auth_basic_user_file /etc/shadow; root /etc; location / { alias /root/; } }",
		"worker lua":                     "server { location / { content_by_lua_block { local t = { a = \"}\" } ngx.say(t.a) } } }",
		"worker lua file":                "server { location / { content_by_lua_file /root/app.lua; } }",
		"map body":                       "map $host $x { default /etc/shadow; access_log /tmp/x; }",
		"location with absolute uri arg": "server { location /etc/shadow { return 301 /etc/shadow; } }",
	}

	for name, config := range configs {
		t.Run(name, func(t *testing.T) {
			if err := tp.checkConfig(t, config); err != nil {
				t.Fatalf("expected config to pass, got: %v", err)
			}
		})
	}
}

func TestCheckAppConfigRejected(t *testing.T) {
	tp := newTestPolicy(t)
	outsideConf := writeFile(t, filepath.Join(tp.outside, "evil.conf"), "add_header X 1;\n", 0644)
	writeFile(t, filepath.Join(tp.confD, "nested.conf"), "access_log /etc/cron.d/x;\n", 0644)
	if err := os.Symlink(outsideConf, filepath.Join(tp.confRoot, "link.conf")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := os.Symlink(tp.outside, filepath.Join(tp.cacheDir, "linked")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	configs := map[string]string{
		"include outside allowed dirs":   "server { include " + outsideConf + "; }",
		"include traversing out":         "server { include " + tp.confRoot + "/../outside/evil.conf; }",
		"relative include traversing":    "server { include ../outside/evil.conf; }",
		"include symlink out":            "server { include " + filepath.Join(tp.confRoot, "link.conf") + "; }",
		"glob include outside":           "server { include " + tp.outside + "/*.conf; }",
		"missing include":                "server { include " + filepath.Join(tp.confRoot, "missing.conf") + "; }",
		"nested include contents":        "server { include " + tp.confD + "/*.conf; }",
		"include in map body":            "map $host $x { include " + outsideConf + "; }",
		"unreadable certificate key":     "server { ssl_certificate_key " + filepath.Join(tp.outside, "missing.key") + "; }",
		"engine certificate key":         "server { ssl_certificate_key engine:pkcs11:id; }",
		"unreadable js import":           "js_import main from " + filepath.Join(tp.outside, "missing.js") + ";",
		"log outside log dir":            "server { access_log /etc/cron.d/x; }",
		"error log outside log dir":      "error_log /etc/cron.d/x warn;",
		"log traversing out":             "server { access_log " + tp.logDir + "/../outside/x.log; }",
		"relative log":                   "server { access_log logs/x.log; }",
		"variable log outside log dir":   "server { access_log /etc/$host; }",
		"log dir itself":                 "server { error_log " + tp.logDir + "; }",
		"cache outside cache dir":        "proxy_cache_path /etc/sudoers.d keys_zone=x:1m;",
		"cache dir itself":               "proxy_cache_path " + tp.cacheDir + " keys_zone=x:1m;",
		"cache through symlink":          "proxy_cache_path " + filepath.Join(tp.cacheDir, "linked", "x") + " keys_zone=x:1m;",
		"temp outside cache dir":         "server { proxy_temp_path /root; }",
		"relative cache":                 "proxy_cache_path cache keys_zone=x:1m;",
		"perl module":                    "perl_modules /tmp;",
		"perl require":                   "perl_require x.pm;",
		"init lua block":                 "init_by_lua_block { os.execute(\"id\") }",
		"init lua file":                  "init_by_lua_file /tmp/x.lua;",
		"load module":                    "load_module /tmp/x.so;",
		"unterminated block":             "server {",
		"rejected directive in location": "server { location / { access_log /etc/x; } }",
	}

	for name, config := range configs {
		t.Run(name, func(t *testing.T) {
			err := tp.checkConfig(t, config)
			if err == nil {
				t.Fatalf("expected config to be rejected: %s", config)
			}
			t.Log(err)
		})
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
	if err := tp.checkConfig(t, "include "+a+";"); err != nil {
		t.Fatalf("expected included files to be checked once, got: %v", err)
	}
}
