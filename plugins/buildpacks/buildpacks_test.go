package buildpacks

import (
	"os"
	"os/user"
	"path/filepath"
	"testing"

	"github.com/dokku/dokku/plugins/common"
	. "github.com/onsi/gomega"
)

func setupTestEnvironment(t *testing.T) string {
	t.Helper()
	tmpDir, err := os.MkdirTemp("", "buildpacks-test")
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("DOKKU_LIB_ROOT", tmpDir)
	t.Setenv("PLUGIN_PATH", "/var/lib/dokku/plugins")
	t.Setenv("PLUGIN_ENABLED_PATH", "/var/lib/dokku/plugins/enabled")

	current, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	group, err := user.LookupGroupId(current.Gid)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DOKKU_SYSTEM_USER", current.Username)
	t.Setenv("DOKKU_SYSTEM_GROUP", group.Name)

	return tmpDir
}

func teardownTestEnvironment(tmpDir string) {
	os.RemoveAll(tmpDir)
}

func TestValidBuildpackURL(t *testing.T) {
	RegisterTestingT(t)

	url, err := validBuildpackURL("")
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("Must specify a buildpack"))

	url, err = validBuildpackURL("heroku/nodejs")
	Expect(err).NotTo(HaveOccurred())
	Expect(url).To(Equal("https://github.com/heroku/heroku-buildpack-nodejs.git"))

	url, err = validBuildpackURL("heroku/python")
	Expect(err).NotTo(HaveOccurred())
	Expect(url).To(Equal("https://github.com/heroku/heroku-buildpack-python.git"))

	url, err = validBuildpackURL("heroku-community/apt")
	Expect(err).NotTo(HaveOccurred())
	Expect(url).To(Equal("https://github.com/heroku/heroku-buildpack-apt.git"))

	url, err = validBuildpackURL("https://github.com/heroku/heroku-buildpack-nodejs.git")
	Expect(err).NotTo(HaveOccurred())
	Expect(url).To(Equal("https://github.com/heroku/heroku-buildpack-nodejs.git"))

	url, err = validBuildpackURL("https://github.com/heroku/heroku-buildpack-nodejs")
	Expect(err).NotTo(HaveOccurred())
	Expect(url).To(Equal("https://github.com/heroku/heroku-buildpack-nodejs"))

	url, err = validBuildpackURL("git://github.com/heroku/heroku-buildpack-nodejs.git")
	Expect(err).NotTo(HaveOccurred())
	Expect(url).To(Equal("git://github.com/heroku/heroku-buildpack-nodejs.git"))

	_, err = validBuildpackURL("nodejs")
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("Invalid buildpack specified"))

	_, err = validBuildpackURL("/nodejs")
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("Invalid buildpack specified"))
}

func TestValidBuildpackURLCharacters(t *testing.T) {
	RegisterTestingT(t)

	for _, value := range []string{
		"git@github.com:heroku/heroku-buildpack-nodejs.git",
		"https://github.com/heroku/heroku-buildpack-nodejs.git#v1.2.3",
		"https://user:token@github.com/heroku/heroku-buildpack-nodejs.git",
		"https://example.com/buildpacks/nodejs.tgz?version=1",
	} {
		url, err := validBuildpackURL(value)
		Expect(err).NotTo(HaveOccurred(), value)
		Expect(url).To(Equal(value))
	}

	for _, value := range []string{
		"https://github.com/heroku/nodejs other",
		"https://github.com/heroku/nodejs;other",
		"https://github.com/heroku/nodejs&other",
		"https://github.com/heroku/nodejs|other",
		"https://github.com/heroku/$nodejs",
		"https://github.com/heroku/`nodejs`",
		"https://github.com/heroku/'nodejs'",
		"https://github.com/heroku/nodejs\nother",
		"heroku/nodejs\nother",
		"other\nheroku/nodejs",
	} {
		_, err := validBuildpackURL(value)
		Expect(err).To(HaveOccurred(), value)
	}
}

func TestWriteBuildpacksFileReplacesSymlink(t *testing.T) {
	RegisterTestingT(t)
	sourceDir := t.TempDir()
	target := filepath.Join(t.TempDir(), "target")
	Expect(os.WriteFile(target, []byte("unchanged"), 0644)).To(Succeed())

	path := filepath.Join(sourceDir, ".buildpacks")
	Expect(os.Symlink(target, path)).To(Succeed())
	Expect(rewriteBuildpacksFile("test-app", sourceDir)).NotTo(Succeed())
	Expect(writeBuildpacksFile(sourceDir, []string{"https://github.com/heroku/heroku-buildpack-nodejs.git"})).To(Succeed())

	info, err := os.Lstat(path)
	Expect(err).NotTo(HaveOccurred())
	Expect(info.Mode().IsRegular()).To(BeTrue())
	Expect(info.Mode().Perm()).To(Equal(os.FileMode(0600)))

	content, err := os.ReadFile(path)
	Expect(err).NotTo(HaveOccurred())
	Expect(string(content)).To(Equal("https://github.com/heroku/heroku-buildpack-nodejs.git\n"))

	content, err = os.ReadFile(target)
	Expect(err).NotTo(HaveOccurred())
	Expect(string(content)).To(Equal("unchanged"))
}

func TestGetBuildpacksEmpty(t *testing.T) {
	RegisterTestingT(t)
	tmpDir := setupTestEnvironment(t)
	defer teardownTestEnvironment(tmpDir)

	buildpacks, err := getBuildpacks("test-app")
	Expect(err).NotTo(HaveOccurred())
	Expect(buildpacks).To(BeEmpty())
}

func TestGetBuildpacksFromProperties(t *testing.T) {
	RegisterTestingT(t)
	tmpDir := setupTestEnvironment(t)
	defer teardownTestEnvironment(tmpDir)

	propDir := filepath.Join(tmpDir, "config", "buildpacks", "test-app")
	Expect(os.MkdirAll(propDir, 0755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(propDir, "buildpacks"), []byte("https://github.com/heroku/heroku-buildpack-nodejs.git\nhttps://github.com/heroku/heroku-buildpack-python.git\n"), 0644)).To(Succeed())

	buildpacks, err := getBuildpacks("test-app")
	Expect(err).NotTo(HaveOccurred())
	Expect(buildpacks).To(HaveLen(2))
	Expect(buildpacks[0]).To(Equal("https://github.com/heroku/heroku-buildpack-nodejs.git"))
	Expect(buildpacks[1]).To(Equal("https://github.com/heroku/heroku-buildpack-python.git"))
}

func TestGetBuildpacksFromAppJSON(t *testing.T) {
	RegisterTestingT(t)
	tmpDir := setupTestEnvironment(t)
	defer teardownTestEnvironment(tmpDir)

	appJSONDir := filepath.Join(tmpDir, "data", "app-json", "test-app")
	Expect(os.MkdirAll(appJSONDir, 0755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(appJSONDir, "app.json"), []byte(`{"buildpacks": [{"url": "https://github.com/heroku/heroku-buildpack-nodejs.git"}]}`), 0644)).To(Succeed())

	buildpacks, err := getBuildpacks("test-app")
	Expect(err).NotTo(HaveOccurred())
	Expect(buildpacks).To(HaveLen(1))
	Expect(buildpacks[0]).To(Equal("https://github.com/heroku/heroku-buildpack-nodejs.git"))
}

func TestGetBuildpacksPropertiesOverrideAppJSON(t *testing.T) {
	RegisterTestingT(t)
	tmpDir := setupTestEnvironment(t)
	defer teardownTestEnvironment(tmpDir)

	propDir := filepath.Join(tmpDir, "config", "buildpacks", "test-app")
	Expect(os.MkdirAll(propDir, 0755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(propDir, "buildpacks"), []byte("https://github.com/heroku/heroku-buildpack-ruby.git\n"), 0644)).To(Succeed())

	appJSONDir := filepath.Join(tmpDir, "data", "app-json", "test-app")
	Expect(os.MkdirAll(appJSONDir, 0755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(appJSONDir, "app.json"), []byte(`{"buildpacks": [{"url": "https://github.com/heroku/heroku-buildpack-nodejs.git"}]}`), 0644)).To(Succeed())

	buildpacks, err := getBuildpacks("test-app")
	Expect(err).NotTo(HaveOccurred())
	Expect(buildpacks).To(HaveLen(1))
	Expect(buildpacks[0]).To(Equal("https://github.com/heroku/heroku-buildpack-ruby.git"))
}

func TestGetBuildpacksAppJSONEmptyArray(t *testing.T) {
	RegisterTestingT(t)
	tmpDir := setupTestEnvironment(t)
	defer teardownTestEnvironment(tmpDir)

	appJSONDir := filepath.Join(tmpDir, "data", "app-json", "test-app")
	Expect(os.MkdirAll(appJSONDir, 0755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(appJSONDir, "app.json"), []byte(`{"buildpacks": []}`), 0644)).To(Succeed())

	buildpacks, err := getBuildpacks("test-app")
	Expect(err).NotTo(HaveOccurred())
	Expect(buildpacks).To(BeEmpty())
}

func TestSetBuildpackListReplacesEntireList(t *testing.T) {
	RegisterTestingT(t)
	tmpDir := setupTestEnvironment(t)
	defer teardownTestEnvironment(tmpDir)

	propDir := filepath.Join(tmpDir, "config", "buildpacks", "test-app")
	Expect(os.MkdirAll(propDir, 0755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(propDir, "buildpacks"), []byte("https://github.com/heroku/heroku-buildpack-nodejs.git\nhttps://github.com/heroku/heroku-buildpack-python.git\nhttps://github.com/heroku/heroku-buildpack-ruby.git\n"), 0644)).To(Succeed())

	err := setBuildpackList("test-app", []string{"heroku/ruby", "heroku/nodejs"}, 0)
	Expect(err).NotTo(HaveOccurred())

	buildpacks, err := getBuildpacks("test-app")
	Expect(err).NotTo(HaveOccurred())
	Expect(buildpacks).To(HaveLen(2))
	Expect(buildpacks[0]).To(Equal("heroku/ruby"))
	Expect(buildpacks[1]).To(Equal("heroku/nodejs"))
}

func TestSetBuildpackListSingleBuildpack(t *testing.T) {
	RegisterTestingT(t)
	tmpDir := setupTestEnvironment(t)
	defer teardownTestEnvironment(tmpDir)

	propDir := filepath.Join(tmpDir, "config", "buildpacks", "test-app")
	Expect(os.MkdirAll(propDir, 0755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(propDir, "buildpacks"), []byte("https://github.com/heroku/heroku-buildpack-nodejs.git\nhttps://github.com/heroku/heroku-buildpack-python.git\n"), 0644)).To(Succeed())

	err := setBuildpackList("test-app", []string{"heroku/ruby"}, 0)
	Expect(err).NotTo(HaveOccurred())

	buildpacks, err := getBuildpacks("test-app")
	Expect(err).NotTo(HaveOccurred())
	Expect(buildpacks).To(HaveLen(1))
	Expect(buildpacks[0]).To(Equal("heroku/ruby"))
}

func TestSetBuildpackListInvalidLeavesListUnchanged(t *testing.T) {
	RegisterTestingT(t)
	tmpDir := setupTestEnvironment(t)
	defer teardownTestEnvironment(tmpDir)

	propDir := filepath.Join(tmpDir, "config", "buildpacks", "test-app")
	Expect(os.MkdirAll(propDir, 0755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(propDir, "buildpacks"), []byte("https://github.com/heroku/heroku-buildpack-nodejs.git\n"), 0644)).To(Succeed())

	err := setBuildpackList("test-app", []string{"heroku/ruby", "nodejs"}, 0)
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("Invalid buildpack specified"))

	buildpacks, err := getBuildpacks("test-app")
	Expect(err).NotTo(HaveOccurred())
	Expect(buildpacks).To(HaveLen(1))
	Expect(buildpacks[0]).To(Equal("https://github.com/heroku/heroku-buildpack-nodejs.git"))
}

func TestSetBuildpackListRejectsIndex(t *testing.T) {
	RegisterTestingT(t)
	tmpDir := setupTestEnvironment(t)
	defer teardownTestEnvironment(tmpDir)

	err := setBuildpackList("test-app", []string{"heroku/ruby"}, 1)
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("--index"))
}

func TestSetBuildpackListRejectsEmpty(t *testing.T) {
	RegisterTestingT(t)
	tmpDir := setupTestEnvironment(t)
	defer teardownTestEnvironment(tmpDir)

	err := setBuildpackList("test-app", []string{}, 0)
	Expect(err).To(HaveOccurred())
	Expect(err.Error()).To(ContainSubstring("buildpacks:clear"))
}

func TestCheckoutBareGitRepoInvalidBranch(t *testing.T) {
	RegisterTestingT(t)

	dir, err := checkoutBareGitRepo(t.TempDir(), "-invalid")
	Expect(err).To(MatchError("Invalid branch specified: -invalid"))
	Expect(dir).To(BeEmpty())
}

func TestBuildpacksForBuilder(t *testing.T) {
	RegisterTestingT(t)

	buildpacks, err := buildpacksForBuilder("pack", []string{"heroku/nodejs"})
	Expect(err).NotTo(HaveOccurred())
	Expect(buildpacks).To(Equal([]string{"heroku/nodejs"}))

	for _, builder := range []string{"herokuish", ""} {
		buildpacks, err := buildpacksForBuilder(builder, []string{"heroku/nodejs"})
		Expect(err).NotTo(HaveOccurred(), builder)
		Expect(buildpacks).To(Equal([]string{"https://github.com/heroku/heroku-buildpack-nodejs.git"}), builder)
	}

	for _, buildpack := range []string{"heroku/nodejs@1.2.3", "https://example.com/buildpack.tgz"} {
		buildpacks, err = buildpacksForBuilder("pack", []string{buildpack})
		Expect(err).NotTo(HaveOccurred(), buildpack)
		Expect(buildpacks).To(Equal([]string{buildpack}))

		_, err = buildpacksForBuilder("herokuish", []string{buildpack})
		Expect(err).To(MatchError(ContainSubstring("Invalid buildpack specified")), buildpack)
	}
}

// setupBuildpackApp creates an app with a stored buildpack list
func setupBuildpackApp(t *testing.T, buildpacks []string) {
	t.Helper()
	tmpDir := setupTestEnvironment(t)
	t.Cleanup(func() { teardownTestEnvironment(tmpDir) })

	dokkuRoot := t.TempDir()
	t.Setenv("DOKKU_ROOT", dokkuRoot)
	Expect(os.MkdirAll(filepath.Join(dokkuRoot, "test-app"), 0755)).To(Succeed())
	Expect(common.PropertyListWrite("buildpacks", "test-app", "buildpacks", buildpacks)).To(Succeed())
}

// storedBuildpacks returns the stored buildpack list of the test app
func storedBuildpacks() []string {
	buildpacks, err := common.PropertyListGet("buildpacks", "test-app", "buildpacks")
	Expect(err).NotTo(HaveOccurred())
	return buildpacks
}

func TestValidateBuildpack(t *testing.T) {
	commands := map[string]func(buildpack string) error{
		"add":         func(buildpack string) error { return CommandAdd("test-app", buildpack, 0) },
		"set":         func(buildpack string) error { return CommandSet("test-app", []string{buildpack}, 0, false) },
		"set replace": func(buildpack string) error { return CommandSet("test-app", []string{buildpack}, 0, true) },
	}

	for name, command := range commands {
		t.Run(name, func(t *testing.T) {
			RegisterTestingT(t)

			for _, buildpack := range []string{
				"heroku/nodejs",
				"heroku/nodejs@1.2.3",
				"docker://a/b:1",
				"urn:cnb:registry:a/b",
				"urn:cnb:builder:a/b@1.2.3",
				"urn:cnb:builder:heroku/nodejs",
				"docker://example/buildpack:1",
				"from=builder",
				"https://example.com/buildpack.tgz",
				"http://example.com/a%2Cb.tgz?v=1",
				"https://github.com/heroku/heroku-buildpack-nodejs.git",
			} {
				setupBuildpackApp(t, nil)
				Expect(command(buildpack)).To(Succeed(), buildpack)
				Expect(storedBuildpacks()).To(Equal([]string{buildpack}))
			}

			for _, buildpack := range []string{
				"nodejs",
				"/nodejs",
				"http://nodejs",
				"https://example.com/",
				"https://example.com/..",
				"https://example.com/a,b.tgz",
				"https://example.com/repo.git",
				"https://example.com/repo.GIT#v1",
				"file:///buildpack.tgz",
				"../x",
				"heroku/nodejs@x",
				"heroku/nodejs\nother",
			} {
				setupBuildpackApp(t, nil)
				Expect(command(buildpack)).To(MatchError(ContainSubstring("Invalid buildpack specified")), buildpack)
				Expect(storedBuildpacks()).To(BeEmpty(), buildpack)
			}
		})
	}
}

func TestCommandRemoveMatchesBothForms(t *testing.T) {
	cases := []struct {
		name   string
		stored string
		remove string
	}{
		{"stored name, url given", "heroku/nodejs", "https://github.com/heroku/heroku-buildpack-nodejs.git"},
		{"stored url, name given", "https://github.com/heroku/heroku-buildpack-nodejs.git", "heroku/nodejs"},
		{"names of the same buildpack", "heroku/apt", "heroku-community/apt"},
		{"name with a version", "heroku/nodejs@1.2.3", "heroku/nodejs@1.2.3"},
		{"url of an archive", "https://example.com/buildpack.tgz", "https://example.com/buildpack.tgz"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			RegisterTestingT(t)
			setupBuildpackApp(t, []string{"heroku/ruby", tc.stored})

			Expect(CommandRemove("test-app", tc.remove, 0)).To(Succeed())
			Expect(storedBuildpacks()).To(Equal([]string{"heroku/ruby"}))
			Expect(CommandRemove("test-app", tc.remove, 0)).To(MatchError("Value not found"))
			Expect(storedBuildpacks()).To(Equal([]string{"heroku/ruby"}))
		})
	}
}
