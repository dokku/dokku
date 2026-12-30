package buildpacks

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	appjson "github.com/dokku/dokku/plugins/app-json"
	"github.com/dokku/dokku/plugins/common"
)

// getBuildpacks returns the buildpacks for a given app
// the order of application is:
// 1. .buildpacks: if it exists, use it
// 2. app.json: if it exists and has buildpacks, use them
// 3. buildpack properties: if they exist, use them
// 4. buildpack detection
func getBuildpacks(appName string) ([]string, error) {
	buildpacks, err := common.PropertyListGet("buildpacks", appName, "buildpacks")
	if err != nil {
		return buildpacks, err
	}

	if len(buildpacks) > 0 {
		return buildpacks, nil
	}

	results, _ := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "git-get-property",
		Args:    []string{appName, "source-image"},
	})
	if results.StdoutContents() != "" {
		return buildpacks, nil
	}

	appJSON, err := appjson.GetAppJSON(appName)
	if err != nil {
		return buildpacks, err
	}

	if len(appJSON.Buildpacks) == 0 {
		return buildpacks, nil
	}

	for _, b := range appJSON.Buildpacks {
		buildpacks = append(buildpacks, b.URL)
	}

	return buildpacks, nil
}

// rewriteBuildpacksFile replaces the names in the .buildpacks file of a source
// directory with git urls. The file is left as is for the pack builder.
func rewriteBuildpacksFile(appName string, sourceWorkDir string) error {
	buildpacksPath, err := common.ResolveSourcePath(sourceWorkDir, ".buildpacks")
	if err != nil {
		return err
	}

	if !common.FileExists(buildpacksPath) {
		return nil
	}

	if detectBuilder(appName, sourceWorkDir) == "pack" {
		return nil
	}

	buildpacks, err := common.FileToSlice(buildpacksPath)
	if err != nil {
		return err
	}

	for i, buildpack := range buildpacks {
		if buildpack == "" {
			continue
		}

		if strings.HasPrefix(buildpack, "#") {
			continue
		}

		buildpack, err = validBuildpackURL(buildpack)
		if err != nil {
			return fmt.Errorf("Unable to parse .buildpacks file, line %d: %s", i, err)
		}

		buildpacks[i] = buildpack
	}

	return writeBuildpacksFile(sourceWorkDir, buildpacks)
}

// writeBuildpacksFile replaces the .buildpacks file in a source directory with a new file
func writeBuildpacksFile(sourceWorkDir string, buildpacks []string) error {
	buildpacksPath := filepath.Join(sourceWorkDir, ".buildpacks")
	if err := os.Remove(buildpacksPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("Error replacing .buildpacks file: %w", err)
	}

	file, err := os.OpenFile(buildpacksPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("Error writing .buildpacks file: %w", err)
	}

	if _, err := file.WriteString(strings.Join(buildpacks, "\n") + "\n"); err != nil {
		file.Close()
		return fmt.Errorf("Error writing .buildpacks file: %w", err)
	}

	if err := file.Close(); err != nil {
		return fmt.Errorf("Error writing .buildpacks file: %w", err)
	}

	return nil
}

func validBuildpackURL(buildpack string) (string, error) {
	if buildpack == "" {
		return buildpack, errors.New("Must specify a buildpack url or reference")
	}

	reHerokuValue := regexp.MustCompile(`\A([\w-]+\/[\w-]+)\z`)
	if found := reHerokuValue.Find([]byte(buildpack)); found != nil {
		parts := strings.SplitN(buildpack, "/", 2)
		if parts[0] == "heroku-community" {
			parts[0] = "heroku"
		}
		return fmt.Sprintf("https://github.com/%s/heroku-buildpack-%s.git", parts[0], parts[1]), nil
	}

	reString := regexp.MustCompile(`\A(http|https|git)(:\/\/|@)[\w.~?#@+,=%-]+[\/:][\w.~?#@+,=%-]+\/[\w.~?#@+,=%:\/-]+\z`)
	if found := reString.Find([]byte(buildpack)); found != nil {
		return buildpack, nil
	}

	return buildpack, fmt.Errorf("Invalid buildpack specified: %v", buildpack)
}

// packBuildpackRegexps match the buildpack forms that only pack accepts: a name
// with a version, an image, a buildpack of the builder or of the registry, the
// order of the builder, and the url of an archive at the root of a host
var packBuildpackRegexps = []*regexp.Regexp{
	regexp.MustCompile(`\A[A-Za-z0-9][\w.-]*\/[A-Za-z0-9][\w.-]*@[0-9][\w.+-]*\z`),
	regexp.MustCompile(`\Adocker:\/\/[A-Za-z0-9][\w.:@-]*(\/[A-Za-z0-9][\w.:@-]*)*\z`),
	regexp.MustCompile(`\Aurn:cnb:(builder|registry):[A-Za-z0-9][\w.-]*(\/[A-Za-z0-9][\w.-]*)*(@[0-9][\w.+-]*)?\z`),
	regexp.MustCompile(`\Afrom=builder\z`),
	regexp.MustCompile(`\Ahttps?:\/\/[A-Za-z0-9][\w.-]*\/[\w%~][\w.~?#@+=%-]*\z`),
}

// gitURLRegexp matches the http urls that builder-pack refuses as a git
// repository, which pack does not clone
var gitURLRegexp = regexp.MustCompile(`(?i)\Ahttps?:\/\/.*\.git([?#].*)?\z`)

// validateBuildpack checks a buildpack that is stored as given. It accepts what
// any builder can use, as the builder of an app is only known when it is built.
func validateBuildpack(buildpack string) error {
	for _, re := range packBuildpackRegexps {
		if re.MatchString(buildpack) && !gitURLRegexp.MatchString(buildpack) {
			return nil
		}
	}

	_, err := validBuildpackURL(buildpack)
	return err
}

// buildpacksForBuilder returns the buildpacks in the form a builder reads. The
// pack builder uses buildpack names, while the other builders use git urls.
func buildpacksForBuilder(builder string, buildpacks []string) ([]string, error) {
	if builder == "pack" {
		return buildpacks, nil
	}

	urls := make([]string, 0, len(buildpacks))
	for _, buildpack := range buildpacks {
		url, err := validBuildpackURL(buildpack)
		if err != nil {
			return nil, err
		}
		urls = append(urls, url)
	}
	return urls, nil
}

// sameBuildpack reports whether two buildpacks are the same one, so that a name
// matches the git url it stands for
func sameBuildpack(first string, second string) bool {
	return comparableBuildpack(first) == comparableBuildpack(second)
}

// comparableBuildpack returns the git url of a buildpack, or the buildpack
// itself when it has none
func comparableBuildpack(buildpack string) string {
	url, err := validBuildpackURL(buildpack)
	if err != nil {
		return buildpack
	}
	return url
}

// detectBuilder returns the builder a deploy of the source directory uses, which
// is empty when none is detected
func detectBuilder(appName string, sourceWorkDir string) string {
	results, _ := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "builder-detect",
		Args:    []string{appName, sourceWorkDir},
	})
	builder, _, _ := strings.Cut(results.Stdout, "\n")
	return builder
}

// checkoutBareGitRepo checks out a branch of a bare git repository into a
// temporary directory, which the caller must remove
func checkoutBareGitRepo(sourceWorkDir string, branch string) (string, error) {
	if strings.HasPrefix(branch, "-") {
		return "", fmt.Errorf("Invalid branch specified: %s", branch)
	}

	tmpdir, err := os.MkdirTemp("", "bare-git-checkout")
	if err != nil {
		return "", fmt.Errorf("Unable to create temporary directory: %s", err.Error())
	}

	args := []string{
		"--git-dir=" + sourceWorkDir,
		"--work-tree=" + tmpdir,
		"checkout", "-f",
	}

	if branch != "" {
		args = append(args, branch)
	}

	result, err := common.CallExecCommand(common.ExecCommandInput{
		Command: "git",
		Args:    args,
	})

	if err != nil {
		os.RemoveAll(tmpdir)
		return "", fmt.Errorf("Unable to checkout bare git repository: %s", result.StderrContents())
	}

	return tmpdir, nil
}
