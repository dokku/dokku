package cron

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/dokku/dokku/plugins/common"
	"golang.org/x/sync/errgroup"
)

const (
	// globalCronConcurrency is how many apps a global cron setting is applied to at once
	globalCronConcurrency = 4

	// cronWriteStopDelay is how long a scheduler-cron-write trigger may take to
	// end once it is asked to
	cronWriteStopDelay = 5 * time.Second
)

// globalCronAppTimeout is how long updating the cron tasks of one app may take
// when a global cron setting is applied. It is a variable so that tests can
// shorten it.
var globalCronAppTimeout = 2 * time.Minute

// The lookups and the trigger a global cron setting is applied with. They are
// variables so that tests can run without plugn.
var (
	globalCronApps       = common.UnfilteredDokkuApps
	globalCronSchedulers = appSchedulers
	globalCronUsesHost   = usesHostCron
	globalCronTasks      = fetchAppCronTasks
	globalCronWrite      = func() error { return triggerCronWrite() }
	globalCronWriteApp   = triggerAppCronWrite
)

// fetchAppCronTasks returns the cron tasks of an app
func fetchAppCronTasks(appName string) ([]CronTask, error) {
	return FetchCronTasks(FetchCronTasksInput{AppName: appName})
}

// triggerCronWrite calls the scheduler-cron-write trigger with the given arguments
func triggerCronWrite(args ...string) error {
	_, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger:     "scheduler-cron-write",
		Args:        args,
		StreamStdio: true,
	})
	return err
}

// triggerAppCronWrite calls the scheduler-cron-write trigger for an app, and
// ends it when the context does
func triggerAppCronWrite(ctx context.Context, scheduler string, appName string) error {
	return runProcessGroup(ctx, cronWriteStopDelay, "plugn", "trigger", "scheduler-cron-write", scheduler, appName)
}

// runProcessGroup runs a command in its own process group, streaming its output,
// and ends the whole group when the context does, as ending only the command
// leaves the processes it started running. The group is asked to end first, and
// is killed when it is still running after stopDelay.
func runProcessGroup(ctx context.Context, stopDelay time.Duration, name string, args ...string) error {
	stderr := &bytes.Buffer{}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = io.MultiWriter(os.Stderr, stderr)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
	}
	cmd.WaitDelay = stopDelay

	err := cmd.Run()
	if ctx.Err() != nil {
		if cmd.Process != nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		return ctx.Err()
	}
	if message := strings.TrimSpace(stderr.String()); err != nil && message != "" {
		return errors.New(message)
	}
	return err
}

// updateAppCronTasks calls the scheduler-cron-write trigger for an app, within
// the time an app may take
func updateAppCronTasks(ctx context.Context, scheduler string, appName string) error {
	ctx, cancel := context.WithTimeout(ctx, globalCronAppTimeout)
	defer cancel()

	err := globalCronWriteApp(ctx, scheduler, appName)
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("The update did not finish within %s", globalCronAppTimeout)
	}
	return err
}

// writeGlobalCron applies a changed global cron property. The host crontab is
// always rewritten, whichever scheduler is the global one. The maintenance
// property also applies to every app whose scheduler manages its own cron
// tasks. A failure does not stop the rest, and is returned at the end.
func writeGlobalCron(property string) error {
	crontabErr := globalCronWrite()
	if crontabErr != nil {
		common.LogWarn(fmt.Sprintf("Unable to update the host crontab: %s", crontabErr.Error()))
	}

	failed := []string{}
	if property == "maintenance" {
		var err error
		failed, err = writeAppCronTasks()
		if err != nil {
			return errors.Join(fmt.Errorf("The setting was saved, but the apps to update could not be listed, run the command again: %w", err), crontabErr)
		}
	}

	if len(failed) > 0 {
		target := "the cron tasks of these apps"
		if crontabErr != nil {
			target = "the host crontab and " + target
		}
		return fmt.Errorf("The setting was saved, but %s could not be updated: %s. Run the command again or deploy them", target, strings.Join(failed, ", "))
	}

	if crontabErr != nil {
		return errors.New("The setting was saved, but the host crontab could not be updated. Run the command again")
	}

	return nil
}

// writeAppCronTasks updates the cron tasks of every app whose scheduler manages
// its own, and returns the apps that could not be updated. The tasks of an app
// that uses the host crontab are only read, as writing the crontab leaves out
// the ones it can't read, with a warning.
func writeAppCronTasks() ([]string, error) {
	apps, err := globalCronApps()
	if err != nil && !errors.Is(err, common.NoAppsExist) {
		return nil, err
	}

	schedulers := globalCronSchedulers(apps)
	hostCron := map[string]bool{}
	for _, scheduler := range schedulers {
		if _, ok := hostCron[scheduler]; !ok {
			hostCron[scheduler] = globalCronUsesHost(scheduler)
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTERM)
	defer stop()

	errs := make([]error, len(apps))
	g := new(errgroup.Group)
	g.SetLimit(globalCronConcurrency)
	for i, appName := range apps {
		g.Go(func() error {
			tasks, err := globalCronTasks(appName)
			if err == nil && len(tasks) > 0 && !hostCron[schedulers[i]] {
				err = updateAppCronTasks(ctx, schedulers[i], appName)
			}
			errs[i] = err
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}

	failed := []string{}
	for i, err := range errs {
		if err != nil {
			if !hostCron[schedulers[i]] {
				common.LogWarn(fmt.Sprintf("Unable to update the cron tasks of %s: %s", apps[i], err.Error()))
			}
			failed = append(failed, apps[i])
		}
	}

	return failed, nil
}
