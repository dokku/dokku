package common

import "maps"

// CronProcessType is the process type cron tasks run as
const CronProcessType = "cron"

// SettingScopes returns the scopes a setting of a process is looked up in below
// the app-wide one, least specific first. These are the process type or, when
// cronID is set, the cron process type followed by the cron task itself.
func SettingScopes(processType string, cronID string) []string {
	if cronID != "" {
		return []string{CronProcessType, cronID}
	}

	if processType == "" {
		return []string{}
	}

	return []string{processType}
}

// MergeScopes merges the settings of each scope key by key. A later scope wins
// for every key it holds, including one with an empty value.
func MergeScopes(scopes []string, read func(scope string) (map[string]string, error)) (map[string]string, error) {
	merged := map[string]string{}
	for _, scope := range scopes {
		values, err := read(scope)
		if err != nil {
			return nil, err
		}
		maps.Copy(merged, values)
	}

	return merged, nil
}
