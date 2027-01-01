package common

import (
	"fmt"
	"path/filepath"
	"strings"
)

// NginxSpecialLogTargets are log targets that do not refer to a file in the nginx log directory
var NginxSpecialLogTargets = []string{"off", "/dev/null", "/dev/stdout", "/dev/stderr"}

// IsNginxSpecialLogTarget returns whether a log path value is a target that is not a file in the nginx log directory
func IsNginxSpecialLogTarget(value string) bool {
	for _, target := range NginxSpecialLogTargets {
		if value == target {
			return true
		}
	}

	return false
}

// ValidateNginxLogPath checks that a log path property value is a special target or a file inside the log directory
func ValidateNginxLogPath(key string, value string, logRoot string) error {
	if value == "" || IsNginxSpecialLogTarget(value) {
		return nil
	}

	if err := ValidateNginxPropertyValue(key, value); err != nil {
		return err
	}

	root := filepath.Clean(logRoot)
	if nginxHasParentSegment(value) || filepath.Clean(value) != value || !strings.HasPrefix(value, root+"/") {
		return fmt.Errorf("Invalid value for %s: must be off or a file in %s", key, root)
	}

	return nil
}
