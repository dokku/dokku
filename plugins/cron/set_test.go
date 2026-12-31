package cron

import (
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
		{name: "address with a name", appName: "--global", value: "Ops <ops@example.com>"},
		{name: "list of addresses", appName: "--global", value: "ops@example.com, dev@example.com"},
		{name: "local user", appName: "--global", value: "root"},
		{name: "empty value", appName: "--global", value: ""},
		{name: "newline", appName: "--global", value: "ops@example.com\nsecond line", wantErr: "value, must be a single line without tabs or other control characters"},
		{name: "trailing newline", appName: "--global", value: "ops@example.com\n", wantErr: "value, must be a single line without tabs or other control characters"},
		{name: "carriage return", appName: "--global", value: "ops@example.com\rsecond line", wantErr: "value, must be a single line without tabs or other control characters"},
		{name: "tab", appName: "--global", value: "ops@example.com\t", wantErr: "value, must be a single line without tabs or other control characters"},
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
