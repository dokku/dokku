package nginxvhosts

import (
	"fmt"

	"github.com/dokku/dokku/plugins/common"
)

// ValidatePropertyValue checks that a value is acceptable for the given nginx property.
// An empty value is always accepted, as it unsets the property.
func ValidatePropertyValue(key string, value string) error {
	if err := common.ValidateNginxPropertyValue(key, value); err != nil {
		return err
	}

	if key == "access-log-path" || key == "error-log-path" {
		return validateLogPath(key, value, getLogRoot())
	}

	return nil
}

// validateLogPath checks that a log path is a special target or a file inside the log directory, after following symlinks
func validateLogPath(key string, value string, logRoot string) error {
	if err := common.ValidateNginxLogPath(key, value, logRoot); err != nil {
		return err
	}

	if value == "" || common.IsNginxSpecialLogTarget(value) {
		return nil
	}

	if !isWithinAny(resolvePath(value), []string{logRoot}, true) {
		return fmt.Errorf("Invalid value for %s: must be off or a file in %s", key, logRoot)
	}

	return nil
}
