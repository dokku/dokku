package common

import (
	"errors"
	"testing"

	. "github.com/onsi/gomega"
)

func TestSettingScopes(t *testing.T) {
	RegisterTestingT(t)

	Expect(SettingScopes("web", "")).To(Equal([]string{"web"}))
	Expect(SettingScopes("cron", cronID68)).To(Equal([]string{"cron", cronID68}))
	Expect(SettingScopes("", cronID68)).To(Equal([]string{"cron", cronID68}))
	Expect(SettingScopes("", "")).To(BeEmpty())
}

func TestMergeScopes(t *testing.T) {
	RegisterTestingT(t)
	settings := map[string]map[string]string{
		"app":    {"a": "1", "b": "1", "c": "1"},
		"cron":   {"b": "2", "c": "2"},
		"task":   {"c": "3"},
		"zeroed": {"a": "0", "b": ""},
	}
	read := func(scope string) (map[string]string, error) {
		return settings[scope], nil
	}

	merged, err := MergeScopes([]string{"app", "cron", "task"}, read)
	Expect(err).NotTo(HaveOccurred())
	Expect(merged).To(Equal(map[string]string{"a": "1", "b": "2", "c": "3"}))

	merged, err = MergeScopes([]string{"app", "zeroed"}, read)
	Expect(err).NotTo(HaveOccurred())
	Expect(merged).To(Equal(map[string]string{"a": "0", "b": "", "c": "1"}))
}

func TestMergeScopesReturnsReadErrors(t *testing.T) {
	RegisterTestingT(t)

	merged, err := MergeScopes([]string{"app", "cron", "task"}, func(scope string) (map[string]string, error) {
		if scope == "cron" {
			return nil, errors.New("unreadable")
		}
		return map[string]string{"a": "1"}, nil
	})
	Expect(err).To(MatchError("unreadable"))
	Expect(merged).To(BeNil())
}
