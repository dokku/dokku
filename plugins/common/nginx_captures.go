package common

import (
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
)

// nginxRegexQuantifier matches a brace quantifier both Go and PCRE read the same way, at the start of the text
var nginxRegexQuantifier = regexp.MustCompile(`^\{[0-9]+(,[0-9]*)?\}`)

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
	for _, regex := range NginxStatementRegexes(name, args) {
		c.AddRegex(regex.Pattern, regex.Caseless)
	}
}

// AddMapEntry records the regex captures a map entry sets when nginx evaluates the map variable
func (c *NginxCaptures) AddMapEntry(key string) {
	if strings.HasPrefix(key, "~*") {
		c.AddRegex(key[2:], true)
	} else if strings.HasPrefix(key, "~") {
		c.AddRegex(key[1:], false)
	}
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

// NginxRegex is a regex a directive matches against the request
type NginxRegex struct {
	Pattern  string
	Caseless bool
}

// NginxStatementRegexes returns the regexes a directive matches against the request, each of which sets numbered captures
func NginxStatementRegexes(name string, args []string) []NginxRegex {
	switch name {
	case "location":
		if len(args) == 2 && (args[0] == "~" || args[0] == "~*") {
			return []NginxRegex{{args[1], args[0] == "~*"}}
		}
		if len(args) == 1 && strings.HasPrefix(args[0], "~*") {
			return []NginxRegex{{args[0][2:], true}}
		}
		if len(args) == 1 && strings.HasPrefix(args[0], "~") {
			return []NginxRegex{{args[0][1:], false}}
		}
	case "if":
		condition := NginxIfCondition(args)
		if len(condition) == 3 && (condition[1] == "~" || condition[1] == "~*" || condition[1] == "!~" || condition[1] == "!~*") {
			return []NginxRegex{{condition[2], strings.HasSuffix(condition[1], "*")}}
		}
	case "rewrite":
		if len(args) > 0 {
			return []NginxRegex{{args[0], false}}
		}
	}

	return nginxTildeRegexes(args)
}

// nginxTildeRegexes returns every argument written as a regex with ~ or ~*, or following a lone ~ or ~*. Directives
// such as server_name, proxy_redirect, proxy_cookie_path and valid_referers set numbered captures when such a regex
// matches, so every one is treated as setting captures
func nginxTildeRegexes(args []string) []NginxRegex {
	regexes := []NginxRegex{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "~" || arg == "~*":
			if i+1 < len(args) {
				regexes = append(regexes, NginxRegex{args[i+1], arg == "~*"})
				i++
			}
		case strings.HasPrefix(arg, "~*"):
			regexes = append(regexes, NginxRegex{arg[2:], true})
		case strings.HasPrefix(arg, "~"):
			regexes = append(regexes, NginxRegex{arg[1:], false})
		}
	}
	return regexes
}

// NginxRegexGroupSafety returns, for each numbered group of a regex, whether the group can match
// neither a / nor exactly . or .., and false when the regex cannot be read the same way by Go and
// PCRE. The whole match, $0, is never safe.
func NginxRegexGroupSafety(pattern string, caseless bool) (map[int]bool, bool) {
	if !nginxRegexSyntaxIsPortable(pattern) {
		return nil, false
	}

	flags := syntax.Perl
	if caseless {
		flags |= syntax.FoldCase
	}

	parsed, err := syntax.Parse(pattern, flags)
	if err != nil {
		return nil, false
	}

	groups := map[int]bool{0: false}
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

// nginxRegexSyntaxIsPortable returns whether a regex avoids syntax Go's regexp package and PCRE read
// differently: a backslash before a digit, which PCRE may read as a backreference, and a brace that is
// not a {n}, {n,} or {n,m} quantifier, since newer PCRE2 reads {,n} and spaced braces as quantifiers
func nginxRegexSyntaxIsPortable(pattern string) bool {
	for i := 0; i < len(pattern); i++ {
		switch pattern[i] {
		case '\\':
			if i+1 < len(pattern) && pattern[i+1] >= '0' && pattern[i+1] <= '9' {
				return false
			}
			i++
		case '{':
			if !nginxRegexQuantifier.MatchString(pattern[i:]) {
				return false
			}
		}
	}

	return true
}

// nginxRegexIsSafeSegment returns whether a regex can match neither a / nor exactly . or .., testing it
// on its own, which is only sound when it holds no assertion that depends on the text around it
func nginxRegexIsSafeSegment(node *syntax.Regexp) bool {
	if nginxRegexCanMatchRune(node, '/') || nginxRegexHasAssertion(node) {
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

// nginxRegexHasAssertion returns whether a regex holds an anchor or word boundary
func nginxRegexHasAssertion(node *syntax.Regexp) bool {
	switch node.Op {
	case syntax.OpBeginLine, syntax.OpEndLine, syntax.OpBeginText, syntax.OpEndText, syntax.OpWordBoundary, syntax.OpNoWordBoundary:
		return true
	}

	for _, sub := range node.Sub {
		if nginxRegexHasAssertion(sub) {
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
