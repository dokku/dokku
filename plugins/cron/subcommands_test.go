package cron

import (
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
)

const (
	testApp  = "node-js-app"
	cronID68 = "l54soc7stvha2vp86uiw4a623g3onru9lb7ys3vaxryd4kckz9uo0034tb0hgnai45re"
)

// setupCronTest gives the test empty property and data stores
func setupCronTest(t *testing.T) {
	t.Helper()
	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
	t.Setenv("DOKKU_SYSTEM_USER", "root")
	t.Setenv("DOKKU_SYSTEM_GROUP", "root")
	if err := common.PropertySetup("cron"); err != nil {
		t.Fatal(err)
	}
}

func TestSuspensionOfARemovedTask(t *testing.T) {
	setupCronTest(t)
	property := MaintenancePropertyPrefix + cronID68
	if err := common.PropertyWrite("cron", testApp, property, "true"); err != nil {
		t.Fatal(err)
	}

	if err := validateTaskMaintenance(testApp, property, ""); err != nil {
		t.Fatalf("expected a stored suspension to be cleared: %v", err)
	}

	for _, value := range []string{"true", "false"} {
		err := validateTaskMaintenance(testApp, property, value)
		if err == nil || !strings.Contains(err.Error(), "no matching task ID found") {
			t.Fatalf("expected setting %s for a removed task to fail, got %v", value, err)
		}
	}

	if err := common.PropertyDelete("cron", testApp, property); err != nil {
		t.Fatal(err)
	}
	err := validateTaskMaintenance(testApp, property, "")
	if err == nil || !strings.Contains(err.Error(), "no matching task ID found") {
		t.Fatalf("expected clearing an unknown suspension to fail, got %v", err)
	}
}
