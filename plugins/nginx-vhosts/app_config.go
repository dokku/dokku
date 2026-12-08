package nginxvhosts

import (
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

	// LogPaths are additional log file paths that are allowed as-is
	LogPaths []string

	// CacheDirs are the directories cache and temp paths may be created in
	CacheDirs []string
}

// readDirectives are directives whose path argument is opened by the nginx master process when the config is loaded
var readDirectives = map[string]bool{
	"geoip2":                         true,
	"geoip_city":                     true,
	"geoip_country":                  true,
	"geoip_org":                      true,
	"grpc_ssl_certificate":           true,
	"grpc_ssl_certificate_key":       true,
	"grpc_ssl_crl":                   true,
	"grpc_ssl_password_file":         true,
	"grpc_ssl_trusted_certificate":   true,
	"js_import":                      true,
	"js_include":                     true,
	"js_path":                        true,
	"proxy_ssl_certificate":          true,
	"proxy_ssl_certificate_key":      true,
	"proxy_ssl_crl":                  true,
	"proxy_ssl_password_file":        true,
	"proxy_ssl_trusted_certificate":  true,
	"ssl_certificate":                true,
	"ssl_certificate_key":            true,
	"ssl_client_certificate":         true,
	"ssl_crl":                        true,
	"ssl_dhparam":                    true,
	"ssl_password_file":              true,
	"ssl_session_ticket_key":         true,
	"ssl_stapling_file":              true,
	"ssl_trusted_certificate":        true,
	"uwsgi_ssl_certificate":          true,
	"uwsgi_ssl_certificate_key":      true,
	"uwsgi_ssl_crl":                  true,
	"uwsgi_ssl_password_file":        true,
	"uwsgi_ssl_trusted_certificate":  true,
	"xslt_stylesheet":                true,
}

// logDirectives are directives whose path argument is a log file opened by the nginx master process
var logDirectives = map[string]bool{
	"access_log": true,
	"error_log":  true,
}

// cacheDirectives are directives whose path argument is a directory created by the nginx master process
var cacheDirectives = map[string]bool{
	"client_body_temp_path": true,
	"fastcgi_cache_path":    true,
	"fastcgi_temp_path":     true,
	"proxy_cache_path":      true,
	"proxy_temp_path":       true,
	"scgi_cache_path":       true,
	"scgi_temp_path":        true,
	"uwsgi_cache_path":      true,
	"uwsgi_temp_path":       true,
}

// specialLogTargets are log targets that do not refer to a file in the nginx log directory
var specialLogTargets = []string{"off", "stderr", "/dev/null", "/dev/stdout", "/dev/stderr"}

// CheckAppConfig checks that a rendered app nginx config only uses allowed paths
func CheckAppConfig(appName string, configPath string) error {
	dokkuRoot := common.GetenvWithDefault("DOKKU_ROOT", "/home/dokku")
	confRoot := getConfRoot()
	cacheDirs := []string{"/var/cache/nginx", "/var/lib/nginx"}
	if isOpenRestyInstalled() {
		cacheDirs = append(cacheDirs, "/var/cache/openresty", "/var/lib/openresty")
	}

	policy := appConfigPolicy{
		ConfRoot:    confRoot,
		IncludeDirs: []string{confRoot, filepath.Join(dokkuRoot, appName, "nginx.conf.d")},
		LogDir:      getLogRoot(),
		LogPaths:    []string{ComputedAccessLogPath(appName), ComputedErrorLogPath(appName)},
		CacheDirs:   cacheDirs,
	}

	return policy.check(configPath)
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
		if err := p.checkDirectives(configPath, config.Parsed, seen, depth); err != nil {
			return err
		}
	}

	return nil
}

// checkDirectives checks a list of directives and their blocks
func (p appConfigPolicy) checkDirectives(configPath string, directives crossplane.Directives, seen map[string]bool, depth int) error {
	for _, directive := range directives {
		if err := p.checkDirective(configPath, directive, seen, depth); err != nil {
			return fmt.Errorf("%s:%d: %w", configPath, directive.Line, err)
		}

		if err := p.checkDirectives(configPath, directive.Block, seen, depth); err != nil {
			return err
		}
	}

	return nil
}

// checkDirective checks a single directive against the policy
func (p appConfigPolicy) checkDirective(configPath string, directive *crossplane.Directive, seen map[string]bool, depth int) error {
	name := directive.Directive
	if name == "include" {
		return p.checkInclude(directive, seen, depth)
	}

	if directive.IsMapBlockParameter {
		return nil
	}

	if isDisallowedDirective(name) {
		return fmt.Errorf("the %s directive is not allowed", name)
	}

	if len(directive.Args) == 0 {
		return nil
	}

	if readDirectives[name] {
		value := directive.Args[0]
		if name == "js_import" {
			value = directive.Args[len(directive.Args)-1]
		}
		return p.checkReadPath(name, value)
	}

	if logDirectives[name] {
		return p.checkLogPath(name, directive.Args[0])
	}

	if cacheDirectives[name] {
		return p.checkCachePath(name, directive.Args[0])
	}

	return nil
}

// isDisallowedDirective returns whether a directive loads code or modules into the nginx master process
func isDisallowedDirective(name string) bool {
	if strings.HasPrefix(name, "perl") || strings.HasPrefix(name, "init_by_lua") {
		return true
	}

	return name == "load_module" || name == "ssl_engine"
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

	for _, logPath := range p.LogPaths {
		if logPath != "" && value == logPath {
			return nil
		}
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
		return nil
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

// resolvePath resolves symlinks in the longest existing prefix of a path and appends the rest
func resolvePath(path string) string {
	path = filepath.Clean(path)
	rest := ""
	current := path
	for {
		resolved, err := filepath.EvalSymlinks(current)
		if err == nil {
			return filepath.Join(resolved, rest)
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
