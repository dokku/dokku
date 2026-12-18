package logs

import (
	"fmt"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/qson"
)

// sinkParserMigration is the config migration marker recorded once stored sink
// values have been compared with the current DSN parser
const sinkParserMigration = "vector-sink-parser-v2"

// legacySinkSuffix is appended to a sink property name to hold a stored value
// that the current DSN parser reads differently
const legacySinkSuffix = "-legacy"

// sinkProperties are the properties holding sink DSN values
var sinkProperties = []string{"vector-sink", "vector-cron-sink"}

// legacySinkProperties are the properties holding moved sink DSN values. They
// are never read, and are left out of backups.
var legacySinkProperties = []string{"vector-sink" + legacySinkSuffix, "vector-cron-sink" + legacySinkSuffix}

// legacyPropertyWrite writes a moved sink value. It is a variable so tests can make the write fail.
var legacyPropertyWrite = common.PropertyWrite

// sinkValueParsesDifferently reports whether the current DSN parser reads a
// stored sink value differently from the given legacy qson version: exactly one
// of them fails, or both succeed with different results
func sinkValueParsesDifferently(value string, version string) bool {
	legacy, legacyErr := legacySinkConfig(value, version)
	current, currentErr := currentSinkConfig(value)
	if (legacyErr != nil) != (currentErr != nil) {
		return true
	}
	if legacyErr != nil {
		return false
	}
	return !reflect.DeepEqual(legacy, current)
}

// legacySinkConfig parses a sink value as the given legacy qson version did,
// decoding `base64enc:` values at the top level only
func legacySinkConfig(value string, version string) (VectorSink, error) {
	scheme, query, err := sinkQuery(value)
	if err != nil {
		return nil, err
	}
	b, err := qson.LegacyToJSON(query, version)
	if err != nil {
		return nil, err
	}
	return sinkFromJSON(b, scheme, false)
}

// currentSinkConfig parses a sink value with the current parser, without inputs
func currentSinkConfig(value string) (VectorSink, error) {
	return SinkValueToConfig(SinkValueToConfigInput{SinkValue: value})
}

// migrateLegacySinkValues moves every stored sink value that the current
// parser reads differently to a -legacy property, once per host. App values
// are compared with v1.0.1, which docker-local used. Global values are
// compared with v1.0.1 and with v1.0.2, which scheduler-k3s used, and are only
// moved when both differ.
func migrateLegacySinkValues() {
	if common.ConfigMigrationRan("logs", sinkParserMigration) {
		return
	}

	apps, _ := common.UnfilteredDokkuApps()
	for _, appName := range apps {
		for _, key := range sinkProperties {
			migrateLegacySinkValue(appName, key)
		}
	}
	for _, key := range sinkProperties {
		migrateLegacySinkValue("--global", key)
	}

	if err := common.MarkConfigMigrationRan("logs", sinkParserMigration); err != nil {
		common.LogWarn("Unable to record that stored vector sink values were checked, they will be checked again at the next install")
	}
}

// migrateLegacySinkValue compares and, if needed, moves one stored sink value
func migrateLegacySinkValue(scope string, key string) {
	value := common.PropertyGet("logs", scope, key)
	if value == "" {
		return
	}

	if scope == "--global" {
		changedV101 := sinkValueParsesDifferently(value, qson.LegacyV101)
		changedV102 := sinkValueParsesDifferently(value, qson.LegacyV102)
		if changedV101 != changedV102 {
			scheduler := "docker-local"
			if changedV102 {
				scheduler = "k3s"
			}
			common.LogWarn(fmt.Sprintf("%s for --global is now read differently by the %s scheduler and was kept; review it and set it again with logs:set", key, scheduler))
			return
		}
		if !changedV101 {
			return
		}
	} else if !sinkValueParsesDifferently(value, qson.LegacyV101) {
		return
	}

	legacyKey := key + legacySinkSuffix
	if common.PropertyExists("logs", scope, legacyKey) {
		common.LogWarn(fmt.Sprintf("%s for %s is now read differently, but %s already exists so it was not moved; review it and set it again with logs:set", key, scope, legacyKey))
		return
	}

	if err := legacyPropertyWrite("logs", scope, legacyKey, value); err != nil {
		common.LogWarn(fmt.Sprintf("%s for %s is now read differently and could not be moved; review it and set it again with logs:set", key, scope))
		return
	}

	if err := common.PropertyDelete("logs", scope, key); err != nil {
		common.LogWarn(fmt.Sprintf("%s for %s is now read differently and could not be removed after copying it to %s; review it and set it again with logs:set", key, scope, legacyKey))
		return
	}

	legacyPath := filepath.Join(common.MustGetEnv("DOKKU_LIB_ROOT"), "config", "logs", scope, legacyKey)
	common.LogWarn(fmt.Sprintf("%s for %s is now read differently and was moved to %s; review that file, set the value again with logs:set, then delete the file", key, scope, legacyPath))
}

// renameFileSinkPath rewrites the app directory prefix of a file sink path
// from oldApp to newApp. Only a raw `path` pair whose value literally starts
// with the old prefix is changed, and every other byte is kept. It returns
// false when the value is left unchanged.
func renameFileSinkPath(value string, oldApp string, newApp string) (string, bool) {
	sink, err := SinkValueToConfig(SinkValueToConfigInput{SinkValue: value})
	if err != nil {
		return value, false
	}

	if sinkType, _ := sink["type"].(string); sinkType != "file" {
		return value, false
	}

	oldPrefix := fmt.Sprintf("%s/%s/", VectorAppLogsDir, oldApp)
	newPrefix := fmt.Sprintf("%s/%s/", VectorAppLogsDir, newApp)
	if filePath, ok := sink["path"].(string); !ok || !strings.HasPrefix(filePath, oldPrefix) {
		return value, false
	}

	head, query, found := strings.Cut(value, "?")
	if !found {
		return value, false
	}

	changed := false
	pairs := strings.Split(query, "&")
	for i, pair := range pairs {
		key, pairValue, found := strings.Cut(pair, "=")
		if !found || key != "path" || !strings.HasPrefix(pairValue, oldPrefix) {
			continue
		}
		pairs[i] = "path=" + newPrefix + strings.TrimPrefix(pairValue, oldPrefix)
		changed = true
	}

	if !changed {
		return value, false
	}

	return head + "?" + strings.Join(pairs, "&"), true
}

// renameFileSinkPaths rewrites the file sink paths of a renamed app's sink properties
func renameFileSinkPaths(oldAppName string, newAppName string) error {
	for _, key := range sinkProperties {
		value := common.PropertyGet("logs", newAppName, key)
		renamed, ok := renameFileSinkPath(value, oldAppName, newAppName)
		if !ok {
			continue
		}
		if err := common.PropertyWrite("logs", newAppName, key, renamed); err != nil {
			return err
		}
	}
	return nil
}
