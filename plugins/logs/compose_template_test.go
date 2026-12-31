package logs

import (
	"strings"
	"testing"
	"text/template"
)

func renderComposeTemplate(t *testing.T, data vectorTemplateData) string {
	t.Helper()
	contents, err := templates.ReadFile("templates/compose.yml.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	tmpl, err := template.New("compose.yml").Parse(string(contents))
	if err != nil {
		t.Fatal(err)
	}

	var got strings.Builder
	if err := tmpl.Execute(&got, data); err != nil {
		t.Fatal(err)
	}
	return got.String()
}

// TestComposeTemplateQuotesValues pins that each setting is written as a single
// quoted value, whichever characters it contains.
func TestComposeTemplateQuotesValues(t *testing.T) {
	tests := []struct {
		name string
		data vectorTemplateData
		want []string
	}{
		{
			name: "image",
			data: vectorTemplateData{VectorImage: "timberio/vector:0.57.0-debian"},
			want: []string{`    image: "timberio/vector:0.57.0-debian"`, `    network_mode: bridge`},
		},
		{
			name: "image with special characters",
			data: vectorTemplateData{VectorImage: "vector\"\\ # a: b\n    hostname: example"},
			want: []string{`    image: "vector\"\\ # a: b\n    hostname: example"`},
		},
		{
			name: "networks",
			data: vectorTemplateData{VectorImage: "vector", VectorNetworks: []string{"logs", "123"}},
			want: []string{`      "logs": {}`, `      "123": {}`, `  "logs":`, `    name: "logs"`, `  "123":`, `    name: "123"`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lines := map[string]bool{}
			for _, line := range strings.Split(renderComposeTemplate(t, tt.data), "\n") {
				lines[line] = true
			}
			for _, want := range tt.want {
				if !lines[want] {
					t.Errorf("missing line %q", want)
				}
			}
			if lines["    hostname: example"] {
				t.Error("a value was written on more than one line")
			}
		})
	}
}
