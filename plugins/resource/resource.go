package resource

import (
	"fmt"
	"strings"

	"github.com/dokku/dokku/plugins/common"
)

// Resource is a collection of resource constraints for apps
type Resource struct {
	CPU            string `json:"cpu"`
	Memory         string `json:"memory"`
	MemorySwap     string `json:"memory-swap"`
	Network        string `json:"network"`
	NetworkIngress string `json:"network-ingress"`
	NetworkEgress  string `json:"network-egress"`
	NvidiaGPU      string `json:"nvidia-gpu"`
}

// ReportSingleApp is an internal function that displays the resource report for one or more apps
func ReportSingleApp(appName, format, infoFlag string) error {
	if appName != "--global" {
		if err := common.VerifyAppName(appName); err != nil {
			return err
		}
	}

	resources, err := common.PropertyGetAll("resource", appName)
	if err != nil {
		return nil
	}

	flags := map[string]string{}
	for key, value := range resources {
		flag := fmt.Sprintf("--resource-%v", key)
		flags[flag] = value
	}

	flagKeys := []string{}
	for flagKey := range flags {
		flagKeys = append(flagKeys, flagKey)
	}

	return common.ReportSingleApp(common.ReportSingleAppInput{
		ReportType:              "resource",
		AppName:                 appName,
		InfoFlag:                infoFlag,
		InfoFlags:               flags,
		InfoFlagKeys:            flagKeys,
		Format:                  format,
		TrimPrefix:              true,
		UppercaseFirstCharacter: false,
		EmitLegacyPrefix:        true,
	})
}

// GetResourceValue fetches a single value for a given app/process/request/key
// combination, or for a single cron task when its cron ID is given
func GetResourceValue(appName string, processType string, cronID string, resourceType string, key string) (string, error) {
	values, err := resourceValues(appName, processType, cronID, resourceType)
	if err != nil {
		return "", err
	}

	return values[key], nil
}

// resourceValues returns the limits or reservations that apply to a process type
// of an app, or to a single cron task when its cron ID is given. The most
// specific value of each resource wins.
func resourceValues(appName string, processType string, cronID string, resourceType string) (map[string]string, error) {
	properties, err := common.PropertyGetAll("resource", appName)
	if err != nil {
		return nil, err
	}

	scopes := append([]string{"_default_"}, common.SettingScopes(processType, cronID)...)
	return common.MergeScopes(scopes, func(scope string) (map[string]string, error) {
		values := map[string]string{}
		for property, value := range properties {
			if key, ok := strings.CutPrefix(property, propertyKey(scope, resourceType, "")); ok {
				values[key] = value
			}
		}
		return values, nil
	})
}

func propertyKey(processType string, resourceType string, key string) string {
	return fmt.Sprintf("%v.%v.%v", processType, resourceType, key)
}
