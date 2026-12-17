package openrestyvhosts

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	crossplane "github.com/nginxinc/nginx-go-crossplane"
)

// includeLogDir is the directory inside the openresty container that include files may write logs to
const includeLogDir = "/var/log/nginx"

// includeRefusedDirectives are directives that open files or directories inside the openresty container and are not allowed in include files
var includeRefusedDirectives = map[string]bool{
	"autoindex": true,
	"include":   true,
}

// includeCheck holds the options used to check an include file
type includeCheck struct {
	// path is the include file being checked
	path string

	// allowScripting allows directives that run Lua or njs code in worker processes
	allowScripting bool

	// unsafeCaptures is set when an if condition captures from a variable that may hold parent path segments
	unsafeCaptures bool
}

// CheckIncludeFile parses an app-supplied openresty include file and returns an error if it cannot be parsed or uses a directive that is not allowed
func CheckIncludeFile(path string, allowScripting bool) error {
	payload, err := crossplane.Parse(path, &crossplane.ParseOptions{
		SingleFile:                true,
		StopParsingOnError:        true,
		SkipDirectiveContextCheck: true,
		SkipDirectiveArgsCheck:    true,
		ParseComments:             false,
		LexOptions: crossplane.LexOptions{
			Lexers: []crossplane.RegisterLexer{(&crossplane.Lua{}).RegisterLexer()},
		},
	})
	if err != nil {
		return fmt.Errorf("unable to parse %s: %w", path, err)
	}

	if payload.Status != "ok" || len(payload.Errors) > 0 {
		var errs []error
		for _, perr := range payload.Errors {
			errs = append(errs, perr.Error)
		}
		return fmt.Errorf("unable to parse %s: %w", path, errors.Join(errs...))
	}

	check := includeCheck{path: path, allowScripting: allowScripting}
	for _, config := range payload.Config {
		if hasUnsafeCaptures(config.Parsed) {
			check.unsafeCaptures = true
		}
	}

	for _, config := range payload.Config {
		if err := check.checkDirectives(config.Parsed, ""); err != nil {
			return err
		}
	}

	return nil
}

// checkDirectives checks a list of directives and their blocks
func (c includeCheck) checkDirectives(directives crossplane.Directives, parent string) error {
	for _, directive := range directives {
		if err := c.checkDirective(directive, parent); err != nil {
			return fmt.Errorf("%s:%d: %w", c.path, directive.Line, err)
		}

		if err := c.checkDirectives(directive.Block, directive.Directive); err != nil {
			return err
		}
	}

	return nil
}

// checkDirective checks a single directive
func (c includeCheck) checkDirective(directive *crossplane.Directive, parent string) error {
	name := directive.Directive
	if directive.IsMapBlockParameter {
		return nil
	}

	if common.IsDisallowedNginxDirective(name) {
		return fmt.Errorf("directive %q is not allowed in include files", name)
	}

	if !c.allowScripting && common.IsScriptingNginxDirective(name) {
		return fmt.Errorf("directive %q is not allowed in include files unless allow-scripting is enabled", name)
	}

	if includeRefusedDirectives[name] || common.NginxReadDirectives[name] || common.NginxCacheDirectives[name] {
		return fmt.Errorf("directive %q is not allowed in include files", name)
	}

	if common.NginxServeDirectives[name] {
		if len(directive.Args) > 0 && directive.Args[0] == "off" {
			return nil
		}
		return fmt.Errorf("directive %q is not allowed in include files", name)
	}

	if common.NginxDirectiveTargetsUnixSocket(name, directive.Args, parent) {
		return fmt.Errorf("directive %q may not use a unix socket", name)
	}

	if common.NginxLogDirectives[name] && len(directive.Args) > 0 {
		return checkIncludeLogPath(name, directive.Args[0])
	}

	for _, arg := range common.NginxUriArgs(name, directive.Args) {
		if err := common.CheckNginxUriVariables(name, arg, c.unsafeCaptures); err != nil {
			return err
		}
	}

	return nil
}

// checkIncludeLogPath checks that a log directive writes to a special target or the openresty log directory
func checkIncludeLogPath(name string, value string) error {
	if value == "stderr" || common.IsNginxSpecialLogTarget(value) || strings.HasPrefix(value, "syslog:") || strings.HasPrefix(value, "memory:") {
		return nil
	}

	static := value
	if index := strings.Index(value, "$"); index >= 0 {
		static = value[:index]
	}

	if !filepath.IsAbs(value) || common.HasNginxDotSegment(static) || !strings.HasPrefix(static, includeLogDir+"/") || value == includeLogDir+"/" {
		return fmt.Errorf("%s path %s is not in %s", name, value, includeLogDir)
	}

	return common.CheckNginxUriVariables(name, value, false)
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
