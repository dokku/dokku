package cron

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/dokku/dokku/plugins/common"
)

// globalCronTest describes the apps a global cron setting is applied to
type globalCronTest struct {
	// schedulers maps each app to its scheduler
	schedulers map[string]string

	// withoutTasks are the apps without cron tasks
	withoutTasks []string

	// unreadable are the apps whose tasks cannot be read
	unreadable []string

	// failing are the trigger calls that fail
	failing []string

	// hanging are the trigger calls that only end with their context
	hanging []string

	// listErr is the error listing the apps returns
	listErr error
}

// run applies a global property and returns the sorted trigger calls
func (g globalCronTest) run(t *testing.T, property string) ([]string, error) {
	t.Helper()
	originalApps, originalSchedulers, originalUsesHost, originalTasks, originalWrite, originalWriteApp, originalTimeout := globalCronApps, globalCronSchedulers, globalCronUsesHost, globalCronTasks, globalCronWrite, globalCronWriteApp, globalCronAppTimeout
	t.Cleanup(func() {
		globalCronApps, globalCronSchedulers, globalCronUsesHost, globalCronTasks, globalCronWrite, globalCronWriteApp, globalCronAppTimeout = originalApps, originalSchedulers, originalUsesHost, originalTasks, originalWrite, originalWriteApp, originalTimeout
	})

	globalCronApps = func() ([]string, error) {
		apps := []string{}
		for appName := range g.schedulers {
			apps = append(apps, appName)
		}
		slices.Sort(apps)
		return apps, g.listErr
	}
	globalCronSchedulers = func(apps []string) []string {
		schedulers := []string{}
		for _, appName := range apps {
			schedulers = append(schedulers, g.schedulers[appName])
		}
		return schedulers
	}
	globalCronUsesHost = func(scheduler string) bool { return scheduler == "docker-local" }
	globalCronTasks = func(appName string) ([]CronTask, error) {
		if slices.Contains(g.unreadable, appName) {
			return nil, errors.New("unreadable app.json")
		}
		if slices.Contains(g.withoutTasks, appName) {
			return []CronTask{}, nil
		}
		return []CronTask{{ID: "task"}}, nil
	}

	var mu sync.Mutex
	calls := []string{}
	record := func(call string) error {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, call)
		if slices.Contains(g.failing, call) {
			return errors.New("trigger failed")
		}
		return nil
	}

	globalCronWrite = func() error { return record("") }
	globalCronWriteApp = func(ctx context.Context, scheduler string, appName string) error {
		call := scheduler + " " + appName
		if slices.Contains(g.hanging, call) {
			_ = record(call)
			if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > time.Second {
				t.Errorf("%s has no time limit", call)
				return errors.New("no time limit")
			}
			<-ctx.Done()
			return ctx.Err()
		}
		return record(call)
	}
	if len(g.hanging) > 0 {
		globalCronAppTimeout = 20 * time.Millisecond
	}

	err := writeGlobalCron(property)
	slices.Sort(calls)
	return calls, err
}

func TestGlobalCronSettings(t *testing.T) {
	mixed := map[string]string{"a": "docker-local", "b": "k3s", "c": "k3s"}
	k3s := map[string]string{"b": "k3s", "d": "k3s", "e": "k3s"}

	testCases := []struct {
		name     string
		test     globalCronTest
		property string
		calls    []string
		err      string
	}{
		{name: "maintenance reaches every app", test: globalCronTest{schedulers: mixed, withoutTasks: []string{"c"}}, property: "maintenance", calls: []string{"", "k3s b"}},
		{name: "mail settings only change the crontab", test: globalCronTest{schedulers: mixed}, property: "mailto", calls: []string{""}},
		{name: "failed apps are named", test: globalCronTest{schedulers: k3s, unreadable: []string{"d"}, failing: []string{"k3s b"}}, property: "maintenance", calls: []string{"", "k3s b", "k3s e"}, err: "The setting was saved, but the cron tasks of these apps could not be updated: b, d. Run the command again or deploy them"},
		{name: "unreadable apps on the host crontab are named", test: globalCronTest{schedulers: map[string]string{"a": "docker-local", "b": "k3s", "c": "docker-local"}, unreadable: []string{"a"}}, property: "maintenance", calls: []string{"", "k3s b"}, err: "The setting was saved, but the cron tasks of these apps could not be updated: a. Run the command again or deploy them"},
		{name: "a failed crontab does not stop the apps", test: globalCronTest{schedulers: map[string]string{"b": "k3s"}, failing: []string{""}}, property: "maintenance", calls: []string{"", "k3s b"}, err: "The setting was saved, but the host crontab could not be updated. Run the command again"},
		{name: "a failed crontab and app", test: globalCronTest{schedulers: map[string]string{"b": "k3s"}, failing: []string{"", "k3s b"}}, property: "maintenance", calls: []string{"", "k3s b"}, err: "The setting was saved, but the host crontab and the cron tasks of these apps could not be updated: b. Run the command again or deploy them"},
		{name: "apps that take too long are named", test: globalCronTest{schedulers: map[string]string{"a": "k3s", "b": "k3s", "c": "k3s", "d": "k3s", "e": "k3s"}, hanging: []string{"k3s a", "k3s b", "k3s c", "k3s d"}}, property: "maintenance", calls: []string{"", "k3s a", "k3s b", "k3s c", "k3s d", "k3s e"}, err: "The setting was saved, but the cron tasks of these apps could not be updated: a, b, c, d. Run the command again or deploy them"},
		{name: "no apps", test: globalCronTest{listErr: common.NoAppsExist}, property: "maintenance", calls: []string{""}},
		{name: "apps cannot be listed", test: globalCronTest{listErr: errors.New("unreadable directory")}, property: "maintenance", calls: []string{""}, err: "The setting was saved, but the apps to update could not be listed, run the command again: unreadable directory"},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			calls, err := testCase.test.run(t, testCase.property)
			if !slices.Equal(calls, testCase.calls) {
				t.Errorf("calls = %q, want %q", calls, testCase.calls)
			}

			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != testCase.err {
				t.Errorf("error = %q, want %q", got, testCase.err)
			}
		})
	}
}

func TestRunProcessGroup(t *testing.T) {
	if err := runProcessGroup(context.Background(), time.Second, "true"); err != nil {
		t.Errorf("error = %v", err)
	}
	if err := runProcessGroup(context.Background(), time.Second, "sh", "-c", "echo refused >&2; exit 3"); err == nil || err.Error() != "refused" {
		t.Errorf("error = %v, want the stderr of the command", err)
	}
	if err := runProcessGroup(context.Background(), time.Second, "sh", "-c", "exit 3"); err == nil {
		t.Error("a failed command without output is accepted")
	}

	for name, trap := range map[string]string{"ends when asked": `trap 'echo ended >"$0.ended"; exit' TERM;`, "ignores the request": "trap '' TERM;"} {
		t.Run(name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			graceful := name == "ends when asked"
			stopDelay := 200 * time.Millisecond
			if graceful {
				stopDelay = 5 * time.Second
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			go func() {
				for ctx.Err() == nil {
					if data, err := os.ReadFile(pidFile); err == nil && strings.HasSuffix(string(data), "\n") {
						cancel()
					}
					time.Sleep(time.Millisecond)
				}
			}()

			start := time.Now()
			err := runProcessGroup(ctx, stopDelay, "sh", "-c", `sh -c "$1" "$0"; true`, pidFile, trap+` echo $$ >"$0"; while :; do sleep 0.1; done`)
			if !errors.Is(err, context.Canceled) || time.Since(start) > 10*time.Second {
				t.Fatalf("error = %v after %s", err, time.Since(start))
			}

			if _, err := os.Stat(pidFile + ".ended"); graceful != (err == nil) {
				t.Errorf("ended on request = %t, want %t", err == nil, graceful)
			}

			data, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatal(err)
			}
			pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
			if err != nil {
				t.Fatal(err)
			}
			for range 500 {
				if syscall.Kill(pid, 0) != nil {
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
			t.Errorf("process %d is still running", pid)
		})
	}
}
