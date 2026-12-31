package common

import (
	"regexp"
	"strings"
)

// hostReservedEnvKeys are exact environment variable names that host
// processes started by dokku interpret, and so must never come from app or
// global config.
var hostReservedEnvKeys = map[string]bool{
	"ALL_PROXY":     true,
	"BASHOPTS":      true,
	"CDPATH":        true,
	"ENV":           true,
	"GLOBIGNORE":    true,
	"HOME":          true,
	"HTTPS_PROXY":   true,
	"HTTP_PROXY":    true,
	"IFS":           true,
	"NO_PROXY":      true,
	"PACK_HOME":     true,
	"PATH":          true,
	"PS4":           true,
	"SHELL":         true,
	"SHELLOPTS":     true,
	"SSL_CERT_DIR":  true,
	"SSL_CERT_FILE": true,
	"TMPDIR":        true,
	"all_proxy":     true,
	"http_proxy":    true,
	"https_proxy":   true,
	"no_proxy":      true,
}

// hostReservedEnvPrefixes are environment variable name prefixes that host
// processes started by dokku interpret, and so must never come from app or
// global config.
var hostReservedEnvPrefixes = []string{
	"BASH_",
	"BUILDKIT_",
	"BUILDX_",
	"DOCKER_",
	"DOKKU_",
	"GIT_",
	"LD_",
	"PLUGIN_",
	"SIGIL_",
}

// appUserPattern matches a POSIX-style user name of at most 32 characters
var appUserPattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

// appUIDPattern matches a numeric user id
var appUIDPattern = regexp.MustCompile(`^[0-9]{1,10}$`)

// IsHostReservedEnvKey reports whether an app or global config key names an
// environment variable that a host process started by dokku interprets: bash
// (BASH_ENV, SHELLOPTS, PS4), the dynamic loader (LD_PRELOAD), the docker CLI
// and its credential helpers (DOCKER_*, HOME, PATH), pack (PACK_HOME), the
// temporary directory, proxy and certificate settings of any tool (TMPDIR,
// HTTP_PROXY, SSL_CERT_FILE), git, sigil and dokku itself. Such keys are never placed in the environment of a host process.
// They are still delivered to app containers, with their value inline.
func IsHostReservedEnvKey(key string) bool {
	if hostReservedEnvKeys[key] {
		return true
	}

	for _, prefix := range hostReservedEnvPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}

	return false
}

// FilterHostReservedEnv returns a copy of env without the keys that
// IsHostReservedEnvKey reports as reserved
func FilterHostReservedEnv(env map[string]string) map[string]string {
	filtered := make(map[string]string, len(env))
	for key, value := range env {
		if IsHostReservedEnvKey(key) {
			continue
		}
		filtered[key] = value
	}

	return filtered
}

// IsValidAppUser reports whether value is usable as the DOKKU_APP_USER of a
// herokuish app: a user name of at most 32 characters, starting with a
// lowercase letter or underscore and containing only lowercase letters,
// digits, underscores and hyphens, or a numeric user id.
func IsValidAppUser(value string) bool {
	return appUserPattern.MatchString(value) || appUIDPattern.MatchString(value)
}
