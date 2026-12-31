package common

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// nginxVariableRegex matches nginx variable references such as $host, ${host} and $1
var nginxVariableRegex = regexp.MustCompile(`\$(\{[A-Za-z0-9_]+\}|[A-Za-z0-9_]+)`)

// nginxCaptureRegex matches numeric regex capture variable names, including $0 for the whole match
var nginxCaptureRegex = regexp.MustCompile(`^[0-9]$`)

// nginxSafePathVariables are request variables nginx normalizes or validates, so they cannot add parent path segments.
// $server_name is left out, since its value comes from the config and nginx allows / in it
var nginxSafePathVariables = map[string]bool{
	"document_uri": true,
	"host":         true,
	"uri":          true,
}

// nginxSocketDirectives are directives whose first argument is an upstream address
var nginxSocketDirectives = map[string]bool{
	"fastcgi_pass":   true,
	"grpc_pass":      true,
	"memcached_pass": true,
	"proxy_pass":     true,
	"scgi_pass":      true,
	"uwsgi_pass":     true,
}

// NginxReadDirectives are directives whose path argument is opened by the nginx master process when the config is loaded
var NginxReadDirectives = map[string]bool{
	"geoip2":                        true,
	"geoip_city":                    true,
	"geoip_country":                 true,
	"geoip_org":                     true,
	"grpc_ssl_certificate":          true,
	"grpc_ssl_certificate_key":      true,
	"grpc_ssl_crl":                  true,
	"grpc_ssl_password_file":        true,
	"grpc_ssl_trusted_certificate":  true,
	"js_import":                     true,
	"js_include":                    true,
	"js_path":                       true,
	"proxy_ssl_certificate":         true,
	"proxy_ssl_certificate_key":     true,
	"proxy_ssl_crl":                 true,
	"proxy_ssl_password_file":       true,
	"proxy_ssl_trusted_certificate": true,
	"ssl_certificate":               true,
	"ssl_certificate_key":           true,
	"ssl_client_certificate":        true,
	"ssl_crl":                       true,
	"ssl_dhparam":                   true,
	"ssl_password_file":             true,
	"ssl_session_ticket_key":        true,
	"ssl_stapling_file":             true,
	"ssl_trusted_certificate":       true,
	"uwsgi_ssl_certificate":         true,
	"uwsgi_ssl_certificate_key":     true,
	"uwsgi_ssl_crl":                 true,
	"uwsgi_ssl_password_file":       true,
	"uwsgi_ssl_trusted_certificate": true,
	"xslt_stylesheet":               true,
}

// NginxLogDirectives are directives whose path argument is a log file opened by the nginx master process
var NginxLogDirectives = map[string]bool{
	"access_log": true,
	"error_log":  true,
}

// NginxCacheDirectives are directives whose path argument is a directory created by the nginx master process
var NginxCacheDirectives = map[string]bool{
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

// NginxServeDirectives are directives whose path argument is opened by nginx worker processes while handling requests
var NginxServeDirectives = map[string]bool{
	"alias":         true,
	"fastcgi_store": true,
	"proxy_store":   true,
	"root":          true,
	"scgi_store":    true,
	"uwsgi_store":   true,
}

// IsNginxStoreToggle returns whether a value of a *_store directive does not name a path
func IsNginxStoreToggle(name string, value string) bool {
	return strings.HasSuffix(name, "_store") && (value == "on" || value == "off")
}

// NginxUriArgs returns the arguments of a directive that nginx uses as a request uri, or nil when it has none
func NginxUriArgs(name string, args []string) []string {
	if len(args) == 0 {
		return nil
	}

	switch name {
	case "rewrite":
		if len(args) < 2 || isNginxRedirectTarget(args[1]) {
			return nil
		}
		for _, flag := range args[2:] {
			if flag == "redirect" || flag == "permanent" {
				return nil
			}
		}
		return args[1:2]
	case "try_files", "index":
		return args
	case "add_before_body", "add_after_body", "auth_request", "mirror":
		if args[0] == "off" {
			return nil
		}
		return args[:1]
	case "error_page":
		target := args[len(args)-1]
		if isNginxRedirectTarget(target) {
			return nil
		}
		return []string{target}
	}

	return nil
}

// isNginxRedirectTarget returns whether a rewrite or error_page target sends the client to another url instead of handling a local uri
func isNginxRedirectTarget(value string) bool {
	for _, prefix := range []string{"http://", "https://", "$scheme://"} {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}

	return false
}

// NginxPathRules decides which variables a file path or uri target may use
type NginxPathRules struct {
	// AllowVariables allows variables and regex captures, which allow-variable-paths enables
	AllowVariables bool

	// Captures records which numbered regex captures are safe
	Captures NginxCaptures
}

// CheckNginxUriVariables returns an error if a value has a . or .. segment, also when percent encoded or once its
// variables are removed or replaced by a slash, or uses a variable or capture the rules do not allow
func CheckNginxUriVariables(name string, value string, rules NginxPathRules) error {
	path := NginxUriPath(value)
	for _, candidate := range []string{path, WithoutNginxVariables(path, ""), WithoutNginxVariables(path, "/")} {
		if hasNginxDotSegmentDecoded(candidate) {
			return fmt.Errorf("%s may not use a . or .. path segment, also next to a variable", name)
		}
	}

	variables := NginxVariables(value)
	if len(variables) > 0 && !rules.AllowVariables {
		return fmt.Errorf("%s may not use variables or regex captures unless allow-variable-paths is enabled", name)
	}

	for _, variable := range variables {
		if IsNginxCaptureVariable(variable) {
			if rules.Captures.Unsafe {
				return fmt.Errorf("%s may not use the $%s variable when an if condition captures from another variable", name, variable)
			}
			if !rules.Captures.IsSafe(NginxCaptureGroup(variable)) {
				return fmt.Errorf("%s may not use the $%s variable unless every regex in the config can be checked and each one that sets it captures inside one path segment that is never only . or .., such as ([a-z0-9_-]+)", name, variable)
			}
			continue
		}

		if !IsSafeNginxPathVariable(variable) {
			return fmt.Errorf("%s may not use the $%s variable", name, variable)
		}
	}

	return nil
}

// NginxUriPath returns the part of a uri before its query string, which nginx splits off at the first ?
func NginxUriPath(value string) string {
	if index := strings.Index(value, "?"); index >= 0 {
		return value[:index]
	}
	return value
}

// CheckNginxSlashArgs returns an error if an argument that starts with / has a . or .. segment before its query string,
// also when percent encoded. It covers every directive that takes a uri, including ones the other rules do not know
func CheckNginxSlashArgs(name string, args []string) error {
	for _, arg := range args {
		if strings.HasPrefix(arg, "/") && hasNginxDotSegmentDecoded(NginxUriPath(arg)) {
			return fmt.Errorf("%s may not use a . or .. path segment", name)
		}
	}
	return nil
}

// CheckNginxServerName returns an error if a server_name argument contains a /, since nginx uses the
// server name as $host for requests without a Host header
func CheckNginxServerName(args []string) error {
	for _, arg := range args {
		if !strings.HasPrefix(arg, "~") && strings.Contains(arg, "/") {
			return fmt.Errorf("server_name %s may not contain a /", arg)
		}
	}
	return nil
}

// NginxSkipsSlashArgCheck returns whether a directive's arguments starting with / are not request uris: file
// paths that other rules check, location and if patterns, and server names
func NginxSkipsSlashArgCheck(name string) bool {
	if NginxServeDirectives[name] || NginxReadDirectives[name] || NginxLogDirectives[name] || NginxCacheDirectives[name] {
		return true
	}
	switch name {
	case "include", "location", "if", "server_name", "auth_basic_user_file":
		return true
	}
	return false
}

// WithoutNginxVariables returns a value with every variable, including numbered captures, replaced
func WithoutNginxVariables(value string, replacement string) string {
	return nginxVariableRegex.ReplaceAllLiteralString(value, replacement)
}

// hasNginxDotSegmentDecoded returns whether a path has a . or .. segment, reading %2e as a dot
func hasNginxDotSegmentDecoded(value string) bool {
	return HasNginxDotSegment(strings.ReplaceAll(strings.ToLower(value), "%2e", "."))
}

// NginxIfCondition returns the condition of an if directive with its parentheses removed, as ngx_http_rewrite_if removes them:
// a leading ( is removed from the first argument, or the argument dropped when it is only (, and the same for a trailing ) on the last
func NginxIfCondition(args []string) []string {
	condition := append([]string{}, args...)
	if len(condition) == 0 || !strings.HasPrefix(condition[0], "(") {
		return condition
	}

	if condition[0] == "(" {
		condition = condition[1:]
	} else {
		condition[0] = condition[0][1:]
	}

	if len(condition) == 0 {
		return condition
	}

	last := len(condition) - 1
	if condition[last] == ")" {
		condition = condition[:last]
	} else if strings.HasSuffix(condition[last], ")") {
		condition[last] = strings.TrimSuffix(condition[last], ")")
	}

	return condition
}

// NginxIfSetsUnsafeCaptures returns whether an if directive's arguments set regex captures from a variable that may hold parent path segments
func NginxIfSetsUnsafeCaptures(name string, args []string) bool {
	if name != "if" {
		return false
	}

	args = NginxIfCondition(args)
	if len(args) < 3 {
		return false
	}

	if args[1] != "~" && args[1] != "~*" && args[1] != "!~" && args[1] != "!~*" {
		return false
	}

	for _, variable := range NginxVariables(strings.TrimPrefix(args[0], "(")) {
		if !IsSafeNginxPathVariable(variable) || IsNginxCaptureVariable(variable) {
			return true
		}
	}

	return false
}

// HasNginxDotSegment returns whether a path has a . or .. segment
func HasNginxDotSegment(value string) bool {
	for _, segment := range strings.Split(value, "/") {
		if segment == "." || segment == ".." {
			return true
		}
	}

	return false
}

// NginxSpecialLogTargets are log targets that do not refer to a file in the nginx log directory
var NginxSpecialLogTargets = []string{"off", "/dev/null", "/dev/stdout", "/dev/stderr"}

// IsNginxSpecialLogTarget returns whether a log path value is a target that is not a file in the nginx log directory
func IsNginxSpecialLogTarget(value string) bool {
	for _, target := range NginxSpecialLogTargets {
		if value == target {
			return true
		}
	}

	return false
}

// ValidateNginxLogPath checks that a log path property value is a special target or a file inside the log directory
func ValidateNginxLogPath(key string, value string, logRoot string) error {
	if value == "" || IsNginxSpecialLogTarget(value) {
		return nil
	}

	if err := ValidateNginxPropertyValue(key, value); err != nil {
		return err
	}

	root := filepath.Clean(logRoot)
	if nginxHasParentSegment(value) || filepath.Clean(value) != value || !strings.HasPrefix(value, root+"/") {
		return fmt.Errorf("Invalid value for %s: must be off or a file in %s", key, root)
	}

	return nil
}

// IsScriptingNginxDirective returns whether a directive runs Lua or njs code in nginx worker processes
func IsScriptingNginxDirective(name string) bool {
	return strings.Contains(name, "_by_lua") || strings.HasPrefix(name, "js_")
}

// NginxDirectiveTargetsUnixSocket returns whether a directive sends requests to a unix socket
func NginxDirectiveTargetsUnixSocket(name string, args []string, parent string) bool {
	if len(args) == 0 {
		return false
	}

	if nginxSocketDirectives[name] || (name == "server" && parent == "upstream") {
		return strings.Contains(strings.ToLower(args[0]), "unix:")
	}

	return false
}

// NginxVariables returns the names of the variables referenced in a directive argument
func NginxVariables(value string) []string {
	var names []string
	for _, match := range nginxVariableRegex.FindAllStringSubmatch(value, -1) {
		names = append(names, strings.Trim(match[1], "{}"))
	}

	return names
}

// IsNginxCaptureVariable returns whether a variable name is a numeric regex capture
func IsNginxCaptureVariable(name string) bool {
	return nginxCaptureRegex.MatchString(name)
}

// IsSafeNginxPathVariable returns whether a variable cannot add parent path segments when used in a file path or uri
func IsSafeNginxPathVariable(name string) bool {
	return nginxSafePathVariables[name] || IsNginxCaptureVariable(name)
}
