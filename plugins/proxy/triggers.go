package proxy

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/dokku/dokku/plugins/common"
)

// TriggerInstall runs the install step for the proxy plugin
func TriggerInstall() error {
	if err := common.PropertySetup("proxy"); err != nil {
		return fmt.Errorf("Unable to install the proxy plugin: %s", err.Error())
	}

	if err := common.MigrateConfigToProperties("proxy", []common.MigrateConfigEntry{
		{
			ConfigVar:       "DOKKU_APP_PROXY_TYPE",
			GlobalConfigVar: "DOKKU_PROXY_TYPE",
			Property:        "type",
		},
		{
			ConfigVar: "DOKKU_DISABLE_PROXY",
			Property:  "disabled",
			Transform: func(value string) string {
				if value != "" {
					return "true"
				}
				return value
			},
		},
		{
			ConfigVar:       "DOKKU_PROXY_PORT",
			GlobalConfigVar: "DOKKU_PROXY_PORT",
			Property:        "proxy-port",
		},
		{
			ConfigVar:       "DOKKU_PROXY_SSL_PORT",
			GlobalConfigVar: "DOKKU_PROXY_SSL_PORT",
			Property:        "proxy-ssl-port",
		},
	}); err != nil {
		return err
	}

	return nil
}

// TriggerProxyIsEnabled prints true or false depending on whether the proxy is enabled
func TriggerProxyIsEnabled(appName string) error {
	if IsAppProxyEnabled(appName) {
		fmt.Println("true")
	} else {
		fmt.Println("false")
	}

	return nil
}

// TriggerProxyType prints out the current proxy type, defaulting to nginx
func TriggerProxyType(appName string) error {
	proxyType := getComputedProxyType(appName)
	fmt.Println(proxyType)

	return nil
}

// TriggerProxyRoutesList prints one "process|port|path|strip" line per route,
// sorted by descending path length. Backends use this to render path-based
// routes in their config or labels.
func TriggerProxyRoutesList(appName string) error {
	routes, err := GetRoutes(appName)
	if err != nil {
		return err
	}
	for _, r := range routes {
		strip := "0"
		if r.StripPrefix {
			strip = "1"
		}
		fmt.Printf("%s|%d|%s|%s\n", r.Process, r.Port, r.Path, strip)
	}
	return nil
}

// TriggerProxyRedirectsList prints one "source|destination|code" line per
// redirect, sorted by source. Backends use this to render domain redirects in
// their config or labels.
func TriggerProxyRedirectsList(appName string) error {
	redirects, err := GetRedirects(appName)
	if err != nil {
		return err
	}
	for _, r := range redirects {
		fmt.Printf("%s|%s|%d\n", r.Source, r.Destination, r.Code)
	}
	return nil
}

// TriggerPostAppCloneSetup creates new proxy files
func TriggerPostAppCloneSetup(oldAppName string, newAppName string) error {
	return common.PropertyClone("proxy", oldAppName, newAppName)
}

// TriggerPostAppRenameSetup renames proxy files
func TriggerPostAppRenameSetup(oldAppName string, newAppName string) error {
	if err := common.PropertyClone("proxy", oldAppName, newAppName); err != nil {
		return err
	}

	return common.PropertyDestroy("proxy", oldAppName)
}

// TriggerPostDelete destroys the proxy property for a given app container
func TriggerPostDelete(appName string) error {
	return common.PropertyDestroy("proxy", appName)
}

// TriggerProxyLabelValidate checks that a container label may be set on an app's containers for the given proxy type
func TriggerProxyLabelValidate(proxyType string, appName string, key string, value string) error {
	return ValidateLabel(proxyType, appName, key, value)
}

// TriggerPreReleaseBuilder checks that the proxy labels on a built image may be set on the app's containers
func TriggerPreReleaseBuilder(builderType string, appName string, image string) error {
	output, err := common.DockerInspect(image, "{{json .Config.Labels}}")
	if err != nil {
		return fmt.Errorf("Unable to read labels from image %s: %w", image, err)
	}

	labels := map[string]string{}
	output = strings.TrimSpace(output)
	if output != "" && output != "null" {
		if err := json.Unmarshal([]byte(output), &labels); err != nil {
			return fmt.Errorf("Unable to parse labels from image %s: %w", image, err)
		}
	}

	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		proxyType := LabelProxyType(key)
		if proxyType == "" {
			continue
		}

		if err := ValidateLabel(proxyType, appName, key, labels[key]); err != nil {
			return fmt.Errorf("Image %s has a label that cannot be used: %w", image, err)
		}
	}

	return nil
}
