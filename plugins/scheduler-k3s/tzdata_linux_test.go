package scheduler_k3s

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

// timeZoneHelperEnv is set when the test binary is re-run as the helper
// process of TestValidateUpgradeTimeZoneWithoutHostTzdata
const timeZoneHelperEnv = "SCHEDULER_K3S_TIME_ZONE_HELPER"

// timeZoneHelperMountFailed is the exit code of the helper process when it
// cannot hide the time zone database
const timeZoneHelperMountFailed = 3

// runTimeZoneHelper hides every time zone database the time package reads
// from the host, then validates a time zone. It runs in its own mount
// namespace.
func runTimeZoneHelper() {
	sources := []string{"/usr/share/zoneinfo", "/usr/share/lib/zoneinfo", "/usr/lib/locale/TZ", "/etc/zoneinfo", filepath.Join(runtime.GOROOT(), "lib", "time")}
	for _, source := range sources {
		if _, err := os.Stat(source); err != nil {
			continue
		}
		if err := syscall.Mount("tmpfs", source, "tmpfs", 0, ""); err != nil {
			fmt.Fprintf(os.Stderr, "unable to hide %s: %v\n", source, err)
			os.Exit(timeZoneHelperMountFailed)
		}
	}

	if _, err := validateUpgradeProperty("upgrade-window-time-zone", "Europe/Paris"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0)
}

func TestValidateUpgradeTimeZoneWithoutHostTzdata(t *testing.T) {
	if os.Getenv(timeZoneHelperEnv) != "" {
		runTimeZoneHelper()
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestValidateUpgradeTimeZoneWithoutHostTzdata$")
	cmd.Env = append(os.Environ(), timeZoneHelperEnv+"=1", "ZONEINFO=")
	cmd.SysProcAttr = &syscall.SysProcAttr{Unshareflags: syscall.CLONE_NEWNS}
	output, err := cmd.CombinedOutput()
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Skipf("unable to start a process in its own mount namespace: %v", err)
	}
	if exitErr != nil && exitErr.ExitCode() == timeZoneHelperMountFailed {
		t.Skipf("unable to hide the host time zone database: %s", output)
	}
	if err != nil {
		t.Errorf("a time zone was rejected without the host time zone database: %v: %s", err, output)
	}
}
