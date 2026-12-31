package backup

import (
	"fmt"
	"strings"
)

// ValidateArguments refuses more positional arguments than a backup command
// takes. An app given with --app before the command name also arrives as the
// first positional argument.
func ValidateArguments(command string, args []string, maxCount int) error {
	if len(args) <= maxCount {
		return nil
	}

	return fmt.Errorf("Unexpected argument for %s: %s. Specify an app after the command name, as in: %s --app %s", command, args[0], command, args[0])
}

// validateServiceSpecs refuses --service values without a type, or without a
// name after the colon. Both would otherwise select more services than the one
// that was meant.
func validateServiceSpecs(serviceSpecs []string) error {
	for _, spec := range serviceSpecs {
		serviceType, serviceName, hasName := strings.Cut(spec, ":")
		if serviceType == "" || (hasName && serviceName == "") {
			return fmt.Errorf("Invalid --service value %q, expected TYPE or TYPE:NAME", spec)
		}
	}

	return nil
}
