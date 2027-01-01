package openrestyvhosts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// includeFixtures are include files with whether CheckIncludeFile refuses them, with variable paths allowed
var includeFixtures = []struct {
	name    string
	content string
	wantErr bool
}{
	{"header", "add_header X-Test 1;\n", false},
	{"location block", "location /health {\n  return 200;\n}\n", false},
	{"proxy to loopback", "location /api {\n  proxy_pass http://127.0.0.1:5000;\n}\n", false},
	{"log in log dir", "access_log /var/log/nginx/app-extra.log;\nerror_log stderr;\n", false},
	{"log with host variable", "access_log /var/log/nginx/$host.log;\n", false},
	{"rewrite with a capture", "rewrite ^/old/([a-z0-9_-]+)$ /new/$1 last;\n", true},
	{"rewrite with a slash capture", "rewrite ^/old(.*)$ /new$1 last;\n", true},
	{"capture that rebuilds parents", "location ~ ^/(..)x/(..)x/(.*)$ {\n  try_files /$1/$2/$3 =404;\n}\n", true},
	{"capture with no regex", "try_files /$1 =404;\n", true},
	{"store off", "proxy_store off;\n", false},
	{"worker lua", "location /lua {\n  content_by_lua_block {\n    ngx.say(\"ok\")\n  }\n}\n", true},
	{"worker lua file", "access_by_lua_file /etc/x.lua;\n", true},
	{"njs handler", "js_content main.handler;\n", true},
	{"root", "root /etc/resty-auto-ssl;\n", true},
	{"alias", "location /x/ {\n  alias /etc/resty-auto-ssl/;\n}\n", true},
	{"autoindex", "autoindex on;\n", true},
	{"include", "include /etc/nginx/mime.types;\n", true},
	{"store path", "proxy_store /tmp/$uri;\n", true},
	{"certificate", "ssl_certificate_key /etc/resty-auto-ssl/storage/key.pem;\n", true},
	{"cache path", "proxy_cache_path /etc/resty-auto-ssl keys_zone=x:1m;\n", true},
	{"log outside log dir", "access_log /etc/resty-auto-ssl/x.log;\n", true},
	{"log traversing out", "access_log /var/log/nginx/../../etc/x.log;\n", true},
	{"log with request variable", "access_log /var/log/nginx/$arg_p;\n", true},
	{"proxy to unix socket", "location /d/ {\n  proxy_pass http://unix:/var/run/docker.sock:/;\n}\n", true},
	{"upstream unix socket", "upstream d {\n  server unix:/var/run/docker.sock;\n}\n", true},
	{"rewrite with request variable", "rewrite ^ /$arg_p break;\n", true},
	{"try files with request variable", "try_files /$arg_p =404;\n", true},
	{"capture from request variable", "if ($args ~ p=(.*)) {\n  rewrite ^ /$1 break;\n}\n", true},
	{"init lua", "init_by_lua_block {\n  os.execute(\"id\")\n}\n", true},
	{"init lua file", "init_by_lua_file /tmp/x.lua;\n", true},
	{"nested perl", "server {\n  perl_require x.pm;\n}\n", true},
	{"load module", "load_module modules/x.so;\n", true},
	{"ssl engine", "ssl_engine x;\n", true},
	{"unbalanced", "location / {\n", true},
	{"log after a dollar brace", "default_type ${;error_log /etc/resty-auto-ssl/x.log;\n", true},
	{"capture with spaced parens", "if ( $args ~ p=(.*) ) {\n  rewrite ^ /$1 break;\n}\n", true},
	{"try files with parent segments", "try_files /../../../etc/passwd =404;\n", true},
	{"rewrite with parent segments", "rewrite ^ /../../etc/passwd break;\n", true},
	{"dots next to uri", "try_files /..$uri =404;\n", true},
	{"add before body with dots", "location / {\n  add_before_body /../../../../etc/passwd;\n}\n", true},
	{"query hides dot segment", "rewrite ^ /..? break;\n", true},
	{"server name with a slash", "server_name /..;\n", true},
	{"proxy redirect sets captures", "location ~ ^/([a-z]+)$ {\n  proxy_redirect ~^(.*)$ /$1;\n  try_files /$1 =404;\n}\n", true},
	{"query string after a uri", "rewrite ^/a$ /b?x=1 break;\n", false},
	{"rewrite chain with dots", "rewrite ^ /..$uri;\nrewrite ^ /..$uri;\n", true},
	{"negated if sets captures", "if ($arg_p !~ \"^(.*)$\") {\n  set $x 1;\n}\nlocation ~ ^/([a-z]+)$ {\n  try_files /$1 =404;\n}\n", true},
	{"map regex overwrites captures", "map $arg_p $m {\n  ~^(.*)$ 1;\n}\n", false},
	{"log path with a nul byte", "access_log /var/log/nginx/x\x00.log;\n", true},
}

func TestCheckIncludeFile(t *testing.T) {
	dir := t.TempDir()
	for _, block := range []string{"server", "location"} {
		for _, tt := range includeFixtures {
			t.Run(block+"/"+tt.name, func(t *testing.T) {
				path := filepath.Join(dir, "test.conf")
				if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
					t.Fatal(err)
				}

				err := CheckIncludeFile(path, block, false, true, false)
				if tt.wantErr && err == nil {
					t.Errorf("expected an error for %q", tt.content)
				}
				if !tt.wantErr && err != nil {
					t.Errorf("unexpected error for %q: %v", tt.content, err)
				}
			})
		}
	}
}

func TestCheckIncludeFileUnknownBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.conf")
	if err := os.WriteFile(path, []byte("add_header X-Test 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CheckIncludeFile(path, "http", false, true, false); err == nil {
		t.Fatal("expected an unknown include block to be rejected")
	}
}

func TestCheckIncludeFileAllowScripting(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.conf")
	content := "location /lua {\n  content_by_lua_block {\n    ngx.say(\"ok\")\n  }\n}\njs_content main.handler;\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CheckIncludeFile(path, "server", true, true, false); err != nil {
		t.Fatalf("expected scripting directives to be allowed, got %v", err)
	}

	if err := os.WriteFile(path, []byte("init_by_lua_block {\n  ngx.say(1)\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CheckIncludeFile(path, "server", true, true, false); err == nil {
		t.Fatal("expected init_by_lua_block to be rejected even when scripting is allowed")
	}
}

func TestCheckIncludeFileVariablesNeedTheProperty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.conf")
	if err := os.WriteFile(path, []byte("location /s/ {\n  try_files $uri =404;\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CheckIncludeFile(path, "server", false, false, false); err == nil || !strings.Contains(err.Error(), "allow-variable-paths") {
		t.Fatalf("expected a variable to need allow-variable-paths, got %v", err)
	}

	if err := CheckIncludeFile(path, "server", false, true, false); err != nil {
		t.Fatalf("expected a variable to pass with allow-variable-paths, got %v", err)
	}
}

func TestCheckIncludeFileCaptureMessageNamesTheProperty(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.conf")
	if err := os.WriteFile(path, []byte("location ~ ^/s/([a-z]+)$ {\n  try_files /$1 =404;\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := CheckIncludeFile(path, "location", false, true, false)
	if err == nil || !strings.Contains(err.Error(), "may not use $1") {
		t.Fatalf("expected a capture in a path to be rejected, got %v", err)
	}
	if strings.Contains(err.Error(), "allow.") || !strings.Contains(err.Error(), "global allow-regex-captures openresty property") {
		t.Fatalf("expected the message to name the allow-regex-captures property and no validator policy setting, got %v", err)
	}
}

func TestCheckIncludeFileAllowRegexCaptures(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.conf")
	if err := os.WriteFile(path, []byte("location ~ ^/s/([a-z]+)$ {\n  try_files /$1 =404;\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CheckIncludeFile(path, "location", false, true, true); err != nil {
		t.Fatalf("expected a safe capture to pass with allow-regex-captures, got %v", err)
	}

	if err := os.WriteFile(path, []byte("location ~ ^/s/(.*)$ {\n  try_files /$1 =404;\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckIncludeFile(path, "location", false, true, true); err == nil {
		t.Fatal("expected a capture that can hold a / to be rejected even with allow-regex-captures")
	}
}

func TestCheckIncludeFileTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.conf")
	if err := os.WriteFile(path, []byte("add_header X-Test 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	previous := checkTimeout
	checkTimeout = time.Nanosecond
	t.Cleanup(func() { checkTimeout = previous })

	if err := CheckIncludeFile(path, "server", false, true, false); err == nil {
		t.Fatal("expected a check that runs out of time to fail")
	}
}

func TestCheckIncludeFileByteLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.conf")
	small := "add_header X-Test 1;\n"
	if err := os.WriteFile(path, []byte(small+strings.Repeat("# padding\n", int(checkMaxBytes)/10)), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := CheckIncludeFile(path, "server", false, true, false); err == nil {
		t.Fatal("expected an include file over the byte limit to be refused")
	}

	if err := os.WriteFile(path, []byte(small), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckIncludeFile(path, "server", false, true, false); err != nil {
		t.Fatalf("expected a small include file to be allowed, got: %v", err)
	}
}
