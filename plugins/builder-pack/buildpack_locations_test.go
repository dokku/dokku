package builderpack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeSourceFile writes a file in a source directory, creating its parent directories
func writeSourceFile(t *testing.T, sourceDir string, path string, contents string) {
	t.Helper()
	fullPath := filepath.Join(sourceDir, path)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		t.Fatalf("unable to create directory: %v", err)
	}
	if err := os.WriteFile(fullPath, []byte(contents), 0o644); err != nil {
		t.Fatalf("unable to write file: %v", err)
	}
}

// newSource returns a source directory and a directory beside it with a buildpack.toml
func newSource(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	sourceDir := filepath.Join(root, "source")
	otherDir := filepath.Join(root, "other")
	writeSourceFile(t, otherDir, "buildpack.toml", "api = \"0.10\"\n")
	if err := os.MkdirAll(sourceDir, 0o755); err != nil {
		t.Fatalf("unable to create source: %v", err)
	}
	return sourceDir, otherDir
}

func TestValidateBuildpackLocationsProjectToml(t *testing.T) {
	tests := []struct {
		name     string
		project  string
		setup    func(t *testing.T, sourceDir string, otherDir string)
		wantErr  string
		location string
	}{
		{name: "absolute uri", project: "[[io.buildpacks.group]]\nuri = \"OTHER\"\n", wantErr: "paths must be relative", location: "entry 1 of the io.buildpacks.group list"},
		{name: "file url", project: "[[io.buildpacks.group]]\nuri = \"file://OTHER\"\n", wantErr: "only image, http and https urls"},
		{name: "upper case file url", project: "[[io.buildpacks.group]]\nuri = \"FILE:/OTHER\"\n", wantErr: "only image, http and https urls"},
		{name: "unsupported scheme", project: "[[io.buildpacks.group]]\nuri = \"ftp://e.com/bp.tgz\"\n", wantErr: "only image, http and https urls"},
		{name: "parent directory", project: "[[io.buildpacks.group]]\nuri = \"../other\"\n", wantErr: "paths must be within the app source"},
		{name: "nested parent directory", project: "[[io.buildpacks.group]]\nuri = \"a/../../other\"\n", wantErr: "paths must be within the app source"},
		{
			name:    "symlink outside",
			project: "[[io.buildpacks.group]]\nuri = \"link\"\n",
			setup: func(t *testing.T, sourceDir string, otherDir string) {
				if err := os.Symlink(otherDir, filepath.Join(sourceDir, "link")); err != nil {
					t.Fatalf("unable to create symlink: %v", err)
				}
			},
			wantErr: "paths must be within the app source",
		},
		{name: "id without uri", project: "[[io.buildpacks.group]]\nid = \"OTHER\"\n", wantErr: "paths must be relative"},
		{name: "pre group", project: "[[io.buildpacks.pre.group]]\nuri = \"OTHER\"\n", wantErr: "paths must be relative", location: "entry 1 of the io.buildpacks.pre.group list"},
		{name: "post group", project: "[[io.buildpacks.group]]\nuri = \"heroku/nodejs\"\n[[io.buildpacks.post.group]]\nuri = \"OTHER\"\n", wantErr: "paths must be relative", location: "entry 1 of the io.buildpacks.post.group list"},
		{name: "schema 0.1", project: "[[build.buildpacks]]\nuri = \"./ok\"\n[[build.buildpacks]]\nuri = \"OTHER\"\n", wantErr: "paths must be relative", location: "entry 2 of the build.buildpacks list"},
		{name: "schema 0.1 pre group", project: "[[build.pre.group]]\nuri = \"OTHER\"\n", wantErr: "paths must be relative", location: "entry 1 of the build.pre.group list"},
		{name: "mixed case keys", project: "[[IO.Buildpacks.Group]]\nURI = \"OTHER\"\n", wantErr: "paths must be relative"},
		{
			name:    "path within the source",
			project: "[_]\nschema-version = \"0.2\"\n[[io.buildpacks.group]]\nuri = \"./cnb/1\"\n[[io.buildpacks.group]]\nuri = \"cnb/1\"\n",
			setup: func(t *testing.T, sourceDir string, otherDir string) {
				writeSourceFile(t, sourceDir, "cnb/1/buildpack.toml", "api = \"0.10\"\n")
			},
		},
		{name: "names, images and urls", project: "[[io.buildpacks.group]]\nuri = \"heroku/nodejs\"\n[[io.buildpacks.group]]\nuri = \"docker://a/b:1\"\n[[io.buildpacks.group]]\nuri = \"https://e.com/bp.tgz\"\n[[io.buildpacks.group]]\nuri = \"HTTP://e.com/bp.tgz\"\n[[io.buildpacks.group]]\nuri = \"urn:cnb:registry:a/b\"\n[[io.buildpacks.group]]\nuri = \"urn:cnb:builder:a/b\"\n[[io.buildpacks.group]]\nuri = \"from=builder\"\n[[io.buildpacks.group]]\nid = \"heroku/python\"\nversion = \"1.2.3\"\n"},
		{name: "inline script", project: "[[io.buildpacks.group]]\nid = \"OTHER\"\n[io.buildpacks.group.script]\napi = \"0.10\"\ninline = \"echo hi\"\n"},
		{name: "empty file", project: ""},
		{name: "invalid toml", project: "[[io.buildpacks.group]\n", wantErr: "Unable to read project.toml"},
		{name: "key in two letter cases", project: "[[io.buildpacks.group]]\nuri = \"heroku/nodejs\"\nURI = \"OTHER\"\n", wantErr: "keys in a table may not differ only in letter case"},
		{name: "table in two letter cases", project: "[[io.buildpacks.group]]\nuri = \"heroku/nodejs\"\n[[io.Buildpacks.group]]\nuri = \"OTHER\"\n", wantErr: "keys in a table may not differ only in letter case"},
		{name: "table in two unicode cases", project: "[[io.buildpacks.group]]\nuri = \"heroku/nodejs\"\n[[io.\"buildpack\u017f\".group]]\nuri = \"OTHER\"\n", wantErr: "keys in a table may not differ only in letter case"},
		{name: "letter case differs between entries", project: "[[io.buildpacks.group]]\nuri = \"heroku/nodejs\"\n[[io.buildpacks.group]]\nURI = \"heroku/python\"\n"},
		{name: "metadata table keys in two letter cases", project: "[_]\nschema-version = \"0.2\"\n[_.metadata]\nFoo = \"a\"\nfoo = \"b\"\n"},
		{name: "top level metadata table keys in two letter cases", project: "[metadata]\nFoo = \"a\"\nfoo = \"b\"\n"},
		{
			name:    "percent encoded path",
			project: "[[io.buildpacks.group]]\nuri = \"..%2Fother\"\n",
			setup: func(t *testing.T, sourceDir string, otherDir string) {
				writeSourceFile(t, sourceDir, "..%2Fother/buildpack.toml", "api = \"0.10\"\n")
			},
			wantErr: "paths may not contain a percent sign",
		},
		{name: "schema 0.2 with a custom build table", project: "[_]\nschema-version = \"0.2\"\n[build]\nbuildpacks = \"x\"\n[[io.buildpacks.group]]\nuri = \"heroku/nodejs\"\n"},
		{name: "schema 0.2 with a custom build table and an outside buildpack", project: "[_]\nschema-version = \"0.2\"\n[build]\nbuildpacks = \"x\"\n[[io.buildpacks.group]]\nuri = \"OTHER\"\n", wantErr: "paths must be relative"},
		{name: "schema 0.1 with a custom io table", project: "[io]\nbuildpacks = \"x\"\n[[build.buildpacks]]\nuri = \"heroku/nodejs\"\n"},
		{name: "schema 0.1 with an invalid build table", project: "[build]\nbuildpacks = \"x\"\n", wantErr: "Unable to read project.toml"},
		{name: "schema 0.2 with an invalid io table", project: "[_]\nschema-version = \"0.2\"\n[io]\nbuildpacks = \"x\"\n", wantErr: "Unable to read project.toml"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sourceDir, otherDir := newSource(t)
			writeSourceFile(t, sourceDir, "project.toml", strings.ReplaceAll(test.project, "OTHER", otherDir))
			if test.setup != nil {
				test.setup(t, sourceDir, otherDir)
			}

			err := ValidateBuildpackLocations(sourceDir, []string{})
			assertValidationError(t, err, test.wantErr, test.location)
			if err != nil && strings.Contains(err.Error(), otherDir) {
				t.Errorf("error includes the buildpack value: %v", err)
			}
		})
	}
}

func TestValidateBuildpackLocationsWithoutProjectToml(t *testing.T) {
	sourceDir, _ := newSource(t)
	if err := ValidateBuildpackLocations(sourceDir, []string{"--buildpack=heroku/nodejs", "--env=A=B"}); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidateBuildpackLocationsPackageToml(t *testing.T) {
	tests := []struct {
		name     string
		project  string
		packArgs []string
		files    map[string]string
		wantErr  string
		location string
	}{
		{
			name:     "absolute dependency",
			project:  "[[io.buildpacks.group]]\nuri = \"bp\"\n",
			files:    map[string]string{"bp/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"OTHER\"\n"},
			wantErr:  "paths must be relative",
			location: "dependency 1 of the package.toml of entry 1 of the io.buildpacks.group list in project.toml",
		},
		{
			name:    "parent directory dependency",
			project: "[[io.buildpacks.group]]\nuri = \"bp\"\n",
			files:   map[string]string{"bp/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nimage = \"a/b\"\n[[dependencies]]\nuri = \"../../other\"\n"},
			wantErr: "paths must be within the app source", location: "dependency 2 of the package.toml",
		},
		{
			name:    "file url dependency",
			project: "[[io.buildpacks.group]]\nuri = \"bp\"\n",
			files:   map[string]string{"bp/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"file://OTHER\"\n"},
			wantErr: "only image, http and https urls",
		},
		{
			name:    "buildpack uri moves the base outside",
			project: "[[io.buildpacks.group]]\nuri = \"bp\"\n",
			files:   map[string]string{"bp/package.toml": "[buildpack]\nuri = \"../..\"\n[[dependencies]]\nuri = \"other\"\n"},
			wantErr: "paths must be within the app source",
		},
		{
			name:    "dependency within the source",
			project: "[[io.buildpacks.group]]\nuri = \"bp\"\n",
			files:   map[string]string{"bp/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"../dep\"\n[[dependencies]]\nuri = \"https://e.com/dep.tgz\"\n[[dependencies]]\nimage = \"a/b\"\n"},
		},
		{
			name:     "url buildpack with a package.toml in the source",
			packArgs: []string{"--buildpack=https://e.com/bp"},
			files:    map[string]string{"https:/e.com/bp/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"OTHER\"\n"},
			wantErr:  "paths must be relative",
			location: "dependency 1 of the package.toml of buildpack value 1",
		},
		{
			name:     "registry buildpack with a package.toml in the source",
			packArgs: []string{"--buildpack=heroku/nodejs"},
			files:    map[string]string{"heroku/nodejs/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"OTHER\"\n"},
			wantErr:  "paths must be relative",
		},
		{
			name:     "registry buildpack argument with a package.toml in the source",
			packArgs: []string{"--buildpack=urn:cnb:registry:a/b"},
			files:    map[string]string{"urn:cnb:registry:a/b/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"OTHER\"\n"},
			wantErr:  "paths must be relative",
		},
		{
			name:     "registry buildpack in project.toml with a package.toml in the source",
			project:  "[[io.buildpacks.group]]\nuri = \"urn:cnb:registry:a/b\"\n",
			files:    map[string]string{"urn:cnb:registry:a/b/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"OTHER\"\n"},
			wantErr:  "paths must be relative",
			location: "dependency 1 of the package.toml of entry 1 of the io.buildpacks.group list in project.toml",
		},
		{
			name:     "image dependency with a base outside",
			packArgs: []string{"--buildpack=bp"},
			files:    map[string]string{"bp/package.toml": "[buildpack]\nuri = \"../../other\"\n[[dependencies]]\nimage = \"a/b\"\n"},
			wantErr:  "paths must be within the app source",
		},
		{
			name:     "empty dependency with a base outside",
			packArgs: []string{"--buildpack=bp"},
			files:    map[string]string{"bp/package.toml": "[buildpack]\nuri = \"../../other\"\n[[dependencies]]\n"},
			wantErr:  "paths must be within the app source",
		},
		{
			name:     "dependency key in two letter cases",
			packArgs: []string{"--buildpack=bp"},
			files:    map[string]string{"bp/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"https://e.com/dep.tgz\"\nURI = \"OTHER\"\n"},
			wantErr:  "keys in a table may not differ only in letter case",
		},
		{
			name:     "metadata table keys in two letter cases",
			packArgs: []string{"--buildpack=bp"},
			files:    map[string]string{"bp/package.toml": "[buildpack]\nuri = \".\"\n[metadata]\nFoo = \"a\"\nfoo = \"b\"\n"},
		},
		{
			name:     "percent encoded dependency",
			packArgs: []string{"--buildpack=bp"},
			files:    map[string]string{"bp/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"..%2F..%2Fother\"\n"},
			wantErr:  "paths may not contain a percent sign",
		},
		{
			name:     "percent encoded dependency base",
			packArgs: []string{"--buildpack=bp"},
			files:    map[string]string{"bp/package.toml": "[buildpack]\nuri = \"..%2F..\"\n[[dependencies]]\nuri = \"other\"\n"},
			wantErr:  "paths may not contain a percent sign",
		},
		{
			name:     "pre buildpack is a single value",
			packArgs: []string{"--pre-buildpack=a,b"},
			files:    map[string]string{"a,b/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"OTHER\"\n"},
			wantErr:  "paths must be relative",
		},
		{
			name:     "post buildpack with a quote",
			packArgs: []string{"--post-buildpack=\"x"},
		},
		{
			name:     "buildpack list",
			packArgs: []string{"--env=A=B", "--buildpack=heroku/nodejs,./bp"},
			files:    map[string]string{"bp/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"OTHER\"\n"},
			wantErr:  "paths must be relative",
			location: "the package.toml of buildpack value 2",
		},
		{
			name:     "pre buildpack",
			packArgs: []string{"--pre-buildpack=bp"},
			files:    map[string]string{"bp/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"OTHER\"\n"},
			wantErr:  "paths must be relative",
		},
		{
			name:     "post buildpack",
			packArgs: []string{"--post-buildpack=bp"},
			files:    map[string]string{"bp/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"OTHER\"\n"},
			wantErr:  "paths must be relative",
		},
		{
			name:     "extension",
			packArgs: []string{"--extension=bp"},
			files:    map[string]string{"bp/package.toml": "[buildpack]\nuri = \".\"\n[[dependencies]]\nuri = \"OTHER\"\n"},
			wantErr:  "paths must be relative",
		},
		{
			name:     "absolute buildpack argument",
			packArgs: []string{"--buildpack=OTHER"},
		},
		{
			name:     "buildpack archive argument",
			packArgs: []string{"--buildpack=bp.tgz"},
			files:    map[string]string{"bp.tgz": "archive"},
		},
		{
			name:     "builder buildpack is not read",
			packArgs: []string{"--buildpack=urn:cnb:builder:heroku/nodejs"},
			files:    map[string]string{"urn:cnb:builder:heroku/nodejs/package.toml": "[[dependencies]]\nuri = \"OTHER\"\n"},
		},
		{
			name:     "invalid package.toml",
			packArgs: []string{"--buildpack=bp"},
			files:    map[string]string{"bp/package.toml": "[[dependencies]\n"},
			wantErr:  "Unable to read the package.toml of buildpack value 1",
		},
		{
			name:     "invalid buildpack list",
			packArgs: []string{"--buildpack=\"a"},
			wantErr:  "Invalid buildpack list specified in a --buildpack value",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			sourceDir, otherDir := newSource(t)
			if test.project != "" {
				writeSourceFile(t, sourceDir, "project.toml", test.project)
			}
			for path, contents := range test.files {
				writeSourceFile(t, sourceDir, path, strings.ReplaceAll(contents, "OTHER", otherDir))
			}

			packArgs := []string{}
			for _, arg := range test.packArgs {
				packArgs = append(packArgs, strings.ReplaceAll(arg, "OTHER", otherDir))
			}

			err := ValidateBuildpackLocations(sourceDir, packArgs)
			assertValidationError(t, err, test.wantErr, test.location)
		})
	}
}

// assertValidationError checks that an error contains a message and location, or that there is no error
func assertValidationError(t *testing.T, err error, wantErr string, location string) {
	t.Helper()
	if wantErr == "" {
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		return
	}

	if err == nil {
		t.Fatalf("expected error containing %q, got nil", wantErr)
	}
	if !strings.Contains(err.Error(), wantErr) {
		t.Errorf("expected error containing %q, got %q", wantErr, err.Error())
	}
	if location != "" && !strings.Contains(err.Error(), location) {
		t.Errorf("expected error naming %q, got %q", location, err.Error())
	}
}
