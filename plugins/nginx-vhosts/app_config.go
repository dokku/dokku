package nginxvhosts

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	nginxconfig "github.com/dokku/nginx-config-parser"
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

	// AllowVariablePaths allows variables and regex captures in file paths and uri targets
	AllowVariablePaths bool

	// captures records which numbered regex captures the config may use in file paths and uris
	captures common.NginxCaptures

	// location is the innermost location block being checked, if any
	location *nginxconfig.Statement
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

		AllowVariablePaths: ComputedAllowVariablePaths(appName) == "true",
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

// checkFile parses a single config file the way nginx reads it and checks its directives, following includes
func (p appConfigPolicy) checkFile(configPath string, seen map[string]bool, depth int) error {
	if depth > maxIncludeDepth {
		return fmt.Errorf("%s: too many nested includes", configPath)
	}

	statements, err := nginxconfig.ParseFile(configPath)
	if err != nil {
		return fmt.Errorf("unable to parse %s: %w", configPath, err)
	}

	p.captures = p.captures.Merge(collectCaptures(statements, ""))

	return p.checkDirectives(configPath, statements, "", seen, depth)
}

// checkDirectives checks a list of directives and their blocks
func (p appConfigPolicy) checkDirectives(configPath string, statements []*nginxconfig.Statement, parent string, seen map[string]bool, depth int) error {
	for _, statement := range statements {
		if err := p.checkDirective(statement, parent, seen, depth); err != nil {
			return fmt.Errorf("%s:%d: %w", configPath, statement.Line, err)
		}

		child := p
		if statement.Name() == "location" {
			child.location = statement
		}
		if err := child.checkDirectives(configPath, statement.Block, statement.Name(), seen, depth); err != nil {
			return err
		}
	}

	return nil
}

// checkDirective checks a single directive against the policy
func (p appConfigPolicy) checkDirective(statement *nginxconfig.Statement, parent string, seen map[string]bool, depth int) error {
	name := statement.Name()
	args := statement.Args()
	if name == "include" {
		return p.checkInclude(args, seen, depth)
	}

	if nginxconfig.IsValueBlock(parent) {
		return nil
	}

	if common.IsDisallowedNginxDirective(name) {
		return fmt.Errorf("the %s directive is not allowed", name)
	}

	if !p.AllowScripting && (common.IsScriptingNginxDirective(name) || statement.IsLuaBlock) {
		return fmt.Errorf("the %s directive is not allowed unless allow-scripting is enabled", name)
	}

	if common.NginxDirectiveTargetsUnixSocket(name, args, parent) {
		return fmt.Errorf("%s may not use a unix socket", name)
	}

	if len(args) == 0 {
		return nil
	}

	if name == "server_name" {
		if err := common.CheckNginxServerName(args); err != nil {
			return err
		}
	}

	if !common.NginxSkipsSlashArgCheck(name) {
		if err := common.CheckNginxSlashArgs(name, args); err != nil {
			return err
		}
	}

	if common.NginxServeDirectives[name] {
		return p.checkServePath(name, args[0])
	}

	for _, arg := range common.NginxUriArgs(name, args) {
		if err := common.CheckNginxUriVariables(name, arg, p.pathRules()); err != nil {
			return err
		}
	}

	if common.NginxReadDirectives[name] {
		value := args[0]
		if name == "js_import" {
			value = args[len(args)-1]
		}
		return p.checkReadPath(name, value)
	}

	if common.NginxLogDirectives[name] {
		return p.checkLogPath(name, args[0])
	}

	if common.NginxCacheDirectives[name] {
		return p.checkCachePath(name, args[0])
	}

	return nil
}

// checkInclude checks that every file matched by an include directive is allowed, readable and itself valid
func (p appConfigPolicy) checkInclude(args []string, seen map[string]bool, depth int) error {
	if len(args) != 1 {
		return errors.New("include takes a single path")
	}

	matches, err := nginxconfig.IncludeFiles(args[0], p.ConfRoot)
	if err != nil {
		return err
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
		return common.CheckNginxUriVariables(name, value, common.NginxPathRules{AllowVariables: true, Captures: p.captures})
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

	if err := common.CheckNginxUriVariables(name, value, p.pathRules()); err != nil {
		return err
	}

	if name == "alias" {
		if err := p.checkAliasPrefix(value); err != nil {
			return err
		}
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

// pathRules returns the rules for variables in file paths and uri targets
func (p appConfigPolicy) pathRules() common.NginxPathRules {
	return common.NginxPathRules{AllowVariables: p.AllowVariablePaths, Captures: p.captures}
}

// checkAliasPrefix checks that an alias in a prefix location ends in a slash exactly when the location prefix does.
// nginx replaces the prefix with the alias, so /x with an alias of /dir/ maps /x../file to /dir/../file, and /x/
// with an alias of /dir maps /x/../ to a sibling of /dir.
func (p appConfigPolicy) checkAliasPrefix(value string) error {
	if p.location == nil {
		return nil
	}

	args := p.location.Args()
	prefix := ""
	switch {
	case len(args) == 1 && !strings.HasPrefix(args[0], "~") && !strings.HasPrefix(args[0], "=") && !strings.HasPrefix(args[0], "@"):
		prefix = args[0]
	case len(args) == 2 && args[0] == "^~":
		prefix = args[1]
	default:
		return nil
	}

	static := common.WithoutNginxVariables(value, "")
	if strings.HasSuffix(prefix, "/") != strings.HasSuffix(static, "/") {
		return fmt.Errorf("alias %s must end in a slash exactly when its location prefix %s does, also when its variables are empty", value, prefix)
	}

	if !strings.HasSuffix(static, "/") && !isWithinAny(resolvePath(filepath.Dir(static)), p.ServeDirs, false) {
		return fmt.Errorf("alias %s without a trailing slash must be inside an allowed directory, since its location prefix also matches longer names", value)
	}

	return nil
}

// collectCaptures records the regex captures every directive outside a value block sets, and whether an if condition captures from a variable that may hold parent path segments
func collectCaptures(statements []*nginxconfig.Statement, parent string) common.NginxCaptures {
	captures := common.NginxCaptures{}
	for _, statement := range statements {
		if parent == "map" {
			captures.AddMapEntry(statement.Name())
		}
		if nginxconfig.IsValueBlock(parent) {
			continue
		}

		if common.NginxIfSetsUnsafeCaptures(statement.Name(), statement.Args()) {
			captures.Unsafe = true
		}
		captures.AddStatement(statement.Name(), statement.Args())
		captures = captures.Merge(collectCaptures(statement.Block, statement.Name()))
	}

	return captures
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
