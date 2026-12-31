package cron

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
)

func TestValidateSetValueMail(t *testing.T) {
	tests := []struct {
		name    string
		appName string
		value   string
		wantErr string
	}{
		{name: "address", appName: "--global", value: "ops@example.com"},
		{name: "list", appName: "--global", value: "ops@example.com,dev@example.com"},
		{name: "all punctuation", appName: "--global", value: "a@!:%-.,_+=/"},
		{name: "double quotes", appName: "--global", value: `"ops@example.com"`},
		{name: "single quotes", appName: "--global", value: `'ops@example.com'`},
		{name: "empty quotes", appName: "--global", value: `""`},
		{name: "surrounding spaces", appName: "--global", value: " ops@example.com "},
		{name: "local user", appName: "--global", value: "root"},
		{name: "empty value", appName: "--global", value: ""},
		{name: "newline", appName: "--global", value: "ops@example.com\nsecond line", wantErr: "value, must be a single line without tabs or other control characters"},
		{name: "trailing newline", appName: "--global", value: "ops@example.com\n", wantErr: "value, must be a single line without tabs or other control characters"},
		{name: "carriage return", appName: "--global", value: "ops@example.com\rsecond line", wantErr: "value, must be a single line without tabs or other control characters"},
		{name: "tab", appName: "--global", value: "ops@example.com\t", wantErr: "value, must be a single line without tabs or other control characters"},
		{name: "longest value", appName: "--global", value: strings.Repeat("a", maxMailValueLength)},
		{name: "too long", appName: "--global", value: strings.Repeat("a", maxMailValueLength+1), wantErr: "value, must be at most 900 characters"},
		{name: "too long in quotes", appName: "--global", value: `"` + strings.Repeat("a", maxMailValueLength) + `"`, wantErr: "value, must be at most 900 characters"},
		{name: "list with a space", appName: "--global", value: "ops@example.com, dev@example.com", wantErr: "value, must start with a letter or digit and contain only letters, digits and @!:%-.,_+=/"},
		{name: "address with a name", appName: "--global", value: "Ops <ops@example.com>", wantErr: "value, must start with a letter or digit and contain only letters, digits and @!:%-.,_+=/"},
		{name: "leading dash", appName: "--global", value: "-ops@example.com", wantErr: "value, must start with a letter or digit and contain only letters, digits and @!:%-.,_+=/"},
		{name: "other punctuation", appName: "--global", value: "ops#1@example.com", wantErr: "value, must start with a letter or digit and contain only letters, digits and @!:%-.,_+=/"},
		{name: "unclosed quote", appName: "--global", value: `"ops@example.com`, wantErr: "value, must start with a letter or digit and contain only letters, digits and @!:%-.,_+=/"},
		{name: "only spaces", appName: "--global", value: "  ", wantErr: "value, must start with a letter or digit and contain only letters, digits and @!:%-.,_+=/"},
		{name: "not ascii", appName: "--global", value: "ops@exämple.com", wantErr: "value, must start with a letter or digit and contain only letters, digits and @!:%-.,_+=/"},
		{name: "not utf-8", appName: "--global", value: "ops@example.com\xff", wantErr: "value, must start with a letter or digit and contain only letters, digits and @!:%-.,_+=/"},
		{name: "app", appName: "node-js-app", value: "ops@example.com", wantErr: "Property cannot be specified on a per-app basis"},
	}

	for _, key := range []string{"mailfrom", "mailto"} {
		for _, tt := range tests {
			t.Run(key+" "+tt.name, func(t *testing.T) {
				want := tt.wantErr
				if want != "" && tt.appName == "--global" {
					want = "Invalid " + key + " " + want
				}

				got := ""
				if err := validateSetValue(tt.appName, key, tt.value); err != nil {
					got = err.Error()
				}
				if got != want {
					t.Errorf("validateSetValue(%q, %q, %q) = %q, want %q", tt.appName, key, tt.value, got, want)
				}
			})
		}
	}
}

func TestCrontabMailValue(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
	}{
		{name: "address", value: "ops@example.com", want: "ops@example.com"},
		{name: "list of addresses", value: "ops@example.com,root", want: "ops@example.com,root"},
		{name: "unset", value: "", want: ""},
		{name: "more than one line", value: "ops@example.com\nsecond line", want: ""},
		{name: "line ending", value: "ops@example.com\n", want: "ops@example.com"},
		{name: "windows line ending", value: "ops@example.com\r\n", want: "ops@example.com"},
		{name: "empty quotes", value: `""`, want: `""`},
		{name: "too long", value: strings.Repeat("a", maxMailValueLength+1), want: ""},
		{name: "list with a space", value: "ops@example.com, dev@example.com", want: ""},
	}

	for _, key := range []string{"mailfrom", "mailto"} {
		for _, tt := range tests {
			t.Run(key+" "+tt.name, func(t *testing.T) {
				t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
				t.Setenv("DOKKU_SYSTEM_USER", "root")
				t.Setenv("DOKKU_SYSTEM_GROUP", "root")
				if err := common.PropertySetup("cron"); err != nil {
					t.Fatal(err)
				}
				if tt.value != "" {
					if err := common.PropertyWrite("cron", "--global", key, tt.value); err != nil {
						t.Fatal(err)
					}
				}

				if got := crontabMailValue(key); got != tt.want {
					t.Errorf("crontabMailValue(%q) = %q, want %q", key, got, tt.want)
				}
			})
		}
	}
}

func TestWithValidMailto(t *testing.T) {
	tests := []struct {
		name   string
		mailto string
		want   string
	}{
		{name: "address", mailto: "ops@example.com", want: "ops@example.com"},
		{name: "list of addresses", mailto: "ops@example.com,root", want: "ops@example.com,root"},
		{name: "empty quotes", mailto: `""`, want: `""`},
		{name: "unset", mailto: "", want: ""},
		{name: "leading underscore", mailto: "_ops@example.com", want: ""},
		{name: "list with a space", mailto: "ops@example.com, dev@example.com", want: ""},
		{name: "too long", mailto: strings.Repeat("a", maxMailValueLength+1), want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first := CronTask{ID: "first", Schedule: "@daily", AltCommand: "/bin/true", LogFile: "/var/log/dokku/first.log", Mailto: tt.mailto}
			second := CronTask{ID: "second", Schedule: "@hourly", AltCommand: "/bin/false", Mailto: "dev@example.com"}
			want := first
			want.Mailto = tt.want

			wantWarnings := 0
			if tt.want != tt.mailto {
				wantWarnings = 1
			}

			got, warnings := withValidMailto([]CronTask{first, second})
			if len(warnings) != wantWarnings {
				t.Errorf("withValidMailto() warnings = %q, want %d", warnings, wantWarnings)
			}
			if !reflect.DeepEqual(got, []CronTask{want, second}) {
				t.Errorf("withValidMailto() = %+v, want %+v", got, []CronTask{want, second})
			}
		})
	}
}
