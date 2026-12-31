package scheduler_k3s

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
	"gopkg.in/yaml.v3"
)

// setupDockerOptions stores docker options for an app, keyed by
// <process-type>.<phase>
func setupDockerOptions(t *testing.T, appName string, options map[string][]string) {
	t.Helper()
	setupChartMigrationTest(t)

	for property, lines := range options {
		if err := common.PropertyListWrite("docker-options", appName, property, lines); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGetSecurityContextMergesScopes(t *testing.T) {
	cases := []struct {
		name   string
		app    []string
		worker []string
		want   SecurityContext
	}{
		{
			name: "app-wide options only",
			app:  []string{"--cap-add=net_admin", "--cap-drop MKNOD", "--privileged"},
			want: SecurityContext{
				Privileged:   true,
				Capabilities: SecurityContextCapabilities{Add: []string{"NET_ADMIN"}, Drop: []string{"MKNOD"}},
			},
		},
		{
			name:   "capabilities are combined without duplicates",
			app:    []string{"--cap-add=NET_ADMIN", "--cap-drop=MKNOD"},
			worker: []string{"--cap-add=net_admin", "--cap-add=SYS_TIME", "--cap-drop=MKNOD"},
			want: SecurityContext{
				Capabilities: SecurityContextCapabilities{Add: []string{"NET_ADMIN", "SYS_TIME"}, Drop: []string{"MKNOD"}},
			},
		},
		{
			name:   "the process sysctl wins",
			app:    []string{"--sysctl net.core.somaxconn=1024", "--sysctl 'kernel.sem=250 32000 100 128'"},
			worker: []string{"--sysctl=net.core.somaxconn=2048"},
			want: SecurityContext{
				Sysctls: []Sysctl{{Name: "kernel.sem", Value: "250 32000 100 128"}, {Name: "net.core.somaxconn", Value: "2048"}},
			},
		},
		{
			name:   "an option quoted together with its value is not matched",
			app:    []string{"'--privileged true'", `"--cap-add ALL"`, `--cap-add\ SYS_ADMIN`, "'--sysctl net.core.somaxconn=1024'"},
			worker: []string{"'--privileged true'", "'--cap-add SYS_ADMIN'"},
			want:   SecurityContext{},
		},
		{
			name: "app-wide privileged can be disabled",
			app:  []string{"--privileged=false"},
			want: SecurityContext{},
		},
		{
			name:   "a process can disable app-wide privileged",
			app:    []string{"--privileged"},
			worker: []string{"--privileged=false"},
			want:   SecurityContext{},
		},
		{
			name:   "a process can enable privileged",
			app:    []string{"--privileged=false"},
			worker: []string{"--privileged=true"},
			want:   SecurityContext{Privileged: true},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupDockerOptions(t, "test-app", map[string][]string{"_default_.deploy": tc.app, "worker.deploy": tc.worker})

			got, err := getSecurityContext("test-app", "worker", "deploy")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestGetSecurityContextFailsOnOptionsThatCannotBeParsed(t *testing.T) {
	setupDockerOptions(t, "test-app", map[string][]string{"_default_.deploy": {"--cap-add=NET_ADMIN", "--label 'a"}})

	got, err := getSecurityContext("test-app", "web", "deploy")
	if err == nil || !strings.Contains(err.Error(), "docker-options:clear test-app deploy") {
		t.Errorf("error = %v, want it to contain the clear command", err)
	}
	if !reflect.DeepEqual(got, SecurityContext{}) {
		t.Errorf("got %#v, want an empty context", got)
	}
}

func TestProcessSecurityContext(t *testing.T) {
	setupDockerOptions(t, "test-app", map[string][]string{
		"_default_.deploy": {"--privileged", "--cap-add=NET_ADMIN"},
		"api.deploy":       {"--memory 1g"},
		"worker.deploy":    {"--privileged=false", "--cap-add=SYS_TIME"},
	})

	for _, processType := range []string{"web", "api"} {
		got, err := processSecurityContext("test-app", processType)
		if err != nil {
			t.Fatal(err)
		}
		if got != nil {
			t.Errorf("%s: got %#v, want nil", processType, got)
		}
	}

	got, err := processSecurityContext("test-app", "worker")
	if err != nil {
		t.Fatal(err)
	}
	want := &SecurityContext{Capabilities: SecurityContextCapabilities{Add: []string{"NET_ADMIN", "SYS_TIME"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("worker: got %#v, want %#v", got, want)
	}
}

// containerSecurityContexts returns the security context of the first container
// of every rendered object, keyed by object name. The value is nil when the
// container has none.
func containerSecurityContexts(t *testing.T, manifest string, specPath ...string) map[string]interface{} {
	t.Helper()

	contexts := map[string]interface{}{}
	decoder := yaml.NewDecoder(strings.NewReader(manifest))
	for {
		doc := map[string]interface{}{}
		if err := decoder.Decode(&doc); err != nil {
			break
		}
		if len(doc) == 0 {
			continue
		}

		current := doc
		for _, key := range specPath {
			next, ok := current[key].(map[string]interface{})
			if !ok {
				t.Fatalf("key %q missing in manifest:\n%s", key, manifest)
			}
			current = next
		}
		container := current["containers"].([]interface{})[0].(map[string]interface{})
		if value, ok := container["securityContext"]; ok && value == nil {
			t.Errorf("container securityContext is rendered without a value:\n%s", manifest)
		}
		contexts[doc["metadata"].(map[string]interface{})["name"].(string)] = container["securityContext"]
	}
	return contexts
}

func TestDeploymentSecurityContext(t *testing.T) {
	global := SecurityContext{Privileged: true}
	manifest := renderSecurityContextChart(t, "deployment.yaml", global, map[string]ProcessValues{
		"api":    {ProcessType: ProcessType_Worker, SecurityContext: &SecurityContext{Capabilities: SecurityContextCapabilities{Add: []string{"SYS_TIME"}}}},
		"web":    {ProcessType: ProcessType_Worker},
		"worker": {ProcessType: ProcessType_Worker, SecurityContext: &SecurityContext{}},
	})

	got := containerSecurityContexts(t, manifest, "spec", "template", "spec")
	want := map[string]interface{}{
		"demo-api":    map[string]interface{}{"capabilities": map[string]interface{}{"add": []interface{}{"SYS_TIME"}}},
		"demo-web":    map[string]interface{}{"privileged": true},
		"demo-worker": nil,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v\n%s", got, want, manifest)
	}
}

func TestDeploymentSysctls(t *testing.T) {
	global := SecurityContext{Sysctls: []Sysctl{{Name: "kernel.sem", Value: "250"}}}
	render := func(securityContext *SecurityContext) map[string]interface{} {
		manifest := renderSecurityContextChart(t, "deployment.yaml", global, map[string]ProcessValues{
			"web": {ProcessType: ProcessType_Worker, SecurityContext: securityContext},
		})
		if contexts := containerSecurityContexts(t, manifest, "spec", "template", "spec"); contexts["demo-web"] != nil {
			t.Errorf("expected no container securityContext, got %#v", contexts["demo-web"])
		}
		return podSpecFrom(t, manifest, "spec", "template", "spec")
	}

	want := map[string]interface{}{"sysctls": []interface{}{map[string]interface{}{"name": "kernel.sem", "value": "250"}}}
	if got := render(nil)["securityContext"]; !reflect.DeepEqual(got, want) {
		t.Errorf("app-wide sysctls: got %#v, want %#v", got, want)
	}

	want = map[string]interface{}{"sysctls": []interface{}{map[string]interface{}{"name": "kernel.sem", "value": "500"}}}
	if got := render(&SecurityContext{Sysctls: []Sysctl{{Name: "kernel.sem", Value: "500"}}})["securityContext"]; !reflect.DeepEqual(got, want) {
		t.Errorf("process sysctls: got %#v, want %#v", got, want)
	}
}

func TestCronSecurityContext(t *testing.T) {
	setupDockerOptions(t, "test-app", map[string][]string{
		"_default_.deploy": {"--privileged", "--cap-add=SYS_TIME"},
		"_default_.run":    {"--cap-add=NET_ADMIN"},
	})

	got, err := cronSecurityContext("test-app")
	if err != nil {
		t.Fatal(err)
	}
	want := &SecurityContext{Capabilities: SecurityContextCapabilities{Add: []string{"NET_ADMIN"}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

func TestCronSecurityContextWithoutRunOptions(t *testing.T) {
	setupDockerOptions(t, "test-app", map[string][]string{"_default_.deploy": {"--privileged"}})

	got, err := cronSecurityContext("test-app")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, &SecurityContext{}) {
		t.Errorf("got %#v, want an empty context", got)
	}
}

func TestCronJobSecurityContext(t *testing.T) {
	global := SecurityContext{Privileged: true, Sysctls: []Sysctl{{Name: "kernel.sem", Value: "250"}}}
	cases := []struct {
		name            string
		securityContext *SecurityContext
		wantContainer   interface{}
		wantPod         interface{}
	}{
		{
			name:            "run options",
			securityContext: &SecurityContext{Capabilities: SecurityContextCapabilities{Add: []string{"NET_ADMIN"}}, Sysctls: []Sysctl{{Name: "kernel.sem", Value: "500"}}},
			wantContainer:   map[string]interface{}{"capabilities": map[string]interface{}{"add": []interface{}{"NET_ADMIN"}}},
			wantPod:         map[string]interface{}{"sysctls": []interface{}{map[string]interface{}{"name": "kernel.sem", "value": "500"}}},
		},
		{name: "no run options", securityContext: &SecurityContext{}},
	}

	specPath := []string{"spec", "jobTemplate", "spec", "template", "spec"}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			manifest := renderSecurityContextChart(t, "cron-job.yaml", global, map[string]ProcessValues{
				"cron-id": {
					Cron:            ProcessCron{ID: "cron-id", Hash: "abc", Schedule: "@daily", Suffix: "xyz"},
					ProcessType:     ProcessType_Cron,
					SecurityContext: tc.securityContext,
				},
			})

			contexts := containerSecurityContexts(t, manifest, specPath...)
			if len(contexts) != 1 {
				t.Fatalf("expected one cron job, got %d:\n%s", len(contexts), manifest)
			}
			for _, got := range contexts {
				if !reflect.DeepEqual(got, tc.wantContainer) {
					t.Errorf("container: got %#v, want %#v", got, tc.wantContainer)
				}
			}
			if got := podSpecFrom(t, manifest, specPath...)["securityContext"]; !reflect.DeepEqual(got, tc.wantPod) {
				t.Errorf("pod: got %#v, want %#v", got, tc.wantPod)
			}
		})
	}
}
