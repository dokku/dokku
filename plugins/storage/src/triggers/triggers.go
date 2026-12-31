package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/dokku/plugins/storage"
)

func main() {
	parts := strings.Split(os.Args[0], "/")
	trigger := parts[len(parts)-1]
	flag.Parse()

	var err error
	switch trigger {
	case "backup-app-export":
		err = storage.TriggerBackupAppExport(flag.Arg(0), flag.Arg(1))
	case "backup-app-import":
		err = storage.TriggerBackupAppImport(flag.Arg(0), flag.Arg(1))
	case "backup-global-export":
		err = storage.TriggerBackupGlobalExport(flag.Arg(0))
	case "backup-global-import":
		err = storage.TriggerBackupGlobalImport(flag.Arg(0))
	case "install":
		err = storage.TriggerInstall()
	case "report":
		appName := flag.Arg(0)
		err = storage.ReportSingleApp(appName, "", "")
	case "storage-list":
		appName := flag.Arg(0)
		phase := flag.Arg(1)
		format := flag.Arg(2)
		err = storage.TriggerStorageList(appName, phase, format)
	case "storage-app-mounts":
		appName := flag.Arg(0)
		phase := flag.Arg(1)
		err = storage.TriggerStorageAppMounts(appName, phase)
	case "docker-args-process-deploy":
		appName := flag.Arg(0)
		processType := flag.Arg(3)
		err = storage.TriggerDockerArgs(appName, storage.PhaseDeploy, processType)
	case "docker-args-deploy":
		// No longer registered in the plugin Makefile; storage emits its
		// deploy-phase flags through docker-args-process-deploy, which every
		// caller of this trigger also invokes. The case remains so a symlink
		// left behind by an older build resolves to a no-op rather than
		// falling through to the error below and failing the deploy.
		err = nil
	case "docker-args-run":
		// A `dokku run` container belongs to no process type, so only
		// default-scoped attachments apply.
		appName := flag.Arg(0)
		err = storage.TriggerDockerArgs(appName, storage.PhaseRun, storage.DefaultProcessType)
	case "post-delete":
		appName := flag.Arg(0)
		err = storage.TriggerPostDelete(appName)
	case "post-app-clone-setup":
		oldName := flag.Arg(0)
		newName := flag.Arg(1)
		err = storage.TriggerPostAppCloneSetup(oldName, newName)
	case "post-app-rename-setup":
		oldName := flag.Arg(0)
		newName := flag.Arg(1)
		err = storage.TriggerPostAppRenameSetup(oldName, newName)
	default:
		err = fmt.Errorf("Invalid plugin trigger call: %s", trigger)
	}

	if err != nil {
		common.LogFailWithError(err)
	}
}
