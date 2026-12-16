package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/dokku/dokku/plugins/common"
)

// AttachmentsProperty is the property-list key used to store attachments
// for an app. All process types live under one list and carry their own
// ProcessType field; we filter on read.
const AttachmentsProperty = "mounts"

// PluginName is the name we register with the property system.
const PluginName = "storage"

// PhaseDeploy is the standard deploy phase identifier.
const PhaseDeploy = "deploy"

// PhaseRun is the standard run phase identifier.
const PhaseRun = "run"

// DefaultProcessType is the wildcard process type that applies to every
// process. Mirrors docker-options' DefaultProcessType.
const DefaultProcessType = "_default_"

// Attachment is the source of truth for *how* an app uses a storage entry.
// One Attachment binds one entry into one container path on one app.
type Attachment struct {
	EntryName     string   `json:"entry_name"`
	ContainerPath string   `json:"container_path"`
	Phases        []string `json:"phases"`
	ProcessType   string   `json:"process_type,omitempty"`
	Subpath       string   `json:"subpath,omitempty"`
	Readonly      bool     `json:"readonly,omitempty"`
	VolumeOptions string   `json:"volume_options,omitempty"`
	VolumeChown   string   `json:"volume_chown,omitempty"`
}

// Validate checks an Attachment's fields against structural rules.
func (a *Attachment) Validate() error {
	if a == nil {
		return errors.New("attachment is nil")
	}
	if a.EntryName == "" {
		return errors.New("attachment is missing entry name")
	}
	if a.ContainerPath == "" {
		return errors.New("attachment is missing container path")
	}
	if !strings.HasPrefix(a.ContainerPath, "/") {
		return fmt.Errorf("attachment container path %q must be absolute", a.ContainerPath)
	}
	if common.ContainsControlCharacter(a.ContainerPath) {
		return fmt.Errorf("attachment container path %q must not contain control characters", a.ContainerPath)
	}
	if common.ContainsControlCharacter(a.Subpath) {
		return fmt.Errorf("attachment subpath %q must not contain control characters", a.Subpath)
	}
	if len(a.Phases) == 0 {
		return errors.New("attachment must specify at least one phase")
	}
	for _, phase := range a.Phases {
		if phase != PhaseDeploy && phase != PhaseRun {
			return fmt.Errorf("attachment phase %q is not supported (must be %q or %q)", phase, PhaseDeploy, PhaseRun)
		}
	}
	return nil
}

// ValidateForDockerLocal checks the fields a docker-local attachment renders
// into a docker -v argument, in addition to the structural rules in Validate
func (a *Attachment) ValidateForDockerLocal() error {
	if err := a.Validate(); err != nil {
		return err
	}
	if containsVolumeSeparator(a.ContainerPath) {
		return fmt.Errorf("attachment container path %q must not contain whitespace, quotes, backslashes or colons", a.ContainerPath)
	}
	return ValidateVolumeOptions(a.VolumeOptions)
}

// EffectiveProcessType returns the process type an attachment is scoped to,
// treating an unset value as the default scope so attachments written before
// the field existed still sort into a scope.
func (a *Attachment) EffectiveProcessType() string {
	if a == nil || a.ProcessType == "" {
		return DefaultProcessType
	}

	return a.ProcessType
}

// AppliesToProcessType reports whether an attachment is mounted into the
// container being built for the given process type. The default scope applies
// to every process; a named scope applies only to itself. An empty processType
// names a container that belongs to no process at all - a `dokku run` one-off,
// an app.json deploy task, a k3s cron job - and so sees the default scope only.
func (a *Attachment) AppliesToProcessType(processType string) bool {
	if processType == "" {
		processType = DefaultProcessType
	}

	scope := a.EffectiveProcessType()
	return scope == DefaultProcessType || scope == processType
}

// scopesOverlap reports whether two process-type scopes can both apply to one
// container. The default scope overlaps every named scope; two named scopes
// overlap only when they are equal.
func scopesOverlap(first string, second string) bool {
	return first == DefaultProcessType || second == DefaultProcessType || first == second
}

// LoadAttachments returns every attachment registered against an app.
func LoadAttachments(appName string) ([]*Attachment, error) {
	lines, err := common.PropertyListGet(PluginName, appName, AttachmentsProperty)
	if err != nil {
		return nil, fmt.Errorf("unable to read storage attachments for %q: %w", appName, err)
	}

	return decodeAttachments(appName, lines)
}

// decodeAttachments parses the stored attachment lines of an app.
func decodeAttachments(appName string, lines []string) ([]*Attachment, error) {
	attachments := []*Attachment{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		attachment := &Attachment{}
		if err := json.Unmarshal([]byte(line), attachment); err != nil {
			return nil, fmt.Errorf("unable to parse storage attachment for %q: %w", appName, err)
		}
		attachments = append(attachments, attachment)
	}
	return attachments, nil
}

// SaveAttachments overwrites the entire attachment list for an app.
func SaveAttachments(appName string, attachments []*Attachment) error {
	lines, err := encodeAttachments(appName, attachments)
	if err != nil {
		return err
	}
	return common.PropertyListWrite(PluginName, appName, AttachmentsProperty, lines)
}

// UpdateAttachments loads the attachment list for an app, passes it to fn and
// saves the list fn returns, holding the app's storage property lock across
// the read and the write so concurrent mounts and unmounts cannot drop each
// other's changes. Nothing is saved when fn returns an error.
func UpdateAttachments(appName string, fn func(attachments []*Attachment) ([]*Attachment, error)) error {
	return common.PropertyListUpdate(PluginName, appName, AttachmentsProperty, func(lines []string) ([]string, error) {
		attachments, err := decodeAttachments(appName, lines)
		if err != nil {
			return nil, err
		}

		attachments, err = fn(attachments)
		if err != nil {
			return nil, err
		}

		return encodeAttachments(appName, attachments)
	})
}

// encodeAttachments serializes attachments into stored attachment lines.
func encodeAttachments(appName string, attachments []*Attachment) ([]string, error) {
	lines := make([]string, 0, len(attachments))
	for _, attachment := range attachments {
		data, err := json.Marshal(attachment)
		if err != nil {
			return nil, fmt.Errorf("unable to encode storage attachment for %q: %w", appName, err)
		}
		lines = append(lines, string(data))
	}
	return lines, nil
}

// ensureContainerPathFree rejects a candidate whose container path is already
// claimed by an attachment in an overlapping scope. Two attachments bound at
// one container path in overlapping scopes emit two -v flags for the same
// target, leaving which volume the process actually sees up to Docker.
func ensureContainerPathFree(appName string, attachments []*Attachment, candidate *Attachment) error {
	for _, existing := range attachments {
		if existing.ContainerPath != candidate.ContainerPath {
			continue
		}
		if !scopesOverlap(existing.EffectiveProcessType(), candidate.EffectiveProcessType()) {
			continue
		}

		return fmt.Errorf("Container path %s on app %s is already mounted by storage entry %s for process type %s",
			candidate.ContainerPath, appName, existing.EntryName, existing.EffectiveProcessType())
	}

	return nil
}

// AddAttachment appends an attachment, rejecting duplicates of the same
// (entry_name, container_path, process_type) tuple as well as container paths
// already claimed by an attachment in an overlapping scope.
func AddAttachment(appName string, attachment *Attachment) error {
	if err := attachment.Validate(); err != nil {
		return err
	}

	return UpdateAttachments(appName, func(attachments []*Attachment) ([]*Attachment, error) {
		for _, existing := range attachments {
			if existing.EntryName == attachment.EntryName &&
				existing.ContainerPath == attachment.ContainerPath &&
				existing.EffectiveProcessType() == attachment.EffectiveProcessType() {
				return nil, fmt.Errorf("storage entry %q is already mounted at %q for process type %q on app %q",
					attachment.EntryName, attachment.ContainerPath, attachment.EffectiveProcessType(), appName)
			}
		}

		if err := ensureContainerPathFree(appName, attachments, attachment); err != nil {
			return nil, err
		}

		return append(attachments, attachment), nil
	})
}

// UpsertAttachment inserts an attachment, or updates the mount-time fields
// on an existing one matching the same (entry_name, container_path,
// process_type) tuple. Returns created=true when a new attachment was
// appended, created=false when an existing one was rewritten.
//
// Mount-time fields (Phases, Subpath, Readonly, VolumeOptions, VolumeChown)
// are overwritten wholesale, not merged: passing an empty Subpath or a
// false Readonly clears any previously-set value, mirroring the operator's
// "set the flags as I just typed them" intent and the same idempotent
// contract storage:create offers for entries.
//
// A new attachment is rejected when its container path is already claimed by
// an attachment in an overlapping scope.
func UpsertAttachment(appName string, attachment *Attachment) (bool, error) {
	if err := attachment.Validate(); err != nil {
		return false, err
	}

	created := false
	err := UpdateAttachments(appName, func(attachments []*Attachment) ([]*Attachment, error) {
		for _, existing := range attachments {
			if existing.EntryName == attachment.EntryName &&
				existing.ContainerPath == attachment.ContainerPath &&
				existing.EffectiveProcessType() == attachment.EffectiveProcessType() {
				existing.Phases = attachment.Phases
				existing.Subpath = attachment.Subpath
				existing.Readonly = attachment.Readonly
				existing.VolumeOptions = attachment.VolumeOptions
				existing.VolumeChown = attachment.VolumeChown
				return attachments, nil
			}
		}

		// Only the append branch needs the overlap check: rewriting an existing
		// tuple in place would otherwise trip over the attachment it is updating.
		if err := ensureContainerPathFree(appName, attachments, attachment); err != nil {
			return nil, err
		}

		created = true
		return append(attachments, attachment), nil
	})
	if err != nil {
		return false, err
	}
	return created, nil
}

// RemoveAttachment removes the attachment matching the given entry and
// optional container path. If containerPath is empty and there is more
// than one match, returns an error.
func RemoveAttachment(appName string, entryName string, containerPath string) error {
	return UpdateAttachments(appName, func(attachments []*Attachment) ([]*Attachment, error) {
		return removeMatchingAttachments(attachments, appName, entryName, containerPath)
	})
}

// removeMatchingAttachments returns the given list with the attachments
// matching the entry and optional container path dropped. Working against an
// in-memory list lets storage:unmount resolve several mounts before any of
// them is written, so one unresolvable mount removes none of them.
func removeMatchingAttachments(attachments []*Attachment, appName string, entryName string, containerPath string) ([]*Attachment, error) {
	matches := []*Attachment{}
	keep := []*Attachment{}
	for _, attachment := range attachments {
		if attachment.EntryName == entryName && (containerPath == "" || attachment.ContainerPath == containerPath) {
			matches = append(matches, attachment)
			continue
		}
		keep = append(keep, attachment)
	}

	if len(matches) == 0 {
		if containerPath == "" {
			return nil, fmt.Errorf("storage entry %q is not mounted on app %q", entryName, appName)
		}
		return nil, fmt.Errorf("storage entry %q is not mounted at %q on app %q", entryName, containerPath, appName)
	}
	if len(matches) > 1 && containerPath == "" {
		paths := []string{}
		for _, attachment := range matches {
			paths = append(paths, attachment.ContainerPath)
		}
		sort.Strings(paths)
		return nil, fmt.Errorf("storage entry %q is mounted at multiple paths on app %q (%s); pass --container-dir to disambiguate",
			entryName, appName, strings.Join(paths, ", "))
	}

	return keep, nil
}

// AttachmentsForPhase returns the subset of an app's attachments that
// apply to the given phase, sorted for stable output.
func AttachmentsForPhase(appName string, phase string) ([]*Attachment, error) {
	attachments, err := LoadAttachments(appName)
	if err != nil {
		return nil, err
	}

	filtered := []*Attachment{}
	for _, attachment := range attachments {
		for _, p := range attachment.Phases {
			if p == phase {
				filtered = append(filtered, attachment)
				break
			}
		}
	}

	sort.Slice(filtered, func(i, j int) bool {
		if filtered[i].EntryName != filtered[j].EntryName {
			return filtered[i].EntryName < filtered[j].EntryName
		}
		return filtered[i].ContainerPath < filtered[j].ContainerPath
	})
	return filtered, nil
}

// AppsUsingEntry returns the list of app names that have at least one
// attachment referencing the given entry name. Used by storage:destroy
// to refuse removing an entry that's still mounted.
func AppsUsingEntry(entryName string) ([]string, error) {
	apps, err := common.DokkuApps()
	if err != nil {
		if errors.Is(err, common.NoAppsExist) {
			return nil, nil
		}
		return nil, err
	}

	using := []string{}
	for _, app := range apps {
		attachments, err := LoadAttachments(app)
		if err != nil {
			return nil, err
		}
		for _, attachment := range attachments {
			if attachment.EntryName == entryName {
				using = append(using, app)
				break
			}
		}
	}
	sort.Strings(using)
	return using, nil
}

// allowedVolumeOptions are the bind mount options docker accepts after the
// container path of a -v argument
var allowedVolumeOptions = map[string]bool{
	"cached":     true,
	"consistent": true,
	"delegated":  true,
	"nocopy":     true,
	"private":    true,
	"rprivate":   true,
	"ro":         true,
	"rshared":    true,
	"rslave":     true,
	"rw":         true,
	"shared":     true,
	"slave":      true,
	"z":          true,
	"Z":          true,
}

// ValidateVolumeOptions checks a comma-separated list of bind mount options
func ValidateVolumeOptions(options string) error {
	if options == "" {
		return nil
	}

	for _, option := range strings.Split(options, ",") {
		if !allowedVolumeOptions[option] {
			return fmt.Errorf("volume option %q is not supported, must be one of cached, consistent, delegated, nocopy, private, rprivate, ro, rshared, rslave, rw, shared, slave, z or Z", option)
		}
	}

	return nil
}

// containsVolumeSeparator reports whether a value holds a character that
// separates arguments or fields of a docker -v argument
func containsVolumeSeparator(value string) bool {
	return strings.IndexFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || r == '\'' || r == '"' || r == '\\' || r == ':'
	}) != -1
}
