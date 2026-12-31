package common

import (
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
)

// nginxCaptureReference matches a numbered capture in an nginx value, which nginx reads as a single digit
var nginxCaptureReference = regexp.MustCompile(`\$(\{[0-9]\}|[0-9])`)

// NginxCaptures records which numbered regex captures a config may use in file paths and uris.
//
// A capture is safe when every regex that sets it keeps it inside one path segment that is never
// only . or ..: the capture group can match neither a / nor exactly . or ... nginx sets captures
// from whichever regex matched last, so every regex that could set a group has to agree.
type NginxCaptures struct {
	// Unsafe is set when an if condition captures from a variable that may hold parent path segments
	Unsafe bool

	// unparsed is set when a regex could not be read, so no capture is known to be safe
	unparsed bool

	// groups maps a group number to whether every regex that sets it keeps it safe
	groups map[int]bool
}

// Merge returns the captures of two parts of a config read together
func (c NginxCaptures) Merge(other NginxCaptures) NginxCaptures {
	merged := NginxCaptures{
		Unsafe:   c.Unsafe || other.Unsafe,
		unparsed: c.unparsed || other.unparsed,
		groups:   map[int]bool{},
	}

	for _, groups := range []map[int]bool{c.groups, other.groups} {
		for group, safe := range groups {
			existing, ok := merged.groups[group]
			merged.groups[group] = safe && (!ok || existing)
		}
	}

	return merged
}

// IsSafe returns whether a numbered capture can be used in a file path or uri
func (c NginxCaptures) IsSafe(group int) bool {
	if c.Unsafe || c.unparsed {
		return false
	}

	safe, ok := c.groups[group]
	return ok && safe
}

// AddStatement records the regex captures a directive sets, if any
func (c *NginxCaptures) AddStatement(name string, args []string) {
	pattern, caseless, ok := NginxStatementRegex(name, args)
	if !ok {
		return
	}

	c.AddRegex(pattern, caseless)
}

// AddRegex records the groups a regex sets and whether each one is safe
func (c *NginxCaptures) AddRegex(pattern string, caseless bool) {
	if c.groups == nil {
		c.groups = map[int]bool{}
	}

	groups, ok := NginxRegexGroupSafety(pattern, caseless)
	if !ok {
		c.unparsed = true
		return
	}

	for group, safe := range groups {
		existing, seen := c.groups[group]
		c.groups[group] = safe && (!seen || existing)
	}
}

// NginxStatementRegex returns the regex a directive matches against the request and sets numbered captures from
func NginxStatementRegex(name string, args []string) (string, bool, bool) {
	switch name {
	case "location":
		if len(args) == 2 && (args[0] == "~" || args[0] == "~*") {
			return args[1], args[0] == "~*", true
		}
		if len(args) == 1 && strings.HasPrefix(args[0], "~*") {
			return args[0][2:], true, true
		}
		if len(args) == 1 && strings.HasPrefix(args[0], "~") {
			return args[0][1:], false, true
		}
	case "if":
		condition := NginxIfCondition(args)
		if len(condition) == 3 && (condition[1] == "~" || condition[1] == "~*") {
			return condition[2], condition[1] == "~*", true
		}
	case "rewrite":
		if len(args) > 0 {
			return args[0], false, true
		}
	case "server_name":
		for _, arg := range args {
			if strings.HasPrefix(arg, "~") {
				return arg[1:], false, true
			}
		}
	}

	return "", false, false
}

// NginxRegexGroupSafety returns, for each numbered group of a regex including the whole match as
// group 0, whether the group can match neither a / nor exactly . or .., and false when the regex
// cannot be read
func NginxRegexGroupSafety(pattern string, caseless bool) (map[int]bool, bool) {
	flags := syntax.Perl
	if caseless {
		flags |= syntax.FoldCase
	}

	parsed, err := syntax.Parse(pattern, flags)
	if err != nil {
		return nil, false
	}

	groups := map[int]bool{0: nginxRegexIsSafeSegment(parsed)}
	ok := true
	walkNginxRegex(parsed, func(node *syntax.Regexp) {
		if node.Op != syntax.OpCapture {
			return
		}
		if node.Name != "" {
			ok = false
			return
		}
		groups[node.Cap] = nginxRegexIsSafeSegment(node.Sub[0])
	})

	return groups, ok
}

// nginxRegexIsSafeSegment returns whether a regex can match neither a / nor exactly . or ..
func nginxRegexIsSafeSegment(node *syntax.Regexp) bool {
	if nginxRegexCanMatchRune(node, '/') {
		return false
	}

	matcher, err := regexp.Compile(`^(?:` + node.String() + `)$`)
	if err != nil {
		return false
	}

	return !matcher.MatchString(".") && !matcher.MatchString("..")
}

// nginxRegexCanMatchRune returns whether a regex can match a string that holds a given rune
func nginxRegexCanMatchRune(node *syntax.Regexp, r rune) bool {
	switch node.Op {
	case syntax.OpAnyChar:
		return true
	case syntax.OpAnyCharNotNL:
		return r != '\n'
	case syntax.OpLiteral:
		for _, literal := range node.Rune {
			if literal == r || (node.Flags&syntax.FoldCase != 0 && strings.EqualFold(string(literal), string(r))) {
				return true
			}
		}
		return false
	case syntax.OpCharClass:
		for i := 0; i+1 < len(node.Rune); i += 2 {
			if node.Rune[i] <= r && r <= node.Rune[i+1] {
				return true
			}
		}
		return false
	}

	for _, sub := range node.Sub {
		if nginxRegexCanMatchRune(sub, r) {
			return true
		}
	}

	return false
}

// walkNginxRegex calls a function on a parsed regex and every node below it
func walkNginxRegex(node *syntax.Regexp, visit func(*syntax.Regexp)) {
	visit(node)
	for _, sub := range node.Sub {
		walkNginxRegex(sub, visit)
	}
}

// NginxCaptureGroup returns the group number of a numbered capture variable name
func NginxCaptureGroup(name string) int {
	group, err := strconv.Atoi(name)
	if err != nil {
		return -1
	}

	return group
}

// WithoutNginxCaptures returns a value with every numbered capture removed
func WithoutNginxCaptures(value string) string {
	return nginxCaptureReference.ReplaceAllString(value, "")
}
