package dockeroptions

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dokku/dokku/plugins/common"
)

// TriggerInstall sets up the docker-options property directory and migrates
// any pre-existing DOCKER_OPTIONS_* files into property lists.
func TriggerInstall() error {
	if err := common.PropertySetup("docker-options"); err != nil {
		return fmt.Errorf("Unable to install the docker-options plugin: %v", err)
	}

	if err := migrateLegacyDockerOptionsFiles(); err != nil {
		return fmt.Errorf("Unable to migrate legacy docker-options files: %v", err)
	}

	if err := migrateTraefikLabelBackticks(); err != nil {
		return fmt.Errorf("Unable to repair docker-options label backticks: %v", err)
	}

	if err := migrateNonCanonicalOptions(); err != nil {
		return fmt.Errorf("Unable to rewrite docker-options into canonical form: %v", err)
	}

	warnUnusableOptions()

	return nil
}

// TriggerPostAppCloneSetup copies docker option properties from the source app
// to the cloned app.
func TriggerPostAppCloneSetup(oldAppName string, newAppName string) error {
	return common.PropertyClone("docker-options", oldAppName, newAppName)
}

// TriggerPostAppRenameSetup moves docker option properties from the old app
// name to the new one.
func TriggerPostAppRenameSetup(oldAppName string, newAppName string) error {
	if err := common.PropertyClone("docker-options", oldAppName, newAppName); err != nil {
		return err
	}
	return common.PropertyDestroy("docker-options", oldAppName)
}

// TriggerPostDelete removes the docker option properties for an app and
// cleans up any leftover migrated legacy files.
func TriggerPostDelete(appName string) error {
	if err := common.PropertyDestroy("docker-options", appName); err != nil {
		return err
	}
	return nil
}

// TriggerDockerArgs implements the legacy docker-args-{build,deploy,run}
// triggers. It echoes stdin verbatim, then appends the default-scope options
// for the given phase. The image source type is only known, and only used to
// filter options, in the build phase.
func TriggerDockerArgs(phase, appName, imageSourceType string) error {
	stdin, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}

	if _, err := os.Stdout.Write(stdin); err != nil {
		return err
	}

	options, err := GetDockerOptionsForProcessPhase(appName, DefaultProcessType, phase)
	if err != nil {
		return err
	}

	if err := ValidateStoredOptions(appName, DefaultProcessType, phase, options); err != nil {
		return err
	}

	return emitFilteredOptions(appName, DefaultProcessType, phase, imageSourceType, options)
}

// TriggerDockerArgsProcessDeploy implements docker-args-process-deploy. It
// echoes stdin verbatim, then appends the deploy-phase options for the
// process-specific scope. Default-scope options are emitted by
// TriggerDockerArgs (docker-args-deploy), which the scheduler invokes alongside
// the per-process trigger.
func TriggerDockerArgsProcessDeploy(appName, processType string) error {
	stdin, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}

	if _, err := os.Stdout.Write(stdin); err != nil {
		return err
	}

	if processType == "" || processType == DefaultProcessType {
		return nil
	}

	options, err := GetDockerOptionsForProcessPhase(appName, processType, "deploy")
	if err != nil {
		return err
	}

	if err := ValidateStoredOptions(appName, processType, "deploy", options); err != nil {
		return err
	}

	return emitFilteredOptions(appName, processType, "deploy", "", options)
}

// emitFilteredOptions writes filtered docker options to stdout, prefixed with
// a single space so concatenation with prior output stays well-formed. Options
// a builder does not support are only dropped in the build phase, as the
// containers created in other phases support every docker option.
func emitFilteredOptions(appName, processType, phase, imageSourceType string, options []string) error {
	for _, option := range options {
		option = strings.TrimSpace(option)
		if option == "" || strings.HasPrefix(option, "#") {
			continue
		}

		if err := validateOptionLabels(option); err != nil {
			return fmt.Errorf("%w. %s", err, removalInstructions(appName, processType, phase, []string{option}))
		}

		if isStoredOption(option, "--restart") {
			if phase == "deploy" {
				fmt.Printf(" %s", option)
			}
			continue
		}

		if phase == "build" && isUnsupportedBuildOption(imageSourceType, option) {
			continue
		}

		fmt.Printf(" %s", option)
	}

	return nil
}

// isUnsupportedBuildOption reports whether the builder for an image source type
// does not support an option in the build phase
func isUnsupportedBuildOption(imageSourceType string, option string) bool {
	switch imageSourceType {
	case "dockerfile", "nixpacks", "railpack":
		return isStoredOption(option, "--link", "-v", "--volume")
	case "herokuish":
		return isStoredOption(option, "--file", "--build-arg")
	}

	return false
}

// isStoredOption reports whether a stored option sets one of the named options
func isStoredOption(option string, names ...string) bool {
	name, _, _ := ParseStoredOption(option, names)
	return name != ""
}
