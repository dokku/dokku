package builderpack

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/BurntSushi/toml"
	"github.com/dokku/dokku/plugins/common"
)

// buildpackOptions are the pack options whose values are lists of buildpacks or extensions
var buildpackOptions = []string{"--buildpack", "--pre-buildpack", "--post-buildpack", "--extension"}

// uriPattern matches the values that pack reads as a uri
var uriPattern = regexp.MustCompile(`^.+:/.*`)

// projectBuildpack is a buildpack entry of a project.toml file
type projectBuildpack struct {
	ID      string `toml:"id"`
	Version string `toml:"version"`
	URI     string `toml:"uri"`
	Script  struct {
		Inline string `toml:"inline"`
	} `toml:"script"`
}

// projectGroup is a list of buildpacks added before or after the builder order
type projectGroup struct {
	Buildpacks []projectBuildpack `toml:"group"`
}

// projectDescriptor holds the buildpack lists of every project.toml schema version
type projectDescriptor struct {
	Build struct {
		Buildpacks []projectBuildpack `toml:"buildpacks"`
		Pre        projectGroup
		Post       projectGroup
	} `toml:"build"`
	IO struct {
		Buildpacks struct {
			Group []projectBuildpack `toml:"group"`
			Pre   projectGroup       `toml:"pre"`
			Post  projectGroup       `toml:"post"`
		} `toml:"buildpacks"`
	} `toml:"io"`
}

// packageConfig holds the buildpack locations of a package.toml file
type packageConfig struct {
	Buildpack struct {
		URI string `toml:"uri"`
	} `toml:"buildpack"`
	Dependencies []struct {
		URI string `toml:"uri"`
	} `toml:"dependencies"`
}

// buildpackLocation is a buildpack value and where it was specified
type buildpackLocation struct {
	Value    string
	Location string
}

// ValidateBuildpackLocations returns an error if a buildpack that pack would read from the
// app source refers to a path outside of it. The pack arguments must be --option=value fields.
func ValidateBuildpackLocations(sourceDir string, packArgs []string) error {
	projectLocations, err := projectBuildpackLocations(sourceDir)
	if err != nil {
		return err
	}

	for _, location := range projectLocations {
		if err := validateBuildpackValue(sourceDir, "", location.Value); err != nil {
			return invalidBuildpackError(location.Location, err)
		}
	}

	argLocations, err := packArgBuildpackLocations(packArgs)
	if err != nil {
		return err
	}

	for _, location := range append(projectLocations, argLocations...) {
		if err := validatePackageConfig(sourceDir, location); err != nil {
			return err
		}
	}

	return nil
}

// projectBuildpackLocations returns the buildpacks of the project.toml file in the source
func projectBuildpackLocations(sourceDir string) ([]buildpackLocation, error) {
	locations := []buildpackLocation{}
	projectPath, exists, err := sourceFile(sourceDir, "project.toml")
	if err != nil {
		return locations, invalidBuildpackError("project.toml", err)
	}
	if !exists {
		return locations, nil
	}

	descriptor := projectDescriptor{}
	if _, err := toml.DecodeFile(projectPath, &descriptor); err != nil {
		return locations, fmt.Errorf("Unable to read project.toml: %w", err)
	}

	lists := []struct {
		name       string
		buildpacks []projectBuildpack
	}{
		{"build.buildpacks", descriptor.Build.Buildpacks},
		{"build.pre.group", descriptor.Build.Pre.Buildpacks},
		{"build.post.group", descriptor.Build.Post.Buildpacks},
		{"io.buildpacks.group", descriptor.IO.Buildpacks.Group},
		{"io.buildpacks.pre.group", descriptor.IO.Buildpacks.Pre.Buildpacks},
		{"io.buildpacks.post.group", descriptor.IO.Buildpacks.Post.Buildpacks},
	}

	for _, list := range lists {
		for i, buildpack := range list.buildpacks {
			value := projectBuildpackLocator(buildpack)
			if value == "" {
				continue
			}

			locations = append(locations, buildpackLocation{
				Value:    value,
				Location: fmt.Sprintf("entry %d of the %s list in project.toml", i+1, list.name),
			})
		}
	}

	return locations, nil
}

// projectBuildpackLocator returns the value pack uses for a project.toml buildpack entry,
// or an empty string when pack does not read a location for it
func projectBuildpackLocator(buildpack projectBuildpack) string {
	switch {
	case buildpack.ID != "" && buildpack.Script.Inline != "" && buildpack.URI == "":
		return ""
	case buildpack.URI != "":
		return buildpack.URI
	case buildpack.ID != "" && buildpack.Version != "":
		return buildpack.ID + "@" + buildpack.Version
	default:
		return buildpack.ID
	}
}

// packArgBuildpackLocations returns the buildpacks and extensions passed as pack arguments
func packArgBuildpackLocations(packArgs []string) ([]buildpackLocation, error) {
	locations := []buildpackLocation{}
	number := 0
	for _, arg := range packArgs {
		name, value, found := strings.Cut(arg, "=")
		if !found || !isBuildpackOption(name) {
			continue
		}

		values, err := readBuildpackList(value)
		if err != nil {
			return locations, fmt.Errorf("Invalid buildpack list specified in a %s value: %w", name, err)
		}

		for _, value := range values {
			number++
			locations = append(locations, buildpackLocation{
				Value:    value,
				Location: fmt.Sprintf("buildpack value %d", number),
			})
		}
	}

	return locations, nil
}

// isBuildpackOption reports whether a pack option takes a list of buildpacks or extensions
func isBuildpackOption(name string) bool {
	for _, option := range buildpackOptions {
		if name == option {
			return true
		}
	}
	return false
}

// readBuildpackList splits a comma-separated list with the same CSV rules as pack
func readBuildpackList(value string) ([]string, error) {
	if value == "" {
		return []string{}, nil
	}

	return csv.NewReader(strings.NewReader(value)).Read()
}

// isUnreadLocator reports whether pack resolves a value without reading a location for it
func isUnreadLocator(value string) bool {
	return value == "" || value == "from=builder" ||
		strings.HasPrefix(value, "urn:cnb:builder:") ||
		strings.HasPrefix(value, "from=builder:") ||
		strings.HasPrefix(value, "urn:cnb:registry:")
}

// validateBuildpackValue returns an error if pack would read a value as a local file outside
// of the source, or as a uri other than an image or an http or https url
func validateBuildpackValue(sourceDir string, baseDir string, value string) error {
	if isUnreadLocator(value) {
		return nil
	}

	if uriPattern.MatchString(value) {
		if strings.HasPrefix(value, "docker:/") {
			return nil
		}

		parsed, err := url.Parse(value)
		if err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
			return nil
		}

		return errors.New("only image, http and https urls are supported")
	}

	if filepath.IsAbs(value) {
		return errors.New("paths must be relative to the app source")
	}

	if _, err := common.ResolveSourcePath(sourceDir, filepath.Join(baseDir, value)); err != nil {
		return errors.New("paths must be within the app source")
	}

	return nil
}

// validatePackageConfig returns an error if the package.toml that pack would read for a
// buildpack lists a dependency outside of the source
func validatePackageConfig(sourceDir string, location buildpackLocation) error {
	if isUnreadLocator(location.Value) || filepath.IsAbs(location.Value) {
		return nil
	}

	packageLocation := fmt.Sprintf("the package.toml of %s", location.Location)
	packagePath, exists, err := sourceFile(sourceDir, filepath.Join(location.Value, "package.toml"))
	if err != nil {
		return invalidBuildpackError(packageLocation, err)
	}
	if !exists {
		return nil
	}

	config := packageConfig{}
	if _, err := toml.DecodeFile(packagePath, &config); err != nil {
		return fmt.Errorf("Unable to read %s: %w", packageLocation, err)
	}

	baseDir := filepath.Join(location.Value, config.Buildpack.URI)
	for i, dependency := range config.Dependencies {
		if dependency.URI == "" {
			continue
		}

		if err := validateBuildpackValue(sourceDir, baseDir, dependency.URI); err != nil {
			return invalidBuildpackError(fmt.Sprintf("dependency %d of %s", i+1, packageLocation), err)
		}
	}

	return nil
}

// sourceFile resolves a path within the source and reports whether a file exists there
func sourceFile(sourceDir string, path string) (string, bool, error) {
	resolved, err := common.ResolveSourcePath(sourceDir, path)
	if err != nil {
		return "", false, errors.New("paths must be within the app source")
	}

	info, err := os.Stat(resolved)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return resolved, false, nil
	}
	if err != nil {
		return resolved, false, fmt.Errorf("unable to read %s: %w", path, err)
	}

	return resolved, !info.IsDir(), nil
}

// invalidBuildpackError returns an error that names where a buildpack is specified, without its value
func invalidBuildpackError(location string, err error) error {
	return fmt.Errorf("Invalid buildpack specified in %s: %s, use a name such as heroku/nodejs, an image, the url of an archive or a path within the app source", location, err.Error())
}
