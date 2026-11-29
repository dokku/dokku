package storage

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

var (
	// qualifiedNamePartRegexp matches the name part of a Kubernetes qualified name
	qualifiedNamePartRegexp = regexp.MustCompile(`^([A-Za-z0-9][-A-Za-z0-9_.]*)?[A-Za-z0-9]$`)

	// dns1123SubdomainRegexp matches a Kubernetes DNS-1123 subdomain
	dns1123SubdomainRegexp = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`)
)

// ReservedLabelKeys lists the label keys dokku sets on storage resources.
// Keys under dokku.com/ are also reserved.
var ReservedLabelKeys = []string{
	"app.kubernetes.io/managed-by",
	"app.kubernetes.io/name",
}

// isReservedMetadataKey reports whether a label or annotation key is managed by dokku
func isReservedMetadataKey(field entryMapField, key string) bool {
	if strings.HasPrefix(key, "dokku.com/") {
		return true
	}

	if field.Name != labelsField.Name {
		return false
	}

	for _, reserved := range ReservedLabelKeys {
		if key == reserved {
			return true
		}
	}

	return false
}

// validateQualifiedName checks a key against the Kubernetes qualified name rules
func validateQualifiedName(key string) error {
	name := key
	if prefix, rest, found := strings.Cut(key, "/"); found {
		if prefix == "" || len(prefix) > 253 || !dns1123SubdomainRegexp.MatchString(prefix) {
			return fmt.Errorf("prefix must be a DNS-1123 subdomain")
		}
		name = rest
	}

	if name == "" || len(name) > 63 || !qualifiedNamePartRegexp.MatchString(name) {
		return fmt.Errorf("name must be 63 characters or less, start and end with an alphanumeric character, and contain only alphanumerics, '-', '_' or '.'")
	}

	return nil
}

// validateLabelValue checks a value against the Kubernetes label value rules
func validateLabelValue(value string) error {
	if value == "" {
		return nil
	}

	if len(value) > 63 || !qualifiedNamePartRegexp.MatchString(value) {
		return fmt.Errorf("must be 63 characters or less, start and end with an alphanumeric character, and contain only alphanumerics, '-', '_' or '.'")
	}

	return nil
}

// validateEntryMetadata checks the keys and values of one of an entry's metadata maps
func validateEntryMetadata(field entryMapField, entryName string, values map[string]string) error {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		if err := validateQualifiedName(key); err != nil {
			return fmt.Errorf("storage entry %q has invalid %s key %s: %w", entryName, field.Singular, key, err)
		}

		if isReservedMetadataKey(field, key) {
			return fmt.Errorf("storage entry %q %s key %s is managed by dokku and cannot be set", entryName, field.Singular, key)
		}

		if field.Name == labelsField.Name {
			if err := validateLabelValue(values[key]); err != nil {
				return fmt.Errorf("storage entry %q has invalid label value for %s: %w", entryName, key, err)
			}
		}
	}

	return nil
}
