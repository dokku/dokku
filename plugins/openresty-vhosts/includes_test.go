package openrestyvhosts

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/nginx-config-validator/presets"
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

func TestCheckIncludeFileSockets(t *testing.T) {
	preset := presets.DokkuOpenRestyInclude{
		AllowVariablePaths: true,
		VariablePrefix:     common.NginxVariablePrefix("app"),
		Sockets: presets.Sockets{
			RestrictServerNames: true,
			ServerNames:         []string{"app.example.com"},
			RestrictListen:      true,
			ListenPorts:         []int{80, 443, 8080},
			TLSPorts:            []int{443},
		},
	}
	cases := map[string]bool{
		"server_name app.example.com;\n":   false,
		"listen 8080;\n":                   false,
		"listen 443 ssl;\n":                false,
		"server_name other.example.com;\n": true,
		"listen 10.0.0.1:80;\n":            true,
		"listen 80 default_server;\n":      true,
		"listen 8080 ssl;\n":               true,
		"listen 80 proxy_protocol;\n":      true,
		"listen 8081;\n":                   true,
	}
	for content, wantErr := range cases {
		path := filepath.Join(t.TempDir(), "test.conf")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		err := CheckIncludeFileWith(IncludeCheck{Path: path, Block: "server", Preset: preset})
		if wantErr && err == nil {
			t.Errorf("expected %q to be refused", content)
		}
		if !wantErr && err != nil {
			t.Errorf("expected %q to be allowed, got %v", content, err)
		}
	}
}

func TestCheckIncludeFileValidatorPolicy(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.conf")
	if err := os.WriteFile(path, []byte("location /lua {\n  content_by_lua_block {\n    ngx.say(\"ok\")\n  }\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	strict := filepath.Join(dir, "strict.yml")
	if err := os.WriteFile(strict, []byte("version: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := CheckIncludeFileWith(IncludeCheck{Path: path, Block: "server", PolicyFile: strict})
	if err == nil || !strings.Contains(err.Error(), "allow.scripting") || strings.Contains(err.Error(), "openresty property") {
		t.Fatalf("expected a policy file refusal that names the policy setting, got %v", err)
	}

	scripting := filepath.Join(dir, "scripting.yml")
	if err := os.WriteFile(scripting, []byte("version: 1\nallow:\n  scripting: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := CheckIncludeFileWith(IncludeCheck{Path: path, Block: "server", PolicyFile: scripting}); err != nil {
		t.Fatalf("expected the policy file to allow scripting, got %v", err)
	}

	if err := CheckIncludeFileWith(IncludeCheck{Path: path, Block: "server", PolicyFile: filepath.Join(dir, "missing.yml")}); err == nil {
		t.Fatal("expected a missing policy file to fail the check")
	}
	if _, err := LoadValidatorPolicy(filepath.Join(dir, "missing.yml")); err == nil {
		t.Fatal("expected a missing policy file to be refused")
	}
}

func TestOpenRestyReservedNames(t *testing.T) {
	apps := []OpenRestyApp{
		{
			Name: "app",
			PortMaps: []common.NginxPortMap{
				{Scheme: "http", HostPort: 80, ContainerPort: 5000},
				{Scheme: "grpc", HostPort: 50051, ContainerPort: 50051},
			},
			Routes: []string{"worker|8080|/api|0"},
		},
		{Name: "app-two", PortMaps: []common.NginxPortMap{{Scheme: "http", HostPort: 80, ContainerPort: 5000}}},
	}
	prefixes, allowed := OpenRestyReservedNames("app", apps)

	wantPrefixes := []string{"app-two-web-", "app-web-", "app-worker-"}
	if !slices.Equal(prefixes, wantPrefixes) {
		t.Errorf("prefixes = %v, want %v", prefixes, wantPrefixes)
	}
	wantAllowed := []string{"app-web-5000", "app-web-50051", "app-worker-5000", "app-worker-8080"}
	if !slices.Equal(allowed, wantAllowed) {
		t.Errorf("allowed = %v, want %v", allowed, wantAllowed)
	}
}

func TestCheckIncludeFileReservedNames(t *testing.T) {
	prefixes, allowed := OpenRestyReservedNames("app", []OpenRestyApp{
		{Name: "app", PortMaps: []common.NginxPortMap{{Scheme: "http", HostPort: 80, ContainerPort: 5000}}},
		{Name: "other", PortMaps: []common.NginxPortMap{{Scheme: "http", HostPort: 80, ContainerPort: 5000}}},
	})
	preset := presets.DokkuOpenRestyInclude{ReservedPrefixes: prefixes, ReservedAllowed: allowed}
	cases := map[string]bool{
		"proxy_pass http://app-web-5000;\n":        false,
		"proxy_pass http://backend.example.com;\n": false,
		"proxy_pass http://other-web-5000;\n":      true,
		"grpc_pass grpc://other-web-5000;\n":       true,
		"proxy_pass http://app-web-6000;\n":        true,
	}
	for content, wantErr := range cases {
		path := filepath.Join(t.TempDir(), "test.conf")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		err := CheckIncludeFileWith(IncludeCheck{Path: path, Block: "location", Preset: preset})
		if wantErr && err == nil {
			t.Errorf("expected %q to be refused", content)
		}
		if !wantErr && err != nil {
			t.Errorf("expected %q to be allowed, got %v", content, err)
		}
	}
}

func TestCheckIncludeFileValidatorPolicyKeepsAppFields(t *testing.T) {
	dir := t.TempDir()
	policyFile := filepath.Join(dir, "policy.yml")
	if err := os.WriteFile(policyFile, []byte("version: 1\ndomains:\n  allow: [\"shared.example.com\"]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	preset := presets.DokkuOpenRestyInclude{
		ReservedPrefixes: []string{"other-web-"},
		VariablePrefix:   common.NginxVariablePrefix("app"),
		Sockets: presets.Sockets{
			RestrictServerNames: true,
			ServerNames:         []string{"app.example.com"},
			RestrictListen:      true,
			ListenPorts:         []int{80, 443, 8080},
			TLSPorts:            []int{443},
		},
	}
	cases := map[string]bool{
		"server_name app.example.com;\n":                         false,
		"server_name shared.example.com;\n":                      false,
		"listen 443 ssl;\n":                                      false,
		"server_name other.example.com;\n":                       true,
		"listen 8080 ssl;\n":                                     true,
		"listen 80 default_server;\n":                            true,
		"listen 8081;\n":                                         true,
		"location / {\n  proxy_pass http://other-web-5000;\n}\n": true,
	}
	for content, wantErr := range cases {
		path := filepath.Join(dir, "test.conf")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		err := CheckIncludeFileWith(IncludeCheck{Path: path, Block: "server", Preset: preset, PolicyFile: policyFile})
		if wantErr && err == nil {
			t.Errorf("expected %q to be refused", content)
		}
		if !wantErr && err != nil {
			t.Errorf("expected %q to be allowed, got %v", content, err)
		}
	}
}

func TestOpenRestyReservedNamesProcessTypes(t *testing.T) {
	apps := []OpenRestyApp{
		{Name: "app", PortMaps: []common.NginxPortMap{{Scheme: "http", HostPort: 80, ContainerPort: 5000}}, ProcessTypes: []string{"web", "clock"}},
		{Name: "other", PortMaps: []common.NginxPortMap{{Scheme: "http", HostPort: 80, ContainerPort: 5000}}, ProcessTypes: []string{"web", "worker"}},
	}
	prefixes, allowed := OpenRestyReservedNames("app", apps)

	wantPrefixes := []string{"app-clock-", "app-web-", "other-web-", "other-worker-"}
	if !slices.Equal(prefixes, wantPrefixes) {
		t.Errorf("prefixes = %v, want %v", prefixes, wantPrefixes)
	}
	wantAllowed := []string{"app-clock-5000", "app-web-5000"}
	if !slices.Equal(allowed, wantAllowed) {
		t.Errorf("allowed = %v, want %v", allowed, wantAllowed)
	}
}

func TestOpenRestyReservedNamesHyphenCollision(t *testing.T) {
	apps := []OpenRestyApp{
		{Name: "a", PortMaps: []common.NginxPortMap{{Scheme: "http", HostPort: 80, ContainerPort: 5000}}, Routes: []string{"b-web|5000|/b|0"}},
		{Name: "a-b", PortMaps: []common.NginxPortMap{{Scheme: "http", HostPort: 80, ContainerPort: 5000}}},
	}
	_, allowed := OpenRestyReservedNames("a", apps)
	if slices.Contains(allowed, "a-b-web-5000") {
		t.Errorf("allowed = %v, must not hold a-b-web-5000, the web upstream of app a-b", allowed)
	}
	if !slices.Contains(allowed, "a-web-5000") {
		t.Errorf("allowed = %v, want a-web-5000", allowed)
	}
	_, allowed = OpenRestyReservedNames("a-b", apps)
	if slices.Contains(allowed, "a-b-web-5000") {
		t.Errorf("allowed = %v, must not hold a-b-web-5000, which app a also renders", allowed)
	}
}

func TestAppIncludeCheckThroughState(t *testing.T) {
	input := AppIncludeInput{
		ServerNames:     []string{"app.example.com"},
		SharedPorts:     common.NginxSharedPorts{TLSPorts: []int{443}},
		BindAddressIPv6: "::",
		Apps: []OpenRestyApp{
			{Name: "app", PortMaps: []common.NginxPortMap{{Scheme: "http", HostPort: 80, ContainerPort: 5000}}},
			{Name: "other", PortMaps: []common.NginxPortMap{{Scheme: "http", HostPort: 8082, ContainerPort: 5000}}},
		},
	}
	built, err := BuildAppIncludeCheck("app", "", "server", false, false, false, input)
	if err != nil {
		t.Fatalf("expected the check to build, got %v", err)
	}
	state, err := IncludeStateFor(built)
	if err != nil {
		t.Fatalf("expected the state to marshal, got %v", err)
	}

	cases := map[string]bool{
		"listen 80;\n":                                           false,
		"server_name app.example.com;\n":                         false,
		"listen 8082;\n":                                         true,
		"server_name other.example.com;\n":                       true,
		"location / {\n  proxy_pass http://other-web-5000;\n}\n": true,
	}
	for content, wantErr := range cases {
		path := filepath.Join(t.TempDir(), "test.conf")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		check, err := IncludeCheckFromState(state, path, "server", false, false, false)
		if err != nil {
			t.Fatalf("expected the state to load, got %v", err)
		}
		err = CheckIncludeFileWith(check)
		if wantErr && err == nil {
			t.Errorf("expected %q to be refused", content)
		}
		if !wantErr && err != nil {
			t.Errorf("expected %q to be allowed, got %v", content, err)
		}
	}

	input.Apps[0].PortMaps = nil
	if _, err := BuildAppIncludeCheck("app", "", "server", false, false, false, input); !errors.Is(err, common.ErrNginxNoHostPorts) {
		t.Errorf("expected an app without port maps to fail the check, got %v", err)
	}
}

func TestOpenRestyReservedNamesKeepsOwnNamesUnderOtherPrefixes(t *testing.T) {
	web := []common.NginxPortMap{{Scheme: "http", HostPort: 80, ContainerPort: 5000}}
	cases := []struct {
		name string
		app  string
		apps []OpenRestyApp
		want string
	}{
		{"app x and app x-web", "x-web", []OpenRestyApp{{Name: "x", PortMaps: web}, {Name: "x-web", PortMaps: web}}, "x-web-web-5000"},
		{"app a with process b and app a-b", "a-b", []OpenRestyApp{{Name: "a", PortMaps: web, ProcessTypes: []string{"web", "B"}}, {Name: "a-b", PortMaps: web}}, "a-b-web-5000"},
	}
	for _, c := range cases {
		prefixes, allowed := OpenRestyReservedNames(c.app, c.apps)
		if !slices.Contains(allowed, c.want) {
			t.Errorf("%s: allowed = %v, want %s", c.name, allowed, c.want)
		}

		path := filepath.Join(t.TempDir(), "test.conf")
		if err := os.WriteFile(path, []byte("proxy_pass http://"+c.want+";\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		preset := presets.DokkuOpenRestyInclude{ReservedPrefixes: prefixes, ReservedAllowed: allowed}
		if err := CheckIncludeFileWith(IncludeCheck{Path: path, Block: "location", Preset: preset}); err != nil {
			t.Errorf("%s: expected %s to be allowed under another app's reserved prefix, got %v", c.name, c.want, err)
		}
	}
}

func TestAppIncludeCheckListenScope(t *testing.T) {
	policyFile := filepath.Join(t.TempDir(), "policy.yml")
	if err := os.WriteFile(policyFile, []byte("version: 1\nlisten:\n  ports: [8080]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name               string
		allowLoopback      bool
		allowUnmappedPorts bool
		policyFile         string
		allowed            []string
		refused            []string
	}{
		{name: "both allowed", allowLoopback: true, allowUnmappedPorts: true, allowed: []string{"listen 127.0.0.1:18999;\n", "listen 18999;\n", "listen [::1]:80;\n"}, refused: []string{"listen 127.0.0.2:80;\n", "listen 18999 ssl;\n"}},
		{name: "loopback only", allowLoopback: true, allowed: []string{"listen 127.0.0.1:80;\n"}, refused: []string{"listen 127.0.0.1:18999;\n", "listen 18999;\n"}},
		{name: "unmapped ports only", allowUnmappedPorts: true, allowed: []string{"listen 18999;\n"}, refused: []string{"listen 127.0.0.1:18999;\n", "listen 127.0.0.1:80;\n"}},
		{name: "neither", allowed: []string{"listen 80;\n"}, refused: []string{"listen 127.0.0.1:80;\n", "listen 18999;\n"}},
		{name: "policy file ports", allowLoopback: true, allowUnmappedPorts: true, policyFile: policyFile, allowed: []string{"listen 80;\n", "listen 8080;\n"}, refused: []string{"listen 18999;\n"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			input := AppIncludeInput{
				ServerNames:        []string{"app.example.com"},
				SharedPorts:        common.NginxSharedPorts{TLSPorts: []int{443}},
				BindAddressIPv6:    "::",
				PolicyFile:         c.policyFile,
				AllowLoopback:      c.allowLoopback,
				AllowUnmappedPorts: c.allowUnmappedPorts,
				Apps: []OpenRestyApp{
					{Name: "app", PortMaps: []common.NginxPortMap{{Scheme: "http", HostPort: 80, ContainerPort: 5000}}},
				},
			}
			built, err := BuildAppIncludeCheck("app", "", "server", false, false, false, input)
			if err != nil {
				t.Fatalf("expected the check to build, got %v", err)
			}
			state, err := IncludeStateFor(built)
			if err != nil {
				t.Fatalf("expected the state to marshal, got %v", err)
			}
			for _, content := range append(append([]string{}, c.allowed...), c.refused...) {
				path := filepath.Join(t.TempDir(), "test.conf")
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
				check, err := IncludeCheckFromState(state, path, "server", false, false, false)
				if err != nil {
					t.Fatalf("expected the state to load, got %v", err)
				}
				err = CheckIncludeFileWith(check)
				wantErr := slices.Contains(c.refused, content)
				if wantErr && err == nil {
					t.Errorf("expected %q to be refused", content)
				}
				if !wantErr && err != nil {
					t.Errorf("expected %q to be allowed, got %v", content, err)
				}
			}
		})
	}

	input := AppIncludeInput{AllowUnmappedPorts: true, Apps: []OpenRestyApp{{Name: "app"}}}
	if _, err := BuildAppIncludeCheck("app", "", "server", false, false, false, input); err != nil {
		t.Errorf("expected an app without port maps to build with allow-unmapped-ports, got %v", err)
	}
}
