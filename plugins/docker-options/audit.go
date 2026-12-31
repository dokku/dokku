package dockeroptions

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/dokku/dokku/plugins/common"
)

// appSchedulerFor resolves the scheduler an app deploys with. It is a variable
// so tests can exercise other schedulers without a plugn install.
var appSchedulerFor = common.GetAppScheduler

// optionNameRegexp matches the name at the start of a stored option: a long
// name that ends at its value, or a single-letter name
var optionNameRegexp = regexp.MustCompile(`^(--[a-z][a-z0-9-]*)(?:[=\s]|$)|^(-[A-Za-z])`)

// warnUnusableOptions warns about every stored docker option that commands
// refuse to use, with the commands to repair them. It only reads, and a failure
// to do so is a warning, so it never fails the install. It has no marker, as it
// is quiet once the options are repaired.
func warnUnusableOptions() {
	apps, err := common.DokkuApps()
	if err != nil {
		if !errors.Is(err, common.NoAppsExist) {
			common.LogWarn(fmt.Sprintf("Unable to check the stored docker options: %s", err.Error()))
		}
		return
	}

	sort.Strings(apps)
	for _, appName := range apps {
		if err := warnUnusableAppOptions(appName); err != nil {
			common.LogWarn(fmt.Sprintf("Unable to check the stored docker options of %s: %s", appName, err.Error()))
		}
	}
}

// warnUnusableAppOptions warns about the stored docker options of one app
func warnUnusableAppOptions(appName string) error {
	properties, err := common.PropertyGetAll("docker-options", appName)
	if err != nil {
		return err
	}

	keys := make([]string, 0, len(properties))
	for key := range properties {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		processType, phase, ok := splitPropertyKey(key)
		if !ok || !isUsableScope(processType) {
			continue
		}

		options, err := GetDockerOptionsForProcessPhase(appName, processType, phase)
		if err != nil {
			common.LogWarn(fmt.Sprintf("Unable to check the %s docker options of %s%s: %s", phase, appName, processDescription(processType), err.Error()))
			continue
		}

		warnUnreadableOptions(appName, processType, phase, options)
		warnReservedLabels(appName, processType, phase, options)
	}

	return nil
}

// isUsableScope reports whether commands can use the options of a process type.
// Older releases accepted process types that no Procfile can declare. Their
// options are never used, and the repair commands refuse such a process type.
func isUsableScope(processType string) bool {
	return processType == DefaultProcessType || common.ValidateProcessType(processType) == nil
}

// warnUnreadableOptions warns about each option of a process type and phase
// that cannot be parsed, naming the option without its value
func warnUnreadableOptions(appName string, processType string, phase string, options []string) {
	unreadable := unreadableOptions(options)
	if len(unreadable) == 0 {
		return
	}

	for _, option := range unreadable {
		common.LogWarn(fmt.Sprintf("Unable to parse a %s docker option of %s%s: %s", phase, appName, processDescription(processType), displayOptionName(option)))
	}
	common.LogWarn(fmt.Sprintf("Commands using these options will fail. %s", repairInstructions(appName, processType, phase)))
}

// warnReservedLabels warns about each option of a process type and phase that
// sets a label reserved for dokku. Options of the deploy and run phases are only
// checked for the docker-local scheduler, as other schedulers do not read labels
// from them.
func warnReservedLabels(appName string, processType string, phase string, options []string) {
	keys := []string{}
	labeled := []string{}
	for _, option := range options {
		if strings.HasPrefix(option, "#") {
			continue
		}
		if key, err := reservedLabelKey(option); err == nil && key != "" {
			keys = append(keys, key)
			labeled = append(labeled, option)
		}
	}

	if len(keys) == 0 || (phase != "build" && appSchedulerFor(appName) != "docker-local") {
		return
	}

	for _, key := range keys {
		common.LogWarn(fmt.Sprintf("A %s docker option of %s%s sets the reserved label %q", phase, appName, processDescription(processType), key))
	}
	common.LogWarn(fmt.Sprintf("Commands using these options will fail. %s", removalInstructions(appName, processType, phase, labeled)))
}

// displayOptionName returns the name of a stored option that cannot be parsed.
// The value may be a secret, so it is never part of the result.
func displayOptionName(option string) string {
	if strings.HasPrefix(option, "'") || strings.HasPrefix(option, `"`) {
		option = option[1:]
	}

	match := optionNameRegexp.FindStringSubmatch(option)
	if match == nil {
		return "not an option"
	}

	return match[1] + match[2]
}
