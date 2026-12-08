package scheduler_k3s

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/fluxcd/pkg/kustomize/filesys"
	"sigs.k8s.io/kustomize/api/konfig"
	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/api/types"
)

// kustomizeBuildMutex serializes kustomize builds while the process environment is adjusted for them
var kustomizeBuildMutex sync.Mutex

// kustomizeRepositoryPrefixes lists the lowercased prefixes kustomize reads as a git repository
var kustomizeRepositoryPrefixes = []string{
	"file://",
	"github.com/",
	"github.com:",
	"http://",
	"https://",
	"ssh://",
}

// kustomizeRepositoryUserPattern matches the user prefix kustomize reads as a git repository, such as git@host:org/repo
var kustomizeRepositoryUserPattern = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9-]*@`)

// nonLocalKustomizeSourceError is returned when a kustomization uses something other than a local file
type nonLocalKustomizeSourceError struct {
	// Kustomization is the kustomization file that lists the source
	Kustomization string

	// Source is the entry that is not a local path
	Source string
}

// Error returns the error message
func (e *nonLocalKustomizeSourceError) Error() string {
	if e.Kustomization == "" {
		return fmt.Sprintf("%s is not a local path, only files within the app's kustomize folder may be used", e.Source)
	}
	return fmt.Sprintf("kustomization %s: %s is not a local path, only files within the app's kustomize folder may be used", e.Kustomization, e.Source)
}

// localOnlyTransport is an http.RoundTripper that refuses every request
type localOnlyTransport struct{}

// RoundTrip refuses the request
func (localOnlyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		req.Body.Close()
	}
	return nil, &nonLocalKustomizeSourceError{Source: req.URL.Redacted()}
}

// isURLKustomizeSource reports whether kustomize would download the value over http or https
func isURLKustomizeSource(value string) bool {
	u, err := url.Parse(strings.TrimSpace(value))
	if err != nil {
		return false
	}
	return u.Scheme == "http" || u.Scheme == "https"
}

// isRemoteKustomizeSource reports whether kustomize would fetch the value from a git repository or a url
// instead of reading it from the kustomization's folder
func isRemoteKustomizeSource(value string) bool {
	value = strings.TrimSpace(value)
	if isURLKustomizeSource(value) {
		return true
	}

	if len(value) >= len("git::") && strings.EqualFold(value[:len("git::")], "git::") {
		value = value[len("git::"):]
	}

	lowered := strings.ToLower(value)
	for _, prefix := range kustomizeRepositoryPrefixes {
		if strings.HasPrefix(lowered, prefix) {
			return true
		}
	}

	return kustomizeRepositoryUserPattern.MatchString(value)
}

// findKustomizationFile returns the kustomization file in a directory, or an empty string if there is none
func findKustomizationFile(directory string) string {
	for _, name := range konfig.RecognizedKustomizationFileNames() {
		path := filepath.Join(directory, name)
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			return path
		}
	}
	return ""
}

// isInlineKustomizeEntry reports whether a kustomization entry holds inline yaml instead of a path
func isInlineKustomizeEntry(value string) bool {
	return strings.Contains(value, "\n")
}

// kustomizeFileSources returns the entries of a kustomization that kustomize reads as single files
func kustomizeFileSources(k *types.Kustomization) []string {
	sources := []string{}
	if path, ok := k.OpenAPI["path"]; ok {
		sources = append(sources, path)
	}
	sources = append(sources, k.Configurations...)
	sources = append(sources, k.Crds...)
	for _, patch := range k.Patches {
		sources = append(sources, patch.Path)
	}
	for _, patch := range k.PatchesJson6902 {
		sources = append(sources, patch.Path)
	}
	for _, patch := range k.PatchesStrategicMerge {
		if !isInlineKustomizeEntry(string(patch)) {
			sources = append(sources, string(patch))
		}
	}
	for _, replacement := range k.Replacements {
		sources = append(sources, replacement.Path)
	}

	generatorArgs := []types.GeneratorArgs{}
	for _, generator := range k.ConfigMapGenerator {
		generatorArgs = append(generatorArgs, generator.GeneratorArgs)
	}
	for _, generator := range k.SecretGenerator {
		generatorArgs = append(generatorArgs, generator.GeneratorArgs)
	}
	for _, args := range generatorArgs {
		for _, source := range args.FileSources {
			sources = append(sources, source)
			if index := strings.Index(source, "="); index >= 0 {
				sources = append(sources, source[index+1:])
			}
		}
		sources = append(sources, args.EnvSources...)
		sources = append(sources, args.EnvSource)
	}

	for _, chart := range k.HelmCharts {
		sources = append(sources, chart.ValuesFile)
		sources = append(sources, chart.AdditionalValuesFiles...)
	}

	return sources
}

// kustomizeTargetSources returns the entries of a kustomization that kustomize reads as a file, a directory or a repository
func kustomizeTargetSources(k *types.Kustomization) []string {
	sources := []string{}
	for _, list := range [][]string{k.Resources, k.Components, k.Generators, k.Transformers, k.Validators} {
		for _, entry := range list {
			if !isInlineKustomizeEntry(entry) {
				sources = append(sources, entry)
			}
		}
	}
	return sources
}

// isWithinDirectory reports whether path is the directory or is inside it
func isWithinDirectory(directory string, path string) bool {
	relative, err := filepath.Rel(directory, path)
	if err != nil {
		return false
	}
	return relative == "." || (relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)))
}

// validateKustomizeSources checks that the kustomization at root, and every local kustomization it
// includes, only uses files from the kustomization folder
func validateKustomizeSources(root string) error {
	absoluteRoot, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("Unable to resolve kustomization path: %w", err)
	}

	return validateKustomizeSourcesInDirectory(absoluteRoot, absoluteRoot, map[string]bool{})
}

// validateKustomizeSourcesInDirectory checks the kustomization in a directory and the local
// kustomizations it includes
func validateKustomizeSourcesInDirectory(root string, directory string, visited map[string]bool) error {
	if visited[directory] {
		return nil
	}
	visited[directory] = true

	kustomizationFile := findKustomizationFile(directory)
	if kustomizationFile == "" {
		return nil
	}

	name, err := filepath.Rel(root, kustomizationFile)
	if err != nil {
		name = kustomizationFile
	}

	data, err := os.ReadFile(kustomizationFile)
	if err != nil {
		return fmt.Errorf("Unable to read kustomization %s: %w", name, err)
	}

	var kustomization types.Kustomization
	if err := kustomization.Unmarshal(data); err != nil {
		return fmt.Errorf("kustomization %s: %w", name, err)
	}
	kustomization.FixKustomization()

	targets := kustomizeTargetSources(&kustomization)
	for _, source := range targets {
		if isRemoteKustomizeSource(source) {
			return &nonLocalKustomizeSourceError{Kustomization: name, Source: source}
		}
	}

	for _, source := range kustomizeFileSources(&kustomization) {
		if isURLKustomizeSource(source) {
			return &nonLocalKustomizeSourceError{Kustomization: name, Source: source}
		}
	}

	for _, source := range targets {
		path := source
		if !filepath.IsAbs(path) {
			path = filepath.Join(directory, path)
		}
		path = filepath.Clean(path)
		if !isWithinDirectory(root, path) {
			continue
		}

		info, err := os.Stat(path)
		if err != nil || !info.IsDir() {
			continue
		}

		if err := validateKustomizeSourcesInDirectory(root, path, visited); err != nil {
			return err
		}
	}

	return nil
}

// runWithoutRemoteSources runs fn with no programs on the PATH and with http requests on the default
// transport refused, so that a kustomize build can only read local files
func runWithoutRemoteSources(fn func() error) error {
	kustomizeBuildMutex.Lock()
	defer kustomizeBuildMutex.Unlock()

	originalPath, hadPath := os.LookupEnv("PATH")
	originalTransport := http.DefaultTransport
	defer func() {
		http.DefaultTransport = originalTransport
		if hadPath {
			os.Setenv("PATH", originalPath)
		} else {
			os.Unsetenv("PATH")
		}
	}()

	if err := os.Setenv("PATH", ""); err != nil {
		return fmt.Errorf("Unable to prepare kustomize build environment: %w", err)
	}
	http.DefaultTransport = localOnlyTransport{}

	return fn()
}

// buildKustomization builds the kustomization at root from local files only and returns the resulting yaml
func buildKustomization(root string) ([]byte, error) {
	fs, err := filesys.MakeFsOnDiskSecure(root)
	if err != nil {
		return nil, fmt.Errorf("Error creating filesystem: %w", err)
	}

	var output []byte
	err = runWithoutRemoteSources(func() error {
		k := krusty.MakeKustomizer(&krusty.Options{
			LoadRestrictions: types.LoadRestrictionsNone,
			PluginConfig:     types.DisabledPluginConfig(),
		})
		m, err := k.Run(fs, root)
		if err != nil {
			return err
		}

		output, err = m.AsYaml()
		return err
	})
	if err != nil {
		return nil, err
	}

	return output, nil
}
