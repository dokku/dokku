package openrestyvhosts

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	nginxconfig "github.com/dokku/nginx-config-parser"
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

	// allowVariablePaths allows variables and regex captures in uri targets
	allowVariablePaths bool

	// captures records which numbered regex captures the include files may use in file paths and uris
	captures common.NginxCaptures
}

// CheckIncludeFile parses an app-supplied openresty include file the way nginx reads it and returns an error if it cannot be parsed or uses a directive that is not allowed.
// Regex captures are read from the file and from each context file, the other include files that share its location, since nginx sets captures from whichever regex matched last.
func CheckIncludeFile(path string, allowScripting bool, allowVariablePaths bool, contextPaths ...string) error {
	statements, err := nginxconfig.ParseFile(path)
	if err != nil {
		return fmt.Errorf("unable to parse %s: %w", path, err)
	}

	check := includeCheck{path: path, allowScripting: allowScripting, allowVariablePaths: allowVariablePaths, captures: collectCaptures(statements, "")}
	for _, contextPath := range contextPaths {
		if contextPath == path {
			continue
		}

		contextStatements, err := nginxconfig.ParseFile(contextPath)
		if err != nil {
			return fmt.Errorf("unable to parse %s: %w", contextPath, err)
		}
		check.captures = check.captures.Merge(collectCaptures(contextStatements, ""))
	}

	return check.checkDirectives(statements, "")
}

// checkDirectives checks a list of directives and their blocks
func (c includeCheck) checkDirectives(statements []*nginxconfig.Statement, parent string) error {
	for _, statement := range statements {
		if err := c.checkDirective(statement, parent); err != nil {
			return fmt.Errorf("%s:%d: %w", c.path, statement.Line, err)
		}

		if err := c.checkDirectives(statement.Block, statement.Name()); err != nil {
			return err
		}
	}

	return nil
}

// checkDirective checks a single directive
func (c includeCheck) checkDirective(statement *nginxconfig.Statement, parent string) error {
	name := statement.Name()
	args := statement.Args()
	if nginxconfig.IsValueBlock(parent) && name != "include" {
		return nil
	}

	if common.IsDisallowedNginxDirective(name) {
		return fmt.Errorf("directive %q is not allowed in include files", name)
	}

	if !c.allowScripting && (common.IsScriptingNginxDirective(name) || statement.IsLuaBlock) {
		return fmt.Errorf("directive %q is not allowed in include files unless allow-scripting is enabled", name)
	}

	if includeRefusedDirectives[name] || common.NginxReadDirectives[name] || common.NginxCacheDirectives[name] {
		return fmt.Errorf("directive %q is not allowed in include files", name)
	}

	if common.NginxServeDirectives[name] {
		if len(args) > 0 && args[0] == "off" {
			return nil
		}
		return fmt.Errorf("directive %q is not allowed in include files", name)
	}

	if common.NginxDirectiveTargetsUnixSocket(name, args, parent) {
		return fmt.Errorf("directive %q may not use a unix socket", name)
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

	if common.NginxLogDirectives[name] && len(args) > 0 {
		return checkIncludeLogPath(name, args[0])
	}

	for _, arg := range common.NginxUriArgs(name, args) {
		if err := common.CheckNginxUriVariables(name, arg, common.NginxPathRules{AllowVariables: c.allowVariablePaths, Captures: c.captures}); err != nil {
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

	return common.CheckNginxUriVariables(name, value, common.NginxPathRules{AllowVariables: true, Captures: common.NginxCaptures{Unsafe: true}})
}

// collectCaptures records the regex captures every directive and map entry sets, and whether an if condition captures from a variable that may hold parent path segments
func collectCaptures(statements []*nginxconfig.Statement, parent string) common.NginxCaptures {
	captures := common.NginxCaptures{}
	for _, statement := range statements {
		if parent == "map" {
			captures.AddMapEntry(statement.Name())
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
