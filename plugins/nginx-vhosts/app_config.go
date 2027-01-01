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

// CheckAppConfig checks that a rendered app nginx config only uses allowed paths
func CheckAppConfig(appName string, configPath string) error {
	dokkuRoot := common.GetenvWithDefault("DOKKU_ROOT", "/home/dokku")
	dokkuLibRoot := common.GetenvWithDefault("DOKKU_LIB_ROOT", "/var/lib/dokku")
	confRoot := getConfRoot()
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
		return err
	}
	serveDirs = append(serveDirs, mountDirs...)

	return checkAppConfig(presets.DokkuApp{
		ConfRoot:              confRoot,
		IncludeDirs:           []string{confRoot, filepath.Join(dokkuRoot, appName, "nginx.conf.d")},
		LogDir:                getLogRoot(),
		CacheDirs:             cacheDirs,
		ServeDirs:             serveDirs,
		AllowScripting:        ComputedAllowScripting(appName) == "true",
		AllowVariablePaths:    ComputedAllowVariablePaths(appName) == "true",
		AllowFragmentCaptures: ComputedAllowRegexCaptures(appName) == "true",
	}, configPath)
}

// checkAppConfig checks an app nginx config, which nginx includes in its http block, against the dokku-app preset
func checkAppConfig(app presets.DokkuApp, configPath string) error {
	entry, err := filepath.Abs(configPath)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()

	report, err := validator.CheckWith(ctx, validator.Input{
		FS:       os.DirFS("/"),
		Entry:    entry,
		Context:  "http",
		ConfRoot: app.ConfRoot,
	}, app.Policy(), rules.Catalog(), checkLimits())
	if err != nil {
		return fmt.Errorf("unable to check %s: %w", configPath, err)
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
// Policy settings in the messages are replaced by the property of the given proxy plugin that sets them.
func reportError(report *validator.Report, plugin string) error {
	if report.Allowed {
		return nil
	}

	lines := []string{}
	for _, finding := range report.Findings {
		if finding.Action != "refuse" {
			continue
		}
		message := strings.ReplaceAll(finding.Message, fragmentCapturesAdvice, fmt.Sprintf(fragmentCapturesHint, plugin))
		for setting, property := range policySettings {
			message = strings.ReplaceAll(message, setting, "the "+property+" "+plugin+" property")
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
