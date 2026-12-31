package cron

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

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

// maxMailValueLength is the longest mailfrom or mailto value that is accepted.
// It leaves room for the rest of the crontab line and of the mail command that
// cron runs, both of which cron cuts off at about 1000 characters.
const maxMailValueLength = 900

// mailValuePattern matches the MAILTO and MAILFROM values that cron uses. Newer
// versions of crontab refuse a whole crontab that sets another value.
// Like cron, it allows spaces around the value and one pair of quotes, which may
// be empty to turn mail off.
var mailValuePattern = regexp.MustCompile(`^ *([A-Za-z0-9][A-Za-z0-9@!:%.,_+=/-]*|"([A-Za-z0-9][A-Za-z0-9@!:%.,_+=/-]*)?"|'([A-Za-z0-9][A-Za-z0-9@!:%.,_+=/-]*)?') *$`)

// validateMailValue ensures a mailfrom or mailto value fits on its line of the
// crontab and is one that cron accepts. It is not limited to a single email
// address, as cron also accepts local users and comma-separated lists.
func validateMailValue(key string, value string) error {
	if common.ContainsControlCharacter(value) {
		return fmt.Errorf("Invalid %s value, must be a single line without tabs or other control characters", key)
	}

	if len(value) > maxMailValueLength {
		return fmt.Errorf("Invalid %s value, must be at most %d characters", key, maxMailValueLength)
	}

	if value != "" && !mailValuePattern.MatchString(value) {
		return fmt.Errorf("Invalid %s value, must start with a letter or digit and contain only letters, digits and @!:%%-.,_+=/", key)
	}

	return nil
}

// crontabMailValue returns the global mailfrom or mailto value to write to the
// crontab, without any line endings after it. A stored value that is not valid is
// left out with a warning, so that the cron tasks are still written.
func crontabMailValue(key string) string {
	value := common.PropertyGetDefault("cron", "--global", key, DefaultProperties[key])
	value = strings.TrimRight(value, "\r\n")
	if err := validateMailValue(key, value); err != nil {
		common.LogWarn(fmt.Sprintf("Leaving %s out of the crontab: %s. Change it with 'dokku cron:set --global %s <value>'", key, err.Error(), key))
		return DefaultProperties[key]
	}

	return value
}

// withValidMailto returns the tasks as they are written to the crontab, where a
// task's own mailto that is not valid is left out, so that the task itself and
// the rest of the crontab are still written. A warning is returned for each value
// left out. It names the task by its id, so it is meant for commands that list
// the tasks.
func withValidMailto(tasks []CronTask) ([]CronTask, []string) {
	valid := make([]CronTask, 0, len(tasks))
	warnings := []string{}
	for _, task := range tasks {
		if err := validateMailValue("mailto", task.Mailto); err != nil {
			warnings = append(warnings, fmt.Sprintf("Leaving the mailto of cron task %s out of the crontab: %s", task.ID, err.Error()))
			task.Mailto = ""
		}
		valid = append(valid, task)
	}

	return valid, warnings
}
