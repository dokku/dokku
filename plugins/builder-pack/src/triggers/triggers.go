package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	builderpack "github.com/dokku/dokku/plugins/builder-pack"
	"github.com/dokku/dokku/plugins/common"
)

// main entrypoint to all triggers
func main() {
	parts := strings.Split(os.Args[0], "/")
	trigger := parts[len(parts)-1]
	flag.Parse()

	var err error
	switch trigger {
	case "backup-app-export":
		err = builderpack.TriggerBackupAppExport(flag.Arg(0), flag.Arg(1))
	case "backup-app-import":
		err = builderpack.TriggerBackupAppImport(flag.Arg(0), flag.Arg(1))
	case "backup-global-export":
		err = builderpack.TriggerBackupGlobalExport(flag.Arg(0))
	case "backup-global-import":
		err = builderpack.TriggerBackupGlobalImport(flag.Arg(0))
	case "builder-pack-validate-buildpacks":
		err = builderpack.ValidateBuildpackLocations(flag.Arg(0), flag.Args()[min(1, flag.NArg()):])
	case "report":
		appName := flag.Arg(0)
		err = builderpack.ReportSingleApp(appName, "", "")
	default:
		err = fmt.Errorf("Invalid plugin trigger call: %s", trigger)
	}

	if err != nil {
		common.LogFailWithError(err)
	}
}
