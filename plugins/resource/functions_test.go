package resource

import (
	"errors"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
)

const (
	testApp   = "node-js-app"
	cronID56  = "5fie4j8nqejlgrwuldlylg0642xx67brzc50b8mss9letexuz6wibwqh"
	cronID68  = "l54soc7stvha2vp86uiw4a623g3onru9lb7ys3vaxryd4kckz9uo0034tb0hgnai45re"
	otherID47 = "1z6zqwpdmxewbkh93ob9rlsboq9q4fkjodckbvu7esn1ym1"

	firstTask  = `{"command": "node index.js", "schedule": "@daily"}`
	secondTask = `{"command": "npm run send-email", "schedule": "0 0 * * *"}`
)

// setupResourceTest gives the test an empty property store and an app.json lookup
func setupResourceTest(t *testing.T, fetcher func(appName string) (string, error)) {
	t.Helper()
	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
	t.Setenv("DOKKU_SYSTEM_USER", "root")
	t.Setenv("DOKKU_SYSTEM_GROUP", "root")
	if err := common.PropertySetup("resource"); err != nil {
		t.Fatal(err)
	}

	original := appJSONFetcher
	appJSONFetcher = fetcher
	t.Cleanup(func() { appJSONFetcher = original })
}

// appJSONWithTasks returns an app.json lookup that finds the given cron tasks
func appJSONWithTasks(tasks ...string) func(appName string) (string, error) {
	return func(appName string) (string, error) {
		return `{"cron": [` + strings.Join(tasks, ",") + `]}`, nil
	}
}

// storedResources returns the resource properties of the test app
func storedResources(t *testing.T) map[string]string {
	t.Helper()
	properties, err := common.PropertyGetAll("resource", testApp)
	if err != nil {
		t.Fatal(err)
	}
	return properties
}

// storeResource stores a resource property of the test app
func storeResource(t *testing.T, property string, value string) {
	t.Helper()
	if err := common.PropertyWrite("resource", testApp, property, value); err != nil {
		t.Fatal(err)
	}
}

func TestFormatResourceValueForDocker(t *testing.T) {
	testCases := []struct {
		name     string
		key      string
		value    string
		expected string
		wantErr  bool
	}{
		{name: "unitless memory defaults to megabytes", key: "memory", value: "100", expected: "100m"},
		{name: "unitless decimal memory defaults to megabytes", key: "memory", value: "1.5", expected: "1.5m"},
		{name: "lowercase memory unit", key: "memory", value: "512m", expected: "512m"},
		{name: "uppercase megabyte unit", key: "memory", value: "512M", expected: "512M"},
		{name: "uppercase gigabyte unit", key: "memory", value: "1G", expected: "1G"},
		{name: "uppercase kilobyte unit", key: "memory", value: "1024K", expected: "1024K"},
		{name: "terabyte unit", key: "memory", value: "1t", expected: "1t"},
		{name: "two letter unit", key: "memory", value: "512MB", expected: "512MB"},
		{name: "binary unit", key: "memory", value: "1GiB", expected: "1GiB"},
		{name: "byte unit", key: "memory", value: "100b", expected: "100b"},
		{name: "memory rejects negative values", key: "memory", value: "-1", wantErr: true},
		{name: "memory rejects extra arguments", key: "memory", value: "100G --foo", wantErr: true},
		{name: "memory rejects invalid units", key: "memory", value: "1Gm", wantErr: true},
		{name: "unlimited memory-swap", key: "memory-swap", value: "-1", expected: "-1"},
		{name: "unitless memory-swap stays in bytes", key: "memory-swap", value: "512", expected: "512"},
		{name: "uppercase memory-swap unit", key: "memory-swap", value: "2G", expected: "2G"},
		{name: "memory-swap rejects invalid units", key: "memory-swap", value: "1x", wantErr: true},
		{name: "memory-swap rejects other negative values", key: "memory-swap", value: "-2", wantErr: true},
		{name: "decimal cpus", key: "cpus", value: "1.5", expected: "1.5"},
		{name: "integer cpus", key: "cpus", value: "2", expected: "2"},
		{name: "millicpus are converted to cpus", key: "cpus", value: "1500m", expected: "1.5"},
		{name: "stored cpu millicpus are accepted", key: "cpu", value: "100m", expected: "100m"},
		{name: "cpus reject extra arguments", key: "cpus", value: "1 --privileged", wantErr: true},
		{name: "cpus reject quotes", key: "cpus", value: "1'", wantErr: true},
		{name: "cpus reject negative values", key: "cpus", value: "-1", wantErr: true},
		{name: "all gpus", key: "gpus", value: "all", expected: "all"},
		{name: "gpu count", key: "nvidia-gpu", value: "2", expected: "2"},
		{name: "gpu device", key: "gpus", value: "device=0", expected: "device=0"},
		{name: "gpu device list is quoted", key: "gpus", value: "device=0,1", expected: `'"device=0,1"'`},
		{name: "gpus reject extra arguments", key: "gpus", value: "all --privileged", wantErr: true},
		{name: "gpus reject other options", key: "gpus", value: "capabilities=compute", wantErr: true},
		{name: "other keys are passed through", key: "network", value: "100", expected: "100"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			value, err := formatResourceValueForDocker(testCase.key, testCase.value)
			if testCase.wantErr {
				if err == nil {
					t.Fatalf("expected an error for %s=%s, got %s", testCase.key, testCase.value, value)
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error for %s=%s: %v", testCase.key, testCase.value, err)
			}

			if value != testCase.expected {
				t.Fatalf("expected %s, got %s", testCase.expected, value)
			}
		})
	}
}

func TestIsResourceTypeKey(t *testing.T) {
	testCases := []struct {
		name         string
		key          string
		resourceType string
		expected     bool
	}{
		{name: "default limit key", key: "_default_.limit.memory", resourceType: "limit", expected: true},
		{name: "process limit key", key: "web.limit.cpu", resourceType: "limit", expected: true},
		{name: "process reserve key", key: "web.reserve.memory", resourceType: "reserve", expected: true},
		{name: "dotted process type", key: "foo.bar.limit.memory", resourceType: "limit", expected: true},
		{name: "reserve key does not match limit", key: "_default_.reserve.memory", resourceType: "limit", expected: false},
		{name: "limit key does not match reserve", key: "web.limit.memory", resourceType: "reserve", expected: false},
		{name: "key without process type", key: "limit.memory", resourceType: "limit", expected: false},
		{name: "key with a single part", key: "limit", resourceType: "limit", expected: false},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			value := isResourceTypeKey(testCase.key, testCase.resourceType)
			if value != testCase.expected {
				t.Fatalf("expected %v for %s/%s, got %v", testCase.expected, testCase.key, testCase.resourceType, value)
			}
		})
	}
}

func TestSetAcceptsCurrentCronTasks(t *testing.T) {
	setupResourceTest(t, appJSONWithTasks(firstTask, `{"command": "true"}`, secondTask))

	for _, cronID := range []string{cronID56, cronID68} {
		if err := setResourceType(testApp, cronID, Resource{Memory: "100"}, "limit"); err != nil {
			t.Fatalf("expected %s to be accepted: %v", cronID, err)
		}
	}

	stored := storedResources(t)
	if len(stored) != 2 || stored[cronID56+".limit.memory"] != "100" || stored[cronID68+".limit.memory"] != "100" {
		t.Fatalf("unexpected stored resources: %v", stored)
	}
}

func TestSetRefusesOtherCronIDs(t *testing.T) {
	testCases := []struct {
		name     string
		fetcher  func(appName string) (string, error)
		cronID   string
		expected []string
	}{
		{name: "removed task", fetcher: appJSONWithTasks(firstTask), cronID: cronID68, expected: []string{"Invalid process type: node-js-app has no cron task with the ID " + cronID68, "cron:list node-js-app"}},
		{name: "task of another app", fetcher: appJSONWithTasks(firstTask), cronID: otherID47, expected: []string{"Invalid process type", "cron:list node-js-app"}},
		{name: "app without a deploy", fetcher: func(string) (string, error) { return "{}", nil }, cronID: cronID56, expected: []string{"Invalid process type", "no deployed cron tasks", "cron:list node-js-app"}},
		{name: "failed lookup", fetcher: func(string) (string, error) { return "", errors.New("lookup failed") }, cronID: cronID56, expected: []string{"Unable to look up the cron tasks", "lookup failed"}},
		{name: "invalid app.json", fetcher: func(string) (string, error) { return "{", nil }, cronID: cronID56, expected: []string{"Unable to look up the cron tasks"}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			setupResourceTest(t, testCase.fetcher)

			err := setResourceType(testApp, testCase.cronID, Resource{Memory: "100"}, "limit")
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, expected := range testCase.expected {
				if !strings.Contains(err.Error(), expected) {
					t.Fatalf("expected %q in %q", expected, err.Error())
				}
			}
			if stored := storedResources(t); len(stored) != 0 {
				t.Fatalf("expected nothing to be stored: %v", stored)
			}
		})
	}
}

func TestProcessTypesNeedNoCronLookup(t *testing.T) {
	setupResourceTest(t, func(string) (string, error) {
		t.Fatal("unexpected app.json lookup")
		return "", nil
	})

	for _, processType := range []string{"", "web", "_default_"} {
		if err := validateProcessTypeFlag(testApp, processType); err != nil {
			t.Fatalf("expected %q to be accepted: %v", processType, err)
		}
	}
}

func TestClearAcceptsStoredCronIDs(t *testing.T) {
	setupResourceTest(t, func(string) (string, error) { return "{}", nil })
	storeResource(t, cronID68+".limit.memory", "100")
	storeResource(t, otherID47+".reserve.cpu", "1")

	if err := clearByResourceType(testApp, cronID68, "limit"); err != nil {
		t.Fatal(err)
	}
	if err := clearByResourceType(testApp, otherID47, "reserve"); err != nil {
		t.Fatal(err)
	}
	if stored := storedResources(t); len(stored) != 0 {
		t.Fatalf("expected every setting to be removed: %v", stored)
	}

	storeResource(t, cronID68+".limit.memory", "100")
	if err := setResourceType(testApp, cronID68, Resource{}, "limit"); err != nil {
		t.Fatalf("expected the settings to be shown: %v", err)
	}
	if err := setResourceType(testApp, cronID68, Resource{Memory: "clear", CPU: "1"}, "limit"); err == nil {
		t.Fatal("expected setting a value for a removed task to fail")
	}
	if stored := storedResources(t); len(stored) != 1 || stored[cronID68+".limit.memory"] != "100" {
		t.Fatalf("expected the settings to be unchanged: %v", stored)
	}
	if err := setResourceType(testApp, cronID68, Resource{Memory: "clear"}, "limit"); err != nil {
		t.Fatal(err)
	}
	if stored := storedResources(t); len(stored) != 0 {
		t.Fatalf("expected every setting to be removed: %v", stored)
	}
}

func TestClearRefusesUnknownCronIDs(t *testing.T) {
	setupResourceTest(t, func(string) (string, error) { return "{}", nil })

	if err := clearByResourceType(testApp, cronID68, "limit"); err == nil {
		t.Fatal("expected clearing an unknown cron ID to fail")
	}
}

func TestMostSpecificResourceValueWins(t *testing.T) {
	setupResourceTest(t, func(string) (string, error) { return "{}", nil })

	assertValue := func(processType string, cronID string, expected string) {
		t.Helper()
		value, err := GetResourceValue(testApp, processType, cronID, "limit", "memory")
		if err != nil {
			t.Fatal(err)
		}
		if value != expected {
			t.Fatalf("expected %q for %q %q, got %q", expected, processType, cronID, value)
		}
	}

	storeResource(t, "_default_.limit.memory", "100")
	storeResource(t, "_default_.reserve.memory", "50")
	storeResource(t, "cron.limit.memory", "200")
	storeResource(t, cronID68+".limit.memory", "300")
	assertValue("cron", cronID68, "300")
	assertValue("cron", cronID56, "200")
	assertValue("web", "", "100")

	for _, step := range []struct{ removed, expected string }{
		{removed: cronID68 + ".limit.memory", expected: "200"},
		{removed: "cron.limit.memory", expected: "100"},
	} {
		if err := common.PropertyDelete("resource", testApp, step.removed); err != nil {
			t.Fatal(err)
		}
		assertValue("cron", cronID68, step.expected)
	}

	storeResource(t, cronID68+".limit.memory", "0")
	assertValue("cron", cronID68, "0")
}

func TestProcessTypeFlagRefusesPaths(t *testing.T) {
	setupResourceTest(t, func(string) (string, error) { return "{}", nil })
	for _, processType := range []string{"../other/_default_", "web/../../x", "web.x", "web worker"} {
		if err := clearByResourceType("app", processType, "limit"); err == nil {
			t.Fatalf("expected clearing %q to fail", processType)
		}

		if err := setResourceType("app", processType, Resource{CPU: "1"}, "limit"); err == nil {
			t.Fatalf("expected setting %q to fail", processType)
		}
	}

	for _, processType := range []string{"", "web", "worker-1", "_default_"} {
		if err := validateProcessTypeFlag("app", processType); err != nil {
			t.Fatalf("expected %q to be accepted: %v", processType, err)
		}
	}
}
