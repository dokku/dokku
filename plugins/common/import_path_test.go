package common

import (
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"
)

func setupImportPathRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	Expect(err).NotTo(HaveOccurred())

	Expect(os.MkdirAll(filepath.Join(root, "app", "sub"), 0755)).To(Succeed())
	Expect(os.MkdirAll(filepath.Join(root, "app-2"), 0755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(root, "app", "sub", "file"), []byte("inside"), 0644)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(root, "app-2", "file"), []byte("sibling"), 0644)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(root, "outside"), []byte("outside"), 0644)).To(Succeed())
	Expect(os.Symlink(filepath.Join(root, "outside"), filepath.Join(root, "app", "link-out"))).To(Succeed())
	Expect(os.Symlink(filepath.Join(root, "app", "sub", "file"), filepath.Join(root, "app", "link-in"))).To(Succeed())

	t.Setenv("DOKKU_ROOT", root)
	return root
}

func TestResolveImportPathRoot(t *testing.T) {
	RegisterTestingT(t)
	root := setupImportPathRoot(t)
	t.Setenv("SSH_USER", "root")

	for _, path := range []string{filepath.Join(root, "outside"), "/does/not/exist", "relative"} {
		resolved, err := ResolveImportPath("app", path)
		Expect(err).NotTo(HaveOccurred())
		Expect(resolved).To(Equal(path))
	}

	resolved, err := ResolveImportPath("", filepath.Join(root, "outside"))
	Expect(err).NotTo(HaveOccurred())
	Expect(resolved).To(Equal(filepath.Join(root, "outside")))
}

func TestResolveImportPathWithinApp(t *testing.T) {
	RegisterTestingT(t)
	root := setupImportPathRoot(t)
	t.Setenv("SSH_USER", "dokku")

	resolved, err := ResolveImportPath("app", filepath.Join(root, "app", "sub", "file"))
	Expect(err).NotTo(HaveOccurred())
	Expect(resolved).To(Equal(filepath.Join(root, "app", "sub", "file")))

	resolved, err = ResolveImportPath("app", filepath.Join(root, "app", "link-in"))
	Expect(err).NotTo(HaveOccurred())
	Expect(resolved).To(Equal(filepath.Join(root, "app", "sub", "file")))

	resolved, err = ResolveImportPath("app", filepath.Join(root, "app", "sub", "..", "sub", "file"))
	Expect(err).NotTo(HaveOccurred())
	Expect(resolved).To(Equal(filepath.Join(root, "app", "sub", "file")))
}

func TestResolveImportPathRefused(t *testing.T) {
	RegisterTestingT(t)
	root := setupImportPathRoot(t)
	t.Setenv("SSH_USER", "dokku")

	cases := map[string]struct {
		appName string
		path    string
	}{
		"outside":        {"app", filepath.Join(root, "outside")},
		"traversal":      {"app", filepath.Join(root, "app", "..", "outside")},
		"symlink escape": {"app", filepath.Join(root, "app", "link-out")},
		"app root":       {"app", filepath.Join(root, "app")},
		"sibling prefix": {"app", filepath.Join(root, "app-2", "file")},
		"empty app":      {"", filepath.Join(root, "app", "sub", "file")},
		"empty path":     {"app", ""},
		"missing":        {"app", filepath.Join(root, "missing")},
		"missing inside": {"app", filepath.Join(root, "app", "missing")},
		"missing app":    {"other", filepath.Join(root, "other", "file")},
	}

	for name, c := range cases {
		_, err := ResolveImportPath(c.appName, c.path)
		Expect(err).To(MatchError(ErrImportPathNotAllowed), name)
	}
}

func TestIsRootCaller(t *testing.T) {
	RegisterTestingT(t)

	t.Setenv("SSH_USER", "root")
	Expect(IsRootCaller()).To(BeTrue())

	for _, user := range []string{"", "dokku", "Root", "root "} {
		t.Setenv("SSH_USER", user)
		Expect(IsRootCaller()).To(BeFalse(), user)
	}
}
