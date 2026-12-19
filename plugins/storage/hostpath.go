package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/dokku/dokku/plugins/common"
)

// hostPathBaseRegexp matches the name of a directory directly inside the
// storage directory that callers other than root may use. The first character
// may be `_` or `-` so that every name accepted by ValidateDirectoryName stays
// usable, but never `.`.
var hostPathBaseRegexp = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)

// hostPathNotAllowedError returns the error for a host path that the caller
// may not use
func hostPathNotAllowedError() error {
	return fmt.Errorf("Host paths must be a directory in %s, run the command as root on the Dokku server to use other paths", filepath.Clean(GetStorageDirectory()))
}

// ValidateHostPathForCaller checks whether the current caller may use a host
// path for a storage entry. Root on the Dokku server may use any path. Other
// callers may only use a directory directly inside the storage directory that
// is not a symlink, and may not use docker named volumes.
func ValidateHostPathForCaller(hostPath string) error {
	if common.IsRootCaller() {
		return nil
	}

	if !filepath.IsAbs(hostPath) {
		return hostPathNotAllowedError()
	}

	cleaned := filepath.Clean(hostPath)
	if filepath.Dir(cleaned) != filepath.Clean(GetStorageDirectory()) {
		return hostPathNotAllowedError()
	}

	base := filepath.Base(cleaned)
	if base == "." || base == ".." || !hostPathBaseRegexp.MatchString(base) {
		return hostPathNotAllowedError()
	}

	info, err := os.Lstat(cleaned)
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		return hostPathNotAllowedError()
	}

	return nil
}

// validateAttachmentHostPathForCaller checks whether the current caller may
// attach an entry to an app. An entry with no host path, such as a k3s entry
// backed by a storage class, is always allowed. Otherwise the host path must
// pass ValidateHostPathForCaller, unless the app already holds an identical
// attachment, so re-declaring an existing mount grants nothing new.
func validateAttachmentHostPathForCaller(appName string, entry *Entry, attachment *Attachment) error {
	if entry.HostPath == "" {
		return nil
	}

	err := ValidateHostPathForCaller(entry.HostPath)
	if err == nil {
		return nil
	}

	identical, loadErr := appHasIdenticalAttachment(appName, attachment)
	if loadErr != nil {
		return loadErr
	}
	if identical {
		return nil
	}

	return err
}

// appHasIdenticalAttachment reports whether an app already holds an attachment
// with the same entry, container path, process type, phases and mount options
// as the candidate
func appHasIdenticalAttachment(appName string, candidate *Attachment) (bool, error) {
	attachments, err := LoadAttachments(appName)
	if err != nil {
		return false, err
	}

	for _, existing := range attachments {
		if attachmentsIdentical(existing, candidate) {
			return true, nil
		}
	}

	return false, nil
}

// attachmentsIdentical reports whether two attachments mount the same entry in
// the same way. Process types are compared by their effective scope and phases
// as a set, since both are stored in more than one form.
func attachmentsIdentical(first *Attachment, second *Attachment) bool {
	if first.EntryName != second.EntryName || first.ContainerPath != second.ContainerPath {
		return false
	}
	if first.EffectiveProcessType() != second.EffectiveProcessType() {
		return false
	}
	if first.Subpath != second.Subpath || first.Readonly != second.Readonly {
		return false
	}
	if first.VolumeOptions != second.VolumeOptions || first.VolumeChown != second.VolumeChown {
		return false
	}

	return phaseSetsEqual(first.Phases, second.Phases)
}

// phaseSetsEqual reports whether two phase lists hold the same phases
func phaseSetsEqual(first []string, second []string) bool {
	firstSet := slices.Clone(first)
	secondSet := slices.Clone(second)
	slices.Sort(firstSet)
	slices.Sort(secondSet)
	return slices.Equal(slices.Compact(firstSet), slices.Compact(secondSet))
}
