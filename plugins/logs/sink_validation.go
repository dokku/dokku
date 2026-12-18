package logs

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode"
)

// VectorAppLogsDir is the directory app log files are mounted at inside the vector container
const VectorAppLogsDir = "/var/log/dokku/apps"

var (
	// unixAddressPattern matches a normalised string value naming a unix socket address
	unixAddressPattern = regexp.MustCompile(`^([a-z0-9.-]*\+)?unix[+:]`)

	// strftimePlain holds the strftime specifiers allowed without a pad flag
	strftimePlain = "YCymbBhdeaAwuUWGgVjDxFvHkIlPpMSfRTXrZzcstn+%"

	// strftimePadded holds the numeric strftime specifiers allowed after a pad flag
	strftimePadded = "YCymdewuUWGgVjHkIlMSs"

	// strftimeLong holds the multi-character strftime specifiers allowed without a pad flag
	strftimeLong = []string{":::z", "::z", ":z", "3f", "6f", "9f"}

	// cronPathTemplateFields maps the template fields allowed in a vector-cron-sink
	// file path to their worst-case rendering
	cronPathTemplateFields = map[string]string{
		"dokku_app":     "x",
		"dokku_cron_id": "",
	}
)

// validateAppVectorSink checks a parsed app-scoped sink against the options an
// app may set. key is the property being set, vector-sink or vector-cron-sink.
func validateAppVectorSink(appName string, key string, sink VectorSink) error {
	if err := validateSinkKeys(sink); err != nil {
		return err
	}

	if _, ok := sink["librdkafka_options"]; ok {
		return errors.New("Invalid vector sink, librdkafka_options may not be set for an app")
	}

	sinkType, _ := sink["type"].(string)
	switch sinkType {
	case "socket", "statsd":
		if err := validateSinkMode(sinkType, sink); err != nil {
			return err
		}
	case "file":
		if err := validateFileSinkPath(appName, key, sink["path"]); err != nil {
			return err
		}
	case "postgres":
		if err := validatePostgresEndpoint(sink["endpoint"]); err != nil {
			return err
		}
	}

	return validateNoUnixAddresses(sink)
}

// validateSinkKeys refuses any option name containing `$`, at any depth
func validateSinkKeys(value interface{}) error {
	switch typed := value.(type) {
	case VectorSink:
		return validateSinkKeys(map[string]interface{}(typed))
	case map[string]interface{}:
		for key, child := range typed {
			if strings.Contains(key, "$") {
				return errors.New("Invalid vector sink, option names may not contain $")
			}
			if err := validateSinkKeys(child); err != nil {
				return err
			}
		}
	case []interface{}:
		for _, child := range typed {
			if err := validateSinkKeys(child); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateSinkMode requires a socket or statsd sink to use tcp or udp, and to set no path
func validateSinkMode(sinkType string, sink VectorSink) error {
	mode, ok := sink["mode"].(string)
	if !ok || (mode != "tcp" && mode != "udp") {
		return fmt.Errorf("Invalid vector sink, %s sink mode must be tcp or udp", sinkType)
	}

	if _, ok := sink["path"]; ok {
		return fmt.Errorf("Invalid vector sink, %s sink path may not be set for an app", sinkType)
	}

	return nil
}

// validateFileSinkPath requires a file sink path inside the app's log directory,
// in clean form, using only allowed template fields and strftime specifiers, and
// with no segment that can render as empty, `.` or `..`
func validateFileSinkPath(appName string, key string, value interface{}) error {
	prefix := fmt.Sprintf("%s/%s/", VectorAppLogsDir, appName)
	filePath, ok := value.(string)
	if !ok || !strings.HasPrefix(filePath, prefix) {
		return fmt.Errorf("Invalid vector sink, file sink path must be within %s", prefix)
	}

	if path.Clean(filePath) != filePath {
		return errors.New("Invalid vector sink, file sink path must be in clean form, with no . or .. segments")
	}

	rendered, err := renderFilePathTemplates(key, filePath[len(prefix):])
	if err != nil {
		return err
	}

	rendered, err = renderStrftime(rendered)
	if err != nil {
		return err
	}

	for _, segment := range strings.Split(rendered, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return errors.New("Invalid vector sink, file sink path may not have a segment that renders as empty, . or ..")
		}
	}

	return nil
}

// renderFilePathTemplates replaces each template field in a file sink path
// with its worst-case rendering, refusing fields other than those allowed
// for key and any stray braces
func renderFilePathTemplates(key string, filePath string) (string, error) {
	if key != "vector-cron-sink" {
		if strings.Contains(filePath, "{{") || strings.Contains(filePath, "}}") {
			return "", errors.New("Invalid vector sink, file sink path may not use template fields in vector-sink")
		}
		return filePath, nil
	}

	templateError := errors.New("Invalid vector sink, file sink path may only use the dokku_app and dokku_cron_id template fields")
	var rendered strings.Builder
	rest := filePath
	for {
		start := strings.Index(rest, "{{")
		end := strings.Index(rest, "}}")
		if start == -1 {
			if end != -1 {
				return "", templateError
			}
			rendered.WriteString(rest)
			return rendered.String(), nil
		}
		if end != -1 && end < start {
			return "", templateError
		}

		closing := strings.Index(rest[start+2:], "}}")
		if closing == -1 {
			return "", templateError
		}
		field := strings.TrimSpace(rest[start+2 : start+2+closing])
		value, ok := cronPathTemplateFields[field]
		if !ok {
			return "", templateError
		}

		rendered.WriteString(rest[:start])
		rendered.WriteString(value)
		rest = rest[start+2+closing+2:]
	}
}

// renderStrftime replaces each strftime specifier in a file sink path with
// `x`, refusing specifiers outside the allowed set
func renderStrftime(filePath string) (string, error) {
	specifierError := errors.New("Invalid vector sink, file sink path has an unsupported strftime specifier")
	var rendered strings.Builder
	for i := 0; i < len(filePath); i++ {
		if filePath[i] != '%' {
			rendered.WriteByte(filePath[i])
			continue
		}

		rest := filePath[i+1:]
		length := strftimeSpecifierLength(rest)
		if length == 0 {
			return "", specifierError
		}

		rendered.WriteByte('x')
		i += length
	}
	return rendered.String(), nil
}

// strftimeSpecifierLength returns the length of the allowed strftime
// specifier at the start of rest, which follows a `%`, or 0 if there is none
func strftimeSpecifierLength(rest string) int {
	if rest == "" {
		return 0
	}

	if strings.ContainsRune("-_0", rune(rest[0])) {
		if len(rest) > 1 && strings.IndexByte(strftimePadded, rest[1]) != -1 {
			return 2
		}
		return 0
	}

	for _, long := range strftimeLong {
		if strings.HasPrefix(rest, long) {
			return len(long)
		}
	}

	if strings.IndexByte(strftimePlain, rest[0]) != -1 {
		return 1
	}

	return 0
}

// validatePostgresEndpoint requires a postgres endpoint that names a network
// host, has a well-formed query, and sets no socket path as a host
func validatePostgresEndpoint(value interface{}) error {
	endpoint, ok := value.(string)
	if !ok {
		return errors.New("Invalid vector sink, postgres endpoint must be a valid url")
	}

	u, err := url.Parse(endpoint)
	if err != nil {
		return errors.New("Invalid vector sink, postgres endpoint must be a valid url")
	}

	if u.Hostname() == "" {
		return errors.New("Invalid vector sink, postgres endpoint must name a network host")
	}

	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return errors.New("Invalid vector sink, postgres endpoint query must be well formed")
	}

	for _, host := range query["host"] {
		if strings.HasPrefix(host, "/") {
			return errors.New("Invalid vector sink, postgres endpoint host may not be a socket path")
		}
	}

	return nil
}

// validateNoUnixAddresses refuses any string value, at any depth, that names a
// unix socket address once whitespace and control characters are removed
func validateNoUnixAddresses(value interface{}) error {
	switch typed := value.(type) {
	case VectorSink:
		return validateNoUnixAddresses(map[string]interface{}(typed))
	case map[string]interface{}:
		for _, child := range typed {
			if err := validateNoUnixAddresses(child); err != nil {
				return err
			}
		}
	case []interface{}:
		for _, child := range typed {
			if err := validateNoUnixAddresses(child); err != nil {
				return err
			}
		}
	case string:
		normalised := strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) || unicode.IsControl(r) {
				return -1
			}
			return unicode.ToLower(r)
		}, typed)
		if unixAddressPattern.MatchString(normalised) {
			return errors.New("Invalid vector sink, unix socket addresses may not be used for an app")
		}
	}
	return nil
}
