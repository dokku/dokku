package nginxvhosts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/nginx-config-validator/policy"
	"github.com/dokku/nginx-config-validator/presets"
	"github.com/dokku/nginx-config-validator/rules"
	validator "github.com/dokku/nginx-config-validator/validator"
)

// checkTimeout is the longest a check of one app config may take
var checkTimeout = 60 * time.Second

// checkMaxBytes is the most an app config and the files it includes may hold in total, which keeps the memory a check uses low
var checkMaxBytes int64 = 1 << 20

// checkLimits returns the validator's limits with dokku's smaller byte limit
func checkLimits() validator.Limits {
	limits := validator.DefaultLimits
	limits.MaxBytes = checkMaxBytes
	return limits
}

// CheckAppConfig checks that a rendered app nginx config only uses allowed paths, names and listen addresses
func CheckAppConfig(appName string, configPath string) error {
	confRoot := getConfRoot()
	app, mappedPorts, err := appPreset(appName, confRoot)
	if err != nil {
		return err
	}

	if policyFile := ComputedValidatorPolicy(appName); policyFile != "" {
		p, err := loadValidatorPolicy(policyFile)
		if err != nil {
			return err
		}
		mergeAppFields(p, app.Policy(), mappedPorts)
		return checkConfig(confRoot, p, false, configPath)
	}

	return checkAppConfig(app, configPath)
}

// appPreset fills in the dokku-app preset for an app from its state and the state every app shares, and returns the host
// ports of the app's port mappings, which are added to the ports a validator-policy file lists
func appPreset(appName string, confRoot string) (presets.DokkuApp, []int, error) {
	dokkuRoot := common.GetenvWithDefault("DOKKU_ROOT", "/home/dokku")
	dokkuLibRoot := common.GetenvWithDefault("DOKKU_LIB_ROOT", "/var/lib/dokku")
	cacheDirs := []string{"/var/cache/nginx", "/var/lib/nginx"}
	if isOpenRestyInstalled() {
		cacheDirs = append(cacheDirs, "/var/cache/openresty", "/var/lib/openresty")
	}

	serveDirs := []string{
		filepath.Join(dokkuLibRoot, "data", "nginx-vhosts", "dokku-errors"),
		filepath.Join(dokkuLibRoot, "data", "nginx-vhosts", "app-"+appName),
	}
	mountDirs, err := appMountHostPaths(appName)
	if err != nil {
		return presets.DokkuApp{}, nil, err
	}
	serveDirs = append(serveDirs, mountDirs...)

	upstreams, err := common.NginxAppUpstreams(appName)
	if err != nil {
		return presets.DokkuApp{}, nil, err
	}
	serverNames, err := common.NginxAppServerNames(appName)
	if err != nil {
		return presets.DokkuApp{}, nil, err
	}
	ports, err := common.NginxAllSharedPorts()
	if err != nil {
		return presets.DokkuApp{}, nil, err
	}
	portMaps, err := common.NginxAppPortMaps(appName)
	if err != nil {
		return presets.DokkuApp{}, nil, err
	}
	listen, err := common.NginxListenScopeFor(ComputedBindAddressIPv4(appName), ComputedBindAddressIPv6(appName), portMaps, ComputedAllowLoopback(appName) == "true", ComputedAllowUnmappedPorts(appName) == "true")
	if err != nil {
		return presets.DokkuApp{}, nil, err
	}

	return presets.DokkuApp{
		ConfRoot:              confRoot,
		IncludeDirs:           []string{confRoot, filepath.Join(dokkuRoot, appName, "nginx.conf.d")},
		LogDir:                getLogRoot(),
		CacheDirs:             cacheDirs,
		ServeDirs:             serveDirs,
		AllowScripting:        ComputedAllowScripting(appName) == "true",
		AllowVariablePaths:    ComputedAllowVariablePaths(appName) == "true",
		AllowFragmentCaptures: ComputedAllowRegexCaptures(appName) == "true",
		ReservedPrefixes:      []string{common.NginxReservedNamePrefix},
		ReservedAllowed:       upstreams,
		VariablePrefix:        common.NginxVariablePrefix(appName),
		Sockets: presets.Sockets{
			RestrictServerNames: true,
			ServerNames:         serverNames,
			RestrictListen:      true,
			ListenAddresses:     listen.Addresses,
			ListenPorts:         listen.Ports,
			TLSPorts:            ports.TLSPorts,
			H2CPorts:            ports.H2CPorts,
		},
	}, listen.MappedPorts, nil
}

// loadValidatorPolicy reads the policy file set with the global validator-policy property
func loadValidatorPolicy(path string) (*policy.Policy, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("unable to read the validator-policy file: %w", err)
	}
	defer file.Close()

	p, err := validator.LoadPolicy(file)
	if err != nil {
		return nil, fmt.Errorf("unable to load the validator-policy file %s: %w", path, err)
	}
	return p, nil
}

// checkAppConfig checks an app nginx config, which nginx includes in its http block, against the dokku-app preset
func checkAppConfig(app presets.DokkuApp, configPath string) error {
	return checkConfig(app.ConfRoot, app.Policy(), true, configPath)
}

// checkConfig checks an app nginx config, which nginx includes in its http block, against a policy. Policy settings in
// messages are only named by the properties that set them for the built-in preset.
func checkConfig(confRoot string, p *policy.Policy, builtIn bool, configPath string) error {
	entry, err := filepath.Abs(configPath)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()

	report, err := validator.CheckWith(ctx, validator.Input{
		FS:       validator.RootFS("/"),
		Entry:    entry,
		Context:  "http",
		ConfRoot: confRoot,
	}, p, rules.Catalog(), checkLimits())
	if err != nil {
		return fmt.Errorf("unable to check %s: %w", configPath, err)
	}

	if !builtIn {
		return reportError(report, "")
	}
	return reportError(report, "nginx")
}

// policySettings maps the validator's policy settings to the properties that set them
var policySettings = map[string]string{
	"allow.scripting":      "allow-scripting",
	"allow.variable_paths": "allow-variable-paths",
}

// fragmentCapturesAdvice is the part of a validator message that names the policy setting the global allow-regex-captures property sets
const fragmentCapturesAdvice = "; set allow.fragment_captures only when every such config is trusted"

// fragmentCapturesHint replaces fragmentCapturesAdvice in messages shown to dokku users
const fragmentCapturesHint = "; set the global allow-regex-captures %s property only when every app's config is trusted"

// reportError returns an error listing every refused finding of a report, or nil when the config is allowed.
// Policy settings in the messages are replaced by the property of the given proxy plugin that sets them, unless no plugin is given.
func reportError(report *validator.Report, plugin string) error {
	if report.Allowed {
		return nil
	}

	lines := []string{}
	for _, finding := range report.Findings {
		if finding.Action != "refuse" {
			continue
		}
		message := finding.Message
		if plugin != "" {
			message = common.NginxPresetMessageReplacer(plugin).Replace(message)
			message = strings.ReplaceAll(message, fragmentCapturesAdvice, fmt.Sprintf(fragmentCapturesHint, plugin))
			for setting, property := range policySettings {
				message = strings.ReplaceAll(message, setting, "the "+property+" "+plugin+" property")
			}
		}
		lines = append(lines, fmt.Sprintf("%s:%d: %s (%s)", finding.File, finding.Line, message, finding.DocsURL))
	}
	if len(lines) == 0 {
		return errors.New("the config is not allowed")
	}

	return errors.New(strings.Join(lines, "\n"))
}

// appMountHostPaths returns the absolute host paths of the storage mounts attached to an app's deployed containers
func appMountHostPaths(appName string) ([]string, error) {
	if !common.PlugnTriggerExists("storage-app-mounts") {
		return []string{}, nil
	}

	result, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "storage-app-mounts",
		Args:    []string{appName, "deploy"},
	})
	if err != nil {
		return nil, fmt.Errorf("unable to list storage mounts: %w", err)
	}

	return parseMountHostPaths(result.StdoutContents())
}

// parseMountHostPaths returns the absolute host paths in the output of the storage-app-mounts trigger
func parseMountHostPaths(output string) ([]string, error) {
	output = strings.TrimSpace(output)
	paths := []string{}
	if output == "" {
		return paths, nil
	}

	var mounts []struct {
		Entry struct {
			HostPath string `json:"host_path"`
		} `json:"entry"`
	}
	if err := json.Unmarshal([]byte(output), &mounts); err != nil {
		return nil, fmt.Errorf("unable to parse storage mounts: %w", err)
	}

	for _, mount := range mounts {
		if filepath.IsAbs(mount.Entry.HostPath) {
			paths = append(paths, filepath.Clean(mount.Entry.HostPath))
		}
	}

	return paths, nil
}

// maxSymlinkDepth is the longest chain of dangling symlinks resolvePath follows
const maxSymlinkDepth = 40

// resolvePath resolves symlinks in the longest existing prefix of a path, including dangling symlinks, and appends the rest
func resolvePath(path string) string {
	return resolvePathDepth(path, 0)
}

// resolvePathDepth resolves a path, following at most maxSymlinkDepth dangling symlinks
func resolvePathDepth(path string, depth int) string {
	path = filepath.Clean(path)
	rest := ""
	current := path
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			return filepath.Join(resolved, rest)
		}

		if info, lerr := os.Lstat(current); lerr == nil && info.Mode()&os.ModeSymlink != 0 && depth < maxSymlinkDepth {
			if target, rerr := os.Readlink(current); rerr == nil {
				if !filepath.IsAbs(target) {
					target = filepath.Join(filepath.Dir(current), target)
				}
				return resolvePathDepth(filepath.Join(target, rest), depth+1)
			}
		}

		parent := filepath.Dir(current)
		if parent == current {
			return path
		}

		rest = filepath.Join(filepath.Base(current), rest)
		current = parent
	}
}

// isWithinAny returns whether a resolved path is inside one of the given directories
func isWithinAny(path string, dirs []string, strict bool) bool {
	for _, dir := range dirs {
		if dir == "" {
			continue
		}

		root := resolvePath(dir)
		if path == root {
			if !strict {
				return true
			}
			continue
		}

		if strings.HasPrefix(path, root+string(os.PathSeparator)) {
			return true
		}
	}

	return false
}
