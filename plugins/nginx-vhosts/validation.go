package nginxvhosts

import (
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	nginxTimeRegex       = regexp.MustCompile(`^[0-9]+(ms|s|m|h|d|w|M|y)?$`)
	nginxSizeRegex       = regexp.MustCompile(`^[0-9]+[kKmMgG]?$`)
	nginxBuffersRegex    = regexp.MustCompile(`^[0-9]+ [0-9]+[kKmMgG]?$`)
	nginxIntegerRegex    = regexp.MustCompile(`^[0-9]+$`)
	nginxLogPathRegex    = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)
	nginxLogFormatRegex  = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	nginxUnsafeCharacter = regexp.MustCompile("[;{}'\"`\\\\\\r\\n]")
)

// ValidatePropertyValue checks that a value is acceptable for the given nginx property.
// An empty value is always accepted, as it unsets the property.
func ValidatePropertyValue(key string, value string) error {
	if value == "" {
		return nil
	}

	switch key {
	case "client-body-timeout", "client-header-timeout", "dns-resolver-timeout", "keepalive-timeout", "lingering-timeout", "proxy-connect-timeout", "proxy-read-timeout", "proxy-send-timeout", "send-timeout":
		return matchPropertyValue(key, value, nginxTimeRegex, "a time value such as 60s")
	case "client-max-body-size", "proxy-buffer-size", "proxy-busy-buffers-size":
		return matchPropertyValue(key, value, nginxSizeRegex, "a size value such as 8k")
	case "proxy-buffers":
		return matchPropertyValue(key, value, nginxBuffersRegex, "a number and size such as 8 8k")
	case "hsts-max-age", "proxy-keepalive":
		return matchPropertyValue(key, value, nginxIntegerRegex, "an integer")
	case "access-log-path", "error-log-path":
		if value == "off" {
			return nil
		}
		return matchPropertyValue(key, value, nginxLogPathRegex, "off or an absolute path")
	case "access-log-format":
		return matchPropertyValue(key, value, nginxLogFormatRegex, "the name of a log format")
	case "proxy-buffering", "underscore-in-headers", "x-forwarded-ssl":
		return oneOfPropertyValue(key, value, []string{"on", "off"})
	case "disable-custom-config", "hsts", "hsts-include-subdomains", "hsts-preload", "http2", "http3":
		return oneOfPropertyValue(key, value, []string{"true", "false"})
	case "proxy-http-version":
		return oneOfPropertyValue(key, value, []string{"1.0", "1.1", "2"})
	case "bind-address-ipv4":
		if ip := net.ParseIP(value); ip == nil || ip.To4() == nil {
			return fmt.Errorf("Invalid value for %s: must be an IPv4 address", key)
		}
		return nil
	case "bind-address-ipv6":
		if ip := net.ParseIP(strings.TrimSuffix(strings.TrimPrefix(value, "["), "]")); ip == nil || ip.To4() != nil {
			return fmt.Errorf("Invalid value for %s: must be an IPv6 address", key)
		}
		return nil
	case "nginx-conf-sigil-path":
		if filepath.IsAbs(value) || hasParentSegment(value) || nginxUnsafeCharacter.MatchString(value) {
			return fmt.Errorf("Invalid value for %s: must be a relative path within the app", key)
		}
		return nil
	case "nginx-service-command":
		if !filepath.IsAbs(value) || nginxUnsafeCharacter.MatchString(value) {
			return fmt.Errorf("Invalid value for %s: must be an absolute path", key)
		}
		return nil
	}

	if nginxUnsafeCharacter.MatchString(value) {
		return fmt.Errorf("Invalid value for %s: must not contain semicolons, braces, quotes, backslashes or newlines", key)
	}

	return nil
}

func matchPropertyValue(key string, value string, pattern *regexp.Regexp, description string) error {
	if pattern.MatchString(value) {
		return nil
	}

	return fmt.Errorf("Invalid value for %s: must be %s", key, description)
}

func oneOfPropertyValue(key string, value string, allowed []string) error {
	for _, candidate := range allowed {
		if value == candidate {
			return nil
		}
	}

	return fmt.Errorf("Invalid value for %s: must be one of %s", key, strings.Join(allowed, ", "))
}

func hasParentSegment(value string) bool {
	for _, segment := range strings.Split(filepath.ToSlash(value), "/") {
		if segment == ".." {
			return true
		}
	}

	return false
}
