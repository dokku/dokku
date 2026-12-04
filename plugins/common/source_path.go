package common

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// maxSourcePathLinks is the number of symlinks followed before a path is considered a loop
const maxSourcePathLinks = 255

// ValidateSourcePathInput is the input for the ValidateSourcePath function
type ValidateSourcePathInput struct {
	// BaseDir is an optional directory within the app source that the value is relative to
	BaseDir string

	// Property is the name of the property being validated
	Property string

	// Value is the property value
	Value string
}

// ValidateSourcePath checks that a property value is a relative path within the app source.
// An empty value is always accepted, as it unsets the property.
func ValidateSourcePath(input ValidateSourcePathInput) error {
	if input.Value == "" {
		return nil
	}

	if filepath.IsAbs(input.Value) || !filepath.IsLocal(filepath.Join(input.BaseDir, input.Value)) {
		return fmt.Errorf("Invalid value for %s: must be a relative path within the app", input.Property)
	}

	return nil
}

// ResolveSourcePath resolves all symlinks in a path relative to a source directory, and
// returns an error if the result is not within that directory. The path may not exist.
func ResolveSourcePath(sourceDir string, path string) (string, error) {
	root, err := filepath.EvalSymlinks(sourceDir)
	if err != nil {
		return "", fmt.Errorf("Unable to resolve source directory: %w", err)
	}

	if filepath.IsAbs(path) {
		return "", fmt.Errorf("Invalid path specified, must be a relative path within the app: %s", path)
	}

	resolved, err := resolveSymlinks(root + "/" + path)
	if err != nil {
		return "", err
	}

	if !isPathWithin(root, resolved) {
		return "", fmt.Errorf("Invalid path specified, must be within the app: %s", path)
	}

	if strings.ContainsAny(resolved, "\r\n") {
		return "", fmt.Errorf("Invalid path specified, must be on a single line: %q", path)
	}

	return resolved, nil
}

// ExternalSymlinks returns the symlinks in a directory that do not resolve to a path within it,
// relative to the directory
func ExternalSymlinks(sourceDir string) ([]string, error) {
	links := []string{}
	root, err := filepath.EvalSymlinks(sourceDir)
	if err != nil {
		return links, fmt.Errorf("Unable to resolve source directory: %w", err)
	}

	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if entry.Type()&fs.ModeSymlink == 0 {
			return nil
		}

		resolved, err := resolveSymlinks(path)
		if err == nil && isPathWithin(root, resolved) {
			return nil
		}

		link, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}

		links = append(links, link)
		return nil
	})
	if err != nil {
		return links, fmt.Errorf("Unable to check symlinks in source directory: %w", err)
	}

	return links, nil
}

// RemoveExternalSymlinks removes the symlinks in a directory that do not resolve to a path within it
func RemoveExternalSymlinks(sourceDir string) error {
	links, err := ExternalSymlinks(sourceDir)
	if err != nil {
		return err
	}

	for _, link := range links {
		LogWarn(fmt.Sprintf("Removing symlink pointing outside of the source directory: %q", link))
		if err := os.Remove(filepath.Join(sourceDir, link)); err != nil {
			return fmt.Errorf("Unable to remove symlink %q: %w", link, err)
		}
	}

	return nil
}

// isPathWithin returns whether a path is equal to or under a parent path
func isPathWithin(parent string, path string) bool {
	return path == parent || strings.HasPrefix(path, strings.TrimSuffix(parent, "/")+"/")
}

// removeSymlink removes a path if it is a symlink
func removeSymlink(path string) error {
	if !IsSymlink(path) {
		return nil
	}

	return os.Remove(path)
}

// resolveSymlinks resolves all symlinks in an absolute path, keeping components that do not exist
func resolveSymlinks(path string) (string, error) {
	resolved := "/"
	followed := 0
	pending := strings.Split(path, "/")
	for len(pending) > 0 {
		component := pending[0]
		pending = pending[1:]

		if component == "" || component == "." {
			continue
		}

		if component == ".." {
			resolved = filepath.Dir(resolved)
			continue
		}

		next := filepath.Join(resolved, component)
		if !IsSymlink(next) {
			resolved = next
			continue
		}

		followed++
		if followed > maxSourcePathLinks {
			return "", fmt.Errorf("Too many symlinks in path: %s", path)
		}

		target, err := os.Readlink(next)
		if err != nil {
			return "", fmt.Errorf("Unable to read symlink: %w", err)
		}

		if filepath.IsAbs(target) {
			resolved = "/"
		}
		pending = append(strings.Split(target, "/"), pending...)
	}

	return resolved, nil
}
