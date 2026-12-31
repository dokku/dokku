package common

import "testing"

func TestNginxStatementRegexesReadsEveryTildeArgument(t *testing.T) {
	cases := map[string][]string{
		"proxy_redirect":      {"~^(.*)$", "/$1"},
		"proxy_cookie_path":   {"~*^/(.*)$", "/"},
		"valid_referers":      {"none", "~\\.example\\.com"},
		"server_name":         {"a.example.com", "~^(x)$", "~^(y)$"},
		"proxy_cookie_domain": {"~", "^(.*)$", "example.com"},
	}
	expected := map[string]int{"proxy_redirect": 1, "proxy_cookie_path": 1, "valid_referers": 1, "server_name": 2, "proxy_cookie_domain": 1}

	for name, args := range cases {
		if got := len(NginxStatementRegexes(name, args)); got != expected[name] {
			t.Errorf("%s: expected %d regexes, got %d", name, expected[name], got)
		}
	}

	if got := NginxStatementRegexes("proxy_cookie_path", []string{"~*^/(.*)$", "/"}); len(got) != 1 || !got[0].Caseless || got[0].Pattern != "^/(.*)$" {
		t.Errorf("expected a caseless regex without its prefix, got %+v", got)
	}
}

func TestNginxRegexGroupSafety(t *testing.T) {
	cases := map[string]struct {
		pattern  string
		caseless bool
		group    int
		safe     bool
	}{
		"word characters":             {`^/s/([a-z0-9_-]+)$`, false, 1, true},
		"file name with dot":          {`^/i/([a-z]+\.png)$`, false, 1, true},
		"dots only":                   {`^/s/([a-z.]+)$`, false, 1, false},
		"two dots":                    {`^/(..)x$`, false, 1, false},
		"anything":                    {`^/s/(.*)$`, false, 1, false},
		"not a slash":                 {`^/s/([^/]+)$`, false, 1, false},
		"three or more dots":          {`^/s/(\.\.\.+)$`, false, 1, true},
		"caseless class":              {`^/s/([A-Z]+)$`, true, 1, true},
		"whole match":                 {`^/s/[a-z]+$`, false, 0, false},
		"whole match of a safe regex": {`[a-z]+`, false, 0, false},
		"anchor inside a group":       {`^/s(^[a-z]+)`, false, 1, false},
		"boundary inside a group":     {`^/a(\b\.\.)/`, false, 1, false},
		"nested inner group":          {`^/s/(a(b+))$`, false, 2, true},
		"alternation with a dot":      {`^/s/(a|\.)$`, false, 1, false},
		"escaped slash in class":      {`^/s/([a-z\/]+)$`, false, 1, false},
		"optional dot only group":     {`^/s/(\.?)$`, false, 1, false},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			groups, ok := NginxRegexGroupSafety(tc.pattern, tc.caseless)
			if !ok {
				t.Fatalf("expected %s to parse", tc.pattern)
			}
			if groups[tc.group] != tc.safe {
				t.Errorf("group %d of %s: got safe=%v, want %v", tc.group, tc.pattern, groups[tc.group], tc.safe)
			}
		})
	}

	for _, pattern := range []string{`^/(?=a)([a-z]+)$`, `^/(?<p>[a-z]+)$`, `^/([a-z]++)$`, `^/(a)\1$`, `^/a(\.{,2})/`, `^/a(\.{ 2 })/`, `^/a([{])`, `^/(()()()()()()()()()(\.)\11)/`} {
		if _, ok := NginxRegexGroupSafety(pattern, false); ok {
			t.Errorf("expected %s to be refused", pattern)
		}
	}
}

func TestNginxCapturesMerge(t *testing.T) {
	safe := NginxCaptures{}
	safe.AddRegex(`^/a/([a-z]+)$`, false)
	if !safe.IsSafe(1) || safe.IsSafe(2) {
		t.Fatalf("expected only group 1 to be safe")
	}

	unsafe := NginxCaptures{}
	unsafe.AddRegex(`^/b/(.*)$`, false)
	if safe.Merge(unsafe).IsSafe(1) {
		t.Error("expected a group another regex sets unsafely to be unsafe")
	}

	unparsed := NginxCaptures{}
	unparsed.AddRegex(`^/(?=a)$`, false)
	if safe.Merge(unparsed).IsSafe(1) {
		t.Error("expected no capture to be safe when a regex cannot be read")
	}
}
