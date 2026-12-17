package common

import (
	"errors"
	"os"
	"path/filepath"
)

// ErrImportPathNotAllowed is returned when a file path cannot be read on behalf of the caller
var ErrImportPathNotAllowed = errors.New("File paths must be within the app directory, pass the contents on stdin instead")

// IsRootCaller returns whether the current command was invoked by root on the server.
// The dokku binary sets SSH_USER to the invoking user before dropping privileges, and
// to the ssh user for commands run over ssh.
func IsRootCaller() bool {
	return os.Getenv("SSH_USER") == "root"
}

// ResolveImportPath returns the path to read for a file given on the command line.
// Root callers may read any path. Other callers may only read files within the app
// directory, after resolving symlinks, and the resolved path is returned so that the
// file that was checked is the one read. Every refusal returns the same error.
func ResolveImportPath(appName string, path string) (string, error) {
	if IsRootCaller() {
		return path, nil
	}

	if appName == "" || path == "" {
		return "", ErrImportPathNotAllowed
	}

	root, err := filepath.EvalSymlinks(AppRoot(appName))
	if err != nil {
		return "", ErrImportPathNotAllowed
	}

	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", ErrImportPathNotAllowed
	}

	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", ErrImportPathNotAllowed
	}

	if resolved == root || !isPathWithin(root, resolved) {
		return "", ErrImportPathNotAllowed
	}

	return resolved, nil
}
