package dockeroptions

import (
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/dokku/plugins/common/shellwords"
)

// DefaultProcessType is the sentinel process-type key used for options that
// apply to every container in an app (i.e. options not scoped to a specific
// Procfile process type).
const DefaultProcessType = "_default_"

// SplitOptionString shell-tokenizes input, groups tokens on flag boundaries,
// and returns one re-serialized option per group. Tokenization honors quotes
// for word boundaries but performs no expansion, so parameter expansions,
// command substitutions, and other shell metacharacters are stored verbatim
// and passed through to the container as written (the bash scheduler splits
// them the same way, without expansion). A docker-options subcommand flag
// (currently just --process) that lands inside the option content - because
// the user typed it after the app name, where pflag's SetInterspersed(false)
// hands it back as positional - is lifted into the returned processes slice
// rather than stored as a docker option. The caller merges those processes
// with whatever pflag already captured. Empty or whitespace-only input returns
// empty slices.
func SplitOptionString(input string) (options []string, processes []string, err error) {
	if strings.TrimSpace(input) == "" {
		return nil, nil, nil
	}

	fields, err := shellwords.Split(input)
	if err != nil {
		return nil, nil, fmt.Errorf("Unable to parse docker option: %s", err.Error())
	}

	for _, group := range groupOptionTokens(fields) {
		head := group[0]
		if head == "--process" {
			if len(group) < 2 {
				return nil, nil, fmt.Errorf("--process requires a value")
			}
			if len(group) > 2 {
				return nil, nil, fmt.Errorf("--process accepts a single value, got %d", len(group)-1)
			}
			processes = append(processes, group[1])
			continue
		}
		if strings.HasPrefix(head, "--process=") {
			if len(group) > 1 {
				return nil, nil, fmt.Errorf("--process=value cannot be followed by additional tokens")
			}
			processes = append(processes, head[len("--process="):])
			continue
		}
		options = append(options, joinShellTokens(group))
	}

	return options, processes, nil
}

// groupOptionTokens groups shell words on flag boundaries so each group holds
// one flag and the values that follow it. A group is emitted for every token
// that looks like a flag, meaning `--build-arg X=Y --link a` yields
// [["--build-arg" "X=Y"] ["--link" "a"]]. Tokens preceding the first flag stay
// in the leading group so malformed input is never silently dropped.
func groupOptionTokens(fields []string) [][]string {
	var groups [][]string
	var current []string
	for _, tok := range fields {
		if isFlagToken(tok) && len(current) > 0 {
			groups = append(groups, current)
			current = nil
		}
		current = append(current, tok)
	}
	if len(current) > 0 {
		groups = append(groups, current)
	}
	return groups
}

// canonicalOptionsFromLine re-serializes a stored option line into the
// canonical, shell-quoted form `docker-options:add` produces, splitting it on
// flag boundaries so a line carrying several flags becomes one entry per flag.
// Unlike SplitOptionString it never lifts `--process`: a stored line is data
// rather than command-line input.
//
// The line is returned unchanged when it cannot be parsed, or when the parser
// stops before consuming all of it - a line whose tail begins with an unquoted
// `#` reads as a shell comment, and dropping it would lose stored data.
func canonicalOptionsFromLine(line string) []string {
	fields, end, err := shellwords.SplitWithEnd(line)
	if err != nil || end < len(strings.TrimRight(line, " \t")) {
		return []string{line}
	}

	groups := groupOptionTokens(fields)
	options := make([]string, 0, len(groups))
	for _, group := range groups {
		options = append(options, joinShellTokens(group))
	}
	return options
}

// optionsEqual reports whether two option strings denote the same docker
// option. Exact equality short-circuits; otherwise both sides are
// shell-tokenized without expansion and compared word by word, so an option
// held in a non-canonical form - drained verbatim out of a pre-0.38.25
// DOCKER_OPTIONS_<PHASE> file, or written directly by another plugin - still
// matches the canonically re-serialized string the CLI builds. Input that
// cannot be parsed never matches.
func optionsEqual(stored string, option string) bool {
	if stored == option {
		return true
	}

	storedFields, err := shellwords.Split(stored)
	if err != nil {
		return false
	}

	optionFields, err := shellwords.Split(option)
	if err != nil {
		return false
	}

	return slices.Equal(storedFields, optionFields)
}

// isFlagToken reports whether tok looks like a CLI flag (long or short) rather
// than a value. Treating any token that begins with `-` and has more than one
// character as a flag matches docker's flag conventions and avoids the need
// for a per-flag whitelist.
func isFlagToken(tok string) bool {
	return len(tok) > 1 && tok[0] == '-'
}

// joinShellTokens joins tokens into a single string suitable for storage,
// shell-quoting any token that contains characters the bash scheduler's
// `eval` re-tokenization would interpret. The stored line round-trips through
// `eval set -- "$line"` back to the original token slice.
func joinShellTokens(tokens []string) string {
	parts := make([]string, len(tokens))
	for i, tok := range tokens {
		parts[i] = quoteShellArg(tok)
	}
	return strings.Join(parts, " ")
}

// quoteShellArg returns s wrapped in single quotes when it contains characters
// the shell would otherwise interpret (whitespace, quotes, expansion sigils,
// globs, redirections, etc.). Embedded single quotes are escaped with the
// standard close-escape-open sequence:
//
//	'\''
//
// Tokens free of such characters are returned verbatim so the stored
// representation stays human-readable for the common case.
func quoteShellArg(s string) string {
	if s == "" {
		return "''"
	}
	if !needsShellQuoting(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func needsShellQuoting(s string) bool {
	for _, r := range s {
		switch r {
		case ' ', '\t', '\n', '"', '\'', '$', '`', '\\',
			'*', '?', '[', ']', '<', '>', '|', '&', ';',
			'(', ')', '{', '}', '!', '#', '~':
			return true
		}
	}
	return false
}

func propertyKey(processType, phase string) string {
	if processType == "" {
		processType = DefaultProcessType
	}
	return fmt.Sprintf("%s.%s", processType, phase)
}

// SetDockerOptionForPhases sets a `--name=value` option in the default scope
// for the specified phases, replacing any existing entry with the same name.
func SetDockerOptionForPhases(appName string, phases []string, name string, value string) error {
	return SetDockerOptionForProcessPhases(appName, []string{DefaultProcessType}, phases, name, value)
}

// SetDockerOptionForProcessPhases sets a `--name=value` option for the specified
// process types and phases, replacing any existing entry with the same name.
func SetDockerOptionForProcessPhases(appName string, processTypes []string, phases []string, name string, value string) error {
	return updateDockerOptionsForProcessPhases(appName, processTypes, phases, func(options []string) []string {
		newOptions := []string{}
		for _, option := range options {
			if strings.HasPrefix(option, fmt.Sprintf("--%s=", name)) {
				continue
			}
			newOptions = append(newOptions, option)
		}

		return append(newOptions, fmt.Sprintf("--%s=%s", name, value))
	})
}

// AddDockerOptionToPhases adds an option to the default scope for the specified phases.
func AddDockerOptionToPhases(appName string, phases []string, option string) error {
	return AddDockerOptionToProcessPhases(appName, []string{DefaultProcessType}, phases, option)
}

// AddDockerOptionToProcessPhases adds an option to the specified process types and phases.
func AddDockerOptionToProcessPhases(appName string, processTypes []string, phases []string, option string) error {
	return updateDockerOptionsForProcessPhases(appName, processTypes, phases, func(options []string) []string {
		return append(options, option)
	})
}

// GetDockerOptionsForPhase returns the docker options stored under the default
// scope for the specified phase.
func GetDockerOptionsForPhase(appName string, phase string) ([]string, error) {
	return GetDockerOptionsForProcessPhase(appName, DefaultProcessType, phase)
}

// GetDockerOptionsForProcessPhase returns the docker options stored under the
// given process-type scope for the specified phase. An empty processType is
// treated as the default scope.
func GetDockerOptionsForProcessPhase(appName, processType, phase string) ([]string, error) {
	options, err := common.PropertyListGet("docker-options", appName, propertyKey(processType, phase))
	if err != nil {
		return nil, fmt.Errorf("Unable to read docker options for %s.%s.%s: %s", appName, processType, phase, err.Error())
	}

	trimmed := make([]string, 0, len(options))
	for _, option := range options {
		option = strings.TrimSpace(option)
		if option == "" {
			continue
		}
		trimmed = append(trimmed, option)
	}
	return trimmed, nil
}

// RemoveDockerOptionFromPhases removes an option from the default scope for the specified phases.
func RemoveDockerOptionFromPhases(appName string, phases []string, option string) error {
	return RemoveDockerOptionFromProcessPhases(appName, []string{DefaultProcessType}, phases, option)
}

// RemoveDockerOptionFromProcessPhases removes an option from the specified
// process types and phases. Stored options are matched against the requested
// option by shell word rather than by raw string, so an entry held in a
// non-canonical form still matches the canonically re-serialized string the
// CLI hands down.
func RemoveDockerOptionFromProcessPhases(appName string, processTypes []string, phases []string, option string) error {
	return updateDockerOptionsForProcessPhases(appName, processTypes, phases, func(options []string) []string {
		newOptions := []string{}
		for _, opt := range options {
			if !optionsEqual(opt, option) {
				newOptions = append(newOptions, opt)
			}
		}
		return newOptions
	})
}

// RemoveDockerOptionsFromPhases removes several options from the default scope
// for the specified phases in one update. Options are matched as in
// RemoveDockerOptionFromProcessPhases. Nothing is written without options.
func RemoveDockerOptionsFromPhases(appName string, phases []string, options []string) error {
	if len(options) == 0 {
		return nil
	}

	removed := map[string]bool{}
	for _, option := range options {
		removed[optionKey(option)] = true
	}

	return updateDockerOptionsForProcessPhases(appName, nil, phases, func(stored []string) []string {
		return slices.DeleteFunc(stored, func(option string) bool {
			return removed[optionKey(option)]
		})
	})
}

// optionKey returns a key that two options share when optionsEqual matches them
func optionKey(option string) string {
	words, err := shellwords.Split(option)
	if err != nil {
		return option
	}

	return fmt.Sprintf("%q", words)
}

// GetSpecifiedDockerOptionsForPhase returns the docker options for the specified
// phase (default scope) that are in the desiredOptions list. See
// GetSpecifiedDockerOptionsForProcessPhase for how options are matched.
func GetSpecifiedDockerOptionsForPhase(appName string, phase string, desiredOptions []string) (map[string][]string, error) {
	return GetSpecifiedDockerOptionsForProcessPhase(appName, DefaultProcessType, phase, desiredOptions)
}

// GetSpecifiedDockerOptionsForProcessPhase returns the docker options stored
// under the given process-type scope for the specified phase that are in the
// desiredOptions list. It expects desiredOptions entries in the form "--option"
// and matches against options stored as "--option", "--option=value", or
// "--option value". Values are returned without shell quoting, in stored order.
// An option stored without a value has an entry with no values. An error is
// returned when a stored option cannot be split into shell words.
func GetSpecifiedDockerOptionsForProcessPhase(appName string, processType string, phase string, desiredOptions []string) (map[string][]string, error) {
	foundOptions := map[string][]string{}
	options, err := GetDockerOptionsForProcessPhase(appName, processType, phase)
	if err != nil {
		return foundOptions, err
	}

	if err := ValidateStoredOptions(appName, processType, phase, options); err != nil {
		return foundOptions, err
	}

	for _, option := range options {
		name, value, hasValue := ParseStoredOption(option, desiredOptions)
		if name == "" {
			continue
		}

		if _, ok := foundOptions[name]; !ok {
			foundOptions[name] = []string{}
		}
		if hasValue {
			foundOptions[name] = append(foundOptions[name], value)
		}
	}

	return foundOptions, nil
}

// unreadableOptions returns the stored options that cannot be split into shell
// words. Empty entries and comments are skipped.
func unreadableOptions(options []string) []string {
	unreadable := []string{}
	for _, option := range options {
		option = strings.TrimSpace(option)
		if option == "" || strings.HasPrefix(option, "#") {
			continue
		}

		if _, err := shellwords.Split(option); err != nil {
			unreadable = append(unreadable, option)
		}
	}
	return unreadable
}

// ValidateStoredOptions returns an error when any of the options stored for a
// process type and phase cannot be split into shell words. The error gives the
// commands to repair them, as docker-options:remove cannot match such an option.
func ValidateStoredOptions(appName string, processType string, phase string, options []string) error {
	if len(unreadableOptions(options)) == 0 {
		return nil
	}

	return fmt.Errorf("Unable to parse a %s docker option of %s%s. %s", phase, appName, processDescription(processType), repairInstructions(appName, processType, phase))
}

// processDescription returns the text that names a process type in a message
// about its options, which is empty for the default scope. A process type that
// no Procfile can declare, as older releases accepted, is quoted.
func processDescription(processType string) string {
	if processType == "" || processType == DefaultProcessType {
		return ""
	}
	if common.ValidateProcessType(processType) != nil {
		return fmt.Sprintf(" for process %+q", processType)
	}
	return fmt.Sprintf(" for process %s", processType)
}

// processFlagFor returns the --process flag that scopes a command to a process
// type, which is empty for the default scope. A process type that no Procfile
// can declare is left out, as the flag is part of commands to copy.
func processFlagFor(processType string) string {
	if processType == "" || processType == DefaultProcessType {
		return ""
	}
	if common.ValidateProcessType(processType) != nil {
		return " --process <process-type>"
	}
	return fmt.Sprintf(" --process %s", processType)
}

// repairInstructions returns the commands that replace the options stored for a
// process type and phase
func repairInstructions(appName string, processType string, phase string) string {
	processFlag := processFlagFor(processType)
	return fmt.Sprintf("Review them with 'dokku docker-options:list %s%s --phase %s', clear them with 'dokku docker-options:clear%s %s %s', and add the valid ones again", appName, processFlag, phase, processFlag, appName, phase)
}

// removalInstructions returns the commands that remove the given options from a
// process type and phase. The docker-options:remove command splits its input
// into one option per flag, so it never matches a stored line that holds several
// flags. Such a line can only be removed by clearing the phase.
func removalInstructions(appName string, processType string, phase string, options []string) string {
	for _, option := range options {
		if split, processes, err := SplitOptionString(option); err != nil || len(split) != 1 || len(processes) != 0 {
			return fmt.Sprintf("An option stored on one line with other options cannot be removed on its own, and clearing removes every %s docker option of %s%s. %s", phase, appName, processDescription(processType), repairInstructions(appName, processType, phase))
		}
	}

	return fmt.Sprintf("Remove them with 'dokku docker-options:remove%s %s %s <option>'", processFlagFor(processType), appName, phase)
}

// ParseStoredOption matches a stored option against a list of option names and
// returns the matching name and the unquoted value. The name is only looked for
// in the first shell word, as docker does, so a quoted word that contains a
// space never matches. A value stored as several words is joined with spaces. An
// option that cannot be split into shell words never matches. The name is empty
// when no option name matches.
func ParseStoredOption(option string, names []string) (name string, value string, hasValue bool) {
	words, err := shellwords.Split(option)
	if err != nil || len(words) == 0 {
		return "", "", false
	}

	for _, name := range names {
		if words[0] == name {
			return name, strings.Join(words[1:], " "), len(words) > 1
		}

		if value, ok := strings.CutPrefix(words[0], name+"="); ok {
			return name, strings.Join(append([]string{value}, words[1:]...), " "), true
		}
	}

	return "", "", false
}

// ListProcessTypesWithOptions returns the sorted list of process types that
// have at least one option configured, excluding DefaultProcessType.
func ListProcessTypesWithOptions(appName string) ([]string, error) {
	properties, err := common.PropertyGetAll("docker-options", appName)
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	for key := range properties {
		processType, _, ok := splitPropertyKey(key)
		if !ok {
			continue
		}
		if processType == DefaultProcessType {
			continue
		}
		seen[processType] = true
	}

	processTypes := make([]string, 0, len(seen))
	for processType := range seen {
		processTypes = append(processTypes, processType)
	}
	sort.Strings(processTypes)
	return processTypes, nil
}

func splitPropertyKey(key string) (processType, phase string, ok bool) {
	idx := strings.LastIndex(key, ".")
	if idx <= 0 || idx == len(key)-1 {
		return "", "", false
	}
	processType = key[:idx]
	phase = key[idx+1:]
	if !isValidPhase(phase) {
		return "", "", false
	}
	return processType, phase, true
}

// updateDockerOptionsForProcessPhases rewrites the stored options of every
// process type and phase combination with the sorted result of update, holding
// the app's docker-options property lock across every read and write so
// concurrent updates to the same app cannot drop each other's options. An
// empty processTypes list is treated as the default scope.
func updateDockerOptionsForProcessPhases(appName string, processTypes []string, phases []string, update func(options []string) []string) error {
	if len(processTypes) == 0 {
		processTypes = []string{DefaultProcessType}
	}

	return common.PropertyLock("docker-options", appName, func(p *common.LockedProperties) error {
		for _, processType := range processTypes {
			for _, phase := range phases {
				options, err := GetDockerOptionsForProcessPhase(appName, processType, phase)
				if err != nil {
					return err
				}

				options = update(options)
				sort.Strings(options)
				if err := p.ListWrite(propertyKey(processType, phase), options); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// validateOptionCharacters refuses an option that the property store would not
// return as it was given. Options are stored one per line, and whitespace
// around a stored option is trimmed when it is read.
func validateOptionCharacters(option string) error {
	if common.ContainsControlCharacter(option) {
		return errors.New("docker options must not contain control characters")
	}

	if strings.TrimSpace(option) != option {
		return errors.New("docker options must not start or end with whitespace")
	}

	return nil
}

// reservedLabelPrefixes are label key prefixes that dokku sets on its own containers and images
var reservedLabelPrefixes = []string{"com.dokku.", "org.label-schema."}

// isReservedLabelKey reports whether a label key is reserved for dokku's own use
func isReservedLabelKey(key string) bool {
	if key == "dokku" {
		return true
	}

	for _, prefix := range reservedLabelPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}

	return false
}

// labelsFromOptionGroup returns the label assignments a single stored option
// may set, such as `--label key=value`, `--label=key=value`, `-l key=value`,
// `-lkey=value` or a bundled short flag such as `-il key=value`. For a bundled
// short flag both the attached text and the next word are returned, since
// either may be read as the label depending on the other flags in the bundle
func labelsFromOptionGroup(group []string) []string {
	if len(group) == 0 {
		return nil
	}

	head := group[0]
	next := ""
	if len(group) > 1 {
		next = group[1]
	}

	if head == "--label" {
		return []string{next}
	}

	if value, ok := strings.CutPrefix(head, "--label="); ok {
		return []string{value}
	}

	if strings.HasPrefix(head, "--") || !strings.HasPrefix(head, "-") {
		return nil
	}

	_, attached, ok := strings.Cut(head[1:], "l")
	if !ok {
		return nil
	}

	attached = strings.TrimPrefix(attached, "=")
	if attached == "" {
		return []string{next}
	}

	return []string{attached, next}
}

// reservedLabelKey returns the first label key an option sets that is reserved
// for dokku, or an empty string when it sets none
func reservedLabelKey(option string) (string, error) {
	fields, err := shellwords.Split(option)
	if err != nil {
		return "", fmt.Errorf("Unable to parse docker option: %s", err.Error())
	}

	for _, group := range groupOptionTokens(fields) {
		for _, label := range labelsFromOptionGroup(group) {
			key, _, _ := strings.Cut(label, "=")
			if isReservedLabelKey(key) {
				return key, nil
			}
		}
	}

	return "", nil
}

// validateOptionLabels refuses an option that sets a label reserved for dokku
func validateOptionLabels(option string) error {
	key, err := reservedLabelKey(option)
	if err != nil {
		return err
	}

	if key != "" {
		return fmt.Errorf("Invalid label %q: label keys starting with com.dokku. or org.label-schema. are reserved", key)
	}

	return nil
}
