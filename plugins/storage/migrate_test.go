package storage

import (
	"io"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/dokku/dokku/plugins/common"
	dockeroptions "github.com/dokku/dokku/plugins/docker-options"
)

// setupMigrationEnv reuses withTempLibRoot for DOKKU_LIB_ROOT plus the
// permission-helper user/group overrides, then layers DOKKU_ROOT and
// PLUGIN_PATH on top so DokkuApps can find the staged apps. Mirrors the
// docker-options migration test fixture.
func setupMigrationEnv(t *testing.T) (libRoot string, dokkuRoot string) {
	t.Helper()
	libRoot = withTempLibRoot(t)
	dokkuRoot = t.TempDir()

	t.Setenv("DOKKU_ROOT", dokkuRoot)
	t.Setenv("PLUGIN_PATH", filepath.Join(libRoot, "plugins"))

	// MigrateLegacyMounts creates the flag dir before iterating apps;
	// migrateApp (the per-app helper) assumes it already exists. Pre-
	// create it so tests that call migrateApp directly don't trip.
	if err := os.MkdirAll(migrationFlagDir(), 0755); err != nil {
		t.Fatalf("mkdir migration flag dir: %v", err)
	}

	return libRoot, dokkuRoot
}

// stageApp registers the named app under DOKKU_ROOT so DokkuApps can
// see it, and seeds its docker-options property files for the requested
// phases. Each map entry is a phase ("deploy", "run", "build") whose
// value is the full property-list contents (one option per line).
func stageApp(t *testing.T, dokkuRoot string, app string, options map[string][]string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dokkuRoot, app), 0755); err != nil {
		t.Fatalf("mkdir app: %v", err)
	}
	for phase, lines := range options {
		if err := dockeroptions.AddDockerOptionToPhases(app, []string{phase}, ""); err != nil {
			t.Fatalf("seed property file: %v", err)
		}
		// Replace whatever AddDockerOptionToPhases left with the precise
		// list the test wants, since it appends rather than overwriting.
		key := "_default_." + phase
		if err := common.PropertyListWrite("docker-options", app, key, lines); err != nil {
			t.Fatalf("PropertyListWrite: %v", err)
		}
	}
}

func phaseOptions(t *testing.T, app string, phase string) []string {
	t.Helper()
	got, err := dockeroptions.GetDockerOptionsForPhase(app, phase)
	if err != nil {
		t.Fatalf("GetDockerOptionsForPhase %s/%s: %v", app, phase, err)
	}
	return got
}

func TestMigrateAppSinglePhase(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"-v /var/log:/log", "--restart=on-failure:5"},
	})

	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	entry := LegacyMountToEntry("/var/log:/log")
	if !EntryExists(entry.Name) {
		t.Fatalf("expected entry %s on disk", entry.Name)
	}
	loaded, err := LoadEntry(entry.Name)
	if err != nil {
		t.Fatalf("LoadEntry: %v", err)
	}
	if loaded.HostPath != "/var/log" {
		t.Errorf("entry HostPath = %s, want /var/log", loaded.HostPath)
	}
	if loaded.Scheduler != SchedulerDockerLocal {
		t.Errorf("entry Scheduler = %s, want %s", loaded.Scheduler, SchedulerDockerLocal)
	}

	attachments, err := LoadAttachments("alpha")
	if err != nil {
		t.Fatalf("LoadAttachments: %v", err)
	}
	if len(attachments) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(attachments))
	}
	att := attachments[0]
	if att.EntryName != entry.Name || att.ContainerPath != "/log" {
		t.Errorf("attachment = %+v, want entry=%s container=/log", att, entry.Name)
	}
	if len(att.Phases) != 1 || att.Phases[0] != PhaseDeploy {
		t.Errorf("attachment phases = %v, want [deploy]", att.Phases)
	}

	// docker-options drained the -v line but kept everything else.
	deployAfter := phaseOptions(t, "alpha", "deploy")
	if !equalSorted(deployAfter, []string{"--restart=on-failure:5"}) {
		t.Errorf("deploy options after migration = %v, want [--restart=on-failure:5]", deployAfter)
	}

	// Property marker is in place.
	if !common.PropertyExists(PluginName, "alpha", MigratedProperty) {
		t.Errorf("legacy-mounts-migrated property missing")
	}
}

func TestMigrateAppCrossPhaseGroupsIntoOneAttachment(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	// Same -v in both phases groups into one attachment with phases = [deploy, run].
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"-v /data:/d"},
		"run":    {"-v /data:/d"},
	})

	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	attachments, err := LoadAttachments("alpha")
	if err != nil {
		t.Fatalf("LoadAttachments: %v", err)
	}
	if len(attachments) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(attachments))
	}
	got := attachments[0].Phases
	sort.Strings(got)
	if !equalSorted(got, []string{PhaseDeploy, PhaseRun}) {
		t.Errorf("phases = %v, want [deploy run]", got)
	}

	// Drain affected both phases.
	if got := phaseOptions(t, "alpha", "deploy"); len(got) != 0 {
		t.Errorf("deploy options after migration = %v, want []", got)
	}
	if got := phaseOptions(t, "alpha", "run"); len(got) != 0 {
		t.Errorf("run options after migration = %v, want []", got)
	}
}

func TestMigrateAppPreservesVolumeOptions(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"-v /ro:/r:ro", "-v /label:/l:Z"},
	})

	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	atts, err := LoadAttachments("alpha")
	if err != nil {
		t.Fatalf("LoadAttachments: %v", err)
	}
	byPath := map[string]*Attachment{}
	for _, a := range atts {
		byPath[a.ContainerPath] = a
	}

	if a := byPath["/r"]; a == nil {
		t.Fatalf("missing /r attachment")
	} else if !a.Readonly || a.VolumeOptions != "" {
		t.Errorf("/r attachment = readonly=%v opts=%q, want readonly=true opts=\"\"", a.Readonly, a.VolumeOptions)
	}

	if a := byPath["/l"]; a == nil {
		t.Fatalf("missing /l attachment")
	} else if a.Readonly || a.VolumeOptions != "Z" {
		t.Errorf("/l attachment = readonly=%v opts=%q, want readonly=false opts=\"Z\"", a.Readonly, a.VolumeOptions)
	}
}

func TestMigrateAppIdempotent(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"-v /var/log:/log"},
	})

	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("first migrateApp: %v", err)
	}

	// Re-stage the same -v line by hand to simulate someone re-adding
	// the legacy form via docker-options:add after migration. The
	// migration is gated by the per-app flag file at the
	// MigrateLegacyMounts level, but migrateApp itself should still be
	// safe to call directly: a second run produces no duplicates.
	if err := common.PropertyListWrite("docker-options", "alpha", "_default_.deploy", []string{"-v /var/log:/log"}); err != nil {
		t.Fatalf("re-stage: %v", err)
	}
	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("second migrateApp: %v", err)
	}

	atts, err := LoadAttachments("alpha")
	if err != nil {
		t.Fatalf("LoadAttachments: %v", err)
	}
	if len(atts) != 1 {
		t.Errorf("expected 1 attachment after rerun, got %d", len(atts))
	}
}

func TestMigrateLegacyMountsBulkAndFlagFastPath(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"-v /alpha-data:/data"},
	})
	stageApp(t, dokkuRoot, "beta", map[string][]string{
		"deploy": {"-v /beta-data:/data"},
		"run":    {"-v /beta-data:/data"},
	})

	if err := MigrateLegacyMounts(); err != nil {
		t.Fatalf("MigrateLegacyMounts: %v", err)
	}

	for _, app := range []string{"alpha", "beta"} {
		if !common.PropertyExists(PluginName, app, MigratedProperty) {
			t.Errorf("legacy-mounts-migrated property missing for %s", app)
		}
		atts, err := LoadAttachments(app)
		if err != nil {
			t.Fatalf("LoadAttachments %s: %v", app, err)
		}
		if len(atts) != 1 {
			t.Errorf("%s: expected 1 attachment, got %d", app, len(atts))
		}
	}

	// Re-stage a -v on alpha and rerun MigrateLegacyMounts. The
	// property marker short-circuits per-app migration, so the new
	// line stays in docker-options.
	if err := common.PropertyListWrite("docker-options", "alpha", "_default_.deploy", []string{"-v /sneaky:/x"}); err != nil {
		t.Fatalf("re-stage alpha: %v", err)
	}
	if err := MigrateLegacyMounts(); err != nil {
		t.Fatalf("MigrateLegacyMounts (rerun): %v", err)
	}
	got := phaseOptions(t, "alpha", "deploy")
	if !equalSorted(got, []string{"-v /sneaky:/x"}) {
		t.Errorf("expected sneaky -v line untouched after second pass, got %v", got)
	}
	atts, err := LoadAttachments("alpha")
	if err != nil {
		t.Fatalf("LoadAttachments alpha rerun: %v", err)
	}
	if len(atts) != 1 {
		t.Errorf("expected 1 attachment after rerun, got %d", len(atts))
	}
}

func TestMigrateAppRefusesEntryNameCollision(t *testing.T) {
	libRoot, dokkuRoot := setupMigrationEnv(t)
	_ = libRoot

	// Plant a colliding entry at the legacy-<hash> name with conflicting
	// fields so migration's "fields match" check trips.
	collide := LegacyMountToEntry("/var/log:/log")
	collide.HostPath = "/something/else"
	if err := SaveEntry(collide); err != nil {
		t.Fatalf("seed colliding entry: %v", err)
	}

	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"-v /var/log:/log"},
	})

	if err := migrateApp("alpha", false); err == nil {
		t.Fatalf("expected migrateApp to error on entry name collision")
	}

	// Drain did not happen.
	if got := phaseOptions(t, "alpha", "deploy"); len(got) != 1 || got[0] != "-v /var/log:/log" {
		t.Errorf("expected legacy line preserved on collision, got %v", got)
	}
}

// TestMigrateAppChownsLegacyEntryFiles is the regression for #8557:
// migrating from the install trigger (which runs as root) must produce
// dokku-owned legacy-*.json files. setupMigrationEnv overrides the
// system user/group to the current process user, so we assert against
// that uid rather than the literal dokku one.
func TestMigrateAppChownsLegacyEntryFiles(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"-v /var/log:/log"},
	})

	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	entry := LegacyMountToEntry("/var/log:/log")
	info, err := os.Stat(entryPath(entry.Name))
	if err != nil {
		t.Fatalf("stat entry: %v", err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("stat.Sys is not *syscall.Stat_t")
	}

	current, err := user.Current()
	if err != nil {
		t.Fatalf("user.Current: %v", err)
	}
	if got := strconv.Itoa(int(stat.Uid)); got != current.Uid {
		t.Errorf("entry file uid = %s, want %s", got, current.Uid)
	}
}

// TestMigrateAppNoMountsDoesNotMarkMigrated confirms that an app with
// no legacy `-v` lines leaves the legacy-mounts-migrated property
// unset. Apps that have never had legacy state are distinguishable
// from apps that did and were drained.
func TestMigrateAppNoMountsDoesNotMarkMigrated(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"--restart=on-failure:5"},
	})

	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	if common.PropertyExists(PluginName, "alpha", MigratedProperty) {
		t.Errorf("legacy-mounts-migrated property should not be set for an app with no -v lines")
	}

	atts, err := LoadAttachments("alpha")
	if err != nil {
		t.Fatalf("LoadAttachments: %v", err)
	}
	if len(atts) != 0 {
		t.Errorf("expected 0 attachments, got %d", len(atts))
	}
}

// TestMigrateLegacyMountsConvertsLegacyFlagFile is the upgrade-cycle
// regression: on an install upgrading from the previous release, the
// per-app filesystem flag file under data/storage-registry/migrations/
// must be drained into the property store and removed.
func TestMigrateLegacyMountsConvertsLegacyFlagFile(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"--restart=on-failure:5"},
	})

	flagPath := migrationFlagFile("alpha")
	if err := common.TouchFile(flagPath); err != nil {
		t.Fatalf("touch flag file: %v", err)
	}

	if err := MigrateLegacyMounts(); err != nil {
		t.Fatalf("MigrateLegacyMounts: %v", err)
	}

	// The flag file converts to the old "true" value, which the version gate
	// then treats as stale and rescans, leaving the marker at the current
	// version rather than at the value the flag file carried.
	got := common.PropertyGetDefault(PluginName, "alpha", MigratedProperty, "")
	if got != MigratedPropertyVersion {
		t.Errorf("legacy-mounts-migrated = %q, want %q", got, MigratedPropertyVersion)
	}
	if _, err := os.Stat(flagPath); !os.IsNotExist(err) {
		t.Errorf("expected flag file gone, got err=%v", err)
	}
}

// TestMigrateLegacyMountsRespectsCurrentMarker confirms that the marker is the
// gate: an app with a `-v` line is skipped when it already carries the current
// version, leaving the legacy line in docker-options.
func TestMigrateLegacyMountsRespectsCurrentMarker(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"-v /var/log:/log"},
	})

	if err := common.PropertyWrite(PluginName, "alpha", MigratedProperty, MigratedPropertyVersion); err != nil {
		t.Fatalf("seed property: %v", err)
	}

	if err := MigrateLegacyMounts(); err != nil {
		t.Fatalf("MigrateLegacyMounts: %v", err)
	}

	got := phaseOptions(t, "alpha", "deploy")
	if !equalSorted(got, []string{"-v /var/log:/log"}) {
		t.Errorf("expected -v line preserved, got %v", got)
	}
	atts, err := LoadAttachments("alpha")
	if err != nil {
		t.Fatalf("LoadAttachments: %v", err)
	}
	if len(atts) != 0 {
		t.Errorf("expected 0 attachments (marker gated migration), got %d", len(atts))
	}
}

// TestMigrateLegacyMountsRescansStaleMarker is the other half of that gate.
// Releases before process-scoped migration wrote "true" and drained only the
// default scope, so an app still holding that value has to be rescanned once
// rather than skipped forever.
func TestMigrateLegacyMountsRescansStaleMarker(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"-v /var/log:/log"},
	})

	if err := common.PropertyWrite(PluginName, "alpha", MigratedProperty, "true"); err != nil {
		t.Fatalf("seed property: %v", err)
	}

	if err := MigrateLegacyMounts(); err != nil {
		t.Fatalf("MigrateLegacyMounts: %v", err)
	}

	if got := phaseOptions(t, "alpha", "deploy"); len(got) != 0 {
		t.Errorf("expected -v line drained, got %v", got)
	}
	atts, err := LoadAttachments("alpha")
	if err != nil {
		t.Fatalf("LoadAttachments: %v", err)
	}
	if len(atts) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(atts))
	}
	if got := common.PropertyGetDefault(PluginName, "alpha", MigratedProperty, ""); got != MigratedPropertyVersion {
		t.Errorf("legacy-mounts-migrated = %q, want %q", got, MigratedPropertyVersion)
	}
}

func equalSorted(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	ax := append([]string(nil), a...)
	bx := append([]string(nil), b...)
	sort.Strings(ax)
	sort.Strings(bx)
	for i := range ax {
		if ax[i] != bx[i] {
			return false
		}
	}
	return true
}

// stageProcessOptions seeds a named process-type scope's docker-options
// property file for one phase, the shape `docker-options:add --process worker`
// leaves behind.
func stageProcessOptions(t *testing.T, app string, processType string, phase string, lines []string) {
	t.Helper()
	key := processType + "." + phase
	if err := common.PropertyListWrite("docker-options", app, key, lines); err != nil {
		t.Fatalf("PropertyListWrite: %v", err)
	}
}

func processPhaseOptions(t *testing.T, app string, processType string, phase string) []string {
	t.Helper()
	got, err := dockeroptions.GetDockerOptionsForProcessPhase(app, processType, phase)
	if err != nil {
		t.Fatalf("GetDockerOptionsForProcessPhase %s/%s/%s: %v", app, processType, phase, err)
	}
	return got
}

// TestMigrateAppDrainsProcessScopedMounts is the migration half of #9059. A
// `-v` line registered under `docker-options:add --process worker` used to be
// invisible to storage forever, because the drain only read the default scope.
func TestMigrateAppDrainsProcessScopedMounts(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"-v /var/log:/log"},
	})
	stageProcessOptions(t, "alpha", "worker", "deploy", []string{"-v /var/spool:/spool", "--restart=on-failure:5"})

	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	attachments, err := LoadAttachments("alpha")
	if err != nil {
		t.Fatalf("LoadAttachments: %v", err)
	}
	if len(attachments) != 2 {
		t.Fatalf("expected 2 attachments, got %d", len(attachments))
	}

	scopes := map[string]string{}
	for _, attachment := range attachments {
		scopes[attachment.ContainerPath] = attachment.EffectiveProcessType()
	}
	if scopes["/log"] != DefaultProcessType {
		t.Errorf("expected /log in the default scope, got %q", scopes["/log"])
	}
	if scopes["/spool"] != "worker" {
		t.Errorf("expected /spool scoped to worker, got %q", scopes["/spool"])
	}

	// The drained line goes, the non-mount option in the same scope stays.
	if got := processPhaseOptions(t, "alpha", "worker", "deploy"); !equalSorted(got, []string{"--restart=on-failure:5"}) {
		t.Errorf("expected only the non-mount option left, got %v", got)
	}
}

// TestMigrateAppSkipsProcessScopeCoveredByDefault covers an app that declared
// the same mount twice, once globally and once for a process. The default
// attachment already reaches that process, so recording the second one would
// emit two -v flags for one container path.
func TestMigrateAppSkipsProcessScopeCoveredByDefault(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{
		"deploy": {"-v /var/log:/log"},
	})
	stageProcessOptions(t, "alpha", "worker", "deploy", []string{"-v /var/log:/log"})

	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	attachments, err := LoadAttachments("alpha")
	if err != nil {
		t.Fatalf("LoadAttachments: %v", err)
	}
	if len(attachments) != 1 {
		t.Fatalf("expected 1 attachment, got %d", len(attachments))
	}
	if attachments[0].EffectiveProcessType() != DefaultProcessType {
		t.Errorf("expected the surviving attachment in the default scope, got %q", attachments[0].EffectiveProcessType())
	}

	// Both lines are still drained, so docker-options stops emitting the
	// duplicate alongside the storage attachment.
	if got := processPhaseOptions(t, "alpha", "worker", "deploy"); len(got) != 0 {
		t.Errorf("expected the worker scope drained, got %v", got)
	}
	if got := phaseOptions(t, "alpha", "deploy"); len(got) != 0 {
		t.Errorf("expected the default scope drained, got %v", got)
	}
}

// attachmentSummaries renders attachments as
// host:container:process:phases[:ro][:options] so tests can compare them
func attachmentSummaries(t *testing.T, app string) []string {
	t.Helper()
	attachments, err := LoadAttachments(app)
	if err != nil {
		t.Fatalf("LoadAttachments: %v", err)
	}

	summaries := []string{}
	for _, attachment := range attachments {
		entry, err := LoadEntry(attachment.EntryName)
		if err != nil {
			t.Fatalf("LoadEntry: %v", err)
		}
		phases := append([]string{}, attachment.Phases...)
		sort.Strings(phases)
		summary := strings.Join([]string{entry.HostPath, attachment.ContainerPath, attachment.EffectiveProcessType(), strings.Join(phases, "+")}, ":")
		if attachment.Readonly {
			summary += ":ro"
		}
		summaries = append(summaries, summary)
	}
	return summaries
}

// captureStderr returns what fn writes to stderr
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	stderr := os.Stderr
	os.Stderr = writer
	defer func() { os.Stderr = stderr }()
	fn()
	writer.Close()

	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(output)
}

func TestMigrateAppMountForms(t *testing.T) {
	cases := []struct {
		name        string
		deploy      []string
		run         []string
		worker      []string
		attachments []string
		wantDeploy  []string
		wantRun     []string
		wantWorker  []string
		wantWarning bool
	}{
		{name: "short with a space", deploy: []string{"-v /a:/b"}, attachments: []string{"/a:/b:_default_:deploy"}},
		{name: "short with an equals sign", deploy: []string{"-v=/a:/b"}, attachments: []string{"/a:/b:_default_:deploy"}},
		{name: "short attached", deploy: []string{"-v/a:/b"}, attachments: []string{"/a:/b:_default_:deploy"}},
		{name: "long with a space", deploy: []string{"--volume /a:/b"}, attachments: []string{"/a:/b:_default_:deploy"}},
		{name: "long with an equals sign", deploy: []string{"--volume=/a:/b:ro"}, attachments: []string{"/a:/b:_default_:deploy:ro"}},
		{name: "quoted path", deploy: []string{"-v '/a(1):/b'"}, attachments: []string{"/a(1):/b:_default_:deploy"}},
		{name: "fully quoted option", deploy: []string{"'--volume=/a(1):/b'"}, attachments: []string{"/a(1):/b:_default_:deploy"}},
		{name: "other options are kept", deploy: []string{"--volume-driver local", "--volumes-from db"}, wantDeploy: []string{"--volume-driver local", "--volumes-from db"}},
		{
			name:        "forms are grouped across phases",
			deploy:      []string{"-v /a:/b"},
			run:         []string{"--volume /a:/b"},
			attachments: []string{"/a:/b:_default_:deploy+run"},
		},
		{
			name:        "read-only in one phase only",
			deploy:      []string{"-v /a:/b"},
			run:         []string{"-v /a:/b:ro"},
			attachments: []string{"/a:/b:_default_:deploy"},
			wantRun:     []string{"-v /a:/b:ro"},
			wantWarning: true,
		},
		{
			name:        "app-wide run mount does not cover a process",
			run:         []string{"-v /a:/b"},
			worker:      []string{"-v /a:/b"},
			attachments: []string{"/a:/b:_default_:run", "/a:/b:worker:deploy"},
		},
		{
			name:        "process mount with a different read-only flag",
			deploy:      []string{"-v /a:/b"},
			worker:      []string{"-v /a:/b:ro"},
			attachments: []string{"/a:/b:_default_:deploy"},
			wantWorker:  []string{"-v /a:/b:ro"},
			wantWarning: true,
		},
		{
			name:        "process mount with a different host path",
			deploy:      []string{"-v /a:/b"},
			worker:      []string{"-v /c:/b"},
			attachments: []string{"/a:/b:_default_:deploy"},
			wantWorker:  []string{"-v /c:/b"},
			wantWarning: true,
		},
		{name: "host path with a space", deploy: []string{"-v '/a b:/c'"}, wantDeploy: []string{"-v '/a b:/c'"}, wantWarning: true},
		{name: "container path with a space", deploy: []string{"-v '/a:/b c'"}, wantDeploy: []string{"-v '/a:/b c'"}, wantWarning: true},
		{name: "unsupported volume option", deploy: []string{"-v /a:/b:bogus"}, wantDeploy: []string{"-v /a:/b:bogus"}, wantWarning: true},
		{name: "anonymous volume", deploy: []string{"-v /cache"}, wantDeploy: []string{"-v /cache"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, dokkuRoot := setupMigrationEnv(t)
			stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": tc.deploy, "run": tc.run})
			stageProcessOptions(t, "alpha", "worker", "deploy", tc.worker)

			warnings := captureStderr(t, func() {
				if err := migrateApp("alpha", false); err != nil {
					t.Fatalf("migrateApp: %v", err)
				}
			})

			if got := attachmentSummaries(t, "alpha"); !equalSorted(got, tc.attachments) {
				t.Errorf("attachments = %v, want %v", got, tc.attachments)
			}
			if got := phaseOptions(t, "alpha", "deploy"); !equalSorted(got, tc.wantDeploy) {
				t.Errorf("deploy options = %v, want %v", got, tc.wantDeploy)
			}
			if got := phaseOptions(t, "alpha", "run"); !equalSorted(got, tc.wantRun) {
				t.Errorf("run options = %v, want %v", got, tc.wantRun)
			}
			if got := processPhaseOptions(t, "alpha", "worker", "deploy"); !equalSorted(got, tc.wantWorker) {
				t.Errorf("worker options = %v, want %v", got, tc.wantWorker)
			}
			if got := warnings != ""; got != tc.wantWarning {
				t.Errorf("warnings = %q, want a warning: %t", warnings, tc.wantWarning)
			}

			if len(tc.attachments) == 0 {
				entries, err := ListEntries()
				if err != nil {
					t.Fatalf("ListEntries: %v", err)
				}
				if len(entries) != 0 {
					t.Errorf("expected no entries to be saved, got %d", len(entries))
				}
			}
		})
	}
}

func TestMigrateAppRerunAddsMissingPhase(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	t.Setenv("SSH_USER", "root")
	stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": {"-v /a:/b"}})
	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	stageApp(t, dokkuRoot, "alpha", map[string][]string{"run": {"--volume=/a:/b"}})
	if err := migrateApp("alpha", true); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	if got := attachmentSummaries(t, "alpha"); !equalSorted(got, []string{"/a:/b:_default_:deploy+run"}) {
		t.Errorf("attachments = %v", got)
	}
	if got := phaseOptions(t, "alpha", "run"); len(got) != 0 {
		t.Errorf("expected the run option to be removed, got %v", got)
	}
}

func TestMigrateAppRerunKeepsOverlappingPhase(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	t.Setenv("SSH_USER", "root")
	stageApp(t, dokkuRoot, "alpha", map[string][]string{"run": {"-v /c:/b"}})
	stageProcessOptions(t, "alpha", "worker", "deploy", []string{"-v /a:/b"})
	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": {"-v /c:/b"}})
	warnings := captureStderr(t, func() {
		if err := migrateApp("alpha", true); err != nil {
			t.Fatalf("migrateApp: %v", err)
		}
	})

	if got := attachmentSummaries(t, "alpha"); !equalSorted(got, []string{"/a:/b:worker:deploy", "/c:/b:_default_:run"}) {
		t.Errorf("attachments = %v", got)
	}
	if got := phaseOptions(t, "alpha", "deploy"); !equalSorted(got, []string{"-v /c:/b"}) {
		t.Errorf("expected the deploy option to be kept, got %v", got)
	}
	if warnings == "" {
		t.Error("expected a warning")
	}
}

func TestMigrateAppKeepsMountCoveredBySubpath(t *testing.T) {
	for _, processType := range []string{DefaultProcessType, "worker"} {
		t.Run(processType, func(t *testing.T) {
			libRoot, dokkuRoot := setupMigrationEnv(t)
			entry := LegacyMountToEntry("/a:/b")
			if err := SaveEntry(entry); err != nil {
				t.Fatal(err)
			}
			writeAttachmentsFile(t, libRoot, "alpha", []*Attachment{
				{EntryName: entry.Name, ContainerPath: "/b", Phases: []string{PhaseDeploy}, Subpath: "uploads"},
			})

			stageApp(t, dokkuRoot, "alpha", nil)
			stageProcessOptions(t, "alpha", processType, "deploy", []string{"-v /a:/b"})
			if err := migrateApp("alpha", false); err != nil {
				t.Fatalf("migrateApp: %v", err)
			}

			if got := attachmentSummaries(t, "alpha"); len(got) != 1 {
				t.Errorf("attachments = %v", got)
			}
			if got := processPhaseOptions(t, "alpha", processType, "deploy"); !equalSorted(got, []string{"-v /a:/b"}) {
				t.Errorf("expected the option to be kept, got %v", got)
			}
		})
	}
}

func TestMigrateAppLeavesOtherSchedulers(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	previous := appSchedulerFor
	appSchedulerFor = func(string) string { return SchedulerK3s }
	t.Cleanup(func() { appSchedulerFor = previous })

	options := []string{"--volume=/c:/d", "-v /a:/b"}
	stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": options})
	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	if got := attachmentSummaries(t, "alpha"); len(got) != 0 {
		t.Errorf("attachments = %v, want none", got)
	}
	if got := phaseOptions(t, "alpha", "deploy"); !equalSorted(got, options) {
		t.Errorf("expected the options to be kept, got %v", got)
	}
}

func TestMigrateLegacyMountsWarnsOnce(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": {"-v '/a b:/c'"}})

	migrate := func() string {
		return captureStderr(t, func() {
			if err := MigrateLegacyMounts(); err != nil {
				t.Fatalf("MigrateLegacyMounts: %v", err)
			}
		})
	}

	if warnings := migrate(); warnings == "" {
		t.Error("expected a warning on the first run")
	}
	if got := common.PropertyGet(PluginName, "alpha", MigratedProperty); got != MigratedPropertyVersion {
		t.Errorf("marker = %q, want %q", got, MigratedPropertyVersion)
	}
	if warnings := migrate(); warnings != "" {
		t.Errorf("expected no warning on the second run, got %q", warnings)
	}
}

// TestMigrateAppKeepsDockerHostPath covers installs where the Docker daemon
// sees DOKKU_LIB_ROOT at another path. A docker option holds the path as the
// daemon sees it, so the migrated mount must resolve to the same one.
func TestMigrateAppKeepsDockerHostPath(t *testing.T) {
	for _, format := range []string{"-v %s:/x", "--volume %s:/x", "--volume=%s:/x", "-v=%s:/x"} {
		t.Run(format, func(t *testing.T) {
			libRoot, dokkuRoot := setupMigrationEnv(t)
			hostRoot := libRoot + "/var/lib/dokku"
			t.Setenv("DOKKU_LIB_HOST_ROOT", hostRoot)
			hostPath := hostRoot + "/data/storage/x"
			stageApp(t, dokkuRoot, "alpha", map[string][]string{
				"deploy": {strings.Replace(format, "%s", hostPath, 1)},
			})

			if err := migrateApp("alpha", false); err != nil {
				t.Fatalf("migrateApp: %v", err)
			}

			attachments, err := LoadAttachments("alpha")
			if err != nil {
				t.Fatalf("LoadAttachments: %v", err)
			}
			if len(attachments) != 1 {
				t.Fatalf("expected 1 attachment, got %d", len(attachments))
			}
			entry, err := LoadEntry(attachments[0].EntryName)
			if err != nil {
				t.Fatalf("LoadEntry: %v", err)
			}
			if want := libRoot + "/data/storage/x"; entry.HostPath != want {
				t.Errorf("entry HostPath = %s, want %s", entry.HostPath, want)
			}
			if got := HostPathForDocker(entry.HostPath); got != hostPath {
				t.Errorf("mounted path = %s, want %s", got, hostPath)
			}
		})
	}
}

// TestMigrateAppLeavesRemappedHostPath covers a mount whose path a storage
// entry would rewrite to a different host directory
func TestMigrateAppLeavesRemappedHostPath(t *testing.T) {
	libRoot, dokkuRoot := setupMigrationEnv(t)
	t.Setenv("DOKKU_LIB_HOST_ROOT", "/srv/dokku-lib")
	option := "--volume " + libRoot + "/data/storage/x:/x"
	stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": {option}})

	if err := migrateApp("alpha", false); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	if got := phaseOptions(t, "alpha", "deploy"); len(got) != 1 || got[0] != option {
		t.Errorf("deploy options = %v, want [%s]", got, option)
	}
	attachments, err := LoadAttachments("alpha")
	if err != nil {
		t.Fatalf("LoadAttachments: %v", err)
	}
	if len(attachments) != 0 {
		t.Errorf("expected no attachments, got %d", len(attachments))
	}
}

// TestMigrateAppRescansOlderMarkers covers apps migrated by a release that did
// not convert `--volume` options
func TestMigrateAppRescansOlderMarkers(t *testing.T) {
	for _, marker := range []string{"true", "2"} {
		t.Run(marker, func(t *testing.T) {
			_, dokkuRoot := setupMigrationEnv(t)
			stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": {"--volume /srv/x:/x"}})
			if err := common.PropertyWrite(PluginName, "alpha", MigratedProperty, marker); err != nil {
				t.Fatal(err)
			}

			if err := migrateApp("alpha", false); err != nil {
				t.Fatalf("migrateApp: %v", err)
			}

			if got := phaseOptions(t, "alpha", "deploy"); len(got) != 0 {
				t.Errorf("deploy options = %v, want none", got)
			}
			if got := common.PropertyGet(PluginName, "alpha", MigratedProperty); got != MigratedPropertyVersion {
				t.Errorf("marker = %q, want %q", got, MigratedPropertyVersion)
			}
		})
	}
}

func TestMigrateLeavesScopeWithUnreadableOption(t *testing.T) {
	cases := []struct {
		name        string
		options     []string
		wantWarning bool
	}{
		{name: "with a mount", options: []string{"--label 'a", "-v /a:/b"}, wantWarning: true},
		{name: "without a mount", options: []string{"--label 'a"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, dokkuRoot := setupMigrationEnv(t)
			stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": tc.options})

			warnings := captureStderr(t, func() {
				if err := MigrateLegacyMounts(); err != nil {
					t.Fatalf("MigrateLegacyMounts: %v", err)
				}
			})

			if got := attachmentSummaries(t, "alpha"); len(got) != 0 {
				t.Errorf("attachments = %v, want none", got)
			}
			if got := phaseOptions(t, "alpha", "deploy"); !equalSorted(got, tc.options) {
				t.Errorf("options = %v, want %v", got, tc.options)
			}
			if got := strings.Contains(warnings, "storage:migrate alpha"); got != tc.wantWarning {
				t.Errorf("warnings = %q, want a warning: %t", warnings, tc.wantWarning)
			}
			if !tc.wantWarning && warnings != "" {
				t.Errorf("warnings = %q, want none", warnings)
			}
			if got := common.PropertyExists(PluginName, "alpha", MigratedProperty); got != tc.wantWarning {
				t.Errorf("marker exists = %t, want %t", got, tc.wantWarning)
			}
		})
	}
}

func TestMigrateStopsAtUnreadableDefaultScope(t *testing.T) {
	cases := []struct {
		name            string
		defaultOptions  []string
		workerOptions   []string
		laterOptions    []string
		wantAttachments []string
		wantWorker      []string
		repaired        map[string][]string
		wantRepaired    []string
	}{
		{
			name:            "default scope with a quoted mount",
			defaultOptions:  []string{"'-v /a:/b"},
			workerOptions:   []string{"-v /a:/b", "-v /c:/d"},
			wantAttachments: []string{},
			wantWorker:      []string{"-v /a:/b", "-v /c:/d"},
			repaired:        map[string][]string{"_default_.deploy": {"-v /a:/b"}},
			wantRepaired:    []string{"/a:/b:_default_:deploy", "/c:/d:worker:deploy"},
		},
		{
			name:            "default scope with a quoted long mount",
			defaultOptions:  []string{"'--volume=/a:/b"},
			workerOptions:   []string{"-v /a:/b", "-v /c:/d"},
			wantAttachments: []string{},
			wantWorker:      []string{"-v /a:/b", "-v /c:/d"},
			repaired:        map[string][]string{"_default_.deploy": {"-v /a:/b"}},
			wantRepaired:    []string{"/a:/b:_default_:deploy", "/c:/d:worker:deploy"},
		},
		{
			name:            "default scope with a double quoted mount",
			defaultOptions:  []string{"\"--volume /a:/b"},
			workerOptions:   []string{"-v /a:/b", "-v /c:/d"},
			wantAttachments: []string{},
			wantWorker:      []string{"-v /a:/b", "-v /c:/d"},
			repaired:        map[string][]string{"_default_.deploy": {"-v /a:/b"}},
			wantRepaired:    []string{"/a:/b:_default_:deploy", "/c:/d:worker:deploy"},
		},
		{
			name:            "default scope with a mount",
			defaultOptions:  []string{"--label 'a", "-v /a:/b"},
			workerOptions:   []string{"-v /a:/b", "-v /c:/d"},
			wantAttachments: []string{},
			wantWorker:      []string{"-v /a:/b", "-v /c:/d"},
			repaired:        map[string][]string{"_default_.deploy": {"-v /a:/b"}},
			wantRepaired:    []string{"/a:/b:_default_:deploy", "/c:/d:worker:deploy"},
		},
		{
			name:            "default scope without a mount",
			defaultOptions:  []string{"--label 'a"},
			workerOptions:   []string{"-v /a:/b"},
			wantAttachments: []string{"/a:/b:worker:deploy"},
			wantWorker:      []string{},
			repaired:        map[string][]string{"_default_.deploy": {}},
			wantRepaired:    []string{"/a:/b:worker:deploy"},
		},
		{
			name:            "only the process scope",
			defaultOptions:  []string{"-v /a:/b"},
			workerOptions:   []string{"--label 'a", "-v /a:/b"},
			laterOptions:    []string{"-v /e:/f"},
			wantAttachments: []string{"/a:/b:_default_:deploy", "/e:/f:worker2:deploy"},
			wantWorker:      []string{"--label 'a", "-v /a:/b"},
			repaired:        map[string][]string{"worker.deploy": {"-v /a:/b"}},
			wantRepaired:    []string{"/a:/b:_default_:deploy", "/e:/f:worker2:deploy"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, dokkuRoot := setupMigrationEnv(t)
			t.Setenv("SSH_USER", "root")
			stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": tc.defaultOptions})
			for property, options := range map[string][]string{"worker.deploy": tc.workerOptions, "worker2.deploy": tc.laterOptions} {
				if err := common.PropertyListWrite("docker-options", "alpha", property, options); err != nil {
					t.Fatal(err)
				}
			}

			captureStderr(t, func() {
				if err := MigrateLegacyMounts(); err != nil {
					t.Fatal(err)
				}
			})
			if got := attachmentSummaries(t, "alpha"); !equalSorted(got, tc.wantAttachments) {
				t.Errorf("attachments = %v, want %v", got, tc.wantAttachments)
			}
			worker, err := dockeroptions.GetDockerOptionsForProcessPhase("alpha", "worker", "deploy")
			if err != nil {
				t.Fatal(err)
			}
			if !equalSorted(worker, tc.wantWorker) {
				t.Errorf("worker options = %v, want %v", worker, tc.wantWorker)
			}
			if got := common.PropertyGet(PluginName, "alpha", MigratedProperty); got != MigratedPropertyVersion {
				t.Errorf("marker = %q, want %q", got, MigratedPropertyVersion)
			}

			for property, options := range tc.repaired {
				if err := common.PropertyListWrite("docker-options", "alpha", property, options); err != nil {
					t.Fatal(err)
				}
			}
			for i := 0; i < 2; i++ {
				warnings := captureStderr(t, func() {
					if err := MigrateApp("alpha"); err != nil {
						t.Fatal(err)
					}
				})
				if warnings != "" {
					t.Errorf("warnings after the repair = %q, want none", warnings)
				}
			}
			if got := attachmentSummaries(t, "alpha"); !equalSorted(got, tc.wantRepaired) {
				t.Errorf("attachments after the repair = %v, want %v", got, tc.wantRepaired)
			}
			for _, processType := range []string{DefaultProcessType, "worker"} {
				options, err := dockeroptions.GetDockerOptionsForProcessPhase("alpha", processType, "deploy")
				if err != nil {
					t.Fatal(err)
				}
				if len(options) != 0 {
					t.Errorf("%s options after the repair = %v, want none", processType, options)
				}
			}
		})
	}
}

func TestMigrateLegacyMountsContinuesAfterFailedApp(t *testing.T) {
	libRoot, dokkuRoot := setupMigrationEnv(t)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{"run": {"-v /a:/b"}})
	stageApp(t, dokkuRoot, "beta", map[string][]string{"deploy": {"-v /c:/d"}})
	unreadable := filepath.Join(libRoot, "config", "docker-options", "alpha", "_default_.deploy")
	if err := os.Mkdir(unreadable, 0755); err != nil {
		t.Fatal(err)
	}

	migrate := func() string {
		return captureStderr(t, func() {
			if err := MigrateLegacyMounts(); err != nil {
				t.Fatalf("MigrateLegacyMounts: %v", err)
			}
		})
	}

	if warnings := migrate(); !strings.Contains(warnings, "Unable to migrate the volume docker options of alpha: ") {
		t.Errorf("warnings = %q, want them to name alpha", warnings)
	}
	if got := attachmentSummaries(t, "beta"); !equalSorted(got, []string{"/c:/d:_default_:deploy"}) {
		t.Errorf("beta attachments = %v, want the mount", got)
	}
	if common.PropertyExists(PluginName, "alpha", MigratedProperty) {
		t.Error("alpha is marked as migrated, want no marker")
	}

	if err := os.Remove(unreadable); err != nil {
		t.Fatal(err)
	}
	if warnings := migrate(); warnings != "" {
		t.Errorf("warnings after the repair = %q, want none", warnings)
	}
	if got := attachmentSummaries(t, "alpha"); !equalSorted(got, []string{"/a:/b:_default_:run"}) {
		t.Errorf("alpha attachments after the repair = %v, want the mount", got)
	}
}

func TestMigrateLegacyMountsKeepsLongOption(t *testing.T) {
	_, dokkuRoot := setupMigrationEnv(t)
	long := "--label a=" + strings.Repeat("b", 100000)
	stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": {long, "-v /a:/b"}})

	warnings := captureStderr(t, func() {
		if err := MigrateLegacyMounts(); err != nil {
			t.Fatalf("MigrateLegacyMounts: %v", err)
		}
	})
	if warnings != "" {
		t.Errorf("warnings = %.200q, want none", warnings)
	}
	if got := attachmentSummaries(t, "alpha"); !equalSorted(got, []string{"/a:/b:_default_:deploy"}) {
		t.Errorf("attachments = %v, want the mount", got)
	}
	if got := phaseOptions(t, "alpha", "deploy"); !equalSorted(got, []string{long}) {
		t.Errorf("got %d options, want only the long one unchanged", len(got))
	}
}

func TestMigrateAppHostPathForCaller(t *testing.T) {
	cases := []struct {
		name     string
		caller   string
		migrate  func() error
		migrated bool
	}{
		{name: "command as another user", caller: "dokku", migrate: func() error { return migrateApp("alpha", true) }},
		{name: "command as root", caller: "root", migrate: func() error { return migrateApp("alpha", true) }, migrated: true},
		{name: "install", caller: "dokku", migrate: MigrateLegacyMounts, migrated: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, dokkuRoot := setupMigrationEnv(t)
			t.Setenv("SSH_USER", tc.caller)
			stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": {"-v /a:/b"}})

			warnings := captureStderr(t, func() {
				if err := tc.migrate(); err != nil {
					t.Fatal(err)
				}
			})

			wantAttachments, wantOptions := []string{}, []string{"-v /a:/b"}
			if tc.migrated {
				wantAttachments, wantOptions = []string{"/a:/b:_default_:deploy"}, []string{}
			}
			if got := attachmentSummaries(t, "alpha"); !equalSorted(got, wantAttachments) {
				t.Errorf("attachments = %v, want %v", got, wantAttachments)
			}
			if got := phaseOptions(t, "alpha", "deploy"); !equalSorted(got, wantOptions) {
				t.Errorf("options = %v, want %v", got, wantOptions)
			}
			if got := strings.Contains(warnings, "Host paths must be a directory in"); got == tc.migrated {
				t.Errorf("warnings = %q, want a warning: %t", warnings, !tc.migrated)
			}
		})
	}
}

// TestMigrateAppChecksDokkuHostPath covers installs where the Docker daemon
// sees the storage directory at another path. The host path rule applies to the
// path as Dokku sees it.
func TestMigrateAppChecksDokkuHostPath(t *testing.T) {
	libRoot, dokkuRoot := setupMigrationEnv(t)
	t.Setenv("DOKKU_LIB_HOST_ROOT", "/srv/dokku-lib")
	t.Setenv("SSH_USER", "dokku")
	stageApp(t, dokkuRoot, "alpha", map[string][]string{"deploy": {"-v /srv/dokku-lib/data/storage/x:/x"}})

	if err := migrateApp("alpha", true); err != nil {
		t.Fatalf("migrateApp: %v", err)
	}

	want := []string{libRoot + "/data/storage/x:/x:_default_:deploy"}
	if got := attachmentSummaries(t, "alpha"); !equalSorted(got, want) {
		t.Errorf("attachments = %v, want %v", got, want)
	}
	if got := phaseOptions(t, "alpha", "deploy"); len(got) != 0 {
		t.Errorf("options = %v, want none", got)
	}
}
