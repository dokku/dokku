package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/dokku/plugins/registry"
)

// main entrypoint to all triggers
func main() {
	parts := strings.Split(os.Args[0], "/")
	trigger := parts[len(parts)-1]
	flag.Parse()

	var err error
	switch trigger {
	case "backup-app-export":
		err = registry.TriggerBackupAppExport(flag.Arg(0), flag.Arg(1))
	case "backup-app-import":
		err = registry.TriggerBackupAppImport(flag.Arg(0), flag.Arg(1))
	case "backup-global-export":
		err = registry.TriggerBackupGlobalExport(flag.Arg(0))
	case "backup-global-import":
		err = registry.TriggerBackupGlobalImport(flag.Arg(0))
	case "deployed-app-image-repo":
		appName := flag.Arg(0)
		err = registry.TriggerDeployedAppImageRepo(appName)
	case "deployed-app-image-tag":
		appName := flag.Arg(0)
		err = registry.TriggerDeployedAppImageTag(appName)
	case "deployed-app-repository":
		appName := flag.Arg(0)
		err = registry.TriggerDeployedAppRepository(appName)
	case "image-repo-owner":
		image := flag.Arg(0)
		appName := flag.Arg(1)
		err = registry.TriggerImageRepoOwner(image, appName)
	case "install":
		err = registry.TriggerInstall()
	case "post-create":
		appName := flag.Arg(0)
		err = registry.TriggerPostCreate(appName)
	case "post-app-clone-setup":
		oldAppName := flag.Arg(0)
		newAppName := flag.Arg(1)
		err = registry.TriggerPostAppCloneSetup(oldAppName, newAppName)
	case "post-app-rename-setup":
		oldAppName := flag.Arg(0)
		newAppName := flag.Arg(1)
		err = registry.TriggerPostAppRenameSetup(oldAppName, newAppName)
	case "post-delete":
		appName := flag.Arg(0)
		err = registry.TriggerPostDelete(appName)
	case "pre-build":
		appName := flag.Arg(1)
		err = registry.TriggerPreBuild(appName)
	case "post-release-builder":
		appName := flag.Arg(1)
		image := flag.Arg(2)
		err = registry.TriggerPostReleaseBuilder(appName, image)
	case "report":
		appName := flag.Arg(0)
		err = registry.ReportSingleApp(appName, "", "")
	default:
		err = fmt.Errorf("Invalid plugin trigger call: %s", trigger)
	}

	if err != nil {
		common.LogFailWithError(err)
	}
}
