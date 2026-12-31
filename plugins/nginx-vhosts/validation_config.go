package nginxvhosts

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	crossplane "github.com/nginxinc/nginx-go-crossplane"
)

// validationNullLog is the log target written in place of every log file in a validation config
const validationNullLog = "/dev/null"

// validationLogDirectives are directives whose first argument is a log file nginx opens while loading a config
var validationLogDirectives = map[string]bool{
	"access_log": true,
	"error_log":  true,
}

// validationPathDirectives are directives whose first argument is a directory nginx creates, and changes the owner of when running as root, while loading a config
var validationPathDirectives = map[string]bool{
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

// validationPortOffset is added to listen ports below 1024 in a validation config, since nginx binds listen addresses while testing and only root may bind those ports
const validationPortOffset = 60000

// validationDefaultPort is the port nginx listens on when a listen address names no port
const validationDefaultPort = 80

// validationDroppedDirectives are directives removed from a validation config, since the test sets the pid file itself and runs without root
var validationDroppedDirectives = map[string]bool{
	"pid":  true,
	"user": true,
}

// WriteValidationConfig writes a copy of an nginx config, with its included files inlined,
// that nginx can test without root: log files are replaced with /dev/null, cache and temp
// directories are moved inside workDir, and the user and pid directives are removed
func WriteValidationConfig(configPath string, outputPath string, workDir string) error {
	if !filepath.IsAbs(workDir) {
		return fmt.Errorf("work directory %s is not an absolute path", workDir)
	}

	payload, err := crossplane.Parse(configPath, &crossplane.ParseOptions{
		CombineConfigs:            true,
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

	if len(payload.Config) != 1 {
		return fmt.Errorf("unable to combine %s into a single config", configPath)
	}

	config := payload.Config[0]
	counter := 0
	config.Parsed = rewriteValidationDirectives(config.Parsed, workDir, &counter)

	var output strings.Builder
	err = crossplane.Build(&output, config, &crossplane.BuildOptions{
		Builders: []crossplane.RegisterBuilder{(&crossplane.Lua{}).RegisterBuilder()},
	})
	if err != nil {
		return fmt.Errorf("unable to build validation config: %w", err)
	}
	output.WriteString("\n")

	return os.WriteFile(outputPath, []byte(output.String()), 0600)
}

// rewriteValidationDirectives returns a copy of a list of directives with host paths replaced and dropped directives removed
func rewriteValidationDirectives(directives crossplane.Directives, workDir string, counter *int) crossplane.Directives {
	rewritten := crossplane.Directives{}
	for _, directive := range directives {
		if directive.IsMapBlockParameter {
			rewritten = append(rewritten, directive)
			continue
		}

		if validationDroppedDirectives[directive.Directive] {
			continue
		}

		copied := *directive
		copied.Args = append([]string{}, directive.Args...)
		copied.Includes = nil

		if validationLogDirectives[copied.Directive] && len(copied.Args) > 0 && copied.Args[0] != "off" {
			copied.Args[0] = validationNullLog
		}

		if copied.Directive == "listen" && len(copied.Args) > 0 {
			copied.Args[0] = validationListenAddress(copied.Args[0])
		}

		if validationPathDirectives[copied.Directive] && len(copied.Args) > 0 {
			*counter++
			copied.Args[0] = filepath.Join(workDir, fmt.Sprintf("path-%d", *counter))
		}

		if directive.Block != nil {
			copied.Block = rewriteValidationDirectives(directive.Block, workDir, counter)
		}

		rewritten = append(rewritten, &copied)
	}

	return rewritten
}

// validationListenAddress returns a listen address with a port below 1024 moved to an unprivileged port.
// nginx ignores addresses already in use while testing, so the moved port only has to stay distinct from the others in the config
func validationListenAddress(address string) string {
	if strings.HasPrefix(address, "unix:") {
		return address
	}

	host, port, hasHost := splitListenAddress(address)
	if port == "" {
		port = strconv.Itoa(validationDefaultPort)
	}

	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number >= 1024 {
		return address
	}

	moved := strconv.Itoa(number + validationPortOffset)
	if !hasHost {
		return moved
	}

	return host + ":" + moved
}

// splitListenAddress splits a listen address into its host and port, reporting whether it names a host
func splitListenAddress(address string) (string, string, bool) {
	if strings.HasPrefix(address, "[") {
		end := strings.Index(address, "]")
		if end < 0 {
			return address, "", true
		}

		rest := address[end+1:]
		if strings.HasPrefix(rest, ":") {
			return address[:end+1], rest[1:], true
		}
		return address[:end+1], "", true
	}

	if index := strings.LastIndex(address, ":"); index >= 0 {
		return address[:index], address[index+1:], true
	}

	if _, err := strconv.Atoi(address); err == nil {
		return "", address, false
	}

	return address, "", true
}
