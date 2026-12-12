package common

import (
	"strings"
)

// hostReservedEnvKeys are exact environment variable names that host
// processes started by dokku interpret, and so must never come from app or
// global config.
var hostReservedEnvKeys = map[string]bool{
	"BASHOPTS":   true,
	"CDPATH":     true,
	"ENV":        true,
	"GLOBIGNORE": true,
	"HOME":       true,
	"IFS":        true,
	"PATH":       true,
	"PS4":        true,
	"SHELL":      true,
	"SHELLOPTS":  true,
}

// hostReservedEnvPrefixes are environment variable name prefixes that host
// processes started by dokku interpret, and so must never come from app or
// global config.
var hostReservedEnvPrefixes = []string{
	"BASH_",
	"BUILDKIT_",
	"DOCKER_",
	"DOKKU_",
	"GIT_",
	"LD_",
	"PLUGIN_",
	"SIGIL_",
}

// IsHostReservedEnvKey reports whether an app or global config key names an
// environment variable that a host process started by dokku interprets: bash
// (BASH_ENV, SHELLOPTS, PS4), the dynamic loader (LD_PRELOAD), the docker CLI
// and its credential helpers (DOCKER_*, HOME, PATH), git, sigil and dokku
// itself. Such keys are never placed in the environment of a host process.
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
