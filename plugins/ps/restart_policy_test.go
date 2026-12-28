package ps

import (
	"os/user"
	"reflect"
	"testing"

	"github.com/dokku/dokku/plugins/common"
	dockeroptions "github.com/dokku/dokku/plugins/docker-options"
)

func TestMigrateRestartPolicy(t *testing.T) {
	cases := []struct {
		name        string
		options     []string
		appPolicy   string
		global      string
		wantPolicy  string
		wantOptions []string
	}{
		{name: "equals form", options: []string{"--restart=always"}, wantPolicy: "always"},
		{name: "space form", options: []string{"--restart always"}, wantPolicy: "always"},
		{name: "quoted form", options: []string{"--restart 'always'"}, wantPolicy: "always"},
		{name: "last valid policy wins", options: []string{"--restart always", "--restart=unless-stopped", "--restart=whenever"}, wantPolicy: "unless-stopped"},
		{name: "invalid multi-word policy", options: []string{"--restart 'always --privileged'"}},
		{name: "existing policy is kept", options: []string{"--restart always"}, appPolicy: "unless-stopped", wantPolicy: "unless-stopped"},
		{name: "default does not override the global policy", options: []string{"--restart on-failure:10"}, global: "always"},
		{name: "other options are kept", options: []string{"--memory 1g", "--restart=always"}, wantPolicy: "always", wantOptions: []string{"--memory 1g"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			current, err := user.Current()
			if err != nil {
				t.Fatal(err)
			}
			group, err := user.LookupGroupId(current.Gid)
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
			t.Setenv("DOKKU_SYSTEM_USER", current.Username)
			t.Setenv("DOKKU_SYSTEM_GROUP", group.Name)

			for property, lines := range map[string][]string{"_default_.deploy": tc.options, "worker.deploy": {"--restart always"}} {
				if err := common.PropertyListWrite("docker-options", "test-app", property, lines); err != nil {
					t.Fatal(err)
				}
			}
			for scope, policy := range map[string]string{"test-app": tc.appPolicy, "--global": tc.global} {
				if policy == "" {
					continue
				}
				if err := common.PropertyWrite("ps", scope, "restart-policy", policy); err != nil {
					t.Fatal(err)
				}
			}

			for _, run := range []string{"first", "second"} {
				if err := migrateRestartPolicy("test-app"); err != nil {
					t.Fatalf("%s run: %v", run, err)
				}
				if got := reportRestartPolicy("test-app"); got != tc.wantPolicy {
					t.Errorf("%s run: restart-policy = %q, want %q", run, got, tc.wantPolicy)
				}

				got, err := dockeroptions.GetDockerOptionsForPhase("test-app", "deploy")
				if err != nil {
					t.Fatal(err)
				}
				if len(got) != len(tc.wantOptions) || (len(got) > 0 && !reflect.DeepEqual(got, tc.wantOptions)) {
					t.Errorf("%s run: options = %v, want %v", run, got, tc.wantOptions)
				}
			}

			got, err := dockeroptions.GetDockerOptionsForProcessPhase("test-app", "worker", "deploy")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, []string{"--restart always"}) {
				t.Errorf("worker options = %v, want them untouched", got)
			}
		})
	}
}
