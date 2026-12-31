package common

import (
	"reflect"
	"testing"
)

func TestNginxIfCondition(t *testing.T) {
	cases := map[string]struct {
		args []string
		want []string
	}{
		"parens attached":   {[]string{"($a", "~", "b)"}, []string{"$a", "~", "b"}},
		"parens spaced":     {[]string{"(", "$a", "~", "b", ")"}, []string{"$a", "~", "b"}},
		"single argument":   {[]string{"($a)"}, []string{"$a"}},
		"regex with parens": {[]string{"($a", "~", "p=(.*))"}, []string{"$a", "~", "p=(.*)"}},
		"no parens":         {[]string{"$a", "~", "b"}, []string{"$a", "~", "b"}},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := NginxIfCondition(tc.args); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestNginxIfSetsUnsafeCapturesWithSpacedParens(t *testing.T) {
	if !NginxIfSetsUnsafeCaptures("if", []string{"(", "$args", "~", "p=(.*)", ")"}) {
		t.Error("expected a capture from $args to be unsafe when the parens are spaced")
	}

	if NginxIfSetsUnsafeCaptures("if", []string{"(", "$host", "~", "^(.+)$", ")"}) {
		t.Error("expected a capture from $host to be safe")
	}
}
