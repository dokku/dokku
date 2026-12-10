package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	flag "github.com/spf13/pflag"
	"k8s.io/utils/ptr"

	"github.com/dokku/dokku/plugins/common"
	scheduler_k3s "github.com/dokku/dokku/plugins/scheduler-k3s"
)

// main entrypoint to all triggers
func main() {
	parts := strings.Split(os.Args[0], "/")
	trigger := parts[len(parts)-1]
	podIdentifier := flag.String("container-id", "", "--container-id: A pod identifier")
	storageExecInteractive := flag.Bool("interactive", false, "--interactive: stdin is open (storage:exec)")
	storageExecTty := flag.Bool("tty", false, "--tty: stdin is a terminal (storage:exec)")
	storageExecAsUser := flag.String("as-user", "", "--as-user: numeric uid override (storage:exec)")
	flag.Parse()

	var err error
	switch trigger {
	case "backup-app-export":
		err = scheduler_k3s.TriggerBackupAppExport(flag.Arg(0), flag.Arg(1))
	case "backup-app-import":
		err = scheduler_k3s.TriggerBackupAppImport(flag.Arg(0), flag.Arg(1))
	case "backup-global-export":
		err = scheduler_k3s.TriggerBackupGlobalExport(flag.Arg(0))
	case "backup-global-import":
		err = scheduler_k3s.TriggerBackupGlobalImport(flag.Arg(0))
	case "core-post-deploy":
		appName := flag.Arg(0)
		err = scheduler_k3s.TriggerCorePostDeploy(appName)
	case "core-post-extract":
		appName := flag.Arg(0)
		sourceWorkDir := flag.Arg(1)
		err = scheduler_k3s.TriggerCorePostExtract(appName, sourceWorkDir)
	case "extracted-files":
		appName := flag.Arg(0)
		mode := flag.Arg(1)
		err = scheduler_k3s.TriggerExtractedFiles(appName, mode)
	case "install":
		err = scheduler_k3s.TriggerInstall()
	case "post-app-clone-setup":
		oldAppName := flag.Arg(0)
		newAppName := flag.Arg(1)
		err = scheduler_k3s.TriggerPostAppCloneSetup(oldAppName, newAppName)
	case "post-app-rename-setup":
		oldAppName := flag.Arg(0)
		newAppName := flag.Arg(1)
		err = scheduler_k3s.TriggerPostAppRenameSetup(oldAppName, newAppName)
	case "post-create":
		appName := flag.Arg(0)
		err = scheduler_k3s.TriggerPostCreate(appName)
	case "post-certs-update":
		appName := flag.Arg(0)
		err = scheduler_k3s.TriggerPostCertsUpdate(appName)
	case "post-certs-remove":
		appName := flag.Arg(0)
		err = scheduler_k3s.TriggerPostCertsRemove(appName)
	case "post-delete":
		appName := flag.Arg(0)
		err = scheduler_k3s.TriggerPostDelete(appName)
	case "report":
		appName := flag.Arg(0)
		err = scheduler_k3s.ReportSingleApp(appName, "", "")
	case "scheduler-app-status":
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		err = scheduler_k3s.TriggerSchedulerAppStatus(scheduler, appName)
	case "scheduler-deploy":
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		imageTag := flag.Arg(2)
		processType := flag.Arg(3)
		err = scheduler_k3s.TriggerSchedulerDeploy(scheduler, appName, imageTag, processType)
	case "scheduler-enter":
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		containerType := flag.Arg(2)
		args := flag.Args()
		if len(args) == 2 {
			_, args = common.ShiftString(args)
			_, args = common.ShiftString(args)
		} else if len(args) >= 3 {
			_, args = common.ShiftString(args)
			_, args = common.ShiftString(args)
			_, args = common.ShiftString(args)
		}

		err = scheduler_k3s.TriggerSchedulerEnter(scheduler, appName, containerType, ptr.Deref(podIdentifier, ""), args)
	case "scheduler-is-deployed":
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		err = scheduler_k3s.TriggerSchedulerIsDeployed(scheduler, appName)
	case "scheduler-uses-host-cron":
		scheduler := flag.Arg(0)
		err = scheduler_k3s.TriggerSchedulerUsesHostCron(scheduler)
	case "scheduler-logs":
		var tail bool
		var quiet bool
		var numLines int64
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		processType := flag.Arg(2)
		tail, err = strconv.ParseBool(flag.Arg(3))
		if err != nil {
			tail = false
		}
		quiet, err = strconv.ParseBool(flag.Arg(4))
		if err != nil {
			quiet = false
		}

		numLines, err = strconv.ParseInt(flag.Arg(5), 10, 64)
		if err != nil {
			numLines = 0
		}

		err = scheduler_k3s.TriggerSchedulerLogs(scheduler, appName, processType, tail, quiet, numLines)
	case "scheduler-proxy-config":
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		proxyType := flag.Arg(2)
		err = scheduler_k3s.TriggerSchedulerProxyConfig(scheduler, appName, proxyType)
	case "scheduler-proxy-logs":
		var tail bool
		var numLines int64
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		proxyType := flag.Arg(2)
		logType := flag.Arg(3)
		tail, err = strconv.ParseBool(flag.Arg(4))
		if err != nil {
			tail = false
		}
		numLines, err = strconv.ParseInt(flag.Arg(5), 10, 64)
		if err != nil {
			numLines = 0
		}
		err = scheduler_k3s.TriggerSchedulerProxyLogs(scheduler, appName, proxyType, logType, tail, numLines)
	case "scheduler-stop":
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		err = scheduler_k3s.TriggerSchedulerStop(scheduler, appName)
	case "scheduler-cron-write":
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		err = scheduler_k3s.TriggerSchedulerCronWrite(scheduler, appName)
	case "scheduler-post-delete":
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		err = scheduler_k3s.TriggerSchedulerPostDelete(scheduler, appName)
	case "scheduler-run":
		var envCount int
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		envCount, err = strconv.Atoi(flag.Arg(2))
		if err != nil {
			envCount = 0
		}
		args := flag.Args()
		if len(args) >= 3 {
			_, args = common.ShiftString(args)
			_, args = common.ShiftString(args)
			_, args = common.ShiftString(args)
		}

		err = scheduler_k3s.TriggerSchedulerRun(scheduler, appName, envCount, args)
	case "scheduler-run-list":
		scheduler := flag.Arg(0)
		appName := flag.Arg(1)
		format := flag.Arg(2)
		err = scheduler_k3s.TriggerSchedulerRunList(scheduler, appName, format)
	case "storage-create":
		entryName := flag.Arg(0)
		err = scheduler_k3s.TriggerStorageCreate(context.Background(), entryName)
	case "storage-destroy":
		entryName := flag.Arg(0)
		err = scheduler_k3s.TriggerStorageDestroy(context.Background(), entryName)
	case "storage-status":
		entryName := flag.Arg(0)
		err = scheduler_k3s.TriggerStorageStatus(context.Background(), entryName)
	case "scheduler-storage-exec":
		positional := flag.Args()
		if len(positional) < 3 {
			err = fmt.Errorf("scheduler-storage-exec requires <scheduler> <entry-name> <image>")
			break
		}
		schedulerName := positional[0]
		entryName := positional[1]
		image := positional[2]
		var cmd []string
		if len(positional) > 3 {
			cmd = positional[3:]
		}
		err = scheduler_k3s.TriggerSchedulerStorageExec(context.Background(), schedulerName, scheduler_k3s.StorageExecInput{
			EntryName:   entryName,
			Image:       image,
			Interactive: *storageExecInteractive,
			Tty:         *storageExecTty,
			AsUser:      *storageExecAsUser,
			Command:     cmd,
		})
	default:
		err = fmt.Errorf("Invalid plugin trigger call: %s", trigger)
	}

	if err != nil {
		common.LogFailWithError(err)
	}
}
