package storage

import (
	"strings"
	"testing"

	. "github.com/onsi/gomega"
)

func TestValidateEntryMetadataLabels(t *testing.T) {
	RegisterTestingT(t)

	valid := map[string]string{
		"team":                      "payments",
		"example.com/team":          "payments",
		"app.kubernetes.io/part-of": "billing",
		"example.com/empty":         "",
	}
	for key, value := range valid {
		Expect(validateEntryMetadata(labelsField, "demo", map[string]string{key: value})).To(Succeed(), key)
	}

	invalid := map[string]string{
		"app.kubernetes.io/name":       "x",
		"app.kubernetes.io/managed-by": "x",
		"dokku.com/managed":            "x",
		"bad key":                      "x",
		"a\nb":                         "x",
		"a: b":                         "x",
		"Example.com/team":             "x",
		"example.com/":                 "x",
		"example.com/multi-line":       "a\nb",
		"example.com/too-long":         strings.Repeat("a", 64),
	}
	for key, value := range invalid {
		Expect(validateEntryMetadata(labelsField, "demo", map[string]string{key: value})).NotTo(Succeed(), key)
	}
}

func TestValidateEntryMetadataAnnotations(t *testing.T) {
	RegisterTestingT(t)

	Expect(validateEntryMetadata(annotationsField, "demo", map[string]string{
		"backup.velero.io/backup-volumes": "demo-data",
		"app.kubernetes.io/name":          "x",
		"example.com/notes":               "a\nb",
	})).To(Succeed())

	Expect(validateEntryMetadata(annotationsField, "demo", map[string]string{"dokku.com/managed": "false"})).NotTo(Succeed())
	Expect(validateEntryMetadata(annotationsField, "demo", map[string]string{"a\nb": "x"})).NotTo(Succeed())
}

func TestEntryValidateChecksMetadata(t *testing.T) {
	RegisterTestingT(t)

	entry := &Entry{
		Name:      "demo-data",
		Scheduler: SchedulerK3s,
		Size:      "1Gi",
		Labels:    map[string]string{"app.kubernetes.io/name": "other"},
	}
	err := entry.Validate()
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("managed by dokku"))

	entry.Labels = map[string]string{"example.com/team": "payments"}
	Expect(entry.Validate()).To(Succeed())
}
