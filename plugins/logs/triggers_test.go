package logs

import (
	"testing"

	"github.com/dokku/dokku/plugins/common"
)

func TestConfiguredLogDriver(t *testing.T) {
	cases := []struct {
		name        string
		app         []string
		worker      []string
		processType string
		want        string
	}{
		{name: "no driver", app: []string{"--memory 1g"}, processType: "worker", want: ""},
		{name: "app-wide equals form", app: []string{"--log-driver=journald"}, processType: "web", want: "journald"},
		{name: "app-wide space form", app: []string{"--log-driver journald"}, processType: "web", want: "journald"},
		{name: "process equals form", worker: []string{"--log-driver=syslog"}, processType: "worker", want: "syslog"},
		{name: "process space form", worker: []string{"--log-driver syslog"}, processType: "worker", want: "syslog"},
		{name: "process wins over app-wide", app: []string{"--log-driver=local"}, worker: []string{"--log-driver syslog"}, processType: "worker", want: "syslog"},
		{name: "other process uses app-wide", app: []string{"--log-driver=local"}, worker: []string{"--log-driver syslog"}, processType: "web", want: "local"},
		{name: "last app-wide driver wins", app: []string{"--log-driver json-file", "--log-driver=syslog"}, processType: "web", want: "syslog"},
		{name: "last process driver wins", worker: []string{"--log-driver=syslog", "--log-driver json-file"}, processType: "worker", want: "json-file"},
		{name: "no process type uses app-wide", app: []string{"--log-driver=local"}, worker: []string{"--log-driver syslog"}, want: "local"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupScopesTest(t, []string{"myapp"})
			for property, lines := range map[string][]string{"_default_.deploy": tc.app, "worker.deploy": tc.worker} {
				if err := common.PropertyListWrite("docker-options", "myapp", property, lines); err != nil {
					t.Fatal(err)
				}
			}

			got, err := configuredLogDriver("myapp", tc.processType)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
