package builder

import (
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"
)

const testAppName = "test-app"

// setupCorePostExtractTest isolates the dokku lib root and temp dir for a test and
// returns a source working directory seeded with a top-level file and a sub directory
func setupCorePostExtractTest(t *testing.T) (string, string) {
	t.Helper()

	t.Setenv("DOKKU_LIB_ROOT", t.TempDir())
	t.Setenv("DOKKU_PID", "12345")

	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)

	sourceWorkDir := t.TempDir()
	writeTestFile(t, filepath.Join(sourceWorkDir, "README"), "readme")
	writeTestFile(t, filepath.Join(sourceWorkDir, "sub", "app.py"), "app")
	writeTestFile(t, filepath.Join(sourceWorkDir, "sub", "nested", "x"), "nested")

	return sourceWorkDir, tmpDir
}

// writeTestFile writes content to a path, creating parent directories as needed
func writeTestFile(t *testing.T, path string, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
}

// setBuildDirProperty writes the builder build-dir property for an app or --global
func setBuildDirProperty(t *testing.T, appName string, value string) {
	t.Helper()

	writeTestFile(t, filepath.Join(os.Getenv("DOKKU_LIB_ROOT"), "config", "builder", appName, "build-dir"), value)
}

// leftoverTempDirs returns any core-post-extract temp directories left in the temp dir
func leftoverTempDirs(t *testing.T, tmpDir string) []string {
	t.Helper()

	matches, err := filepath.Glob(filepath.Join(tmpDir, "dokku-*-CorePostExtract*"))
	if err != nil {
		t.Fatal(err)
	}

	return matches
}

// listFiles returns every file under a directory, relative to it
func listFiles(t *testing.T, dir string) []string {
	t.Helper()

	files := []string{}
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		if info.IsDir() {
			return nil
		}

		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}

		files = append(files, rel)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	return files
}

func TestTriggerCorePostExtractRewritesSource(t *testing.T) {
	RegisterTestingT(t)
	sourceWorkDir, tmpDir := setupCorePostExtractTest(t)
	setBuildDirProperty(t, testAppName, "sub")

	Expect(TriggerCorePostExtract(testAppName, sourceWorkDir)).To(Succeed())
	Expect(listFiles(t, sourceWorkDir)).To(ConsistOf("app.py", filepath.Join("nested", "x")))
	Expect(leftoverTempDirs(t, tmpDir)).To(BeEmpty())
}

func TestTriggerCorePostExtractGlobalBuildDir(t *testing.T) {
	RegisterTestingT(t)
	sourceWorkDir, tmpDir := setupCorePostExtractTest(t)
	setBuildDirProperty(t, "--global", "/sub/")

	Expect(TriggerCorePostExtract(testAppName, sourceWorkDir)).To(Succeed())
	Expect(listFiles(t, sourceWorkDir)).To(ConsistOf("app.py", filepath.Join("nested", "x")))
	Expect(leftoverTempDirs(t, tmpDir)).To(BeEmpty())
}

func TestTriggerCorePostExtractNoBuildDir(t *testing.T) {
	RegisterTestingT(t)
	sourceWorkDir, tmpDir := setupCorePostExtractTest(t)

	Expect(TriggerCorePostExtract(testAppName, sourceWorkDir)).To(Succeed())
	Expect(listFiles(t, sourceWorkDir)).To(ConsistOf("README", filepath.Join("sub", "app.py"), filepath.Join("sub", "nested", "x")))
	Expect(leftoverTempDirs(t, tmpDir)).To(BeEmpty())
}

func TestTriggerCorePostExtractMissingBuildDir(t *testing.T) {
	RegisterTestingT(t)
	sourceWorkDir, tmpDir := setupCorePostExtractTest(t)
	setBuildDirProperty(t, testAppName, "missing")

	err := TriggerCorePostExtract(testAppName, sourceWorkDir)
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("Specified build-dir not found"))
	Expect(listFiles(t, sourceWorkDir)).To(ConsistOf("README", filepath.Join("sub", "app.py"), filepath.Join("sub", "nested", "x")))
	Expect(leftoverTempDirs(t, tmpDir)).To(BeEmpty())
}
