package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/dokku/plugins/common/shellwords"
	dockeroptions "github.com/dokku/dokku/plugins/docker-options"
)

// MigratedProperty is the per-app marker recording that legacy
// docker-options `-v` and `--volume` lines have been examined, and drained
// into named storage entries plus attachments where possible. Written via the property store so it is
// visible to property-store backup/restore tooling, replacing the old
// filesystem flag file at `data/storage-registry/migrations/<app>`.
const MigratedProperty = "legacy-mounts-migrated"

// MigratedPropertyVersion is the value MigratedProperty carries once an app
// has been through the current migration. Earlier releases wrote "true" and
// drained only the default process-type scope, or "2" and drained only `-v`
// lines, so an app still holding one of those values is rescanned once.
const MigratedPropertyVersion = "3"

// migrationFlagDir / migrationFlagFile remain for one release cycle so
// the upgrade-cycle helper convertLegacyMigrationFlag can drain any
// leftover flag files into the new property.
// TODO(post-deprecation): remove both functions and the
// migrationFlagDir entry in triggers.go's install directory list.
func migrationFlagDir() string {
	return filepath.Join(RegistryDirectory(), "migrations")
}

func migrationFlagFile(appName string) string {
	return filepath.Join(migrationFlagDir(), appName)
}

// MigrateApp re-runs the legacy migration for a single app so an
// operator can force-rescan an app whose docker-options state changed
// after the bulk install-time pass. Used by `dokku storage:migrate
// <app>`. The marker property is intentionally left in place, so a re-run on
// an app with no new mount options preserves the existing "had legacy state"
// signal.
func MigrateApp(appName string) error {
	if err := convertLegacyMigrationFlag(appName); err != nil {
		return err
	}
	if err := migrateApp(appName, true); err != nil {
		return fmt.Errorf("storage migration failed for app %q: %w", appName, err)
	}
	return nil
}

// MigrateLegacyMounts walks every app and converts its legacy `-v`
// and `--volume` docker-options entries into named storage entries plus attachments.
// Idempotent: the per-app legacy-mounts-migrated property short-circuits
// re-runs. An app that cannot be migrated is not marked as migrated and only
// gets a warning, so that the other apps and the install are not affected.
func MigrateLegacyMounts() error {
	apps, err := common.DokkuApps()
	if err != nil {
		if errors.Is(err, common.NoAppsExist) {
			return nil
		}
		return err
	}

	for _, app := range apps {
		if err := migrateLegacyMountsForApp(app); err != nil {
			common.LogWarn(fmt.Sprintf("Unable to migrate the volume docker options of %s: %s", app, err.Error()))
		}
	}
	return nil
}

// migrateLegacyMountsForApp runs the install-time migration of one app
func migrateLegacyMountsForApp(appName string) error {
	if err := convertLegacyMigrationFlag(appName); err != nil {
		return err
	}
	return migrateApp(appName, false)
}

// convertLegacyMigrationFlag drains the legacy filesystem flag file
// (data/storage-registry/migrations/<app>) into the new
// legacy-mounts-migrated property and removes the file. Runs as part
// of the per-app loop so installs upgrading from the previous release
// surface the marker in the property store without re-running the
// drain logic. No-op when the flag file is absent.
// TODO(post-deprecation): remove this helper and its callers.
func convertLegacyMigrationFlag(appName string) error {
	path := migrationFlagFile(appName)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := common.PropertyWrite(PluginName, appName, MigratedProperty, "true"); err != nil {
		return err
	}
	return os.Remove(path)
}

// migrateApp performs the per-app migration across every process-type scope
// docker-options holds options for. The default scope is migrated first: the
// per-scope drain skips a named-scope mount that the default scope already
// covers, which only works once the default scope's attachments exist. The other
// scopes are therefore left in place too when the default scope is left in place
// because one of its options cannot be parsed.
//
// force bypasses the version gate, which is what `dokku storage:migrate <app>`
// wants - it exists so an operator can rescan an app whose docker-options
// state changed after the bulk install-time pass. It also applies the host path
// rule of `storage:mount` to the caller, which the install-time pass does not.
func migrateApp(appName string, force bool) error {
	migrated := common.PropertyGet(PluginName, appName, MigratedProperty)
	if !force && migrated == MigratedPropertyVersion {
		return nil
	}

	processTypes := []string{DefaultProcessType}
	named, err := dockeroptions.ListProcessTypesWithOptions(appName)
	if err != nil {
		return err
	}
	processTypes = append(processTypes, named...)

	examined := false
	for _, processType := range processTypes {
		scopeExamined, unreadable, err := migrateProcessScope(appName, processType, force)
		if err != nil {
			return err
		}
		examined = examined || scopeExamined
		if processType == DefaultProcessType && scopeExamined && unreadable {
			break
		}
	}

	// An app that never had legacy state keeps no marker at all, so
	// `storage:report` (and future tooling) can still tell it apart from one
	// that did. An app whose mounts were all left in docker options does get
	// one, so it is not rescanned on every install. An app already carrying an
	// older marker keeps one, advanced to the current version so it stops being
	// rescanned.
	if !examined && migrated == "" {
		return nil
	}

	return common.PropertyWrite(PluginName, appName, MigratedProperty, MigratedPropertyVersion)
}

// legacyMount is a mount held in docker options, together with every stored
// option that declares it
type legacyMount struct {
	parsed  StorageListEntry
	options []legacyMountOption
}

// legacyMountOption is a stored docker option and the phase it is stored in
type legacyMountOption struct {
	phase  string
	option string
}

// phases returns the phases the mount is declared in, without duplicates
func (m *legacyMount) phases() []string {
	phases := []string{}
	for _, option := range m.options {
		if !slices.Contains(phases, option.phase) {
			phases = append(phases, option.phase)
		}
	}
	return phases
}

// migrateProcessScope converts one process-type scope's mount options into
// attachments. Mounts that cannot be converted are left in docker options, and
// so is the whole scope when one of its options cannot be parsed. Reports
// whether the scope held any mount option, and whether it has an option that
// cannot be parsed. Mounts of host paths that the caller may not use are left in
// place when checkHostPath is set.
func migrateProcessScope(appName string, processType string, checkHostPath bool) (examined bool, unreadable bool, err error) {
	mounts := map[StorageListEntry]*legacyMount{}
	var parseError error
	for _, phase := range []string{PhaseDeploy, PhaseRun} {
		options, err := dockeroptions.GetDockerOptionsForProcessPhase(appName, processType, phase)
		if err != nil {
			return false, false, err
		}

		if err := dockeroptions.ValidateStoredOptions(appName, processType, phase, options); err != nil && parseError == nil {
			parseError = err
		}

		for _, option := range options {
			value, ok := mountOptionValue(option)
			if !ok {
				continue
			}
			examined = true

			parsed := ParseMountPath(value)
			if parsed.HostPath == "" || parsed.ContainerPath == "" {
				continue
			}

			if mounts[parsed] == nil {
				mounts[parsed] = &legacyMount{parsed: parsed}
			}
			mounts[parsed].options = append(mounts[parsed].options, legacyMountOption{phase: phase, option: option})
		}
	}

	if parseError != nil {
		if examined {
			common.LogWarn(fmt.Sprintf("Leaving the volume docker options of %s in place: %s. Then run 'dokku storage:migrate %s'", appName, parseError.Error(), appName))
		}
		return examined, true, nil
	}

	if len(mounts) == 0 {
		return examined, false, nil
	}

	if scheduler := appSchedulerFor(appName); scheduler != SchedulerDockerLocal {
		common.LogWarn(fmt.Sprintf("Leaving the volume docker options of %s in place, as storage entries for the %s scheduler cannot be created from them", appName, scheduler))
		return examined, false, nil
	}

	sorted := make([]*legacyMount, 0, len(mounts))
	for _, mount := range mounts {
		sorted = append(sorted, mount)
	}
	sort.Slice(sorted, func(i int, j int) bool {
		return mountSortKey(sorted[i].parsed) < mountSortKey(sorted[j].parsed)
	})

	for _, mount := range sorted {
		if err := migrateMount(appName, processType, mount, checkHostPath); err != nil {
			return false, false, err
		}
	}

	return examined, false, nil
}

// mountSortKey returns a key that orders mounts by host and container path
func mountSortKey(mount StorageListEntry) string {
	return fmt.Sprintf("%s:%s:%t:%s", mount.HostPath, mount.ContainerPath, mount.Readonly, mount.VolumeOptions)
}

// mountOptionValue returns the unquoted value of a stored `-v` or `--volume`
// docker option. An option that cannot be split into shell words is matched as
// is, without the quotes it starts with.
func mountOptionValue(option string) (string, bool) {
	words, err := shellwords.Split(option)
	if err != nil {
		words = strings.Fields(strings.TrimLeft(option, `'"`))
	}
	if len(words) == 0 {
		return "", false
	}

	if words[0] == "-v" || words[0] == "--volume" {
		return strings.Join(words[1:], " "), true
	}

	value := strings.Join(words, " ")
	for _, prefix := range []string{"--volume=", "-v=", "-v"} {
		if trimmed, ok := strings.CutPrefix(value, prefix); ok {
			return trimmed, true
		}
	}

	return "", false
}

// migrateMount converts one mount into a storage entry and an attachment, and
// removes the docker options that declared it. The options are left in place,
// with a warning, when the mount is not valid for a storage entry, would mount a
// different host path, or conflicts with another mount of the app. With
// checkHostPath, they are also left in place when the caller may not use the
// host path of the storage entry.
func migrateMount(appName string, processType string, mount *legacyMount, checkHostPath bool) error {
	entryPath, ok := entryPathForDockerPath(mount.parsed.HostPath)
	if !ok {
		warnMountLeftInPlace(appName, mount, fmt.Errorf("a storage entry would mount %s instead", HostPathForDocker(mount.parsed.HostPath)))
		return nil
	}

	entry := legacyEntryFor(entryPath)
	attachment := &Attachment{
		EntryName:     entry.Name,
		ContainerPath: mount.parsed.ContainerPath,
		Phases:        mount.phases(),
		ProcessType:   processType,
		Readonly:      mount.parsed.Readonly,
		VolumeOptions: mount.parsed.VolumeOptions,
	}

	if err := entry.Validate(); err != nil {
		warnMountLeftInPlace(appName, mount, err)
		return nil
	}
	if err := attachment.ValidateForDockerLocal(); err != nil {
		warnMountLeftInPlace(appName, mount, err)
		return nil
	}
	if checkHostPath {
		if err := ValidateHostPathForCaller(entry.HostPath); err != nil {
			warnMountLeftInPlace(appName, mount, err)
			return nil
		}
	}

	entryExists := EntryExists(entry.Name)
	if entryExists {
		existing, err := LoadEntry(entry.Name)
		if err != nil {
			return err
		}
		if existing.HostPath != entry.HostPath || existing.Scheduler != entry.Scheduler {
			return fmt.Errorf("legacy entry %q already exists with conflicting fields", entry.Name)
		}
	}

	var conflict error
	err := UpdateAttachments(appName, func(existing []*Attachment) ([]*Attachment, error) {
		updated, err := mergeLegacyAttachment(appName, existing, attachment)
		if err != nil {
			conflict = err
			return existing, nil
		}

		if !entryExists {
			if err := SaveEntry(entry); err != nil {
				return nil, err
			}
		}
		return updated, nil
	})
	if err != nil {
		return err
	}
	if conflict != nil {
		warnMountLeftInPlace(appName, mount, conflict)
		return nil
	}

	for _, option := range mount.options {
		if err := dockeroptions.RemoveDockerOptionFromProcessPhases(appName, []string{processType}, []string{option.phase}, option.option); err != nil {
			return err
		}
	}
	return nil
}

// warnMountLeftInPlace warns that the docker options of a mount were not
// converted into a storage entry
func warnMountLeftInPlace(appName string, mount *legacyMount, reason error) {
	for _, option := range mount.options {
		common.LogWarn(fmt.Sprintf("Leaving the %s docker option %q of %s in place: %s", option.phase, option.option, appName, reason.Error()))
	}
}

// mergeLegacyAttachment returns the attachments of an app with a migrated one
// added. The phases of an attachment the app already has are extended instead
// of adding a second one. Phases of a process mount that an identical
// default-scope attachment already mounts are skipped, as recording both would
// manufacture two -v flags for one container path. An error is returned when
// the mount conflicts with an existing attachment, in which case the existing
// attachments are not modified.
func mergeLegacyAttachment(appName string, existing []*Attachment, candidate *Attachment) ([]*Attachment, error) {
	phases := candidate.Phases
	var current *Attachment
	others := []*Attachment{}
	for _, attachment := range existing {
		if attachment.EntryName == candidate.EntryName &&
			attachment.ContainerPath == candidate.ContainerPath &&
			attachment.EffectiveProcessType() == candidate.EffectiveProcessType() {
			current = attachment
			continue
		}
		others = append(others, attachment)
	}

	if current != nil {
		if !mountsIdentically(current, candidate) {
			return nil, fmt.Errorf("%s is already mounted with different settings", candidate.ContainerPath)
		}
		phases = phasesWithout(phases, current.Phases)
	}

	if candidate.EffectiveProcessType() != DefaultProcessType {
		for _, attachment := range others {
			if attachment.EffectiveProcessType() == DefaultProcessType &&
				attachment.EntryName == candidate.EntryName &&
				attachment.ContainerPath == candidate.ContainerPath &&
				mountsIdentically(attachment, candidate) {
				phases = phasesWithout(phases, attachment.Phases)
			}
		}
	}

	if len(phases) == 0 {
		return existing, nil
	}

	overlapping := []*Attachment{}
	for _, attachment := range others {
		if len(phasesWithout(phases, attachment.Phases)) < len(phases) {
			overlapping = append(overlapping, attachment)
		}
	}
	if err := ensureContainerPathFree(appName, overlapping, candidate); err != nil {
		return nil, err
	}

	if current != nil {
		current.Phases = append(current.Phases, phases...)
		return existing, nil
	}

	added := *candidate
	added.Phases = phases
	return append(existing, &added), nil
}

// mountsIdentically reports whether an attachment of the same entry and
// container path mounts the whole volume with the same settings as a migrated
// one
func mountsIdentically(attachment *Attachment, candidate *Attachment) bool {
	return attachment.Subpath == "" &&
		attachment.Readonly == candidate.Readonly &&
		attachment.VolumeOptions == candidate.VolumeOptions
}

// phasesWithout returns the phases that are not in the excluded list
func phasesWithout(phases []string, excluded []string) []string {
	remaining := []string{}
	for _, phase := range phases {
		if !slices.Contains(excluded, phase) {
			remaining = append(remaining, phase)
		}
	}
	return remaining
}
