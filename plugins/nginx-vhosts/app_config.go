package nginxvhosts

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	crossplane "github.com/nginxinc/nginx-go-crossplane"
)

// maxIncludeDepth is the deepest chain of included files that is followed
const maxIncludeDepth = 10

// appConfigPolicy holds the directories that paths in an app nginx config may use
type appConfigPolicy struct {
	// ConfRoot is the directory relative paths are resolved against
	ConfRoot string

	// IncludeDirs are the directories included files may come from
	IncludeDirs []string

	// LogDir is the directory log files may be written to
	LogDir string

	// CacheDirs are the directories cache and temp paths may be created in
	CacheDirs []string

	// ServeDirs are the directories files may be served from or stored in while handling requests
	ServeDirs []string

	// AllowScripting allows directives that run Lua or njs code in nginx worker processes
	AllowScripting bool

	// unsafeCaptures is set when an if condition captures from a variable that may hold parent path segments
	unsafeCaptures bool
}

// specialLogTargets are log targets that do not refer to a file in the nginx log directory
var specialLogTargets = append([]string{"stderr"}, common.NginxSpecialLogTargets...)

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

	policy := appConfigPolicy{
		ConfRoot:       confRoot,
		IncludeDirs:    []string{confRoot, filepath.Join(dokkuRoot, appName, "nginx.conf.d")},
		LogDir:         getLogRoot(),
		CacheDirs:      cacheDirs,
		ServeDirs:      serveDirs,
		AllowScripting: ComputedAllowScripting(appName) == "true",
	}

	return policy.check(configPath)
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

// check parses a config file and checks every directive in it
func (p appConfigPolicy) check(configPath string) error {
	return p.checkFile(configPath, map[string]bool{}, 0)
}

// checkFile parses a single config file and checks its directives, following includes
func (p appConfigPolicy) checkFile(configPath string, seen map[string]bool, depth int) error {
	if depth > maxIncludeDepth {
		return fmt.Errorf("%s: too many nested includes", configPath)
	}

	payload, err := crossplane.Parse(configPath, &crossplane.ParseOptions{
		SingleFile:                true,
		StopParsingOnError:        true,
		SkipDirectiveContextCheck: true,
		SkipDirectiveArgsCheck:    true,
		LexOptions: crossplane.LexOptions{
			Lexers: []crossplane.RegisterLexer{(&crossplane.Lua{}).RegisterLexer()},
		},
	})
	if err != nil {
		return fmt.Errorf("unable to parse %s: %w", configPath, err)
	}

	if payload.Status != "ok" || len(payload.Errors) > 0 {
		var errs []error
		for _, perr := range payload.Errors {
			errs = append(errs, perr.Error)
		}
		return fmt.Errorf("unable to parse %s: %w", configPath, errors.Join(errs...))
	}

	for _, config := range payload.Config {
		if hasUnsafeCaptures(config.Parsed) {
			p.unsafeCaptures = true
		}
	}

	for _, config := range payload.Config {
		if err := p.checkDirectives(configPath, config.Parsed, "", seen, depth); err != nil {
			return err
		}
	}

	return nil
}

// checkDirectives checks a list of directives and their blocks
func (p appConfigPolicy) checkDirectives(configPath string, directives crossplane.Directives, parent string, seen map[string]bool, depth int) error {
	for _, directive := range directives {
		if err := p.checkDirective(configPath, directive, parent, seen, depth); err != nil {
			return fmt.Errorf("%s:%d: %w", configPath, directive.Line, err)
		}

		if err := p.checkDirectives(configPath, directive.Block, directive.Directive, seen, depth); err != nil {
			return err
		}
	}

	return nil
}

// checkDirective checks a single directive against the policy
func (p appConfigPolicy) checkDirective(configPath string, directive *crossplane.Directive, parent string, seen map[string]bool, depth int) error {
	name := directive.Directive
	if name == "include" {
		return p.checkInclude(directive, seen, depth)
	}

	if directive.IsMapBlockParameter {
		return nil
	}

	if common.IsDisallowedNginxDirective(name) {
		return fmt.Errorf("the %s directive is not allowed", name)
	}

	if !p.AllowScripting && common.IsScriptingNginxDirective(name) {
		return fmt.Errorf("the %s directive is not allowed unless allow-scripting is enabled", name)
	}

	if common.NginxDirectiveTargetsUnixSocket(name, directive.Args, parent) {
		return fmt.Errorf("%s may not use a unix socket", name)
	}

	if len(directive.Args) == 0 {
		return nil
	}

	if common.NginxServeDirectives[name] {
		return p.checkServePath(name, directive.Args[0])
	}

	for _, arg := range common.NginxUriArgs(name, directive.Args) {
		if err := common.CheckNginxUriVariables(name, arg, p.unsafeCaptures); err != nil {
			return err
		}
	}

	if common.NginxReadDirectives[name] {
		value := directive.Args[0]
		if name == "js_import" {
			value = directive.Args[len(directive.Args)-1]
		}
		return p.checkReadPath(name, value)
	}

	if common.NginxLogDirectives[name] {
		return p.checkLogPath(name, directive.Args[0])
	}

	if common.NginxCacheDirectives[name] {
		return p.checkCachePath(name, directive.Args[0])
	}

	return nil
}

// checkInclude checks that every file matched by an include directive is allowed, readable and itself valid
func (p appConfigPolicy) checkInclude(directive *crossplane.Directive, seen map[string]bool, depth int) error {
	if len(directive.Args) != 1 {
		return errors.New("include takes a single path")
	}

	pattern := p.absolutePath(directive.Args[0])
	var matches []string
	if strings.ContainsAny(pattern, "*?[") {
		var err error
		matches, err = filepath.Glob(pattern)
		if err != nil {
			return fmt.Errorf("include path %s is invalid: %w", directive.Args[0], err)
		}
	} else {
		matches = []string{pattern}
	}

	for _, match := range matches {
		resolved, err := filepath.EvalSymlinks(match)
		if err != nil {
			return fmt.Errorf("include path %s is not readable", match)
		}

		if !isWithinAny(resolved, p.IncludeDirs, false) {
			return fmt.Errorf("include path %s is not in an allowed directory", match)
		}

		if err := checkReadable(resolved); err != nil {
			return fmt.Errorf("include path %s is not readable", match)
		}

		if seen[resolved] {
			continue
		}
		seen[resolved] = true

		if err := p.checkFile(resolved, seen, depth+1); err != nil {
			return err
		}
	}

	return nil
}

// checkReadPath checks that a file read by the nginx master process is readable by the current user
func (p appConfigPolicy) checkReadPath(name string, value string) error {
	if strings.Contains(value, "$") || strings.HasPrefix(value, "data:") {
		return nil
	}

	if strings.HasPrefix(value, "engine:") {
		return fmt.Errorf("%s does not support engine keys", name)
	}

	if err := checkReadable(p.absolutePath(value)); err != nil {
		return fmt.Errorf("%s path %s is not readable", name, value)
	}

	return nil
}

// checkLogPath checks that a log file is written to the nginx log directory or an allowed target
func (p appConfigPolicy) checkLogPath(name string, value string) error {
	for _, target := range specialLogTargets {
		if value == target {
			return nil
		}
	}

	if strings.HasPrefix(value, "syslog:") || strings.HasPrefix(value, "memory:") {
		return nil
	}

	if !filepath.IsAbs(value) {
		return fmt.Errorf("%s path %s is not in an allowed directory", name, value)
	}

	if index := strings.Index(value, "$"); index >= 0 {
		static := value[:index]
		dir := filepath.Dir(static)
		if strings.HasSuffix(static, "/") {
			dir = filepath.Clean(static)
		}

		if !isWithinAny(resolvePath(dir), []string{p.LogDir}, false) {
			return fmt.Errorf("%s path %s is not in an allowed directory", name, value)
		}
		return common.CheckNginxUriVariables(name, value, p.unsafeCaptures)
	}

	if !isWithinAny(resolvePath(value), []string{p.LogDir}, true) {
		return fmt.Errorf("%s path %s is not in an allowed directory", name, value)
	}

	return nil
}

// checkCachePath checks that a cache or temp directory is inside an allowed directory
func (p appConfigPolicy) checkCachePath(name string, value string) error {
	if !filepath.IsAbs(value) || strings.Contains(value, "$") {
		return fmt.Errorf("%s path %s is not in an allowed directory", name, value)
	}

	if !isWithinAny(resolvePath(value), p.CacheDirs, true) {
		return fmt.Errorf("%s path %s is not in an allowed directory", name, value)
	}

	return nil
}

// checkServePath checks that a path used while handling requests is inside an allowed directory and only uses safe variables
func (p appConfigPolicy) checkServePath(name string, value string) error {
	if common.IsNginxStoreToggle(name, value) {
		return nil
	}

	if !filepath.IsAbs(value) {
		return fmt.Errorf("%s path %s is not in an allowed directory", name, value)
	}

	if err := common.CheckNginxUriVariables(name, value, p.unsafeCaptures); err != nil {
		return err
	}

	static := value
	if index := strings.Index(value, "$"); index >= 0 {
		static = value[:index]
		if !strings.HasSuffix(static, "/") {
			static = filepath.Dir(static)
		}
	}

	if common.HasNginxDotSegment(static) || !isWithinAny(resolvePath(static), p.ServeDirs, false) {
		return fmt.Errorf("%s path %s is not in an allowed directory", name, value)
	}

	return nil
}

// hasUnsafeCaptures returns whether an if condition sets regex captures from a variable that may hold parent path segments
func hasUnsafeCaptures(directives crossplane.Directives) bool {
	for _, directive := range directives {
		if common.NginxIfSetsUnsafeCaptures(directive.Directive, directive.Args) || hasUnsafeCaptures(directive.Block) {
			return true
		}
	}

	return false
}

// absolutePath resolves a path relative to the nginx config root, the way nginx does
func (p appConfigPolicy) absolutePath(value string) string {
	if filepath.IsAbs(value) {
		return filepath.Clean(value)
	}

	return filepath.Join(p.ConfRoot, value)
}

// checkReadable returns an error if the current user cannot open a path for reading
func checkReadable(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}

	return f.Close()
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
