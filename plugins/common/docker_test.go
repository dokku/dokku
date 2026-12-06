package common

import (
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"
)

func TestCommonCopyDirFiles(t *testing.T) {
	RegisterTestingT(t)

	// dos2unix is a dokku dependency but may be missing where the tests run
	binDir := t.TempDir()
	Expect(os.WriteFile(filepath.Join(binDir, "dos2unix"), []byte("#!/bin/sh\ncp \"$3\" \"$4\"\n"), 0755)).To(Succeed())
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	sourceDir := t.TempDir()
	Expect(os.WriteFile(filepath.Join(sourceDir, "custom.conf"), []byte("gzip on;"), 0644)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(sourceDir, "other.conf"), []byte("gzip off;"), 0644)).To(Succeed())
	Expect(os.Mkdir(filepath.Join(sourceDir, "nested"), 0755)).To(Succeed())

	destination := filepath.Join(t.TempDir(), "http-includes")
	Expect(copyDirFiles(sourceDir, destination)).To(Succeed())

	content, err := os.ReadFile(filepath.Join(destination, "custom.conf"))
	Expect(err).NotTo(HaveOccurred())
	Expect(string(content)).To(Equal("gzip on;\n"))

	content, err = os.ReadFile(filepath.Join(destination, "other.conf"))
	Expect(err).NotTo(HaveOccurred())
	Expect(string(content)).To(Equal("gzip off;\n"))

	Expect(filepath.Join(destination, "nested")).NotTo(BeADirectory())
}
