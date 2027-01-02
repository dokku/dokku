package dockeroptions

import (
	"encoding/csv"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/dokku/plugins/common/shellwords"
)

// optionPair is a single flag and its value as a docker, buildx or builder
// command line parser would read it from a stored option
type optionPair struct {
	name     string
	value    string
	hasValue bool
}

// shortBooleanFlags are the docker run single-letter flags that take no value
var shortBooleanFlags = map[byte]bool{
	'd': true,
	'i': true,
	't': true,
	'P': true,
	'q': true,
}

// shortValueFlags maps the docker run single-letter flags that take a value
// to their long names
var shortValueFlags = map[byte]string{
	'a': "--attach",
	'c': "--cpu-shares",
	'e': "--env",
	'h': "--hostname",
	'l': "--label",
	'm': "--memory",
	'p': "--publish",
	'u': "--user",
	'v': "--volume",
	'w': "--workdir",
}

// rootOnlyOptions are options that only root on the Dokku server may add
var rootOnlyOptions = map[string]bool{
	"--allow":                  true,
	"--builder":                true,
	"--cache":                  true,
	"--cap-add":                true,
	"--cgroup-parent":          true,
	"--cidfile":                true,
	"--docker-host":            true,
	"--docker-tls-verify":      true,
	"--env-file":               true,
	"--label-file":             true,
	"--lifecycle-image":        true,
	"--mount":                  true,
	"--privileged":             true,
	"--runtime":                true,
	"--secret":                 true,
	"--ssh":                    true,
	"--trust-builder":          true,
	"--trust-extra-buildpacks": true,
	"--use-api-socket":         true,
	"--userns-host":            true,
	"--volume-driver":          true,
	"--volumes-from":           true,
}

// valueCheckedOptions maps options that root only needs to add for some
// values to the check that reports whether a value is allowed for other callers
var valueCheckedOptions = map[string]func(value string) bool{
	"--network":        allowedNetworkValue,
	"--net":            allowedNetworkValue,
	"--ipc":            allowedSharedNamespaceValue,
	"--pid":            allowedSharedNamespaceValue,
	"--uts":            allowedHostNamespaceValue,
	"--userns":         allowedHostNamespaceValue,
	"--cgroupns":       allowedHostNamespaceValue,
	"--volume":         allowedVolumeValue,
	"--security-opt":   allowedSecurityOptValue,
	"--cache-to":       allowedBuildCacheValue,
	"--cache-from":     allowedBuildCacheValue,
	"--buildpack":      allowedBuildpackListValue,
	"-b":               allowedBuildpackListValue,
	"--pre-buildpack":  allowedBuildpackValue,
	"--post-buildpack": allowedBuildpackValue,
	"--extension":      allowedBuildpackListValue,
}

// validateOptionHostAccess refuses an option that reaches the Dokku host,
// such as a bind mount, a host namespace or a host file read by the docker
// CLI or a builder, unless the command is run by root on the Dokku server
func validateOptionHostAccess(option string) error {
	if common.IsRootCaller() {
		return nil
	}

	fields, err := shellwords.Split(option)
	if err != nil {
		return fmt.Errorf("Unable to parse docker option: %s", err.Error())
	}

	for _, group := range groupOptionTokens(fields) {
		for _, pair := range optionPairsFromGroup(group) {
			if err := validateOptionPair(pair); err != nil {
				return err
			}
		}
	}

	return nil
}

// validateOptionPair checks one flag and its value against the options that
// only root may add
func validateOptionPair(pair optionPair) error {
	if rootOnlyOptions[pair.name] || strings.HasPrefix(pair.name, "--device") {
		return rootOnlyOptionError(pair.name)
	}

	check, ok := valueCheckedOptions[pair.name]
	if !ok {
		return nil
	}

	if !pair.hasValue || !check(pair.value) {
		return rootOnlyOptionError(pair.name)
	}

	return nil
}

// rootOnlyOptionError returns the error for an option that only root may add
func rootOnlyOptionError(name string) error {
	return fmt.Errorf("The %s option can only be added as root on the Dokku server", name)
}

// optionPairsFromGroup returns every flag and value a group of option tokens
// may be read as. A long flag is read as `--name value` or `--name=value`. A
// short flag is read both the way docker reads a bundle of single-letter
// flags, such as `-itv /:/h`, and the way the builder option filters read a
// single-letter name followed by `=value` or the next token.
func optionPairsFromGroup(group []string) []optionPair {
	if len(group) == 0 {
		return nil
	}

	head := group[0]
	next := ""
	hasNext := len(group) > 1
	if hasNext {
		next = group[1]
	}

	if strings.HasPrefix(head, "--") {
		if name, value, ok := strings.Cut(head, "="); ok {
			return []optionPair{{name: name, value: value, hasValue: true}}
		}
		return []optionPair{{name: head, value: next, hasValue: hasNext}}
	}

	if !strings.HasPrefix(head, "-") || len(head) < 2 {
		return nil
	}

	pairs := []optionPair{}

	filterName, filterValue, hasEquals := strings.Cut(head, "=")
	if len(filterName) == 2 {
		pair := optionPair{name: normalizeShortName(filterName), value: next, hasValue: hasNext}
		if hasEquals {
			pair.value = filterValue
			pair.hasValue = true
		}
		pairs = append(pairs, pair)
	}

	shorthands := head[1:]
	for index := 0; index < len(shorthands); index++ {
		letter := shorthands[index]
		if shortBooleanFlags[letter] {
			continue
		}

		name, ok := shortValueFlags[letter]
		if !ok {
			break
		}

		rest := strings.TrimPrefix(shorthands[index+1:], "=")
		if rest != "" {
			pairs = append(pairs, optionPair{name: name, value: rest, hasValue: true})
		} else {
			pairs = append(pairs, optionPair{name: name, value: next, hasValue: hasNext})
		}
		break
	}

	return pairs
}

// normalizeShortName maps a single-letter flag to its docker long name,
// keeping `-b` as is since the builders read it as different options
func normalizeShortName(name string) string {
	if name == "-b" {
		return name
	}

	if long, ok := shortValueFlags[name[1]]; ok {
		return long
	}

	return name
}

// readFields splits a value into fields using the CSV rules docker, buildx
// and pack apply to structured option values. A value that cannot be parsed,
// or a field that still holds the separator after parsing, is reported as not
// ok so that the caller refuses it.
func readFields(value string, separator rune) ([]string, bool) {
	reader := csv.NewReader(strings.NewReader(value))
	reader.Comma = separator
	fields, err := reader.Read()
	if err != nil {
		return nil, false
	}

	for _, field := range fields {
		if strings.ContainsRune(field, separator) {
			return nil, false
		}
	}

	return fields, true
}

// readKeyValueFields parses a structured option value into lowercased keys
// and their values. A field with whitespace around its key or value is
// refused, since buildx does not trim it and would read the field as a
// different key than this check does.
func readKeyValueFields(value string, separator rune) (map[string]string, bool) {
	fields, ok := readFields(value, separator)
	if !ok {
		return nil, false
	}

	result := map[string]string{}
	for _, field := range fields {
		key, fieldValue, _ := strings.Cut(field, "=")
		if key != strings.TrimSpace(key) || fieldValue != strings.TrimSpace(fieldValue) {
			return nil, false
		}
		result[strings.ToLower(key)] = fieldValue
	}

	return result, true
}

// isHostOrContainerMode reports whether a namespace value shares the host's
// namespace or another container's
func isHostOrContainerMode(value string) bool {
	mode := strings.ToLower(strings.TrimSpace(value))
	return mode == "host" || strings.HasPrefix(mode, "container:")
}

// allowedNetworkValue reports whether a --network value is allowed, reading
// both the plain network name and the `name=` field of the long form
func allowedNetworkValue(value string) bool {
	if !strings.Contains(value, "=") {
		return !isHostOrContainerMode(value)
	}

	fields, ok := readKeyValueFields(value, ',')
	if !ok {
		return false
	}

	return !isHostOrContainerMode(fields["name"])
}

// allowedSharedNamespaceValue reports whether an --ipc or --pid value is allowed
func allowedSharedNamespaceValue(value string) bool {
	return !isHostOrContainerMode(value)
}

// allowedHostNamespaceValue reports whether a --uts, --userns or --cgroupns value is allowed
func allowedHostNamespaceValue(value string) bool {
	return strings.ToLower(strings.TrimSpace(value)) != "host"
}

// allowedVolumeValue reports whether a --volume value is allowed. Only an
// anonymous volume, given as a single container path, is allowed.
func allowedVolumeValue(value string) bool {
	return !strings.Contains(value, ":")
}

// allowedSecurityOptValue reports whether a --security-opt value is allowed
func allowedSecurityOptValue(value string) bool {
	switch strings.TrimSpace(value) {
	case "no-new-privileges", "no-new-privileges:true", "no-new-privileges=true":
		return true
	}

	return false
}

// allowedBuildCacheValue reports whether a --cache-to or --cache-from value
// is allowed. Only image references and registry or inline caches are
// allowed, since other cache types read or write host paths or load
// credentials on the host.
func allowedBuildCacheValue(value string) bool {
	if !strings.Contains(value, "=") {
		return true
	}

	fields, ok := readKeyValueFields(value, ',')
	if !ok {
		return false
	}

	switch strings.ToLower(fields["type"]) {
	case "", "registry", "inline":
		return true
	}

	return false
}

// allowedBuildpackListValue reports whether every reference in a
// comma-separated list of buildpacks or extensions is allowed. The list is read
// with the same CSV rules as pack.
func allowedBuildpackListValue(value string) bool {
	references, ok := readFields(value, ',')
	if !ok {
		return false
	}

	for _, reference := range references {
		if !allowedBuildpackValue(reference) {
			return false
		}
	}

	return true
}

// allowedBuildpackValue reports whether a buildpack or extension reference is
// allowed. References to paths outside of the app source are refused, both as
// given and once percent-decoded.
func allowedBuildpackValue(value string) bool {
	return !isOutsideSourcePath(value) && !isOutsideSourcePath(percentDecode(value))
}

// percentEncodedByte matches a valid percent-encoded byte
var percentEncodedByte = regexp.MustCompile(`%[0-9A-Fa-f]{2}`)

// percentDecode decodes the valid percent-encoded bytes of a value once. Any
// other percent sign is kept, as in the format of a date command.
func percentDecode(value string) string {
	return percentEncodedByte.ReplaceAllStringFunc(value, func(encoded string) string {
		decoded, err := url.PathUnescape(encoded)
		if err != nil {
			return encoded
		}
		return decoded
	})
}

// isOutsideSourcePath reports whether a reference is an absolute path, a path
// in a home directory or a file url, or has a parent directory segment
func isOutsideSourcePath(value string) bool {
	reference := strings.TrimSpace(value)
	if strings.HasPrefix(reference, "/") || strings.HasPrefix(reference, "~") || strings.HasPrefix(strings.ToLower(reference), "file:") {
		return true
	}

	return slices.Contains(strings.Split(reference, "/"), "..")
}
