package common

import (
	"math/big"
	"strings"
)

// cronIDBase is the base a cron ID is encoded in
const cronIDBase = 36

// cronIDSeparator separates the app, command and schedule in a decoded cron ID
const cronIDSeparator = "==="

// EncodeCronID returns the unique ID of an app's cron task, which is the
// lowercase base36 encoding of its app, command and schedule. The ID grows with
// the command, so it can be longer than a process type or a file name may be.
func EncodeCronID(appName string, command string, schedule string) string {
	text := appName + cronIDSeparator + command + cronIDSeparator + schedule
	return new(big.Int).SetBytes([]byte(text)).Text(cronIDBase)
}

// DecodeCronID returns the app, command and schedule a cron ID was created
// from, and false for any other value. The command may contain the separator.
func DecodeCronID(id string) (appName string, command string, schedule string, ok bool) {
	number, valid := new(big.Int).SetString(id, cronIDBase)
	if !valid {
		return "", "", "", false
	}

	appName, rest, found := strings.Cut(string(number.Bytes()), cronIDSeparator)
	if !found {
		return "", "", "", false
	}

	index := strings.LastIndex(rest, cronIDSeparator)
	if index < 0 {
		return "", "", "", false
	}

	command, schedule = rest[:index], rest[index+len(cronIDSeparator):]
	if appName == "" || command == "" || schedule == "" || EncodeCronID(appName, command, schedule) != id {
		return "", "", "", false
	}

	return appName, command, schedule, true
}

// renameCronIDs returns the name of a property for another app. Every
// dot-separated part that is the ID of a cron task of the old app is replaced
// by the ID of the same task for the new app.
func renameCronIDs(property string, oldAppName string, newAppName string) string {
	parts := strings.Split(property, ".")
	for i, part := range parts {
		appName, command, schedule, ok := DecodeCronID(part)
		if ok && appName == oldAppName {
			parts[i] = EncodeCronID(newAppName, command, schedule)
		}
	}

	return strings.Join(parts, ".")
}
