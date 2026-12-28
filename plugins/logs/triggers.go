package logs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/dokku/dokku/plugins/common"
	dockeroptions "github.com/dokku/dokku/plugins/docker-options"
)

// TriggerDockerArgsProcessDeploy outputs the logs plugin docker options for a
// process of an app
func TriggerDockerArgsProcessDeploy(appName string, processType string) error {
	stdin, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}

	allowedDrivers := map[string]bool{
		"local":     true,
		"json-file": true,
	}

	logDriver, err := configuredLogDriver(appName, processType)
	if err != nil {
		return err
	}

	if logDriver == "" {
		result, _ := common.CallExecCommand(common.ExecCommandInput{
			Command: common.DockerBin(),
			Args:    []string{"system", "info", "--format", "{{ .LoggingDriver }}"},
		})
		logDriver = result.StdoutContents()
	}

	if allowedDrivers[logDriver] {
		maxSize := common.PropertyGet("logs", appName, "max-size")
		if maxSize == "" {
			maxSize = common.PropertyGetDefault("logs", "--global", "max-size", MaxSize)
		}

		if maxSize != "unlimited" {
			fmt.Printf(" --log-opt=max-size=%s ", maxSize)
		}
	}

	fmt.Print(string(stdin))
	return nil
}

// configuredLogDriver returns the log driver set through docker options for a
// process. A driver scoped to the process is used over an app-wide one, and the
// last one is used when a scope has several, as docker does. The driver is empty
// when neither is set.
func configuredLogDriver(appName string, processType string) (string, error) {
	scopes := []string{dockeroptions.DefaultProcessType}
	if processType != "" && processType != dockeroptions.DefaultProcessType {
		scopes = []string{processType, dockeroptions.DefaultProcessType}
	}

	for _, scope := range scopes {
		options, err := dockeroptions.GetSpecifiedDockerOptionsForProcessPhase(appName, scope, "deploy", []string{"--log-driver"})
		if err != nil {
			return "", err
		}

		if drivers := options["--log-driver"]; len(drivers) > 0 {
			return drivers[len(drivers)-1], nil
		}
	}

	return "", nil
}

// TriggerInstall initializes log configuration
func TriggerInstall() error {
	if err := common.PropertySetup("logs"); err != nil {
		return fmt.Errorf("Unable to install the logs plugin: %s", err.Error())
	}

	if err := common.SetupAppData("logs"); err != nil {
		return err
	}

	migrateLegacySinkValues()

	if common.FileExists(filepath.Join(common.GetDataDirectory("logs"), "vector.json")) {
		regenerateVectorConfig()
	}

	logDirectory := filepath.Join(common.MustGetEnv("DOKKU_LOGS_DIR"), "apps")
	if err := os.MkdirAll(logDirectory, 0755); err != nil {
		return err
	}

	return common.SetPermissions(common.SetPermissionInput{
		Filename: logDirectory,
		Mode:     os.FileMode(0755),
	})
}

// TriggerLogsGetProperty writes the logs key to stdout for a given app container
func TriggerLogsGetProperty(appName string, key string) error {
	if key != "max-size" {
		return errors.New("Invalid logs property specified")
	}

	value := common.PropertyGet("logs", appName, "max-size")
	if value == "" {
		value = common.PropertyGetDefault("logs", "--global", "max-size", MaxSize)
	}

	fmt.Println(value)
	return nil
}

// TriggerPostAppCloneSetup creates new logs files and regenerates the vector
// config so that the clone gets a source of its own for the sink it inherited
func TriggerPostAppCloneSetup(oldAppName string, newAppName string) error {
	err := common.PropertyClone("logs", oldAppName, newAppName)
	if err != nil {
		return err
	}

	if err := common.CloneAppData("logs", oldAppName, newAppName); err != nil {
		return err
	}

	regenerateVectorConfig()
	return nil
}

// TriggerPostAppRename removes the old app data
func TriggerPostAppRename(oldAppName string, newAppName string) error {
	return common.MigrateAppDataDirectory("logs", oldAppName, newAppName)
}

// TriggerPostAppRenameSetup renames logs files, rewrites file sink paths that
// point at the old app's log directory, and regenerates the vector config.
// Both app roots exist at this point, but the old app no longer has any logs
// properties, so it drops out of the generated config.
func TriggerPostAppRenameSetup(oldAppName string, newAppName string) error {
	if err := common.PropertyClone("logs", oldAppName, newAppName); err != nil {
		return err
	}

	if err := renameFileSinkPaths(oldAppName, newAppName); err != nil {
		return err
	}

	if err := common.PropertyDestroy("logs", oldAppName); err != nil {
		return err
	}

	if err := common.CloneAppData("logs", oldAppName, newAppName); err != nil {
		return err
	}

	regenerateVectorConfig()
	return nil
}

// TriggerPostCreate ensures apps have the correct data directory structure
func TriggerPostCreate(appName string) error {
	return common.CreateAppDataDirectory("logs", appName)
}

// TriggerPostDelete destroys the logs property for a given app container and
// regenerates the vector config. The regeneration runs after the properties are
// destroyed so that the app drops out of the config even though its app root is
// only removed later in the destroy flow.
func TriggerPostDelete(appName string) error {
	dataErr := common.RemoveAppDataDirectory("logs", appName)
	propertyErr := common.PropertyDestroy("logs", appName)

	regenerateVectorConfig()

	if dataErr != nil {
		return dataErr
	}

	return propertyErr
}
