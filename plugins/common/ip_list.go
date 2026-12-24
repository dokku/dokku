package common

import (
	"fmt"
	"net"
	"strings"
)

// ValidateIPList returns an error unless value is a comma-separated list of IPv4
// or IPv6 addresses with no whitespace and no empty entries. IPv6 addresses may
// be wrapped in square brackets.
func ValidateIPList(value string) error {
	if value == "" {
		return fmt.Errorf("Invalid value: must be an IP address or a comma-separated list of IP addresses")
	}

	for _, address := range strings.Split(value, ",") {
		unwrapped := address
		if strings.HasPrefix(address, "[") && strings.HasSuffix(address, "]") {
			unwrapped = strings.TrimSuffix(strings.TrimPrefix(address, "["), "]")
			if ip := net.ParseIP(unwrapped); ip == nil || ip.To4() != nil {
				return fmt.Errorf("Invalid value %q: square brackets are only allowed around IPv6 addresses", address)
			}
		}

		if net.ParseIP(unwrapped) == nil {
			return fmt.Errorf("Invalid value %q: must be an IP address or a comma-separated list of IP addresses", address)
		}
	}

	return nil
}
