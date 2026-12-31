package resource

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/dokku/dokku/plugins/common"
)

// cpuValueRegexp matches a decimal cpu count, optionally in millicpus
var cpuValueRegexp = regexp.MustCompile(`^([0-9]+(\.[0-9]*)?|\.[0-9]+)m?$`)

// gpuValueRegexp matches `all`, a gpu count, or a list of gpu device ids
var gpuValueRegexp = regexp.MustCompile(`^(all|[0-9]+|device=[A-Za-z0-9:_.-]+(,[A-Za-z0-9:_.-]+)*)$`)

// resourceKeys are the resources a limit or reservation can be set for
var resourceKeys = []string{
	"cpu",
	"memory",
	"memory-swap",
	"network",
	"network-ingress",
	"network-egress",
	"nvidia-gpu",
}

// appJSONFetcher returns the content of an app's deployed app.json file. It is
// a variable so that tests can run without plugn.
var appJSONFetcher = fetchAppJSON

// fetchAppJSON fetches the content of an app's deployed app.json file via the
// app-json-get-content trigger, which is an empty object without such a file
func fetchAppJSON(appName string) (string, error) {
	results, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "app-json-get-content",
		Args:    []string{appName},
	})
	if err != nil {
		return "", err
	}

	return results.StdoutContents(), nil
}

// validateResourceValue returns an error if the value is not valid for the given resource key
func validateResourceValue(key string, value string) error {
	switch key {
	case "cpu", "cpus":
		if !cpuValueRegexp.MatchString(value) {
			return fmt.Errorf("Invalid cpu value '%s': must be a decimal number of cpus, optionally with an m suffix", value)
		}
	case "nvidia-gpu", "gpus":
		if !gpuValueRegexp.MatchString(value) {
			return fmt.Errorf("Invalid nvidia-gpu value '%s': must be all, a number of gpus, or device=<id>[,<id>...]", value)
		}
	case "memory":
		if !common.IsValidMemoryValue(value) {
			return fmt.Errorf("Invalid memory value '%s': must be a number with an optional unit suffix of b, k, m, g, t or p", value)
		}
	case "memory-swap":
		if value != "-1" && !common.IsValidMemoryValue(value) {
			return fmt.Errorf("Invalid memory-swap value '%s': must be -1 or a number with an optional unit suffix of b, k, m, g, t or p", value)
		}
	}

	return nil
}

// formatResourceValueForDocker validates a resource value and formats it for use as a docker flag value.
// Memory values without a unit default to megabytes
func formatResourceValueForDocker(key string, value string) (string, error) {
	if err := validateResourceValue(key, value); err != nil {
		return "", err
	}

	if key == "memory" && common.IsUnitlessMemoryValue(value) {
		value = value + "m"
	}

	if key == "cpus" {
		if millicpus, ok := strings.CutSuffix(value, "m"); ok {
			cpus, err := strconv.ParseFloat(millicpus, 64)
			if err != nil {
				return "", fmt.Errorf("Invalid cpu value '%s': %w", value, err)
			}
			value = strconv.FormatFloat(cpus/1000, 'f', -1, 64)
		}
	}

	// docker reads --gpus as a csv record, so a device list must be wrapped in
	// double quotes, which are themselves quoted for the docker args splitter
	if key == "gpus" && strings.Contains(value, ",") {
		value = fmt.Sprintf(`'"%s"'`, value)
	}

	return value, nil
}

// isResourceTypeKey returns true if the property key is a `<process>.<resource-type>.<resource>` key
// for the given resource type. The process type may contain dots, so the key is matched from the right
func isResourceTypeKey(key string, resourceType string) bool {
	parts := strings.Split(key, ".")
	if len(parts) < 3 {
		return false
	}

	return parts[len(parts)-2] == resourceType
}

// currentCronIDs returns the IDs of the cron tasks in an app's deployed app.json
func currentCronIDs(appName string) (map[string]bool, error) {
	content, err := appJSONFetcher(appName)
	if err != nil {
		return nil, err
	}

	var appJSON struct {
		Cron []struct {
			Command  string `json:"command"`
			Schedule string `json:"schedule"`
		} `json:"cron"`
	}
	if err := json.Unmarshal([]byte(content), &appJSON); err != nil {
		return nil, fmt.Errorf("Unable to parse app.json: %w", err)
	}

	cronIDs := map[string]bool{}
	for _, task := range appJSON.Cron {
		if task.Command == "" || task.Schedule == "" {
			continue
		}
		cronIDs[common.EncodeCronID(appName, task.Command, task.Schedule)] = true
	}

	return cronIDs, nil
}

// validateProcessTypeFlag checks a --process-type value, which may be empty. A
// cron ID must belong to a cron task in the app's deployed app.json.
func validateProcessTypeFlag(appName string, processType string) error {
	if processType == "" {
		return nil
	}

	if _, _, _, ok := common.DecodeCronID(processType); !ok {
		return common.ValidateProcessType(processType)
	}

	cronIDs, err := currentCronIDs(appName)
	if err != nil {
		return fmt.Errorf("Unable to look up the cron tasks of %s, check 'dokku cron:list %s': %w", appName, appName, err)
	}

	if len(cronIDs) == 0 {
		return fmt.Errorf("Invalid process type: %s has no deployed cron tasks. Run 'dokku cron:list %s' after deploying it", appName, appName)
	}

	if !cronIDs[processType] {
		return fmt.Errorf("Invalid process type: %s has no cron task with the ID %s. Run 'dokku cron:list %s' to see its current tasks", appName, processType, appName)
	}

	return nil
}

// validateClearProcessTypeFlag checks a --process-type value of a command that
// only shows or removes settings, which may be any value the app has limits or
// reservations stored for
func validateClearProcessTypeFlag(appName string, processType string) error {
	for _, resourceType := range []string{"limit", "reserve"} {
		for _, key := range resourceKeys {
			if common.PropertyExists("resource", appName, propertyKey(processType, resourceType, key)) {
				return nil
			}
		}
	}

	return validateProcessTypeFlag(appName, processType)
}

func clearByResourceType(appName string, processType string, resourceType string) error {
	if err := validateClearProcessTypeFlag(appName, processType); err != nil {
		return err
	}

	noun := "limits"
	if resourceType == "reserve" {
		noun = "reservation"
	}

	message := fmt.Sprintf("clearing %v %v", appName, noun)
	if processType != "_default_" && processType != "" {
		message = fmt.Sprintf("%v (%v)", message, processType)
	}
	common.LogInfo2Quiet(message)

	if processType == "" {
		resources, err := common.PropertyGetAll("resource", appName)
		if err != nil {
			return nil
		}
		for key := range resources {
			if !isResourceTypeKey(key, resourceType) {
				continue
			}
			common.PropertyDelete("resource", appName, key)
		}
	} else {
		for _, key := range resourceKeys {
			property := propertyKey(processType, resourceType, key)
			if err := common.PropertyDelete("resource", appName, property); err != nil {
				return err
			}
		}
	}

	return nil
}

func setResourceType(appName string, processType string, r Resource, resourceType string) error {
	resources := map[string]string{
		"cpu":             r.CPU,
		"memory":          r.Memory,
		"memory-swap":     r.MemorySwap,
		"network":         r.Network,
		"network-ingress": r.NetworkIngress,
		"network-egress":  r.NetworkEgress,
		"nvidia-gpu":      r.NvidiaGPU,
	}

	hasValues := false
	setsValues := false
	for _, value := range resources {
		if value != "" {
			hasValues = true
		}
		if value != "" && value != "clear" {
			setsValues = true
		}
	}

	validate := validateClearProcessTypeFlag
	if setsValues {
		validate = validateProcessTypeFlag
	}
	if err := validate(appName, processType); err != nil {
		return err
	}

	if len(processType) == 0 {
		processType = "_default_"
	}

	if !hasValues {
		reportResourceType(appName, processType, resourceType)
		return nil
	}

	for key, value := range resources {
		if value == "" || value == "clear" {
			continue
		}

		if err := validateResourceValue(key, value); err != nil {
			return err
		}
	}

	noun := "limits"
	if resourceType == "reserve" {
		noun = "reservation"
	}
	message := fmt.Sprintf("Setting resource %v for %v", noun, appName)
	if processType != "_default_" {
		message = fmt.Sprintf("%v (%v)", message, processType)
	}
	common.LogInfo2Quiet(message)

	for key, value := range resources {
		if value == "" {
			continue
		}

		property := propertyKey(processType, resourceType, key)
		if value == "clear" {
			common.LogVerbose(fmt.Sprintf("%v: cleared", key))
			if err := common.PropertyDelete("resource", appName, property); err != nil {
				return err
			}
			continue
		}

		common.LogVerbose(fmt.Sprintf("%v: %v", key, value))
		if err := common.PropertyWrite("resource", appName, property, value); err != nil {
			return err
		}
	}

	return nil
}

func reportResourceType(appName string, processType string, resourceType string) {
	noun := "limits"
	if resourceType == "reserve" {
		noun = "reservation"
	}

	message := fmt.Sprintf("resource %v %v information", noun, appName)
	if processType == "_default_" {
		message = fmt.Sprintf("%v [defaults]", message)
	} else {
		message = fmt.Sprintf("%v (%v)", message, processType)
	}
	common.LogInfo2Quiet(message)

	for _, key := range resourceKeys {
		property := propertyKey(processType, resourceType, key)
		value := common.PropertyGet("resource", appName, property)
		common.LogVerbose(fmt.Sprintf("%v: %v", key, value))
	}
}
