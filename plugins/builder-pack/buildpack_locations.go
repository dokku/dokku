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
	"slices"
	"strings"
	"syscall"
	"unicode"

	"github.com/BurntSushi/toml"
	"github.com/dokku/dokku/plugins/common"
)

// buildpackListOptions are the pack options whose values are comma-separated lists of buildpacks or extensions
var buildpackListOptions = []string{"--buildpack", "--extension"}

// buildpackValueOptions are the pack options whose values are a single buildpack
var buildpackValueOptions = []string{"--pre-buildpack", "--post-buildpack"}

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

// projectSchema holds the schema version of a project.toml file
type projectSchema struct {
	Project struct {
		SchemaVersion string `toml:"schema-version"`
	} `toml:"_"`
}

// projectDescriptorV01 holds the buildpack lists of a schema 0.1 project.toml file
type projectDescriptorV01 struct {
	Build struct {
		Buildpacks []projectBuildpack `toml:"buildpacks"`
		Pre        projectGroup
		Post       projectGroup
	} `toml:"build"`
}

// projectDescriptorV02 holds the buildpack lists of a schema 0.2 or 0.3 project.toml file
type projectDescriptorV02 struct {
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

	contents, err := os.ReadFile(projectPath)
	if err != nil {
		return locations, fmt.Errorf("Unable to read project.toml: %w", err)
	}

	if err := validateKeyCase(string(contents)); err != nil {
		return locations, fmt.Errorf("Unable to read project.toml: %w", err)
	}

	schema := projectSchema{}
	if _, err := toml.Decode(string(contents), &schema); err != nil {
		return locations, fmt.Errorf("Unable to read project.toml: %w", err)
	}
	usesV01 := schema.Project.SchemaVersion == "" || schema.Project.SchemaVersion == "0.1"

	descriptorV01 := projectDescriptorV01{}
	if _, err := toml.Decode(string(contents), &descriptorV01); err != nil {
		if usesV01 {
			return locations, fmt.Errorf("Unable to read project.toml: %w", err)
		}
		descriptorV01 = projectDescriptorV01{}
	}

	descriptorV02 := projectDescriptorV02{}
	if _, err := toml.Decode(string(contents), &descriptorV02); err != nil {
		if !usesV01 {
			return locations, fmt.Errorf("Unable to read project.toml: %w", err)
		}
		descriptorV02 = projectDescriptorV02{}
	}

	lists := []struct {
		name       string
		buildpacks []projectBuildpack
	}{
		{"build.buildpacks", descriptorV01.Build.Buildpacks},
		{"build.pre.group", descriptorV01.Build.Pre.Buildpacks},
		{"build.post.group", descriptorV01.Build.Post.Buildpacks},
		{"io.buildpacks.group", descriptorV02.IO.Buildpacks.Group},
		{"io.buildpacks.pre.group", descriptorV02.IO.Buildpacks.Pre.Buildpacks},
		{"io.buildpacks.post.group", descriptorV02.IO.Buildpacks.Post.Buildpacks},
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
		if !found {
			continue
		}

		values := []string{}
		switch {
		case slices.Contains(buildpackListOptions, name):
			list, err := readBuildpackList(value)
			if err != nil {
				return locations, fmt.Errorf("Invalid buildpack list specified in a %s value: %w", name, err)
			}
			values = list
		case slices.Contains(buildpackValueOptions, name):
			values = []string{value}
		default:
			continue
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

// readBuildpackList splits a comma-separated list with the same CSV rules as pack
func readBuildpackList(value string) ([]string, error) {
	if value == "" {
		return []string{}, nil
	}

	return csv.NewReader(strings.NewReader(value)).Read()
}

// isBuilderLocator reports whether pack uses a value from the builder without fetching it
func isBuilderLocator(value string) bool {
	return value == "" || value == "from=builder" ||
		strings.HasPrefix(value, "urn:cnb:builder:") ||
		strings.HasPrefix(value, "from=builder:")
}

// isUnreadLocator reports whether pack resolves a value without reading a local file for it
func isUnreadLocator(value string) bool {
	return isBuilderLocator(value) || strings.HasPrefix(value, "urn:cnb:registry:")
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

	path := filepath.Join(baseDir, value)
	if strings.Contains(path, "%") {
		return errors.New("paths may not contain a percent sign")
	}

	if _, err := common.ResolveSourcePath(sourceDir, path); err != nil {
		return errors.New("paths must be within the app source")
	}

	return nil
}

// validatePackageConfig returns an error if the package.toml that pack would read for a
// buildpack lists a dependency outside of the source
func validatePackageConfig(sourceDir string, location buildpackLocation) error {
	if isBuilderLocator(location.Value) || filepath.IsAbs(location.Value) {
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

	contents, err := os.ReadFile(packagePath)
	if err != nil {
		return fmt.Errorf("Unable to read %s: %w", packageLocation, err)
	}

	if err := validateKeyCase(string(contents)); err != nil {
		return fmt.Errorf("Unable to read %s: %w", packageLocation, err)
	}

	config := packageConfig{}
	if _, err := toml.Decode(string(contents), &config); err != nil {
		return fmt.Errorf("Unable to read %s: %w", packageLocation, err)
	}

	baseDir := filepath.Join(location.Value, config.Buildpack.URI)
	for i, dependency := range config.Dependencies {
		value := dependency.URI
		if value == "" {
			value = "."
		}

		if err := validateBuildpackValue(sourceDir, baseDir, value); err != nil {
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

// validateKeyCase returns an error if a table of a toml document has two keys that only differ
// in letter case, as the decoder may then use either of them
func validateKeyCase(contents string) error {
	document := map[string]any{}
	if _, err := toml.Decode(contents, &document); err != nil {
		return err
	}

	return validateTableKeyCase(document)
}

// validateTableKeyCase checks the keys of a decoded toml value and of every table within it
func validateTableKeyCase(value any) error {
	switch typed := value.(type) {
	case map[string]any:
		seen := map[string]bool{}
		for key, child := range typed {
			folded := foldKey(key)
			if seen[folded] {
				return errors.New("keys in a table may not differ only in letter case")
			}
			seen[folded] = true

			// metadata tables are free-form and pack never reads them, so their keys may differ in case
			if strings.EqualFold(key, "metadata") {
				continue
			}

			if err := validateTableKeyCase(child); err != nil {
				return err
			}
		}
	case []map[string]any:
		for _, child := range typed {
			if err := validateTableKeyCase(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range typed {
			if err := validateTableKeyCase(child); err != nil {
				return err
			}
		}
	}

	return nil
}

// foldKey maps each rune of a key to the smallest rune that strings.EqualFold treats as equal to it
func foldKey(key string) string {
	var folded strings.Builder
	for _, r := range key {
		smallest := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < smallest {
				smallest = next
			}
		}
		folded.WriteRune(smallest)
	}
	return folded.String()
}
