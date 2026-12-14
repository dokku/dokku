package openrestyvhosts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckIncludeFile(t *testing.T) {
	tests := []struct {
		name    string
		content string
		wantErr bool
	}{
		{"header", "add_header X-Test 1;\n", false},
		{"location block", "location /health {\n  return 200;\n}\n", false},
		{"worker lua", "location /lua {\n  content_by_lua_block {\n    ngx.say(\"ok\")\n  }\n}\n", false},
		{"init lua", "init_by_lua_block {\n  os.execute(\"id\")\n}\n", true},
		{"init lua file", "init_by_lua_file /tmp/x.lua;\n", true},
		{"nested perl", "server {\n  perl_require x.pm;\n}\n", true},
		{"load module", "load_module modules/x.so;\n", true},
		{"ssl engine", "ssl_engine x;\n", true},
		{"unbalanced", "location / {\n", true},
	}

	dir := t.TempDir()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(dir, "test.conf")
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatal(err)
			}

			err := CheckIncludeFile(path)
			if tt.wantErr && err == nil {
				t.Errorf("expected an error for %q", tt.content)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("unexpected error for %q: %v", tt.content, err)
			}
		})
	}
}
