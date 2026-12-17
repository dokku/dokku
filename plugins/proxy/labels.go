package proxy

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

var (
	labelKeyRegex          = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@/-]*$`)
	traefikRedirectRegex   = regexp.MustCompile(`^-redirect-[0-9]+-(http|https)$`)
	openrestyUnsafeValue   = regexp.MustCompile("[;{}\"`\\\\]")
	traefikRefusedSuffixes = []string{".rule", ".priority"}
	caddySocketValue       = regexp.MustCompile(`(?i)unix(\+h2c)?/`)
	caddyOrderPrefix       = regexp.MustCompile(`^[0-9]+_`)
	caddyIndexSuffix       = regexp.MustCompile(`_[0-9]+$`)
	traefikInternalValue   = regexp.MustCompile(`(?i)@internal`)
)

// caddyRefusedDirectives are caddy directives that serve or read files inside the caddy container
var caddyRefusedDirectives = map[string]bool{
	"file_server": true,
	"fs":          true,
	"import":      true,
	"php_fastcgi": true,
	"root":        true,
	"templates":   true,
}

// labelPrefixes maps each proxy type to the label key prefix its proxy reads
var labelPrefixes = map[string]string{
	"caddy":     "caddy",
	"haproxy":   "haproxy.",
	"openresty": "openresty.",
	"traefik":   "traefik.",
}

// LabelProxyType returns the proxy type that reads a label key, or an empty string when no supported proxy reads it
func LabelProxyType(key string) string {
	for proxyType, prefix := range labelPrefixes {
		if strings.HasPrefix(key, prefix) {
			return proxyType
		}
	}

	return ""
}

// ValidateLabel checks that a container label may be set on an app's containers for the given proxy type
func ValidateLabel(proxyType string, appName string, key string, value string) error {
	prefix, ok := labelPrefixes[proxyType]
	if !ok {
		return fmt.Errorf("Invalid proxy type for labels: %s", proxyType)
	}

	if !labelKeyRegex.MatchString(key) {
		return fmt.Errorf("Invalid label name %q: must start with a letter or number and contain only letters, numbers, '.', '_', '@', '/' and '-'", key)
	}

	if !strings.HasPrefix(key, prefix) {
		return fmt.Errorf("Invalid label name %q: %s labels must start with %q", key, proxyType, labelPrefixes[proxyType])
	}

	if err := validateLabelValue(key, value); err != nil {
		return err
	}

	switch proxyType {
	case "caddy":
		return validateCaddyLabel(key, value)
	case "haproxy":
		return validateHaproxyLabel(appName, key)
	case "openresty":
		return validateOpenrestyLabel(key, value)
	case "traefik":
		return validateTraefikLabel(appName, key, value)
	}

	return nil
}

// validateLabelValue checks that a label value has no quote or control characters
func validateLabelValue(key string, value string) error {
	if strings.Contains(value, "'") {
		return fmt.Errorf("Invalid value for label %q: must not contain single quotes", key)
	}

	for _, r := range value {
		if unicode.IsControl(r) {
			return fmt.Errorf("Invalid value for label %q: must not contain control characters", key)
		}
	}

	return nil
}

// validateCaddyLabel checks that a caddy label configures the app's own site and does not define a new one, serve files or use unix sockets
func validateCaddyLabel(key string, value string) error {
	if !strings.HasPrefix(key, "caddy.") {
		return fmt.Errorf("Invalid label name %q: caddy labels must start with \"caddy.\", as site addresses are set from the app's domains", key)
	}

	for _, segment := range strings.Split(strings.TrimPrefix(key, "caddy."), ".") {
		directive := caddyIndexSuffix.ReplaceAllString(caddyOrderPrefix.ReplaceAllString(segment, ""), "")
		if caddyRefusedDirectives[directive] {
			return fmt.Errorf("Invalid label name %q: the caddy %s directive is not allowed", key, directive)
		}
	}

	if caddySocketValue.MatchString(value) {
		return fmt.Errorf("Invalid value for label %q: must not use a unix socket address", key)
	}

	return nil
}

// validateHaproxyLabel checks that a haproxy label belongs to the app's own web definition and does not set its host, port or redirects
func validateHaproxyLabel(appName string, key string) error {
	definition := "haproxy." + appName + "-web."
	if !strings.HasPrefix(key, definition) {
		return fmt.Errorf("Invalid label name %q: haproxy labels must start with %q", key, definition)
	}

	property := strings.TrimPrefix(key, definition)
	if property == "" {
		return fmt.Errorf("Invalid label name %q: missing haproxy property", key)
	}

	switch strings.SplitN(property, ".", 2)[0] {
	case "host", "port", "redirect":
		return fmt.Errorf("Invalid label name %q: the haproxy %s property is managed by dokku", key, property)
	}

	return nil
}

// validateOpenrestyLabel checks that an openresty label does not set domains, routes, redirects or config includes, and that its value cannot add nginx directives
func validateOpenrestyLabel(key string, value string) error {
	property := strings.TrimPrefix(key, "openresty.")
	if property == "" {
		return fmt.Errorf("Invalid label name %q: missing openresty property", key)
	}

	if property == "domains" || strings.HasPrefix(property, "include-") || strings.HasPrefix(property, "route.") || strings.HasPrefix(property, "redirect.") {
		return fmt.Errorf("Invalid label name %q: this openresty property is managed by dokku", key)
	}

	if openrestyUnsafeValue.MatchString(value) {
		return fmt.Errorf("Invalid value for label %q: must not contain semicolons, braces, quotes or backslashes", key)
	}

	return nil
}

// validateTraefikLabel checks that a traefik label configures one of the app's own http routers, services or middlewares and does not set routing rules
func validateTraefikLabel(appName string, key string, value string) error {
	if traefikInternalValue.MatchString(value) && value != "noop@internal" {
		return fmt.Errorf("Invalid value for label %q: must not refer to a traefik internal service", key)
	}

	if key == "traefik.enable" || strings.HasPrefix(key, "traefik.docker.") {
		return nil
	}

	parts := strings.SplitN(key, ".", 5)
	if len(parts) < 5 || parts[1] != "http" || (parts[2] != "routers" && parts[2] != "services" && parts[2] != "middlewares") {
		return fmt.Errorf("Invalid label name %q: traefik labels must be traefik.enable, traefik.docker.* or traefik.http.{routers,services,middlewares}.<name>.*", key)
	}

	name := parts[3]
	if !isOwnedTraefikName(appName, name) {
		return fmt.Errorf("Invalid label name %q: traefik object name must be %s-web-http, %s-web-https or %s-redirect-<index>-<scheme>", key, appName, appName, appName)
	}

	for _, suffix := range traefikRefusedSuffixes {
		if strings.HasSuffix(key, suffix) {
			return fmt.Errorf("Invalid label name %q: traefik routing rules are set from the app's domains", key)
		}
	}

	if strings.Contains(parts[4], "tls.domains") {
		return fmt.Errorf("Invalid label name %q: traefik certificate domains are set from the app's domains", key)
	}

	return nil
}

// isOwnedTraefikName returns whether a traefik object name is one dokku generates for the app's web process
func isOwnedTraefikName(appName string, name string) bool {
	if name == appName+"-web-http" || name == appName+"-web-https" {
		return true
	}

	if !strings.HasPrefix(name, appName) {
		return false
	}

	return traefikRedirectRegex.MatchString(strings.TrimPrefix(name, appName))
}
