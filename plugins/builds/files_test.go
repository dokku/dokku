package builds

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeTestFile writes a file, creating its parent directories
func writeTestFile(t *testing.T, filename string, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(filename), 0755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filename, []byte(contents), 0644); err != nil {
		t.Fatalf("write %s: %v", filename, err)
	}
}

// stubExtractedPathsLister replaces the extracted-files trigger call for the
// duration of a test, returning the paths for the requested mode
func stubExtractedPathsLister(t *testing.T, paths map[string][]extractedPath) {
	t.Helper()
	original := extractedPathsLister
	extractedPathsLister = func(appName string, mode string) ([]extractedPath, error) {
		entries, ok := paths[mode]
		if !ok {
			return nil, errors.New("unexpected extracted-files mode " + mode)
		}
		return entries, nil
	}
	t.Cleanup(func() {
		extractedPathsLister = original
	})
}

// writeTestBuild writes a finalized build record for an app
func writeTestBuild(t *testing.T, app string, buildID string) {
	t.Helper()
	b := Build{
		ID:        buildID,
		App:       app,
		Kind:      BuildKindBuild,
		PID:       1,
		StartedAt: time.Now().UTC().Truncate(time.Second),
		Status:    BuildStatusSucceeded,
		Source:    BuildSourceGitHook,
	}
	if err := WriteBuild(b); err != nil {
		t.Fatalf("WriteBuild: %v", err)
	}
}

// fileNames returns the names of the specified files
func fileNames(files []ExtractedFile) []string {
	names := []string{}
	for _, file := range files {
		names = append(names, file.Name)
	}
	return names
}

func TestParseExtractedPaths(t *testing.T) {
	paths, err := parseExtractedPaths("ps\tProcfile\t/data/ps/demo/Procfile\n\nscheduler-k3s\tkustomization\t/data/k3s/demo/kustomization\n")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(paths) != 2 || paths[0].Plugin != "ps" || paths[0].Name != "Procfile" || paths[1].Path != "/data/k3s/demo/kustomization" {
		t.Fatalf("unexpected paths: %+v", paths)
	}

	for _, line := range []string{
		"ps\tProcfile",
		"ps\t\t/data/ps/demo/Procfile",
		"ps\t../Procfile\t/data/ps/demo/Procfile",
		"ps\t/etc/passwd\t/etc/passwd",
		"ps\ta/../b\t/data/ps/demo/Procfile",
		"ps\t.\t/data/ps/demo/Procfile",
	} {
		if _, err := parseExtractedPaths(line); err == nil {
			t.Errorf("parseExtractedPaths(%q) = nil error, want error", line)
		}
	}
}

func TestExpandExtractedPathsSkipsSymlinks(t *testing.T) {
	tmp := t.TempDir()
	writeTestFile(t, filepath.Join(tmp, "Procfile"), "web: python3 web.py\n")
	writeTestFile(t, filepath.Join(tmp, "includes", "a.conf"), "a")
	writeTestFile(t, filepath.Join(tmp, "includes", "nested", "b.conf"), "bb")
	writeTestFile(t, filepath.Join(tmp, "outside", "secret"), "secret")
	if err := os.Symlink(filepath.Join(tmp, "outside", "secret"), filepath.Join(tmp, "includes", "link.conf")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := os.Symlink(filepath.Join(tmp, "outside"), filepath.Join(tmp, "includes", "linkdir")); err != nil {
		t.Fatalf("symlink: %v", err)
	}
	if err := os.Symlink(filepath.Join(tmp, "outside"), filepath.Join(tmp, "linked-root")); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	files, err := expandExtractedPaths([]extractedPath{
		{Plugin: "ps", Name: "Procfile", Path: filepath.Join(tmp, "Procfile")},
		{Plugin: "nginx-vhosts", Name: "nginx.conf.sigil.d", Path: filepath.Join(tmp, "includes")},
		{Plugin: "other", Name: "linked", Path: filepath.Join(tmp, "linked-root")},
		{Plugin: "other", Name: "missing", Path: filepath.Join(tmp, "missing")},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	got := strings.Join(fileNames(files), ",")
	want := "Procfile,nginx.conf.sigil.d/a.conf,nginx.conf.sigil.d/nested/b.conf"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if files[2].Size != 2 {
		t.Fatalf("expected size 2, got %d", files[2].Size)
	}
}

func TestSnapshotExtractedFiles(t *testing.T) {
	tmp := setupTestRoot(t)
	app := "demo"
	buildID := "abc123xyz00001"
	writeTestBuild(t, app, buildID)

	procfile := filepath.Join(tmp, "data", "ps", app, "Procfile.123")
	includes := filepath.Join(tmp, "data", "nginx-vhosts", "app-"+app, "includes.123")
	writeTestFile(t, procfile, "web: python3 web.py\n")
	writeTestFile(t, filepath.Join(includes, "a.conf"), "a")
	stubExtractedPathsLister(t, map[string][]extractedPath{
		"pending": {
			{Plugin: "ps", Name: "Procfile", Path: procfile},
			{Plugin: "nginx-vhosts", Name: "nginx.conf.sigil.d", Path: includes},
		},
	})

	if err := SnapshotExtractedFiles(app, buildID); err != nil {
		t.Fatalf("SnapshotExtractedFiles: %v", err)
	}

	files, err := readSnapshot(app, buildID)
	if err != nil {
		t.Fatalf("readSnapshot: %v", err)
	}
	if got := strings.Join(fileNames(files), ","); got != "Procfile,nginx.conf.sigil.d/a.conf" {
		t.Fatalf("unexpected snapshot entries: %s", got)
	}

	writeTestFile(t, procfile, "web: python3 web.py --refreshed\n")
	if err := os.RemoveAll(includes); err != nil {
		t.Fatalf("remove includes: %v", err)
	}
	if err := SnapshotExtractedFiles(app, buildID); err != nil {
		t.Fatalf("SnapshotExtractedFiles refresh: %v", err)
	}

	files, err = readSnapshot(app, buildID)
	if err != nil {
		t.Fatalf("readSnapshot: %v", err)
	}
	if got := strings.Join(fileNames(files), ","); got != "Procfile" {
		t.Fatalf("unexpected refreshed snapshot entries: %s", got)
	}

	body, err := os.ReadFile(files[0].path)
	if err != nil {
		t.Fatalf("read snapshot file: %v", err)
	}
	if string(body) != "web: python3 web.py --refreshed\n" {
		t.Fatalf("unexpected snapshot contents: %q", string(body))
	}

	for _, dir := range []string{snapshotTmpDir(app, buildID), snapshotOldDir(app, buildID)} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, got %v", dir, err)
		}
	}
}

func TestReadSnapshotReadsInterruptedRefresh(t *testing.T) {
	setupTestRoot(t)
	app := "demo"
	buildID := "abc123xyz00001"
	writeTestBuild(t, app, buildID)

	oldDir := snapshotOldDir(app, buildID)
	index, err := json.Marshal([]ExtractedFile{{Name: "Procfile", Plugin: "ps", Size: 4}})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	writeTestFile(t, filepath.Join(oldDir, snapshotIndexFile), string(index))
	writeTestFile(t, filepath.Join(oldDir, snapshotContentsDir, "Procfile"), "web\n")

	files, err := readSnapshot(app, buildID)
	if err != nil {
		t.Fatalf("readSnapshot: %v", err)
	}
	if len(files) != 1 || files[0].Name != "Procfile" {
		t.Fatalf("unexpected entries: %+v", files)
	}
	if _, err := os.Stat(oldDir); err != nil {
		t.Fatalf("expected the read to leave %s in place, got %v", oldDir, err)
	}
	if _, err := os.Stat(SnapshotDir(app, buildID)); !os.IsNotExist(err) {
		t.Fatalf("expected the read to not create the snapshot dir, got %v", err)
	}

	stubExtractedPathsLister(t, map[string][]extractedPath{"pending": {}})
	if err := SnapshotExtractedFiles(app, buildID); err != nil {
		t.Fatalf("SnapshotExtractedFiles: %v", err)
	}
	if _, err := os.Stat(oldDir); !os.IsNotExist(err) {
		t.Fatalf("expected the refresh to remove %s, got %v", oldDir, err)
	}
}

func TestReadSnapshotErrors(t *testing.T) {
	setupTestRoot(t)
	app := "demo"

	if _, err := readSnapshot(app, "abc123xyz00001"); err == nil || !strings.Contains(err.Error(), "No such build") {
		t.Fatalf("expected an unknown build error, got %v", err)
	}

	writeTestBuild(t, app, "abc123xyz00001")
	if _, err := readSnapshot(app, "abc123xyz00001"); err == nil || !strings.Contains(err.Error(), "No extracted files recorded") {
		t.Fatalf("expected a missing snapshot error, got %v", err)
	}
}

func TestRemoveBuildFilesRemovesSnapshots(t *testing.T) {
	setupTestRoot(t)
	app := "demo"
	buildID := "abc123xyz00001"
	writeTestBuild(t, app, buildID)

	for _, dir := range []string{SnapshotDir(app, buildID), snapshotTmpDir(app, buildID), snapshotOldDir(app, buildID)} {
		writeTestFile(t, filepath.Join(dir, snapshotContentsDir, "Procfile"), "web\n")
	}

	removeBuildFiles(app, buildID)

	for _, dir := range []string{SnapshotDir(app, buildID), snapshotTmpDir(app, buildID), snapshotOldDir(app, buildID)} {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be removed, got %v", dir, err)
		}
	}
}

func TestResolveExtractedFilesSources(t *testing.T) {
	tmp := setupTestRoot(t)
	app := "demo"
	stored := filepath.Join(tmp, "data", "ps", app, "Procfile")
	pending := filepath.Join(tmp, "data", "ps", app, "Procfile.123")
	writeTestFile(t, stored, "web: stored\n")
	writeTestFile(t, pending, "web: pending\n")
	stubExtractedPathsLister(t, map[string][]extractedPath{
		"deployed": {{Plugin: "ps", Name: "Procfile", Path: stored}},
		"pending":  {{Plugin: "ps", Name: "Procfile", Path: pending}},
	})

	for _, source := range []string{"", FilesSourceDeployed} {
		files, err := resolveExtractedFiles(app, source)
		if err != nil {
			t.Fatalf("resolveExtractedFiles(%q): %v", source, err)
		}
		if len(files) != 1 || files[0].path != stored {
			t.Fatalf("resolveExtractedFiles(%q) = %+v, want the stored Procfile", source, files)
		}
	}

	if _, err := resolveExtractedFiles(app, FilesSourceCurrent); err == nil || err.Error() != "App not currently deploying" {
		t.Fatalf("expected a not deploying error, got %v", err)
	}

	buildID := "abc123xyz00001"
	writeTestBuild(t, app, buildID)
	if err := SnapshotExtractedFiles(app, buildID); err != nil {
		t.Fatalf("SnapshotExtractedFiles: %v", err)
	}
	writeTestFile(t, deployLockPath(app), buildID+"\n")

	for _, source := range []string{buildID, FilesSourceCurrent} {
		files, err := resolveExtractedFiles(app, source)
		if err != nil {
			t.Fatalf("resolveExtractedFiles(%q): %v", source, err)
		}
		body, err := os.ReadFile(files[0].path)
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if string(body) != "web: pending\n" {
			t.Fatalf("resolveExtractedFiles(%q) returned %q, want the snapshot of the pending Procfile", source, string(body))
		}
	}

	if _, err := resolveExtractedFiles(app, "../escape"); err == nil {
		t.Fatal("expected an invalid build id error")
	}
}

func TestCommandFilesAndFile(t *testing.T) {
	tmp := setupTestRoot(t)
	app := "demo"
	setupTestAppRoot(t, tmp, app)
	stored := filepath.Join(tmp, "data", "ps", app, "Procfile")
	writeTestFile(t, stored, "web: python3 web.py\n")
	stubExtractedPathsLister(t, map[string][]extractedPath{
		"deployed": {{Plugin: "ps", Name: "Procfile", Path: stored}},
	})

	out, err := captureStdout(t, func() error { return CommandFiles(app, "", "json") })
	if err != nil {
		t.Fatalf("CommandFiles: %v", err)
	}
	var files []map[string]interface{}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &files); err != nil {
		t.Fatalf("unmarshal %q: %v", out, err)
	}
	if len(files) != 1 || files[0]["name"] != "Procfile" || files[0]["plugin"] != "ps" || files[0]["size"] != float64(20) {
		t.Fatalf("unexpected json output: %s", out)
	}

	out, err = captureStdout(t, func() error { return CommandFiles(app, FilesSourceDeployed, "stdout") })
	if err != nil {
		t.Fatalf("CommandFiles: %v", err)
	}
	if !strings.Contains(out, "Procfile") || !strings.Contains(out, "ps") {
		t.Fatalf("unexpected table output: %s", out)
	}

	out, err = captureStdout(t, func() error { return CommandFile(app, FilesSourceDeployed, "Procfile") })
	if err != nil {
		t.Fatalf("CommandFile: %v", err)
	}
	if out != "web: python3 web.py\n" {
		t.Fatalf("unexpected file output: %q", out)
	}

	if err := CommandFile(app, FilesSourceDeployed, "app.json"); err == nil || !strings.Contains(err.Error(), "No extracted file named app.json") {
		t.Fatalf("expected an unknown file error, got %v", err)
	}
	if err := CommandFile(app, "", "Procfile"); err == nil {
		t.Fatal("expected a missing source error")
	}
	if err := CommandFile(app, FilesSourceDeployed, ""); err == nil {
		t.Fatal("expected a missing name error")
	}
	if err := CommandFiles(app, FilesSourceDeployed, "yaml"); err == nil {
		t.Fatal("expected an invalid format error")
	}
}
