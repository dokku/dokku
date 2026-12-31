package nginxvhosts

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// writeValidationFixture writes a wrapper config and the app config it includes, returning the wrapper path and the work directory
func writeValidationFixture(t *testing.T, appConfig string) (string, string) {
	t.Helper()
	base := t.TempDir()
	workDir := filepath.Join(base, "work")
	if err := os.MkdirAll(workDir, 0700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	appPath := filepath.Join(base, "app.conf")
	if err := os.WriteFile(appPath, []byte(appConfig), 0644); err != nil {
		t.Fatalf("write app config: %v", err)
	}

	wrapper := "user www-data;\npid /run/nginx.pid;\nevents { worker_connections 768; }\nhttp {\n  access_log off;\n  error_log /dev/null;\n  include " + appPath + ";\n}\n"
	wrapperPath := filepath.Join(workDir, "wrapper.conf")
	if err := os.WriteFile(wrapperPath, []byte(wrapper), 0644); err != nil {
		t.Fatalf("write wrapper: %v", err)
	}

	return wrapperPath, workDir
}

// buildValidationConfig runs WriteValidationConfig on a fixture and returns the written config
func buildValidationConfig(t *testing.T, appConfig string) (string, string) {
	t.Helper()
	wrapperPath, workDir := writeValidationFixture(t, appConfig)
	outputPath := filepath.Join(workDir, "test.conf")
	if err := WriteValidationConfig(wrapperPath, outputPath, workDir); err != nil {
		t.Fatalf("WriteValidationConfig: %v", err)
	}

	contents, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}

	return string(contents), workDir
}

func TestWriteValidationConfigReplacesLogFiles(t *testing.T) {
	output, _ := buildValidationConfig(t, `log_format custom '$remote_addr';
server {
  listen 80;
  access_log /var/log/nginx/app-access.log custom buffer=16k;
  error_log /var/log/nginx/app-error.log warn;
  location /quiet { access_log off; }
}
`)

	for _, want := range []string{
		"access_log /dev/null custom buffer=16k;",
		"error_log /dev/null warn;",
		"access_log off;",
		"log_format custom",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("expected %q in output:\n%s", want, output)
		}
	}

	if strings.Contains(output, "/var/log/nginx") {
		t.Errorf("expected no log directory paths in output:\n%s", output)
	}
}

func TestWriteValidationConfigMovesCacheAndTempPaths(t *testing.T) {
	output, workDir := buildValidationConfig(t, `proxy_cache_path /var/cache/nginx/app levels=1:2 keys_zone=appcache:1m use_temp_path=off;
client_body_temp_path /var/lib/nginx/body 1 2;
server {
  listen 80;
  location / {
    proxy_cache appcache;
    proxy_temp_path /var/lib/nginx/proxy;
  }
}
`)

	for _, want := range []string{
		"proxy_cache_path " + filepath.Join(workDir, "path-1") + " levels=1:2 keys_zone=appcache:1m use_temp_path=off;",
		"client_body_temp_path " + filepath.Join(workDir, "path-2") + " 1 2;",
		"proxy_temp_path " + filepath.Join(workDir, "path-3") + ";",
		"proxy_cache appcache;",
	} {
		if !strings.Contains(output, want) {
			t.Errorf("expected %q in output:\n%s", want, output)
		}
	}

	for _, unwanted := range []string{"/var/cache/nginx", "/var/lib/nginx"} {
		if strings.Contains(output, unwanted) {
			t.Errorf("expected no %s in output:\n%s", unwanted, output)
		}
	}
}

func TestWriteValidationConfigDropsUserAndPid(t *testing.T) {
	output, _ := buildValidationConfig(t, "server { listen 80; }\n")

	for _, unwanted := range []string{"user ", "pid "} {
		if strings.Contains(output, unwanted) {
			t.Errorf("expected no %q directive in output:\n%s", unwanted, output)
		}
	}

	if !strings.Contains(output, "listen 60080;") {
		t.Errorf("expected the included app config to be inlined:\n%s", output)
	}

	if strings.Contains(output, "include ") {
		t.Errorf("expected no include directives in output:\n%s", output)
	}
}

func TestWriteValidationConfigKeepsMapEntries(t *testing.T) {
	output, _ := buildValidationConfig(t, `map $http_upgrade $connection_upgrade {
  default upgrade;
  user close;
}
server { listen 80; }
`)

	if !strings.Contains(output, "user close;") {
		t.Errorf("expected map entries to be kept:\n%s", output)
	}
}

func TestWriteValidationConfigKeepsLuaBlocks(t *testing.T) {
	output, _ := buildValidationConfig(t, `server {
  listen 80;
  location / {
    content_by_lua_block {
      ngx.say("ok")
    }
  }
}
`)

	if !strings.Contains(output, `ngx.say("ok")`) {
		t.Errorf("expected the lua block to be kept:\n%s", output)
	}
}

func TestWriteValidationConfigKeepsUnknownLuaBlocks(t *testing.T) {
	output, _ := buildValidationConfig(t, `server {
  listen 80;
  location / {
    proxy_ssl_verify_by_lua_block {
    }
  }
}
`)

	if !strings.Contains(output, "proxy_ssl_verify_by_lua_block {\n") {
		t.Errorf("expected a lua block directive crossplane does not know to keep its block:\n%s", output)
	}

	if strings.Count(output, "{") != strings.Count(output, "}") {
		t.Errorf("expected balanced braces in output:\n%s", output)
	}
}

func TestValidationListenAddress(t *testing.T) {
	cases := map[string]string{
		"80":                 "60080",
		"443":                "60443",
		"8080":               "8080",
		"*:80":               "*:60080",
		"127.0.0.1:443":      "127.0.0.1:60443",
		"127.0.0.1":          "127.0.0.1:60080",
		"[::]:80":            "[::]:60080",
		"[::1]":              "[::1]:60080",
		"[::]:8443":          "[::]:8443",
		"localhost:80":       "localhost:60080",
		"unix:/run/app.sock": "unix:/run/app.sock",
		"0.0.0.0:1023":       "0.0.0.0:61023",
		"0.0.0.0:1024":       "0.0.0.0:1024",
	}

	for input, want := range cases {
		if got := validationListenAddress(input, 60000); got != want {
			t.Errorf("validationListenAddress(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestWriteValidationConfigMovesListenPorts(t *testing.T) {
	output, _ := buildValidationConfig(t, "server {\n  listen 80 default_server;\n  listen [::]:443 ssl;\n  listen 5000;\n}\n")

	for _, want := range []string{"listen 60080 default_server;", "listen [::]:60443 ssl;", "listen 5000;"} {
		if !strings.Contains(output, want) {
			t.Errorf("expected %q in output:\n%s", want, output)
		}
	}
}

func TestWriteValidationConfigRejectsRelativeWorkDir(t *testing.T) {
	wrapperPath, workDir := writeValidationFixture(t, "server { listen 80; }\n")
	if err := WriteValidationConfig(wrapperPath, filepath.Join(workDir, "test.conf"), "work"); err == nil {
		t.Fatal("expected an error for a relative work directory")
	}
}

func TestWriteValidationConfigFailsOnUnparseableConfig(t *testing.T) {
	wrapperPath, workDir := writeValidationFixture(t, "server { listen 80;\n")
	if err := WriteValidationConfig(wrapperPath, filepath.Join(workDir, "test.conf"), workDir); err == nil {
		t.Fatal("expected an error for an unbalanced config")
	}
}

func TestWriteValidationConfigWritesErrorLogOff(t *testing.T) {
	output, _ := buildValidationConfig(t, "server {\n  listen 80;\n  error_log off;\n  access_log off;\n}\n")

	for _, want := range []string{"error_log /dev/null;", "access_log off;"} {
		if !strings.Contains(output, want) {
			t.Errorf("expected %q in output:\n%s", want, output)
		}
	}

	if strings.Contains(output, "error_log off;") {
		t.Errorf("expected error_log off to be replaced, since nginx reads it as a file name:\n%s", output)
	}

	if !strings.HasPrefix(output, "error_log /dev/null;\n") {
		t.Errorf("expected a top-level error_log at the start of the output:\n%s", output)
	}
}

func TestWriteValidationConfigQuotesHashArguments(t *testing.T) {
	output, _ := buildValidationConfig(t, `map $host $color {
  default "#000";
  "#key" value;
}
server {
  listen 80;
  set $accent "#fff";
  return 200 "#ok";
}
`)

	for _, want := range []string{`default "#000";`, `"#key" value;`, `set $accent "#fff";`, `return 200 "#ok";`} {
		if !strings.Contains(output, want) {
			t.Errorf("expected %q in output:\n%s", want, output)
		}
	}
}

func TestWriteValidationConfigReusesMovedPaths(t *testing.T) {
	output, workDir := buildValidationConfig(t, `proxy_cache_path /var/cache/nginx/app keys_zone=one:1m;
proxy_cache_path /var/cache/nginx/app/ keys_zone=two:1m;
proxy_cache_path /var/cache/nginx/other keys_zone=three:1m;
server { listen 80; }
`)

	first := "proxy_cache_path " + filepath.Join(workDir, "path-1")
	if strings.Count(output, first+" ") != 2 {
		t.Errorf("expected the same cache path to move to the same directory:\n%s", output)
	}

	if !strings.Contains(output, "proxy_cache_path "+filepath.Join(workDir, "path-2")+" keys_zone=three:1m;") {
		t.Errorf("expected a different cache path to move to its own directory:\n%s", output)
	}
}

func TestWriteValidationConfigAvoidsUsedPorts(t *testing.T) {
	output, _ := buildValidationConfig(t, `server { listen 80 default_server; }
server { listen 60080 default_server; }
`)

	for _, want := range []string{"listen 59080 default_server;", "listen 60080 default_server;"} {
		if !strings.Contains(output, want) {
			t.Errorf("expected %q in output:\n%s", want, output)
		}
	}
}

func TestWriteValidationConfigPassesNginxTest(t *testing.T) {
	nginxPath, err := exec.LookPath("nginx")
	if err != nil {
		t.Skip("nginx is not installed")
	}

	base, err := os.MkdirTemp("", "dokku-validation-config-")
	if err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })

	if err := os.Chmod(base, 0755); err != nil {
		t.Fatalf("chmod: %v", err)
	}

	workDir := filepath.Join(base, "work")
	if err := os.Mkdir(workDir, 0700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	appPath := filepath.Join(base, "app.conf")
	appConfig := `proxy_cache_path /var/cache/nginx/dokku-validation-test keys_zone=validationtest:1m;
server {
  listen 127.0.0.1:80 default_server;
  access_log /var/log/nginx/dokku-validation-test-access.log;
  error_log off;
  set $accent "#fff";
  location / {
    proxy_cache validationtest;
    proxy_pass http://127.0.0.1:18996;
  }
}
server {
  listen 127.0.0.1:60080 default_server;
  error_log /var/log/nginx/dokku-validation-test-error.log;
}
`
	if err := os.WriteFile(appPath, []byte(appConfig), 0644); err != nil {
		t.Fatalf("write app config: %v", err)
	}

	wrapper := "user www-data;\nevents { worker_connections 768; }\nhttp {\n  access_log off;\n  error_log /dev/null;\n  include " + appPath + ";\n}\n"
	wrapperPath := filepath.Join(workDir, "wrapper.conf")
	if err := os.WriteFile(wrapperPath, []byte(wrapper), 0644); err != nil {
		t.Fatalf("write wrapper: %v", err)
	}

	testPath := filepath.Join(workDir, "test.conf")
	if err := WriteValidationConfig(wrapperPath, testPath, workDir); err != nil {
		t.Fatalf("WriteValidationConfig: %v", err)
	}

	cmd := exec.Command(nginxPath, "-t", "-q", "-g", "pid "+filepath.Join(workDir, "nginx.pid")+";", "-c", testPath)
	if os.Geteuid() == 0 {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: unprivilegedCredential(t, workDir, testPath)}
	}

	if combined, err := cmd.CombinedOutput(); err != nil {
		contents, _ := os.ReadFile(testPath)
		t.Fatalf("nginx -t failed: %v\n%s\nconfig:\n%s", err, combined, contents)
	}

	for _, path := range []string{"/var/cache/nginx/dokku-validation-test", "/var/log/nginx/dokku-validation-test-access.log", "/var/log/nginx/dokku-validation-test-error.log", "/usr/share/nginx/off"} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("expected %s not to be created", path)
		}
	}
}

// unprivilegedCredential gives the nobody user the work directory and test config, returning its credential so nginx can run as it
func unprivilegedCredential(t *testing.T, paths ...string) *syscall.Credential {
	t.Helper()
	nobody, err := user.Lookup("nobody")
	if err != nil {
		t.Skipf("no nobody user to run nginx as: %v", err)
	}

	uid, err := strconv.Atoi(nobody.Uid)
	if err != nil {
		t.Fatalf("parse uid: %v", err)
	}

	gid, err := strconv.Atoi(nobody.Gid)
	if err != nil {
		t.Fatalf("parse gid: %v", err)
	}

	for _, path := range paths {
		if err := os.Chown(path, uid, gid); err != nil {
			t.Fatalf("chown %s: %v", path, err)
		}
	}

	return &syscall.Credential{Uid: uint32(uid), Gid: uint32(gid)}
}
