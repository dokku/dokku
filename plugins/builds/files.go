package builds

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dokku/dokku/plugins/common"
)

const (
	// FilesSourceCurrent selects the snapshot of the in-flight build
	FilesSourceCurrent = "current"

	// FilesSourceDeployed selects the files currently stored for an app
	FilesSourceDeployed = "deployed"

	// extractedFilesModeDeployed asks the extracted-files trigger for stored files
	extractedFilesModeDeployed = "deployed"

	// extractedFilesModePending asks the extracted-files trigger for the files the
	// current deploy reads
	extractedFilesModePending = "pending"

	// snapshotContentsDir is the directory within a snapshot holding file contents
	snapshotContentsDir = "contents"

	// snapshotIndexFile is the file within a snapshot listing its entries
	snapshotIndexFile = "index.json"
)

// ExtractedFile is a single file extracted from an app's source or image
type ExtractedFile struct {
	// Name is the name of the file, relative to the root of the extracted path
	Name string `json:"name"`

	// Plugin is the plugin that extracted the file
	Plugin string `json:"plugin"`

	// Size is the size of the file in bytes
	Size int64 `json:"size"`

	// path is the on-disk location of the file
	path string
}

// extractedPath is a file or directory reported by the extracted-files trigger
type extractedPath struct {
	// Plugin is the plugin that extracted the path
	Plugin string

	// Name is the name of the path
	Name string

	// Path is the on-disk location of the path
	Path string
}

// extractedPathsLister returns the paths reported by the extracted-files
// trigger. It is a variable so that tests can run without plugn.
var extractedPathsLister = listExtractedPaths

// listExtractedPaths calls the extracted-files trigger for an app
func listExtractedPaths(appName string, mode string) ([]extractedPath, error) {
	results, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "extracted-files",
		Args:    []string{appName, mode},
	})
	if err != nil {
		return nil, fmt.Errorf("Unable to list extracted files for %s: %w", appName, err)
	}

	return parseExtractedPaths(results.StdoutContents())
}

// parseExtractedPaths parses `plugin<TAB>name<TAB>path` lines
func parseExtractedPaths(output string) ([]extractedPath, error) {
	paths := []extractedPath{}
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}

		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
			return nil, fmt.Errorf("Invalid extracted-files entry: %q", line)
		}

		if !isValidExtractedName(parts[1]) {
			return nil, fmt.Errorf("Invalid extracted file name: %q", parts[1])
		}

		paths = append(paths, extractedPath{Plugin: parts[0], Name: parts[1], Path: parts[2]})
	}

	return paths, nil
}

// isValidExtractedName reports whether a name is a clean, relative, slash-separated path
func isValidExtractedName(name string) bool {
	if name == "" || name == "." || strings.Contains(name, "\\") || path.Clean(name) != name {
		return false
	}

	return filepath.IsLocal(filepath.FromSlash(name))
}

// expandExtractedPaths turns extracted paths into a sorted list of regular
// files, expanding directories into one entry per file. Symlinks and other
// non-regular files are skipped and never followed.
func expandExtractedPaths(paths []extractedPath) ([]ExtractedFile, error) {
	files := []ExtractedFile{}
	seen := map[string]bool{}
	add := func(file ExtractedFile) {
		if seen[file.Name] {
			common.LogWarn(fmt.Sprintf("Skipping duplicate extracted file %s from %s", file.Name, file.Plugin))
			return
		}
		seen[file.Name] = true
		files = append(files, file)
	}

	for _, p := range paths {
		info, err := os.Lstat(p.Path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}

		if info.Mode().IsRegular() {
			add(ExtractedFile{Name: p.Name, Plugin: p.Plugin, Size: info.Size(), path: p.Path})
			continue
		}

		if !info.IsDir() {
			continue
		}

		err = filepath.WalkDir(p.Path, func(walkPath string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}

			if !entry.Type().IsRegular() {
				return nil
			}

			relativePath, err := filepath.Rel(p.Path, walkPath)
			if err != nil {
				return err
			}

			entryInfo, err := entry.Info()
			if err != nil {
				return err
			}

			add(ExtractedFile{
				Name:   path.Join(p.Name, filepath.ToSlash(relativePath)),
				Plugin: p.Plugin,
				Size:   entryInfo.Size(),
				path:   walkPath,
			})
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("Unable to read extracted directory %s: %w", p.Name, err)
		}
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].Name < files[j].Name
	})

	return files, nil
}

// openRegularFile opens a file, refusing anything that is not a regular file
// at the time it is opened
func openRegularFile(filename string) (*os.File, error) {
	info, err := os.Lstat(filename)
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", filename)
	}

	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}

	openedInfo, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}

	if !os.SameFile(info, openedInfo) {
		f.Close()
		return nil, fmt.Errorf("%s changed while it was being opened", filename)
	}

	return f, nil
}

// SnapshotDir returns the directory holding the extracted files snapshot for a build
func SnapshotDir(appName string, buildID string) string {
	return filepath.Join(AppDataDir(appName), buildID+".files")
}

// snapshotTmpDir returns the directory a snapshot is written to before being moved into place
func snapshotTmpDir(appName string, buildID string) string {
	return SnapshotDir(appName, buildID) + ".tmp"
}

// snapshotOldDir returns the directory a previous snapshot is moved to while it is replaced
func snapshotOldDir(appName string, buildID string) string {
	return SnapshotDir(appName, buildID) + ".old"
}

// removeSnapshotDirs removes every snapshot directory for a build
func removeSnapshotDirs(appName string, buildID string) {
	for _, dir := range []string{SnapshotDir(appName, buildID), snapshotTmpDir(appName, buildID), snapshotOldDir(appName, buildID)} {
		if err := os.RemoveAll(dir); err != nil {
			common.LogWarn(fmt.Sprintf("Could not remove build files snapshot %s: %s", dir, err))
		}
	}
}

// recoverSnapshot restores a snapshot left aside by an interrupted refresh,
// or removes it when a newer snapshot is in place
func recoverSnapshot(appName string, buildID string) error {
	snapshotDir := SnapshotDir(appName, buildID)
	oldDir := snapshotOldDir(appName, buildID)
	if !common.DirectoryExists(oldDir) {
		return nil
	}

	if common.DirectoryExists(snapshotDir) {
		return os.RemoveAll(oldDir)
	}

	return os.Rename(oldDir, snapshotDir)
}

// SnapshotExtractedFiles copies the files the current deploy reads into the
// build's snapshot directory, replacing any earlier snapshot for the build
func SnapshotExtractedFiles(appName string, buildID string) error {
	if err := ValidateBuildID(buildID); err != nil {
		return err
	}

	paths, err := extractedPathsLister(appName, extractedFilesModePending)
	if err != nil {
		return err
	}

	files, err := expandExtractedPaths(paths)
	if err != nil {
		return err
	}

	if err := recoverSnapshot(appName, buildID); err != nil {
		return fmt.Errorf("Unable to recover the previous snapshot: %w", err)
	}

	tmpDir := snapshotTmpDir(appName, buildID)
	if err := os.RemoveAll(tmpDir); err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	if err := writeSnapshot(tmpDir, files); err != nil {
		return err
	}

	snapshotDir := SnapshotDir(appName, buildID)
	oldDir := snapshotOldDir(appName, buildID)
	movedAside := false
	if common.DirectoryExists(snapshotDir) {
		if err := os.Rename(snapshotDir, oldDir); err != nil {
			return fmt.Errorf("Unable to move the previous snapshot aside: %w", err)
		}
		movedAside = true
	}

	if err := os.Rename(tmpDir, snapshotDir); err != nil {
		if movedAside {
			if restoreErr := os.Rename(oldDir, snapshotDir); restoreErr != nil {
				return fmt.Errorf("Unable to move the snapshot into place: %w (and the previous snapshot could not be restored: %s)", err, restoreErr)
			}
		}
		return fmt.Errorf("Unable to move the snapshot into place: %w", err)
	}

	if movedAside {
		if err := os.RemoveAll(oldDir); err != nil {
			common.LogWarn(fmt.Sprintf("Could not remove the previous snapshot %s: %s", oldDir, err))
		}
	}

	return nil
}

// writeSnapshot writes the contents and index of a snapshot to a directory
func writeSnapshot(dir string, files []ExtractedFile) error {
	contentsDir := filepath.Join(dir, snapshotContentsDir)
	if err := os.MkdirAll(contentsDir, 0755); err != nil {
		return fmt.Errorf("Unable to create snapshot directory: %w", err)
	}

	index := make([]ExtractedFile, 0, len(files))
	for _, file := range files {
		size, err := copyExtractedFile(file.path, filepath.Join(contentsDir, filepath.FromSlash(file.Name)))
		if err != nil {
			return fmt.Errorf("Unable to copy %s: %w", file.Name, err)
		}

		index = append(index, ExtractedFile{Name: file.Name, Plugin: file.Plugin, Size: size})
	}

	body, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(filepath.Join(dir, snapshotIndexFile), body, 0644)
}

// copyExtractedFile copies a regular file to a destination, returning the number of bytes copied
func copyExtractedFile(source string, destination string) (int64, error) {
	src, err := openRegularFile(source)
	if err != nil {
		return 0, err
	}
	defer src.Close()

	if err := os.MkdirAll(filepath.Dir(destination), 0755); err != nil {
		return 0, err
	}

	dst, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return 0, err
	}

	size, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		return 0, copyErr
	}

	return size, closeErr
}

// readSnapshot returns the entries of a build's snapshot. It never changes
// the snapshot dirs, and reads the snapshot left aside by a refresh that is
// in progress or was interrupted, leaving recovery to SnapshotExtractedFiles
func readSnapshot(appName string, buildID string) ([]ExtractedFile, error) {
	if _, err := ReadBuild(appName, buildID); err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("No such build %s for app %s", buildID, appName)
		}
		return nil, err
	}

	snapshotDir := SnapshotDir(appName, buildID)
	body, err := os.ReadFile(filepath.Join(snapshotDir, snapshotIndexFile))
	if os.IsNotExist(err) {
		snapshotDir = snapshotOldDir(appName, buildID)
		body, err = os.ReadFile(filepath.Join(snapshotDir, snapshotIndexFile))
	}
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("No extracted files recorded for build %s", buildID)
		}
		return nil, err
	}

	files := []ExtractedFile{}
	if err := json.Unmarshal(body, &files); err != nil {
		return nil, fmt.Errorf("Unable to parse the extracted files index for build %s: %w", buildID, err)
	}

	contentsDir := filepath.Join(snapshotDir, snapshotContentsDir)
	for i := range files {
		if !isValidExtractedName(files[i].Name) {
			return nil, fmt.Errorf("Invalid extracted file name in build %s: %q", buildID, files[i].Name)
		}
		files[i].path = filepath.Join(contentsDir, filepath.FromSlash(files[i].Name))
	}

	return files, nil
}

// currentBuildID returns the build id recorded in the app's deploy lock. The
// returned bool is false when the app is not deploying.
func currentBuildID(appName string) (string, bool, error) {
	body, err := os.ReadFile(deployLockPath(appName))
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}

	return strings.TrimSpace(string(body)), true, nil
}

// resolveExtractedFiles returns the extracted files for a source: a build id,
// current or deployed
func resolveExtractedFiles(appName string, source string) ([]ExtractedFile, error) {
	if source == "" || source == FilesSourceDeployed {
		paths, err := extractedPathsLister(appName, extractedFilesModeDeployed)
		if err != nil {
			return nil, err
		}
		return expandExtractedPaths(paths)
	}

	buildID := source
	if source == FilesSourceCurrent {
		id, deploying, err := currentBuildID(appName)
		if err != nil {
			return nil, err
		}
		if !deploying {
			return nil, errors.New("App not currently deploying")
		}
		if id == "" {
			return nil, errors.New("No matching app deploy found")
		}
		buildID = id
	}

	if err := ValidateBuildID(buildID); err != nil {
		return nil, err
	}

	return readSnapshot(appName, buildID)
}
