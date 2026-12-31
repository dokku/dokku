package common

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	. "github.com/onsi/gomega"
)

const (
	propertyTestPlugin = "test-plugin"
	propertyTestApp    = "--global"
	propertyTestName   = "chart-overrides.traefik"
)

func setupPropertyMapTest(t *testing.T) {
	t.Helper()
	RegisterTestingT(t)
	Expect(setupTests()).To(Succeed())
	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
	t.Setenv("DOKKU_SYSTEM_USER", "root")
	t.Setenv("DOKKU_SYSTEM_GROUP", "root")
	Expect(PropertySetup(propertyTestPlugin)).To(Succeed())
}

func TestPropertyMapWriteAndGetRoundTrip(t *testing.T) {
	setupPropertyMapTest(t)

	want := map[string]string{"installCRDs": "false", "version": "1.13.3"}
	Expect(PropertyMapWrite(propertyTestPlugin, propertyTestApp, propertyTestName, want)).To(Succeed())

	got, err := PropertyMapGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(got).To(Equal(want))
}

func TestPropertyMapHandlesSlashInKey(t *testing.T) {
	setupPropertyMapTest(t)

	key := "service.annotations.prometheus.io/scrape"
	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, key, "true")).To(Succeed())

	got, err := PropertyMapGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(got).To(HaveKeyWithValue(key, "true"))
}

func TestPropertyMapHandlesNewlineInValue(t *testing.T) {
	setupPropertyMapTest(t)

	value := "line one\nline two\nline three"
	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, "controller.config", value)).To(Succeed())

	got, err := PropertyMapGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(got).To(HaveKeyWithValue("controller.config", value))
}

func TestPropertyMapEmptyMap(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyMapWrite(propertyTestPlugin, propertyTestApp, propertyTestName, map[string]string{})).To(Succeed())

	got, err := PropertyMapGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(got).To(BeEmpty())
}

func TestPropertyMapNilMapPersistsAsEmptyJSON(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyMapWrite(propertyTestPlugin, propertyTestApp, propertyTestName, nil)).To(Succeed())

	b, err := os.ReadFile(mustPropertyPath(propertyTestPlugin, propertyTestApp, propertyTestName))
	Expect(err).NotTo(HaveOccurred())
	Expect(string(b)).To(Equal("{}"))
}

func TestPropertyMapGetMissingReturnsEmpty(t *testing.T) {
	setupPropertyMapTest(t)

	got, err := PropertyMapGet(propertyTestPlugin, propertyTestApp, "chart-overrides.never-written")
	Expect(err).NotTo(HaveOccurred())
	Expect(got).To(BeEmpty())
}

func TestPropertyMapSetCreatesMissingFile(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyExists(propertyTestPlugin, propertyTestApp, propertyTestName)).To(BeFalse())
	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, "version", "1.0")).To(Succeed())
	Expect(PropertyExists(propertyTestPlugin, propertyTestApp, propertyTestName)).To(BeTrue())

	got, err := PropertyMapGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(got).To(Equal(map[string]string{"version": "1.0"}))
}

func TestPropertyMapDeleteRemovesKeyOnly(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, "version", "1.0")).To(Succeed())
	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, "installCRDs", "false")).To(Succeed())

	Expect(PropertyMapDelete(propertyTestPlugin, propertyTestApp, propertyTestName, "version")).To(Succeed())

	got, err := PropertyMapGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(got).To(Equal(map[string]string{"installCRDs": "false"}))
}

func TestPropertyMapDeleteMissingKeyIsNoOp(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, "version", "1.0")).To(Succeed())

	Expect(PropertyMapDelete(propertyTestPlugin, propertyTestApp, propertyTestName, "missing")).To(Succeed())
	Expect(PropertyMapDelete(propertyTestPlugin, propertyTestApp, "chart-overrides.never-written", "anything")).To(Succeed())

	got, err := PropertyMapGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(got).To(Equal(map[string]string{"version": "1.0"}))
}

func TestPropertyMapLength(t *testing.T) {
	setupPropertyMapTest(t)

	length, err := PropertyMapLength(propertyTestPlugin, propertyTestApp, "chart-overrides.never-written")
	Expect(err).NotTo(HaveOccurred())
	Expect(length).To(Equal(0))

	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, "a", "1")).To(Succeed())
	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, "b", "2")).To(Succeed())

	length, err = PropertyMapLength(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(length).To(Equal(2))
}

func TestPropertyMapRewriteIsStable(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, "version", "1.0")).To(Succeed())
	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, "version", "1.0")).To(Succeed())

	got, err := PropertyMapGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(got).To(Equal(map[string]string{"version": "1.0"}))
}

func TestPropertyMapFileMode(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, "version", "1.0")).To(Succeed())

	fi, err := os.Stat(filepath.Clean(mustPropertyPath(propertyTestPlugin, propertyTestApp, propertyTestName)))
	Expect(err).NotTo(HaveOccurred())
	Expect(fi.Mode().Perm()).To(Equal(os.FileMode(0600)))
}

func TestPropertyMapMalformedJSONReturnsError(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyMapWrite(propertyTestPlugin, propertyTestApp, propertyTestName, map[string]string{"k": "v"})).To(Succeed())
	Expect(os.WriteFile(mustPropertyPath(propertyTestPlugin, propertyTestApp, propertyTestName), []byte("not-json"), 0600)).To(Succeed())

	_, err := PropertyMapGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).To(HaveOccurred())
}

func TestPropertyListAddConcurrent(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(runConcurrently(50, func(i int) error {
		return PropertyListAdd(propertyTestPlugin, propertyTestApp, "list", fmt.Sprintf("value-%d", i), 0)
	})).To(Succeed())

	lines, err := PropertyListGet(propertyTestPlugin, propertyTestApp, "list")
	Expect(err).NotTo(HaveOccurred())
	Expect(lines).To(HaveLen(50))
	for i := 0; i < 50; i++ {
		Expect(lines).To(ContainElement(fmt.Sprintf("value-%d", i)))
	}
}

func TestPropertyListRemoveConcurrent(t *testing.T) {
	setupPropertyMapTest(t)

	values := []string{}
	for i := 0; i < 50; i++ {
		values = append(values, fmt.Sprintf("value-%d", i))
	}
	Expect(PropertyListWrite(propertyTestPlugin, propertyTestApp, "list", values)).To(Succeed())

	Expect(runConcurrently(len(values), func(i int) error {
		return PropertyListRemove(propertyTestPlugin, propertyTestApp, "list", values[i])
	})).To(Succeed())

	lines, err := PropertyListGet(propertyTestPlugin, propertyTestApp, "list")
	Expect(err).NotTo(HaveOccurred())
	Expect(lines).To(BeEmpty())
}

func TestPropertyListRemoveMissingDoesNotCreateDirectory(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyListRemove(propertyTestPlugin, "missing-app", "list", "value")).NotTo(Succeed())
	Expect(PropertyListRemoveByPrefix(propertyTestPlugin, "missing-app", "list", "value")).NotTo(Succeed())
	Expect(PropertyMapDelete(propertyTestPlugin, "missing-app", "map", "key")).To(Succeed())
	Expect(DirectoryExists(getPluginAppPropertyPath(propertyTestPlugin, "missing-app"))).To(BeFalse())
}

func TestPropertyListRemoveNotFoundLeavesList(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyListWrite(propertyTestPlugin, propertyTestApp, "list", []string{"a", "b"})).To(Succeed())
	Expect(PropertyListRemove(propertyTestPlugin, propertyTestApp, "list", "c")).To(MatchError("Property not found, nothing was removed"))

	lines, err := PropertyListGet(propertyTestPlugin, propertyTestApp, "list")
	Expect(err).NotTo(HaveOccurred())
	Expect(lines).To(Equal([]string{"a", "b"}))
}

func TestPropertyListUpdateErrorLeavesListUnchanged(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyListWrite(propertyTestPlugin, propertyTestApp, "list", []string{"a", "b"})).To(Succeed())
	err := PropertyListUpdate(propertyTestPlugin, propertyTestApp, "list", func(lines []string) ([]string, error) {
		return nil, errors.New("boom")
	})
	Expect(err).To(MatchError("boom"))

	lines, err := PropertyListGet(propertyTestPlugin, propertyTestApp, "list")
	Expect(err).NotTo(HaveOccurred())
	Expect(lines).To(Equal([]string{"a", "b"}))
}

func TestPropertyListWriteRefusesLineBreaks(t *testing.T) {
	writers := map[string]func() error{
		"write": func() error {
			return PropertyListWrite(propertyTestPlugin, propertyTestApp, propertyTestName, []string{"a", "b\nc"})
		},
		"add": func() error {
			return PropertyListAdd(propertyTestPlugin, propertyTestApp, propertyTestName, "b\nc", 0)
		},
		"set": func() error {
			return PropertyListSet(propertyTestPlugin, propertyTestApp, propertyTestName, "b\nc", 0)
		},
	}

	for name, write := range writers {
		t.Run(name, func(t *testing.T) {
			setupPropertyMapTest(t)
			Expect(PropertyListWrite(propertyTestPlugin, propertyTestApp, propertyTestName, []string{"x"})).To(Succeed())

			Expect(write()).To(MatchError(ContainSubstring("must not contain line breaks")))

			lines, err := PropertyListGet(propertyTestPlugin, propertyTestApp, propertyTestName)
			Expect(err).NotTo(HaveOccurred())
			Expect(lines).To(Equal([]string{"x"}))
		})
	}
}

func TestPropertyListWriteKeepsCarriageReturns(t *testing.T) {
	setupPropertyMapTest(t)
	Expect(PropertyListWrite(propertyTestPlugin, propertyTestApp, propertyTestName, []string{"a\rb"})).To(Succeed())

	lines, err := PropertyListGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(lines).To(Equal([]string{"a\rb"}))
}

func TestPropertyListReadsLongEntries(t *testing.T) {
	setupPropertyMapTest(t)
	long := strings.Repeat("a", 200000)
	Expect(PropertyListWrite(propertyTestPlugin, propertyTestApp, propertyTestName, []string{long, "b"})).To(Succeed())

	lines, err := PropertyListGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(lines).To(Equal([]string{long, "b"}))

	length, err := PropertyListLength(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(length).To(Equal(2))

	Expect(PropertyListAdd(propertyTestPlugin, propertyTestApp, propertyTestName, "c", 0)).To(Succeed())
	Expect(PropertyListRemove(propertyTestPlugin, propertyTestApp, propertyTestName, long)).To(Succeed())
	lines, err = PropertyListGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(lines).To(Equal([]string{"b", "c"}))
}

func TestSplitConfigList(t *testing.T) {
	RegisterTestingT(t)
	Expect(splitConfigList("http:80:5000\nhttps:443:5000  http:81:5001")).To(Equal([]string{"http:80:5000", "https:443:5000", "http:81:5001"}))
}

func TestPropertyMapSetConcurrent(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(runConcurrently(50, func(i int) error {
		return PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, fmt.Sprintf("key-%d", i), "value")
	})).To(Succeed())

	got, err := PropertyMapGet(propertyTestPlugin, propertyTestApp, propertyTestName)
	Expect(err).NotTo(HaveOccurred())
	Expect(got).To(HaveLen(50))
}

func TestPropertyLockSerializesReadModifyWrite(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(runConcurrently(50, func(i int) error {
		return PropertyLock(propertyTestPlugin, propertyTestApp, func(p *LockedProperties) error {
			current, err := strconv.Atoi(PropertyGetDefault(propertyTestPlugin, propertyTestApp, "counter", "0"))
			if err != nil {
				return err
			}
			return p.Write("counter", strconv.Itoa(current+1))
		})
	})).To(Succeed())

	Expect(PropertyGet(propertyTestPlugin, propertyTestApp, "counter")).To(Equal("50"))
}

func TestLockDirectorySerializesConcurrentCallers(t *testing.T) {
	RegisterTestingT(t)
	t.Setenv(LockedDirectoriesEnvVar, "")

	dir := t.TempDir()
	var active atomic.Int32
	var overlapped atomic.Bool
	Expect(runConcurrently(20, func(i int) error {
		return LockDirectory(dir, func() error {
			if active.Add(1) > 1 {
				overlapped.Store(true)
			}
			defer active.Add(-1)
			time.Sleep(5 * time.Millisecond)
			return nil
		})
	})).To(Succeed())

	Expect(overlapped.Load()).To(BeFalse())
}

func TestLockDirectorySkipsDirectoriesHeldByParent(t *testing.T) {
	setupPropertyMapTest(t)

	dir := getPluginAppPropertyPath(propertyTestPlugin, propertyTestApp)
	Expect(makePluginAppPropertyPath(propertyTestPlugin, propertyTestApp)).To(Succeed())
	t.Setenv(LockedDirectoriesEnvVar, "/some/other/dir\n"+dir+"/")

	done := make(chan error, 1)
	go func() {
		done <- LockDirectory(dir, func() error {
			return PropertyWrite(propertyTestPlugin, propertyTestApp, "nested", "value")
		})
	}()

	select {
	case err := <-done:
		Expect(err).NotTo(HaveOccurred())
	case <-time.After(5 * time.Second):
		t.Fatal("nested lock on a directory listed in DOKKU_LOCKED_DIRECTORIES blocked")
	}
	Expect(PropertyGet(propertyTestPlugin, propertyTestApp, "nested")).To(Equal("value"))
}

func TestPropertyWritesLeaveNoTemporaryFiles(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyWrite(propertyTestPlugin, propertyTestApp, "plain", "value")).To(Succeed())
	Expect(PropertyListWrite(propertyTestPlugin, propertyTestApp, "list", []string{"a"})).To(Succeed())
	Expect(PropertyMapSet(propertyTestPlugin, propertyTestApp, propertyTestName, "key", "value")).To(Succeed())

	entries, err := os.ReadDir(getPluginAppPropertyPath(propertyTestPlugin, propertyTestApp))
	Expect(err).NotTo(HaveOccurred())
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	Expect(names).To(ConsistOf("plain", "list", propertyTestName))
}

func TestPropertyGetAllIgnoresHiddenFiles(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyWrite(propertyTestPlugin, propertyTestApp, "plain", "value")).To(Succeed())
	stray := filepath.Join(getPluginAppPropertyPath(propertyTestPlugin, propertyTestApp), ".plain.tmp-123")
	Expect(os.WriteFile(stray, []byte("partial"), 0600)).To(Succeed())

	all, err := PropertyGetAll(propertyTestPlugin, propertyTestApp)
	Expect(err).NotTo(HaveOccurred())
	Expect(all).To(Equal(map[string]string{"plain": "value"}))

	byPrefix, err := PropertyGetAllByPrefix(propertyTestPlugin, propertyTestApp, "")
	Expect(err).NotTo(HaveOccurred())
	Expect(byPrefix).To(Equal(map[string]string{"plain": "value"}))
}

// runConcurrently calls fn with 0 through n-1 from n goroutines started
// together, returning the joined errors of every call.
func runConcurrently(n int, fn func(i int) error) error {
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			errs[i] = fn(i)
		}(i)
	}
	close(start)
	wg.Wait()
	return errors.Join(errs...)
}

func TestConfigMigrationMarkers(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(ConfigMigrationRan(propertyTestPlugin, "DOKKU_APP_PROXY_TYPE")).To(BeFalse())
	Expect(MarkConfigMigrationRan(propertyTestPlugin, "DOKKU_APP_PROXY_TYPE")).To(Succeed())
	Expect(ConfigMigrationRan(propertyTestPlugin, "DOKKU_APP_PROXY_TYPE")).To(BeTrue())
	Expect(ConfigMigrationRan(propertyTestPlugin, "DOKKU_PROXY_TYPE")).To(BeFalse())

	Expect(MarkConfigMigrationRan(propertyTestPlugin, "DOKKU_APP_PROXY_TYPE")).To(Succeed())
	Expect(MarkConfigMigrationRan(propertyTestPlugin, "DOKKU_PROXY_TYPE")).To(Succeed())
	lines, err := PropertyListGet(propertyTestPlugin, "--global", ConfigMigrationsProperty)
	Expect(err).NotTo(HaveOccurred())
	Expect(lines).To(Equal([]string{"DOKKU_APP_PROXY_TYPE", "DOKKU_PROXY_TYPE"}))
}

func TestConfigMigrationMarkersNotBackedUp(t *testing.T) {
	setupPropertyMapTest(t)
	scopeDir := t.TempDir()

	Expect(MarkConfigMigrationRan(propertyTestPlugin, "DOKKU_APP_PROXY_TYPE")).To(Succeed())
	Expect(PropertyWrite(propertyTestPlugin, "--global", "kept", "value")).To(Succeed())
	Expect(BackupPropertyExport(propertyTestPlugin, "--global", scopeDir, "")).To(Succeed())

	contents, err := os.ReadFile(BackupRecipePath(propertyTestPlugin, scopeDir))
	Expect(err).NotTo(HaveOccurred())
	Expect(string(contents)).To(ContainSubstring("property: kept"))
	Expect(string(contents)).NotTo(ContainSubstring(ConfigMigrationsProperty))

	recipe := fmt.Sprintf("- name: %s properties\n  tasks:\n    - dokku_test_property:\n        global: true\n        property: %s\n        value: DOKKU_PROXY_TYPE\n", propertyTestPlugin, ConfigMigrationsProperty)
	Expect(os.WriteFile(BackupRecipePath(propertyTestPlugin, scopeDir), []byte(recipe), 0o644)).To(Succeed())
	Expect(BackupPropertyImport(propertyTestPlugin, "--global", scopeDir)).To(Succeed())
	Expect(ConfigMigrationRan(propertyTestPlugin, "DOKKU_PROXY_TYPE")).To(BeFalse())
	Expect(ConfigMigrationRan(propertyTestPlugin, "DOKKU_APP_PROXY_TYPE")).To(BeTrue())
}

// mustPropertyPath returns a property path, failing the test when the name is refused
func mustPropertyPath(pluginName string, appName string, property string) string {
	propertyPath, err := getPropertyPath(pluginName, appName, property)
	Expect(err).NotTo(HaveOccurred())
	return propertyPath
}

func TestPropertyNamesStayInsideTheAppDirectory(t *testing.T) {
	setupPropertyMapTest(t)

	otherApp := "other-app"
	Expect(PropertyWrite(propertyTestPlugin, otherApp, "_default_.deploy", "--memory=1g")).To(Succeed())

	for _, property := range []string{"../other-app/_default_.deploy", "a/b", "a\\b", "..", ".", ""} {
		_, err := getPropertyPath(propertyTestPlugin, propertyTestApp, property)
		Expect(err).To(HaveOccurred(), property)
		Expect(PropertyExists(propertyTestPlugin, propertyTestApp, property)).To(BeFalse(), property)
		Expect(PropertyDelete(propertyTestPlugin, propertyTestApp, property)).NotTo(Succeed(), property)
		Expect(PropertyWrite(propertyTestPlugin, propertyTestApp, property, "x")).NotTo(Succeed(), property)
		_, err = PropertyListGet(propertyTestPlugin, propertyTestApp, property)
		Expect(err).NotTo(HaveOccurred(), property)
	}

	Expect(PropertyGet(propertyTestPlugin, "test-app", "../other-app/_default_.deploy")).To(Equal(""))
	Expect(PropertyGet(propertyTestPlugin, otherApp, "_default_.deploy")).To(Equal("--memory=1g"))
}

// longPropertyID is a cron ID sized name that no filesystem accepts as a file name
var longPropertyID = strings.Repeat("a1", 155)

// propertyFileNames returns the names of the files in an app's property directory
func propertyFileNames(appName string) []string {
	entries, err := os.ReadDir(getPluginAppPropertyPath(propertyTestPlugin, appName))
	Expect(err).NotTo(HaveOccurred())
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestLongPropertyNames(t *testing.T) {
	setupPropertyMapTest(t)
	property := longPropertyID + ".limit.cpu"

	Expect(PropertyExists(propertyTestPlugin, "test-app", longPropertyID+".pod")).To(BeFalse())
	m, err := PropertyMapGet(propertyTestPlugin, "test-app", longPropertyID+".pod")
	Expect(err).NotTo(HaveOccurred())
	Expect(m).To(BeEmpty())

	Expect(PropertyWrite(propertyTestPlugin, "test-app", property, "1")).To(Succeed())
	Expect(PropertyExists(propertyTestPlugin, "test-app", property)).To(BeTrue())
	Expect(PropertyGet(propertyTestPlugin, "test-app", property)).To(Equal("1"))

	all, err := PropertyGetAll(propertyTestPlugin, "test-app")
	Expect(err).NotTo(HaveOccurred())
	Expect(all).To(Equal(map[string]string{property: "1"}))

	Expect(PropertyWrite(propertyTestPlugin, "test-app", "maintenance."+longPropertyID, "true")).To(Succeed())
	byPrefix, err := PropertyGetAllByPrefix(propertyTestPlugin, "test-app", "maintenance.")
	Expect(err).NotTo(HaveOccurred())
	Expect(byPrefix).To(Equal(map[string]string{"maintenance." + longPropertyID: "true"}))

	Expect(PropertyDelete(propertyTestPlugin, "test-app", property)).To(Succeed())
	Expect(PropertyDelete(propertyTestPlugin, "test-app", "maintenance."+longPropertyID)).To(Succeed())
	Expect(propertyFileNames("test-app")).To(BeEmpty())
}

func TestPropertyNameLimit(t *testing.T) {
	setupPropertyMapTest(t)
	longest := strings.Repeat("a", 255)
	tooLong := strings.Repeat("a", 256)

	Expect(PropertyWrite(propertyTestPlugin, "test-app", longest, "1")).To(Succeed())
	Expect(propertyFileNames("test-app")).To(ConsistOf(longest))

	Expect(PropertyWrite(propertyTestPlugin, "test-app", tooLong, "2")).To(Succeed())
	Expect(propertyFileNames("test-app")).To(ConsistOf(
		longest,
		"@02d7160d77e18c6447be80c2e355c7ed4388545271702c50253b0914c65ce5fe",
		"@02d7160d77e18c6447be80c2e355c7ed4388545271702c50253b0914c65ce5fe.name",
	))

	Expect(PropertyGet(propertyTestPlugin, "test-app", longest)).To(Equal("1"))
	Expect(PropertyGet(propertyTestPlugin, "test-app", tooLong)).To(Equal("2"))
}

func TestPropertyNamesUpToTheLimitKeepTheirFile(t *testing.T) {
	setupPropertyMapTest(t)
	property := strings.Repeat("a", 227) + ".keda_trigger_authentication"
	Expect(makePluginAppPropertyPath(propertyTestPlugin, "test-app")).To(Succeed())
	file := filepath.Join(getPluginAppPropertyPath(propertyTestPlugin, "test-app"), property)
	Expect(os.WriteFile(file, []byte(`{"key":"value"}`), 0600)).To(Succeed())

	m, err := PropertyMapGet(propertyTestPlugin, "test-app", property)
	Expect(err).NotTo(HaveOccurred())
	Expect(m).To(Equal(map[string]string{"key": "value"}))
}

func TestLongPropertyNamesAreClonedAndBackedUp(t *testing.T) {
	setupPropertyMapTest(t)
	property := longPropertyID + ".pod"
	Expect(PropertyWrite(propertyTestPlugin, "app-a", property, "value")).To(Succeed())

	Expect(PropertyClone(propertyTestPlugin, "app-a", "app-b")).To(Succeed())
	cloned, err := PropertyGetAll(propertyTestPlugin, "app-b")
	Expect(err).NotTo(HaveOccurred())
	Expect(cloned).To(Equal(map[string]string{property: "value"}))

	scopeDir := t.TempDir()
	Expect(BackupPropertyExport(propertyTestPlugin, "app-a", scopeDir, "")).To(Succeed())
	Expect(BackupPropertyImport(propertyTestPlugin, "app-c", scopeDir)).To(Succeed())
	restored, err := PropertyGetAll(propertyTestPlugin, "app-c")
	Expect(err).NotTo(HaveOccurred())
	Expect(restored).To(Equal(map[string]string{property: "value"}))
}

func TestPropertyGetAllSkipsHashedValuesWithoutTheirName(t *testing.T) {
	setupPropertyMapTest(t)
	Expect(PropertyWrite(propertyTestPlugin, "test-app", "plain", "value")).To(Succeed())
	Expect(PropertyWrite(propertyTestPlugin, "test-app", longPropertyID, "value")).To(Succeed())

	nameFile := mustPropertyPath(propertyTestPlugin, "test-app", longPropertyID) + ".name"
	Expect(os.WriteFile(nameFile, []byte("missing"), 0600)).To(Succeed())
	all, err := PropertyGetAll(propertyTestPlugin, "test-app")
	Expect(err).NotTo(HaveOccurred())
	Expect(all).To(Equal(map[string]string{"plain": "value"}))

	Expect(os.Remove(nameFile)).To(Succeed())
	all, err = PropertyGetAll(propertyTestPlugin, "test-app")
	Expect(err).NotTo(HaveOccurred())
	Expect(all).To(Equal(map[string]string{"plain": "value"}))
}

func TestPropertyDeleteWaitsForTheLock(t *testing.T) {
	setupPropertyMapTest(t)
	Expect(PropertyWrite(propertyTestPlugin, "test-app", "plain", "value")).To(Succeed())

	deleted := make(chan error, 1)
	Expect(PropertyLock(propertyTestPlugin, "test-app", func(p *LockedProperties) error {
		go func() {
			deleted <- PropertyDelete(propertyTestPlugin, "test-app", "plain")
		}()

		select {
		case <-deleted:
			return errors.New("the property was deleted while it was locked")
		case <-time.After(200 * time.Millisecond):
		}
		if !PropertyExists(propertyTestPlugin, "test-app", "plain") {
			return errors.New("the property is gone while it was locked")
		}
		return nil
	})).To(Succeed())

	Expect(<-deleted).To(Succeed())
	Expect(PropertyExists(propertyTestPlugin, "test-app", "plain")).To(BeFalse())
}

func TestLockedPropertiesDeleteDoesNotBlock(t *testing.T) {
	setupPropertyMapTest(t)
	Expect(PropertyWrite(propertyTestPlugin, "test-app", "plain", "value")).To(Succeed())

	done := make(chan error, 1)
	go func() {
		done <- PropertyLock(propertyTestPlugin, "test-app", func(p *LockedProperties) error {
			return p.Delete("plain")
		})
	}()

	select {
	case err := <-done:
		Expect(err).NotTo(HaveOccurred())
	case <-time.After(5 * time.Second):
		t.Fatal("deleting a property while holding its lock blocked")
	}
	Expect(PropertyExists(propertyTestPlugin, "test-app", "plain")).To(BeFalse())
}

func TestPropertyDeleteMissingDoesNotCreateDirectory(t *testing.T) {
	setupPropertyMapTest(t)

	Expect(PropertyDelete(propertyTestPlugin, "missing-app", "plain")).To(Succeed())
	Expect(PropertyDelete(propertyTestPlugin, "missing-app", longPropertyID)).To(Succeed())
	Expect(DirectoryExists(getPluginAppPropertyPath(propertyTestPlugin, "missing-app"))).To(BeFalse())
}
