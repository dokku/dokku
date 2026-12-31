package backup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"unicode"

	"github.com/dokku/dokku/plugins/common"
	"github.com/mattn/go-isatty"
)

// CommandImport implements `dokku backup:import`. It extracts the backup,
// validates the manifest, enforces per-item access control, then restores the
// global scope, services, and apps in order. Restore is best-effort per item:
// a failed or access-denied item is skipped and reported in the closing
// summary; the rest of the import proceeds.
func CommandImport(backupFile string, appNames []string, serviceSpecs []string, force bool, installPlugins bool) error {
	if err := requireRootCaller("backup:import"); err != nil {
		return err
	}

	if err := validateServiceSpecs(serviceSpecs); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGQUIT, syscall.SIGTERM)
	defer stop()

	if !common.FileExists(backupFile) {
		return fmt.Errorf("backup file does not exist: %s", backupFile)
	}

	workDir, err := os.MkdirTemp(os.TempDir(), ".dokku-backup-import-*")
	if err != nil {
		return fmt.Errorf("unable to create extraction directory: %w", err)
	}
	defer os.RemoveAll(workDir)

	common.LogStderr(fmt.Sprintf("Extracting backup %s", backupFile))
	if err := TarGzExtract(backupFile, workDir); err != nil {
		return errors.New(printable(err.Error()))
	}
	if ctx.Err() != nil {
		return errInterrupted
	}

	manifest, err := ReadManifest(filepath.Join(workDir, ManifestFilename))
	if err != nil {
		return fmt.Errorf("unable to read backup manifest: %s", printable(err.Error()))
	}
	if err := manifest.Validate(); err != nil {
		return err
	}
	if manifest.DokkuVersion != "" && manifest.DokkuVersion != dokkuVersion() {
		common.LogWarn(fmt.Sprintf("backup was created with dokku %+q; restoring onto %s", manifest.DokkuVersion, dokkuVersion()))
	}

	explicitApp := len(appNames) > 0
	explicitService := len(serviceSpecs) > 0
	var apps []string
	var services []serviceRef
	if !explicitApp && !explicitService {
		apps = selectApps(manifest, nil)
		services = selectServices(manifest, nil)
	} else {
		if explicitApp {
			apps = selectApps(manifest, appNames)
		}
		if explicitService {
			services = selectServices(manifest, serviceSpecs)
		}
	}

	apps, services, failures := skipUnrestorable(apps, services)

	plugins, err := pendingPlugins(workDir)
	if err != nil {
		return fmt.Errorf("unable to list the plugins recorded in the backup: %w", err)
	}
	logPendingPlugins(plugins, installPlugins)
	if !installPlugins {
		plugins = nil
	}

	conflicts, err := preflightConflicts(workDir, apps, services, force)
	if interrupted(ctx, err) {
		return errInterrupted
	}
	if err != nil {
		return err
	}
	if !force && len(conflicts)+len(plugins) > 0 {
		if !stdinIsTerminal() {
			return nonInteractiveError(conflicts, plugins)
		}
		if err := confirmImport(ctx, conflicts, plugins, backupFile); err != nil {
			return err
		}
	}
	consent := newOverwriteConsent(force, conflicts)

	// Install third-party plugins first, before any other restore step, so
	// that datastore and other plugins exist before their state is restored.
	if len(plugins) > 0 {
		common.LogStderr("Reinstalling plugins recorded in the backup")
		err := dispatchTrigger("backup-plugins-install", globalScopeDir(workDir))
		if interrupted(ctx, err) {
			return errInterrupted
		}
		if err != nil {
			common.LogWarn(fmt.Sprintf("plugin reinstall failed: %v", err))
			common.LogWarn("Fix the errors above and import again. If an install trigger failed, run dokku plugin:install as root first")
			failures = append(failures, "plugins")
		}
	}

	err = dispatchTrigger("pre-backup-import", workDir, backupFile)
	if interrupted(ctx, err) {
		return errInterrupted
	}
	if err != nil {
		return err
	}

	err = dispatchTrigger("backup-global-import", globalScopeDir(workDir))
	if interrupted(ctx, err) {
		return errInterrupted
	}
	if err != nil {
		common.LogWarn(fmt.Sprintf("global import failed: %v", err))
		failures = append(failures, "global")
	}

	for _, ref := range services {
		err := importService(workDir, ref, consent.allows(ref.String()))
		if interrupted(ctx, err) {
			return errInterrupted
		}
		if err != nil {
			common.LogWarn(err.Error())
			failures = append(failures, ref.String())
		}
	}

	for _, appName := range apps {
		err := importApp(ctx, workDir, appName, manifest.Apps[appName], consent.allows(appName))
		if interrupted(ctx, err) {
			return errInterrupted
		}
		if err != nil {
			common.LogWarn(err.Error())
			failures = append(failures, appName)
		}
	}

	if err := dispatchTrigger("post-backup-import", workDir, backupFile); err != nil {
		return err
	}

	if len(failures) > 0 {
		return fmt.Errorf("backup import completed with errors for: %s", strings.Join(failures, ", "))
	}
	common.LogStderr("Backup import complete")
	return nil
}

// selectApps returns the apps from the manifest, optionally filtered to the
// requested subset.
func selectApps(manifest *Manifest, appNames []string) []string {
	var apps []string
	if len(appNames) == 0 {
		for name := range manifest.Apps {
			apps = append(apps, name)
		}
	} else {
		for _, name := range appNames {
			if _, ok := manifest.Apps[name]; ok {
				apps = append(apps, name)
			}
		}
	}
	sort.Strings(apps)
	return apps
}

// selectServices returns the services from the manifest, optionally filtered to
// the requested subset (by "type:name" or a bare "type").
func selectServices(manifest *Manifest, serviceSpecs []string) []serviceRef {
	var refs []serviceRef
	for key := range manifest.Services {
		parts := strings.SplitN(key, "/", 2)
		if len(parts) != 2 {
			continue
		}
		ref := serviceRef{Type: parts[0], Name: parts[1]}
		if len(serviceSpecs) == 0 || serviceMatchesSpecs(ref, serviceSpecs) {
			refs = append(refs, ref)
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].key() < refs[j].key() })
	return refs
}

// validServiceKey matches a "type/name" service key whose parts are single path
// components.
var validServiceKey = regexp.MustCompile(`^[0-9A-Za-z_][0-9A-Za-z_.-]*/[0-9A-Za-z_][0-9A-Za-z_.-]*$`)

// skipUnrestorable drops apps that app-create would refuse and services whose
// name could be another path, before anything uses their names, and returns the
// dropped names as failures. An existing app with such a name is left alone, as
// it could be destroyed but not recreated.
func skipUnrestorable(apps []string, services []serviceRef) ([]string, []serviceRef, []string) {
	var validApps, failures []string
	var validServices []serviceRef
	for _, appName := range apps {
		if common.IsValidAppName(appName) == nil {
			validApps = append(validApps, appName)
			continue
		}
		common.LogWarn(fmt.Sprintf("Skipping app %+q: apps with this name cannot be created", appName))
		failures = append(failures, fmt.Sprintf("%+q", appName))
	}
	for _, ref := range services {
		if validServiceKey.MatchString(ref.key()) {
			validServices = append(validServices, ref)
			continue
		}
		common.LogWarn(fmt.Sprintf("Skipping service %+q: invalid name", ref.String()))
		failures = append(failures, fmt.Sprintf("%+q", ref.String()))
	}
	return validApps, validServices, failures
}

// serviceMatchesSpecs reports whether a service matches any of the requested
// --service specs.
func serviceMatchesSpecs(ref serviceRef, serviceSpecs []string) bool {
	for _, spec := range serviceSpecs {
		serviceType, serviceName := parseServiceSpec(spec)
		if serviceType != ref.Type {
			continue
		}
		if serviceName == "" || serviceName == ref.Name {
			return true
		}
	}
	return false
}

// globalConflictName is how the global scope is listed among the things an
// import would overwrite.
const globalConflictName = "global configuration"

// preflightConflicts returns the names of existing, accessible targets that
// would be overwritten without --force. The global configuration is always
// listed when the backup carries any global state, since every host has global
// configuration of its own. Inaccessible existing targets are not listed (they
// are skipped generically during restore). It fails when the existing services
// cannot be listed, since the prompt would then be incomplete.
func preflightConflicts(workDir string, apps []string, services []serviceRef, force bool) ([]string, error) {
	if force {
		return nil, nil
	}
	var conflicts []string
	for _, appName := range apps {
		if appExists(appName) && callerHasAppAccess(appName) {
			conflicts = append(conflicts, appName)
		}
	}
	for _, ref := range services {
		exists, err := serviceExists(ref)
		if err != nil {
			return nil, err
		}
		if exists && callerHasServiceAccess(ref) {
			conflicts = append(conflicts, ref.String())
		}
	}
	sort.Strings(conflicts)
	if directoryHasFiles(globalScopeDir(workDir)) {
		conflicts = append(conflicts, globalConflictName)
	}
	return conflicts, nil
}

// errInterrupted is returned when an import is interrupted by a signal.
var errInterrupted = errors.New("import interrupted; the backup was not fully restored")

// interrupted reports whether a signal arrived, either seen by the import itself
// or by the trigger that returned err.
func interrupted(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled)
}

// printable replaces characters that could change how a terminal shows text
// taken from an archive.
func printable(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return '?'
	}, text)
}

// overwriteConsent records what an import may overwrite: everything with
// --force, otherwise only the items listed in the confirmation prompt.
type overwriteConsent struct {
	force bool
	names map[string]bool
}

// newOverwriteConsent returns the consent given by --force or by confirming the
// listed conflicts.
func newOverwriteConsent(force bool, conflicts []string) overwriteConsent {
	names := map[string]bool{}
	for _, conflict := range conflicts {
		names[conflict] = true
	}
	return overwriteConsent{force: force, names: names}
}

// allows reports whether an existing app or service may be overwritten.
func (c overwriteConsent) allows(name string) bool {
	return c.force || c.names[name]
}

// urlCredentials matches the user information in an http or https url.
var urlCredentials = regexp.MustCompile(`^(?i)(https?://)[^/?#]*@`)

// recordedPlugin is a third-party plugin recorded in a backup that is not
// installed yet.
type recordedPlugin struct {
	Name       string
	URL        string
	Kind       string
	Committish string
}

// String renders a recorded plugin with the git source it is installed from,
// hiding any credentials in an http or https remote.
func (p recordedPlugin) String() string {
	url := urlCredentials.ReplaceAllString(p.URL, "${1}***@")
	if p.Committish == "" {
		return fmt.Sprintf("%s (%s at the default branch)", p.Name, url)
	}
	return fmt.Sprintf("%s (%s at %s %s)", p.Name, url, p.Kind, p.Committish)
}

// pendingPlugins returns the plugins recorded in the backup that an import
// would install, as reported by the backup-plugins-list trigger.
func pendingPlugins(workDir string) ([]recordedPlugin, error) {
	result, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger:      "backup-plugins-list",
		Args:         []string{globalScopeDir(workDir)},
		Env:          streamTriggerEnv,
		StreamStderr: true,
	})
	if err != nil {
		return nil, err
	}
	return parsePendingPlugins(result.StdoutContents()), nil
}

// parsePendingPlugins parses the tab-separated name, remote, kind and committish
// lines written by the backup-plugins-list trigger.
func parsePendingPlugins(output string) []recordedPlugin {
	var plugins []recordedPlugin
	for _, line := range uniqueNonEmptyLines(output) {
		fields := strings.Split(line, "\t")
		if len(fields) < 3 {
			continue
		}
		plugin := recordedPlugin{Name: fields[0], URL: fields[1], Kind: fields[2]}
		if len(fields) > 3 {
			plugin.Committish = fields[3]
		}
		plugins = append(plugins, plugin)
	}
	return plugins
}

// logPendingPlugins lists the recorded plugins that are not installed, and
// whether the import is about to install them.
func logPendingPlugins(plugins []recordedPlugin, install bool) {
	if len(plugins) == 0 {
		return
	}
	if install {
		common.LogWarn("The following plugins will be installed and can run code on this server:")
	} else {
		common.LogWarn("The backup was created with the following third-party plugins, which are not installed.")
		common.LogWarn("Install the ones you trust with plugin:install, or re-run backup:import with --install-plugins:")
	}
	for _, plugin := range plugins {
		common.LogWarn(fmt.Sprintf("  %s", plugin))
	}
}

// nonInteractiveError explains why an import that needs confirmation was
// refused without an interactive terminal.
func nonInteractiveError(conflicts []string, plugins []recordedPlugin) error {
	var reasons []string
	if len(conflicts) > 0 {
		reasons = append(reasons, fmt.Sprintf("the following already exist and would be overwritten; re-run with --force to replace them: %s", strings.Join(conflicts, ", ")))
	}
	if len(plugins) > 0 {
		names := make([]string, 0, len(plugins))
		for _, plugin := range plugins {
			names = append(names, plugin.Name)
		}
		reasons = append(reasons, fmt.Sprintf("the following plugins would be installed; re-run with --force to install them: %s", strings.Join(names, ", ")))
	}
	return errors.New(strings.Join(reasons, "; "))
}

// confirmImport lists everything an import would overwrite, after the plugins
// it would install have been listed, and asks the caller to confirm by typing a
// name: the app or service itself when overwriting it is the only thing to
// confirm, otherwise the backup archive's file name.
func confirmImport(ctx context.Context, conflicts []string, plugins []recordedPlugin, backupFile string) error {
	expected := filepath.Base(backupFile)
	if len(plugins) == 0 && len(conflicts) == 1 && conflicts[0] != globalConflictName {
		expected = conflicts[0]
	}

	common.LogWarn("WARNING: Potentially Destructive Action")
	if len(conflicts) > 0 {
		common.LogWarn("This restore will overwrite the following:")
	}
	for _, conflict := range conflicts {
		common.LogWarn(fmt.Sprintf("  %s", conflict))
	}
	common.LogWarn(fmt.Sprintf("To proceed, type \"%s\"", expected))
	fmt.Fprint(os.Stderr, "> ")

	response, err := readAnswer(ctx, os.Stdin)
	if interrupted(ctx, err) {
		return fmt.Errorf("restore aborted")
	}
	if err != nil && response == "" {
		return fmt.Errorf("no confirmation received; restore aborted")
	}
	if strings.TrimSpace(response) != expected {
		return fmt.Errorf("confirmation did not match; restore aborted")
	}
	return nil
}

// readAnswer reads a line from input, or returns the context's error when it is
// cancelled first.
func readAnswer(ctx context.Context, input io.Reader) (string, error) {
	type answer struct {
		text string
		err  error
	}
	answers := make(chan answer, 1)
	go func() {
		text, err := bufio.NewReader(input).ReadString('\n')
		answers <- answer{text: text, err: err}
	}()

	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case result := <-answers:
		return result.text, result.err
	}
}

// stdinIsTerminal reports whether stdin is an interactive terminal, so a
// confirmation prompt can be answered.
func stdinIsTerminal() bool {
	fd := os.Stdin.Fd()
	return isatty.IsTerminal(fd) || isatty.IsCygwinTerminal(fd)
}

// directoryHasFiles reports whether a directory contains at least one regular
// file anywhere below it.
func directoryHasFiles(root string) bool {
	found := false
	_ = filepath.WalkDir(root, func(_ string, entry fs.DirEntry, err error) error {
		if err != nil || found {
			return filepath.SkipDir
		}
		if entry.Type().IsRegular() {
			found = true
			return filepath.SkipAll
		}
		return nil
	})
	return found
}

// importApp restores a single app: it enforces access, (re)creates the app,
// dispatches the app-import triggers so each plugin reapplies its slice, and
// redeploys once when the app was deployed with code.
func importApp(ctx context.Context, workDir string, appName string, meta ManifestApp, force bool) error {
	scope := appScopeDir(workDir, appName)
	exists := appExists(appName)

	if exists && !callerHasAppAccess(appName) {
		return fmt.Errorf("Unable to restore %s", appName)
	}
	if exists {
		if !force {
			return fmt.Errorf("Unable to restore %s", appName)
		}
		if err := dispatchTriggerWithEnv(map[string]string{"DOKKU_APPS_FORCE_DELETE": "1"}, "app-destroy", appName); err != nil {
			return fmt.Errorf("unable to replace existing app %s: %w", appName, err)
		}
	}

	if err := dispatchTrigger("app-create", appName); err != nil {
		return fmt.Errorf("unable to create app %s: %w", appName, err)
	}

	if err := dispatchTrigger("pre-backup-app-import", appName, scope); err != nil {
		return err
	}
	if err := dispatchTrigger("backup-app-import", appName, scope); err != nil {
		return err
	}
	if err := dispatchTrigger("post-backup-app-import", appName, scope); err != nil {
		return err
	}

	if meta.Deployed && meta.HasCode {
		// Give plugins a chance to act right before the restore redeploy (for
		// example refreshing a TLS certificate). Best-effort: a failure here must
		// not block the redeploy.
		err := dispatchTrigger("pre-backup-app-deploy", appName, scope)
		if interrupted(ctx, err) {
			return errInterrupted
		}
		if err != nil {
			common.LogWarn(fmt.Sprintf("pre-backup-app-deploy failed for %s: %v", appName, err))
		}

		common.LogStderr(fmt.Sprintf("Redeploying %s", appName))
		if _, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
			Trigger:      "receive-app",
			Args:         []string{appName},
			StreamStderr: true,
		}); err != nil {
			return fmt.Errorf("unable to redeploy %s: %w", appName, err)
		}
	}

	return nil
}

// importService restores a single service: it enforces access then dispatches
// the service-import triggers so the datastore plugin recreates it. When the
// service already exists (only reachable with --force), DOKKU_BACKUP_FORCE=1 is
// set on backup-service-import so the datastore plugin replaces it.
func importService(workDir string, ref serviceRef, force bool) error {
	scope := serviceScopeDir(workDir, ref.Type, ref.Name)
	if !common.DirectoryExists(scope) {
		return nil
	}

	exists, err := serviceExists(ref)
	if err != nil {
		return err
	}
	if exists && !callerHasServiceAccess(ref) {
		return fmt.Errorf("Unable to restore %s", ref)
	}
	if exists && !force {
		return fmt.Errorf("Unable to restore %s", ref)
	}

	if err := dispatchTrigger("pre-backup-service-import", ref.Type, ref.Name, scope); err != nil {
		return err
	}
	env := map[string]string{}
	if exists {
		env["DOKKU_BACKUP_FORCE"] = "1"
	}
	if err := dispatchTriggerWithEnv(env, "backup-service-import", ref.Type, ref.Name, scope); err != nil {
		return err
	}
	restored, err := serviceExists(ref)
	if err != nil {
		return err
	}
	if !restored {
		if !serviceTypeHasOwnPlugin(ref.Type) {
			return fmt.Errorf("Unable to restore %s: no installed plugin provides %s services", ref, ref.Type)
		}
		common.LogWarn(fmt.Sprintf("Unable to verify that %s was restored", ref))
	}
	return dispatchTrigger("post-backup-service-import", ref.Type, ref.Name, scope)
}
