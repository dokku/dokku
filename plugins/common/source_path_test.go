package common

import (
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"
)

func setupSourceDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	Expect(err).NotTo(HaveOccurred())

	source := filepath.Join(root, "source")
	Expect(os.MkdirAll(filepath.Join(source, "sub", "dir"), 0755)).To(Succeed())
	Expect(os.MkdirAll(filepath.Join(root, "source-sibling"), 0755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(source, "file"), []byte("inside"), 0644)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(root, "outside"), []byte("outside"), 0644)).To(Succeed())
	return source
}

func TestValidateSourcePath(t *testing.T) {
	RegisterTestingT(t)

	for _, value := range []string{"", ".", "Procfile", ".dokku/Procfile", "./Procfile", "app2/", "a..b"} {
		Expect(ValidateSourcePath(ValidateSourcePathInput{Property: "some-path", Value: value})).To(Succeed(), value)
	}

	for _, value := range []string{"/", "/Procfile", "..", "../Procfile", "sub/../../Procfile"} {
		err := ValidateSourcePath(ValidateSourcePathInput{Property: "some-path", Value: value})
		Expect(err).To(MatchError("Invalid value for some-path: must be a relative path within the app"), value)
	}

	Expect(ValidateSourcePath(ValidateSourcePathInput{BaseDir: "app2", Property: "some-path", Value: "../app.json"})).To(Succeed())
	Expect(ValidateSourcePath(ValidateSourcePathInput{BaseDir: "app2", Property: "some-path", Value: "../../app.json"})).NotTo(Succeed())
	Expect(ValidateSourcePath(ValidateSourcePathInput{BaseDir: "app2", Property: "some-path", Value: "/app.json"})).NotTo(Succeed())
}

func TestResolveSourcePath(t *testing.T) {
	RegisterTestingT(t)
	source := setupSourceDir(t)
	Expect(os.Symlink("../file", filepath.Join(source, "sub", "inside-link"))).To(Succeed())
	Expect(os.Symlink("sub", filepath.Join(source, "dir-link"))).To(Succeed())
	Expect(os.Symlink("../outside", filepath.Join(source, "outside-link"))).To(Succeed())
	Expect(os.Symlink("outside-link", filepath.Join(source, "chained-link"))).To(Succeed())

	for path, expected := range map[string]string{
		"file":                 "file",
		"./sub/../file":        "file",
		"sub/inside-link":      "file",
		"dir-link/inside-link": "file",
		"missing/file":         "missing/file",
	} {
		resolved, err := ResolveSourcePath(source, path)
		Expect(err).NotTo(HaveOccurred(), path)
		Expect(resolved).To(Equal(filepath.Join(source, expected)), path)
	}

	Expect(os.Symlink("file\n", filepath.Join(source, "newline-link"))).To(Succeed())
	for _, path := range []string{"newline-link", "../outside", "../source-sibling", "/etc/hostname", "outside-link", "chained-link", "missing/../../outside"} {
		_, err := ResolveSourcePath(source, path)
		Expect(err).To(HaveOccurred(), path)
	}
}

func TestExternalSymlinks(t *testing.T) {
	RegisterTestingT(t)
	source := setupSourceDir(t)
	for link, target := range map[string]string{
		"inside":          "file",
		"inside-missing":  "missing/file",
		"sub/dir/inside":  "../../file",
		"sub/inside-root": "..",
	} {
		Expect(os.Symlink(target, filepath.Join(source, link))).To(Succeed())
	}

	links, err := ExternalSymlinks(source)
	Expect(err).NotTo(HaveOccurred())
	Expect(links).To(BeEmpty())

	external := map[string]string{
		"absolute":         "/etc/hostname",
		"missing-absolute": "/nonexistent/file",
		"missing-parent":   "missing/../../outside",
		"relative":         "../outside",
		"sibling":          "../source-sibling",
		"new\nline":        "../outside",
		"loop":             "loop",
		"chained":          "relative",
	}
	names := []string{}
	for link, target := range external {
		names = append(names, link)
		Expect(os.Symlink(target, filepath.Join(source, link))).To(Succeed())
	}

	links, err = ExternalSymlinks(source)
	Expect(err).NotTo(HaveOccurred())
	Expect(links).To(ConsistOf(names))

	Expect(RemoveExternalSymlinks(source)).To(Succeed())
	links, err = ExternalSymlinks(source)
	Expect(err).NotTo(HaveOccurred())
	Expect(links).To(BeEmpty())
	Expect(IsSymlink(filepath.Join(source, "inside"))).To(BeTrue())

	_, err = ExternalSymlinks(filepath.Join(source, "nonexistent"))
	Expect(err).To(HaveOccurred())
}
