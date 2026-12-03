package common

import (
	"fmt"
	"regexp"
)

// processTypePattern matches the process types supported by the Procfile format
var processTypePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,63}$`)

// ValidateProcessType returns an error when a process type could not be declared in a Procfile
func ValidateProcessType(processType string) error {
	if processTypePattern.MatchString(processType) {
		return nil
	}

	return fmt.Errorf("Invalid process type %q: must be at most 63 characters and contain only letters, numbers, dashes, and underscores", processType)
}
