package common

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"
)

type archiveEntry struct {
	name     string
	typeflag byte
	mode     int64
	body     string
	linkname string
}

func buildArchive(t *testing.T, entries []archiveEntry) *bytes.Buffer {
	t.Helper()
	buffer := &bytes.Buffer{}
	writer := tar.NewWriter(buffer)
	for _, entry := range entries {
		header := &tar.Header{
			Name:     entry.name,
			Typeflag: entry.typeflag,
			Mode:     entry.mode,
			Size:     int64(len(entry.body)),
			Linkname: entry.linkname,
		}
		Expect(writer.WriteHeader(header)).To(Succeed())
		if entry.body != "" {
			_, err := writer.Write([]byte(entry.body))
			Expect(err).NotTo(HaveOccurred())
		}
	}
	Expect(writer.Close()).To(Succeed())
	return buffer
}

func TestExtractTreeArchiveCopiesReadOnlyFolders(t *testing.T) {
	RegisterTestingT(t)
	destination := filepath.Join(t.TempDir(), "destination")

	archive := buildArchive(t, []archiveEntry{
		{name: "folder/", typeflag: tar.TypeDir, mode: 0555},
		{name: "folder/file.conf", typeflag: tar.TypeReg, mode: 0444, body: "file"},
		{name: "folder/nested/", typeflag: tar.TypeDir, mode: 0555},
		{name: "folder/nested/nested.conf", typeflag: tar.TypeReg, mode: 0444, body: "nested"},
		{name: "folder/inside.conf", typeflag: tar.TypeSymlink, mode: 0777, linkname: "nested/nested.conf"},
		{name: "folder/outside.conf", typeflag: tar.TypeSymlink, mode: 0777, linkname: "/etc/passwd"},
		{name: "folder/hardlink.conf", typeflag: tar.TypeLink, linkname: "folder/file.conf"},
	})
	Expect(extractTreeArchive(archive, destination)).To(Succeed())

	contents, err := os.ReadFile(filepath.Join(destination, "nested", "nested.conf"))
	Expect(err).NotTo(HaveOccurred())
	Expect(string(contents)).To(Equal("nested"))

	contents, err = os.ReadFile(filepath.Join(destination, "hardlink.conf"))
	Expect(err).NotTo(HaveOccurred())
	Expect(string(contents)).To(Equal("file"))

	link, err := os.Readlink(filepath.Join(destination, "outside.conf"))
	Expect(err).NotTo(HaveOccurred())
	Expect(link).To(Equal("/etc/passwd"))

	info, err := os.Stat(filepath.Join(destination, "nested"))
	Expect(err).NotTo(HaveOccurred())
	Expect(info.Mode().Perm()).To(Equal(os.FileMode(0755)))

	info, err = os.Stat(filepath.Join(destination, "file.conf"))
	Expect(err).NotTo(HaveOccurred())
	Expect(info.Mode().Perm()).To(Equal(os.FileMode(0644)))

	Expect(os.RemoveAll(destination)).To(Succeed())
}

func TestExtractTreeArchiveRejectsTopLevelSymlinks(t *testing.T) {
	RegisterTestingT(t)
	destination := filepath.Join(t.TempDir(), "destination")

	archive := buildArchive(t, []archiveEntry{
		{name: "folder", typeflag: tar.TypeSymlink, mode: 0777, linkname: "/etc"},
	})
	Expect(extractTreeArchive(archive, destination)).To(MatchError(errTopLevelSymlink))

	_, err := os.Lstat(destination)
	Expect(os.IsNotExist(err)).To(BeTrue())
}

func TestSymlinkSourceErrorExitCode(t *testing.T) {
	RegisterTestingT(t)
	var err error = &SymlinkSourceError{Path: "config/kustomize"}

	Expect(err).To(MatchError("Invalid path specified, must not be a symlink: config/kustomize"))
	Expect(err.(ErrWithExitCode).ExitCode()).To(Equal(21))
}

func TestExtractTreeArchiveCopiesTopLevelFiles(t *testing.T) {
	RegisterTestingT(t)
	destination := filepath.Join(t.TempDir(), "destination")

	archive := buildArchive(t, []archiveEntry{
		{name: "file.conf", typeflag: tar.TypeReg, mode: 0444, body: "file"},
	})
	Expect(extractTreeArchive(archive, destination)).To(Succeed())

	contents, err := os.ReadFile(destination)
	Expect(err).NotTo(HaveOccurred())
	Expect(string(contents)).To(Equal("file"))
}

func TestExtractTreeArchiveStaysInDestination(t *testing.T) {
	RegisterTestingT(t)
	tmpDir := t.TempDir()

	for _, entries := range [][]archiveEntry{
		{
			{name: "folder/", typeflag: tar.TypeDir, mode: 0755},
			{name: "folder/../escape.conf", typeflag: tar.TypeReg, mode: 0644, body: "escape"},
		},
		{
			{name: "folder/", typeflag: tar.TypeDir, mode: 0755},
			{name: "other/escape.conf", typeflag: tar.TypeReg, mode: 0644, body: "escape"},
		},
		{
			{name: "folder/", typeflag: tar.TypeDir, mode: 0755},
			{name: "folder/link", typeflag: tar.TypeSymlink, mode: 0777, linkname: tmpDir},
			{name: "folder/link/escape.conf", typeflag: tar.TypeReg, mode: 0644, body: "escape"},
		},
		{
			{name: "folder/", typeflag: tar.TypeDir, mode: 0755},
			{name: "folder/hardlink.conf", typeflag: tar.TypeLink, linkname: "/etc/passwd"},
		},
		{
			{name: "../folder/", typeflag: tar.TypeDir, mode: 0755},
		},
	} {
		destination, err := os.MkdirTemp(tmpDir, "destination.")
		Expect(err).NotTo(HaveOccurred())
		Expect(os.Remove(destination)).To(Succeed())

		Expect(extractTreeArchive(buildArchive(t, entries), destination)).NotTo(Succeed(), entries[len(entries)-1].name)
	}

	_, err := os.Stat(filepath.Join(tmpDir, "escape.conf"))
	Expect(os.IsNotExist(err)).To(BeTrue())
}

func TestExtractTreeArchiveRejectsEmptyArchives(t *testing.T) {
	RegisterTestingT(t)
	destination := filepath.Join(t.TempDir(), "destination")

	Expect(extractTreeArchive(buildArchive(t, nil), destination)).To(MatchError("archive is empty"))
}
