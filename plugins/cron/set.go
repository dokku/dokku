package cron

import (
	"errors"
	"fmt"

	"github.com/dokku/dokku/plugins/common"
)

func validateSetValue(appName string, key string, value string) error {
	if key != "mailfrom" && key != "mailto" {
		return nil
	}

	if appName != "--global" {
		return errors.New("Property cannot be specified on a per-app basis")
	}

	return validateMailValue(key, value)
}

// validateMailValue ensures a mailfrom or mailto value fits on its line of the
// crontab. It is not limited to a single email address, as cron also accepts
// local users and comma-separated lists.
func validateMailValue(key string, value string) error {
	if common.ContainsControlCharacter(value) {
		return fmt.Errorf("Invalid %s value, must be a single line without tabs or other control characters", key)
	}

	return nil
}

// crontabMailValue returns the global mailfrom or mailto value to write to the
// crontab. A stored value that is not valid is left out with a warning, so that
// the cron tasks are still written.
func crontabMailValue(key string) string {
	value := common.PropertyGetDefault("cron", "--global", key, DefaultProperties[key])
	if err := validateMailValue(key, value); err != nil {
		common.LogWarn(fmt.Sprintf("Leaving %s out of the crontab: %s. Change it with 'dokku cron:set --global %s <value>'", key, err.Error(), key))
		return DefaultProperties[key]
	}

	return value
}
