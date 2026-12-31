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

// validationPortLimit is the first port that a user other than root may bind
const validationPortLimit = 1024

// validationPortOffsets are the offsets tried, in order, for moving listen ports below 1024 in a validation config.
// nginx binds listen addresses while testing, so ports below 1024 have to move, and the first offset that moves no port onto one the config already uses is taken
var validationPortOffsets = []int{60000, 59000, 58000, 57000, 56000, 55000, 54000, 53000, 52000, 51000, 50000}

// validationDefaultPort is the port nginx listens on when a listen address names no port
const validationDefaultPort = 80

// validationDroppedDirectives are directives removed from a validation config, since the test sets the pid file itself and runs without root
var validationDroppedDirectives = map[string]bool{
	"pid":  true,
	"user": true,
}

// validationRewriter holds the state shared while rewriting the directives of one validation config
type validationRewriter struct {
	// workDir is the directory cache and temp paths are moved into
	workDir string

	// portOffset is added to listen ports below 1024
	portOffset int

	// paths maps each cleaned cache or temp path to the directory it was moved to
	paths map[string]string
}

// WriteValidationConfig writes a copy of an nginx config, with its included files inlined,
// that nginx can test without root: log files are replaced with /dev/null, cache and temp
// directories are moved inside workDir, listen ports below 1024 are moved to unprivileged
// ports, and the user and pid directives are removed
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

	parsed := payload.Config[0].Parsed
	offset, err := validationPortOffset(parsed)
	if err != nil {
		return err
	}

	rewriter := validationRewriter{
		workDir:    workDir,
		portOffset: offset,
		paths:      map[string]string{},
	}

	directives := crossplane.Directives{{Directive: "error_log", Args: []string{validationNullLog}}}
	directives = append(directives, rewriter.rewrite(parsed)...)

	var output strings.Builder
	writeValidationDirectives(&output, directives, 0)

	return os.WriteFile(outputPath, []byte(output.String()), 0600)
}

// rewrite returns a copy of a list of directives with host paths replaced, listen ports moved and dropped directives removed
func (r *validationRewriter) rewrite(directives crossplane.Directives) crossplane.Directives {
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

		switch {
		case copied.Directive == "error_log" && len(copied.Args) > 0:
			copied.Args[0] = validationNullLog
		case copied.Directive == "access_log" && len(copied.Args) > 0 && copied.Args[0] != "off":
			copied.Args[0] = validationNullLog
		case copied.Directive == "listen" && len(copied.Args) > 0:
			copied.Args[0] = validationListenAddress(copied.Args[0], r.portOffset)
		case validationPathDirectives[copied.Directive] && len(copied.Args) > 0:
			copied.Args[0] = r.movedPath(copied.Args[0])
		}

		if directive.Block != nil {
			copied.Block = r.rewrite(directive.Block)
		}

		rewritten = append(rewritten, &copied)
	}

	return rewritten
}

// movedPath returns the work directory path a cache or temp path is moved to, reusing it for every directive naming the same path
func (r *validationRewriter) movedPath(path string) string {
	key := filepath.Clean(path)
	if moved, ok := r.paths[key]; ok {
		return moved
	}

	moved := filepath.Join(r.workDir, fmt.Sprintf("path-%d", len(r.paths)+1))
	r.paths[key] = moved
	return moved
}

// validationPortOffset returns the first offset in validationPortOffsets that moves no listen port below 1024 onto a port the config already listens on
func validationPortOffset(directives crossplane.Directives) (int, error) {
	used := map[int]bool{}
	collectListenPorts(directives, used)

	for _, offset := range validationPortOffsets {
		clashes := false
		for port := range used {
			if port < validationPortLimit && used[port+offset] {
				clashes = true
				break
			}
		}

		if !clashes {
			return offset, nil
		}
	}

	return 0, errors.New("unable to find unused ports for the listen addresses below 1024")
}

// collectListenPorts records every numeric port named by a listen directive in a list of directives and their blocks
func collectListenPorts(directives crossplane.Directives, used map[int]bool) {
	for _, directive := range directives {
		if directive.IsMapBlockParameter {
			continue
		}

		if directive.Directive == "listen" && len(directive.Args) > 0 {
			if port, ok := listenPort(directive.Args[0]); ok {
				used[port] = true
			}
		}

		collectListenPorts(directive.Block, used)
	}
}

// listenPort returns the numeric port a listen address uses, reporting whether it uses one
func listenPort(address string) (int, bool) {
	if strings.HasPrefix(address, "unix:") {
		return 0, false
	}

	_, port, _ := splitListenAddress(address)
	if port == "" {
		return validationDefaultPort, true
	}

	number, err := strconv.Atoi(port)
	if err != nil || number < 1 {
		return 0, false
	}

	return number, true
}

// validationListenAddress returns a listen address with a port below 1024 moved up by offset.
// nginx ignores addresses already in use while testing, so the moved port only has to stay distinct from the others in the config
func validationListenAddress(address string, offset int) string {
	number, ok := listenPort(address)
	if !ok || number >= validationPortLimit {
		return address
	}

	host, _, hasHost := splitListenAddress(address)
	moved := strconv.Itoa(number + offset)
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

// writeValidationDirectives writes a list of directives and their blocks as nginx configuration
func writeValidationDirectives(output *strings.Builder, directives crossplane.Directives, depth int) {
	lua := &crossplane.Lua{}
	margin := strings.Repeat("    ", depth)
	for _, directive := range directives {
		output.WriteString(margin)

		if strings.HasSuffix(directive.Directive, "_by_lua_block") && directive.Block == nil && len(directive.Args) > 0 {
			output.WriteString(lua.Build(directive))
			output.WriteString("\n")
			continue
		}

		output.WriteString(validationQuote(directive.Directive))

		args := make([]string, 0, len(directive.Args))
		for _, arg := range directive.Args {
			args = append(args, validationQuote(arg))
		}

		if directive.Directive == "if" {
			output.WriteString(" (" + strings.Join(args, " ") + ")")
		} else if len(args) > 0 {
			output.WriteString(" " + strings.Join(args, " "))
		}

		if !directive.IsBlock() {
			output.WriteString(";\n")
			continue
		}

		output.WriteString(" {\n")
		writeValidationDirectives(output, directive.Block, depth+1)
		output.WriteString(margin + "}\n")
	}
}

// validationQuote quotes an argument when nginx would not read it back unchanged without quotes.
// crossplane leaves arguments starting with # unquoted, which nginx reads as the start of a comment
func validationQuote(arg string) string {
	quoted := crossplane.Enquote(arg)
	if quoted == arg && strings.HasPrefix(arg, "#") {
		return `"` + arg + `"`
	}

	return quoted
}
