package openrestyvhosts

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/dokku/dokku/plugins/common"
)

// defaultContainerPort is the container port openresty-docker-proxy uses for a container without a port-mapping label,
// as dokku starts the containers of every process type other than web
const defaultContainerPort = 5000

// webProcessType is the process type whose containers openresty-docker-proxy renders an upstream for per port mapping
const webProcessType = "web"

// OpenRestyApp is what openresty-docker-proxy names an app's upstreams from
type OpenRestyApp struct {
	// Name is the app name
	Name string

	// PortMaps are the app's port mappings
	PortMaps []common.NginxPortMap

	// ProcessTypes are the process types in the app's formation
	ProcessTypes []string

	// Routes are the app's proxy routes, as the proxy-routes-list trigger prints them
	Routes []string
}

// routeProcessPorts returns the ports of each process type the app's proxy routes send requests to
func (app OpenRestyApp) routeProcessPorts() map[string][]string {
	ports := map[string][]string{}
	for _, route := range app.Routes {
		fields := strings.Split(route, "|")
		if len(fields) < 2 || fields[0] == "" || fields[1] == "" || fields[0] == webProcessType {
			continue
		}
		ports[fields[0]] = append(ports[fields[0]], fields[1])
	}
	return ports
}

// prefixes returns the upstream name prefixes openresty-docker-proxy renders for the app: one for the web process type
// and one for each other process type in its formation or with a proxy route
func (app OpenRestyApp) prefixes() []string {
	prefixes := []string{fmt.Sprintf("%s-%s-", app.Name, webProcessType)}
	for _, processType := range app.ProcessTypes {
		prefixes = append(prefixes, fmt.Sprintf("%s-%s-", app.Name, processType))
	}
	for processType := range app.routeProcessPorts() {
		prefixes = append(prefixes, fmt.Sprintf("%s-%s-", app.Name, processType))
	}
	return prefixes
}

// upstreams returns the upstream names openresty-docker-proxy renders for the app: one per port mapping for the web
// process type, and for every other process type one for the default container port and one per proxy route port
func (app OpenRestyApp) upstreams() []string {
	names := []string{}
	for _, portMap := range app.PortMaps {
		switch portMap.Scheme {
		case "http", "https", "grpc", "grpcs":
			names = append(names, fmt.Sprintf("%s-%s-%d", app.Name, webProcessType, portMap.ContainerPort))
		}
	}
	for _, processType := range app.ProcessTypes {
		if processType != webProcessType {
			names = append(names, fmt.Sprintf("%s-%s-%d", app.Name, processType, defaultContainerPort))
		}
	}
	for processType, ports := range app.routeProcessPorts() {
		names = append(names, fmt.Sprintf("%s-%s-%d", app.Name, processType, defaultContainerPort))
		for _, port := range ports {
			names = append(names, fmt.Sprintf("%s-%s-%s", app.Name, processType, port))
		}
	}
	return names
}

// OpenRestyReservedNames returns the upstream name prefixes openresty-docker-proxy renders for every app, which include
// files may not refer to, and the upstream names of the given app that its include files may still use. An app's own
// upstream name is left out only when another app renders exactly the same name, compared without case as nginx does,
// such as a-b-web-5000 for app a with process type b-web and for the web process type of an app named a-b.
func OpenRestyReservedNames(appName string, apps []OpenRestyApp) ([]string, []string) {
	prefixes := []string{}
	otherNames := map[string]bool{}
	allowed := []string{}
	for _, app := range apps {
		prefixes = append(prefixes, app.prefixes()...)
		if app.Name == appName {
			allowed = append(allowed, app.upstreams()...)
			continue
		}
		for _, name := range app.upstreams() {
			otherNames[strings.ToLower(name)] = true
		}
	}

	allowed = slices.DeleteFunc(allowed, func(name string) bool {
		return otherNames[strings.ToLower(name)]
	})
	slices.Sort(prefixes)
	slices.Sort(allowed)
	return slices.Compact(prefixes), slices.Compact(allowed)
}

// openRestyApps returns the port mappings, process types and proxy routes of every app. The given app's own state must be
// readable. For other apps, state that cannot be read is skipped with a warning: missing port mappings only leave their
// ports out of the ports snippets may use ssl or http2 on, and missing process types or routes leave their upstream names
// for those process types unreserved.
func openRestyApps(appName string) ([]OpenRestyApp, error) {
	appNames, err := common.UnfilteredDokkuApps()
	if err != nil && !errors.Is(err, common.NoAppsExist) {
		return nil, err
	}

	apps := []OpenRestyApp{}
	for _, name := range appNames {
		app := OpenRestyApp{Name: name}
		portMaps, err := common.NginxAppPortMaps(name)
		if err != nil {
			if name == appName {
				return nil, err
			}
			common.LogWarn(fmt.Sprintf("Skipping the ports of %s in the include file check: %s", name, err.Error()))
		}
		app.PortMaps = portMaps

		lines, err := triggerLines("ps-current-scale", name)
		if err != nil {
			if name == appName {
				return nil, fmt.Errorf("unable to read the formation of %s: %w", name, err)
			}
			common.LogWarn(fmt.Sprintf("Skipping the process types of %s in the include file check: %s", name, err.Error()))
		}
		for _, line := range lines {
			processType, _, _ := strings.Cut(line, "=")
			if processType = strings.TrimSpace(processType); processType != "" {
				app.ProcessTypes = append(app.ProcessTypes, processType)
			}
		}

		app.Routes, err = triggerLines("proxy-routes-list", name)
		if err != nil {
			if name == appName {
				return nil, fmt.Errorf("unable to list the proxy routes of %s: %w", name, err)
			}
			common.LogWarn(fmt.Sprintf("Skipping the proxy routes of %s in the include file check: %s", name, err.Error()))
		}
		apps = append(apps, app)
	}
	return apps, nil
}

// triggerLines returns the non-empty lines a plugin trigger prints for an app
func triggerLines(trigger string, appName string) ([]string, error) {
	result, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: trigger,
		Args:    []string{appName},
	})
	if err != nil {
		return nil, err
	}
	lines := []string{}
	for _, line := range strings.Split(result.StdoutContents(), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	return lines, nil
}
