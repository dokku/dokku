package nginxvhosts

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

func TestValidationListenAddress(t *testing.T) {
	cases := map[string]string{
		"80":                "60080",
		"443":               "60443",
		"8080":              "8080",
		"*:80":              "*:60080",
		"127.0.0.1:443":     "127.0.0.1:60443",
		"127.0.0.1":         "127.0.0.1:60080",
		"[::]:80":           "[::]:60080",
		"[::1]":             "[::1]:60080",
		"[::]:8443":         "[::]:8443",
		"localhost:80":      "localhost:60080",
		"unix:/run/app.sock": "unix:/run/app.sock",
		"0.0.0.0:1023":      "0.0.0.0:61023",
		"0.0.0.0:1024":      "0.0.0.0:1024",
	}

	for input, want := range cases {
		if got := validationListenAddress(input); got != want {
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

func TestWriteValidationConfigPassesNginxTest(t *testing.T) {
	nginxPath, err := exec.LookPath("nginx")
	if err != nil {
		t.Skip("nginx is not installed")
	}

	output, workDir := buildValidationConfig(t, `proxy_cache_path /var/cache/nginx/dokku-validation-test keys_zone=validationtest:1m;
server {
  listen 127.0.0.1:80;
  access_log /var/log/nginx/dokku-validation-test-access.log;
  error_log /var/log/nginx/dokku-validation-test-error.log;
  location / {
    proxy_cache validationtest;
    proxy_pass http://127.0.0.1:18996;
  }
}
`)

	if os.Geteuid() == 0 {
		t.Skip("must run as a user other than root to test the unprivileged check")
	}

	cmd := exec.Command(nginxPath, "-t", "-q", "-e", "stderr", "-g", "pid "+filepath.Join(workDir, "nginx.pid")+";", "-c", filepath.Join(workDir, "test.conf"))
	if combined, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("nginx -t failed: %v\n%s\nconfig:\n%s", err, combined, output)
	}

	for _, path := range []string{"/var/cache/nginx/dokku-validation-test", "/var/log/nginx/dokku-validation-test-access.log", "/var/log/nginx/dokku-validation-test-error.log"} {
		if _, err := os.Stat(path); err == nil {
			t.Errorf("expected %s not to be created", path)
		}
	}
}
