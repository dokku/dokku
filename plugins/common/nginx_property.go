package common

import (
	"fmt"
	"net"
	"path/filepath"
	"regexp"
	"strings"
)

// nginxMaxPropertyLength is the longest free-form property value, well below the 2048 bytes nginx reads as one token
const nginxMaxPropertyLength = 1024

// nginxStrictStoredProperties are the properties whose stored values are checked against their full format when a config is built,
// since they are new in 0.39.0, name files, commands or resolvers, or set listen addresses that every app shares
var nginxStrictStoredProperties = map[string]bool{
	"access-log-path":       true,
	"allow-loopback":        true,
	"allow-unmapped-ports":  true,
	"bind-address-ipv4":     true,
	"bind-address-ipv6":     true,
	"dns-resolver":          true,
	"dns-resolver-timeout":  true,
	"dns-zone":              true,
	"error-log-path":        true,
	"nginx-conf-sigil-path": true,
	"nginx-service-command": true,
	"validation-image":      true,
	"validator-policy":      true,
}

// nginxSingleValueProperties are free-form properties rendered as one directive argument, so they may not hold whitespace
var nginxSingleValueProperties = map[string]bool{
	"x-forwarded-for-value":   true,
	"x-forwarded-port-value":  true,
	"x-forwarded-proto-value": true,
}

var (
	nginxTimeRegex       = regexp.MustCompile(`^[0-9]+(ms|s|m|h|d|w|M|y)?$`)
	nginxSizeRegex       = regexp.MustCompile(`^[0-9]+[kKmMgG]?$`)
	nginxBuffersRegex    = regexp.MustCompile(`^[0-9]+ [0-9]+[kKmMgG]?$`)
	nginxIntegerRegex    = regexp.MustCompile(`^[0-9]+$`)
	nginxLogPathRegex    = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)
	nginxLogFormatRegex  = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	nginxUnsafeCharacter = regexp.MustCompile("[;{}'\"`#\\\\\\r\\n]")
	nginxDNSName         = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)
	nginxImageReference  = regexp.MustCompile(`^([a-z0-9][a-z0-9.-]*(:[0-9]+)?/)?[a-z0-9][a-z0-9._/-]*(:[A-Za-z0-9_][A-Za-z0-9._-]{0,127})?(@sha256:[a-f0-9]{64})?$`)
)

// ValidateNginxPropertyValue checks that a value is acceptable for the given nginx property.
// An empty value is always accepted, as it unsets the property.
func ValidateNginxPropertyValue(key string, value string) error {
	if value == "" {
		return nil
	}

	switch key {
	case "client-body-timeout", "client-header-timeout", "dns-resolver-timeout", "keepalive-timeout", "lingering-timeout", "proxy-connect-timeout", "proxy-read-timeout", "proxy-send-timeout", "send-timeout":
		return nginxMatchPropertyValue(key, value, nginxTimeRegex, "a time value such as 60s")
	case "client-max-body-size", "proxy-buffer-size", "proxy-busy-buffers-size":
		return nginxMatchPropertyValue(key, value, nginxSizeRegex, "a size value such as 8k")
	case "proxy-buffers":
		return nginxMatchPropertyValue(key, value, nginxBuffersRegex, "a number and size such as 8 8k")
	case "hsts-max-age", "proxy-keepalive":
		return nginxMatchPropertyValue(key, value, nginxIntegerRegex, "an integer")
	case "access-log-path", "error-log-path":
		if value == "off" {
			return nil
		}
		return nginxMatchPropertyValue(key, value, nginxLogPathRegex, "off or an absolute path")
	case "access-log-format":
		return nginxMatchPropertyValue(key, value, nginxLogFormatRegex, "the name of a log format")
	case "proxy-buffering", "underscore-in-headers", "x-forwarded-ssl":
		return nginxOneOfPropertyValue(key, value, []string{"on", "off"})
	case "allow-loopback", "allow-regex-captures", "allow-scripting", "allow-unmapped-ports", "allow-variable-paths", "disable-custom-config", "hsts", "hsts-include-subdomains", "hsts-preload", "http2", "http3":
		return nginxOneOfPropertyValue(key, value, []string{"true", "false"})
	case "proxy-http-version":
		return nginxOneOfPropertyValue(key, value, []string{"1.0", "1.1", "2"})
	case "bind-address-ipv4":
		for _, address := range strings.Split(value, ",") {
			if ip := net.ParseIP(address); ip == nil || ip.To4() == nil {
				return fmt.Errorf("Invalid value for %s: must be an IPv4 address or a comma-separated list of IPv4 addresses", key)
			}
		}
		return nil
	case "bind-address-ipv6":
		for _, address := range strings.Split(value, ",") {
			address = strings.TrimSuffix(strings.TrimPrefix(address, "["), "]")
			if ip := net.ParseIP(address); ip == nil || ip.To4() != nil {
				return fmt.Errorf("Invalid value for %s: must be an IPv6 address or a comma-separated list of IPv6 addresses", key)
			}
		}
		return nil
	case "nginx-conf-sigil-path":
		if filepath.IsAbs(value) || nginxHasParentSegment(value) || nginxUnsafeCharacter.MatchString(value) {
			return fmt.Errorf("Invalid value for %s: must be a relative path within the app", key)
		}
		return nil
	case "nginx-service-command":
		if !filepath.IsAbs(value) || nginxUnsafeCharacter.MatchString(value) {
			return fmt.Errorf("Invalid value for %s: must be an absolute path", key)
		}
		return nil
	case "dns-resolver":
		return nginxValidateResolver(key, value)
	case "dns-zone":
		if len(value) > 253 || !nginxDNSName.MatchString(value) {
			return fmt.Errorf("Invalid value for %s: must be a DNS name such as docker", key)
		}
		return nil
	case "validation-image":
		if !nginxImageReference.MatchString(value) {
			return fmt.Errorf("Invalid value for %s: must be a docker image reference", key)
		}
		return nil
	case "validator-policy":
		if !filepath.IsAbs(value) || nginxHasParentSegment(value) || !nginxLogPathRegex.MatchString(value) {
			return fmt.Errorf("Invalid value for %s: must be an absolute path to a policy file", key)
		}
		return nil
	}

	return nginxValidateFreeForm(key, value)
}

// ValidateStoredNginxPropertyValue checks a stored value when a config is built. Values that earlier releases accepted keep working:
// only the properties in nginxStrictStoredProperties get their full check, and the rest are refused only when they could change the
// config around them.
func ValidateStoredNginxPropertyValue(key string, value string) error {
	if value == "" || nginxStrictStoredProperties[key] {
		return ValidateNginxPropertyValue(key, value)
	}

	return nginxValidateFreeForm(key, value)
}

// nginxValidateFreeForm refuses values that could change the config around the place they are rendered
func nginxValidateFreeForm(key string, value string) error {
	if nginxUnsafeCharacter.MatchString(value) {
		return fmt.Errorf("Invalid value for %s: must not contain semicolons, braces, quotes, backslashes, # or newlines", key)
	}

	if len(value) > nginxMaxPropertyLength {
		return fmt.Errorf("Invalid value for %s: must be at most %d characters", key, nginxMaxPropertyLength)
	}

	if nginxSingleValueProperties[key] && strings.ContainsAny(value, " \t") {
		return fmt.Errorf("Invalid value for %s: must not contain spaces or tabs", key)
	}

	return nil
}

// nginxValidateResolver checks a dns-resolver value: one or more resolver addresses, each an IP address with an optional port, with
// IPv6 addresses in brackets. Host names are refused since nginx resolves them whenever it loads its config. The template sets the
// resolver options itself.
func nginxValidateResolver(key string, value string) error {
	fields := strings.Fields(value)
	if len(fields) == 0 || len(value) > nginxMaxPropertyLength {
		return fmt.Errorf("Invalid value for %s: must be one or more resolver addresses such as 127.0.0.1:1053", key)
	}
	for _, field := range fields {
		if !nginxResolverAddress(field) {
			return fmt.Errorf("Invalid value for %s: must be one or more resolver addresses such as 127.0.0.1:1053", key)
		}
	}

	return nil
}

// nginxResolverAddress reports whether a value is an IP address with an optional port, with IPv6 addresses in brackets
func nginxResolverAddress(value string) bool {
	host, port := value, ""
	if strings.HasPrefix(value, "[") {
		end := strings.Index(value, "]")
		if end < 0 {
			return false
		}
		host, port = value[1:end], strings.TrimPrefix(value[end+1:], ":")
		if value[end+1:] != "" && !strings.HasPrefix(value[end+1:], ":") {
			return false
		}
		if ip := net.ParseIP(host); ip == nil || ip.To4() != nil {
			return false
		}
	} else {
		if before, after, ok := strings.Cut(value, ":"); ok {
			host, port = before, after
		}
		if ip := net.ParseIP(host); ip == nil || ip.To4() == nil {
			return false
		}
	}

	if ip := net.ParseIP(host); ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
		return false
	}

	if port == "" {
		return !strings.HasSuffix(value, ":")
	}
	if !nginxIntegerRegex.MatchString(port) || len(port) > 5 {
		return false
	}
	number := 0
	fmt.Sscanf(port, "%d", &number)
	return number > 0 && number <= 65535
}

func nginxMatchPropertyValue(key string, value string, pattern *regexp.Regexp, description string) error {
	if pattern.MatchString(value) {
		return nil
	}

	return fmt.Errorf("Invalid value for %s: must be %s", key, description)
}

func nginxOneOfPropertyValue(key string, value string, allowed []string) error {
	for _, candidate := range allowed {
		if value == candidate {
			return nil
		}
	}

	return fmt.Errorf("Invalid value for %s: must be one of %s", key, strings.Join(allowed, ", "))
}

func nginxHasParentSegment(value string) bool {
	for _, segment := range strings.Split(filepath.ToSlash(value), "/") {
		if segment == ".." {
			return true
		}
	}

	return false
}
