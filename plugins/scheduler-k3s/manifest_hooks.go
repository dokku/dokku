package scheduler_k3s

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/dokku/dokku/plugins/common"
)

// ManifestHookFunc is the signature for a function that runs around the
// application of a manifest bundle
type ManifestHookFunc func(ctx context.Context, clientset KubernetesClient) error

// ManifestTransformFunc rewrites a downloaded manifest file before it is applied
type ManifestTransformFunc func(data []byte) ([]byte, error)

// ManifestHook attaches behaviour to the application of a manifest bundle
type ManifestHook struct {
	// PreApply runs once before the last file of the bundle is applied
	PreApply ManifestHookFunc

	// PostApply runs once after the last file of the bundle is applied
	PostApply ManifestHookFunc

	// Transform rewrites every file of the bundle before it is applied
	Transform ManifestTransformFunc
}

// ManifestHooks is keyed by ManifestDependency.Name
var ManifestHooks = map[string]ManifestHook{
	"system-upgrade-controller": {
		PreApply:  replaceSystemUpgradeClusterRoleBinding,
		PostApply: scaleUpSystemUpgradeController,
		Transform: addSUCUnschedulableToleration,
	},
}

// manifestLastFileIndexes returns the index of the last file of each bundle,
// keyed by bundle name
func manifestLastFileIndexes(manifests []Manifest) map[string]int {
	out := map[string]int{}
	for i, manifest := range manifests {
		out[manifest.Name] = i
	}
	return out
}

// manifestPreApplyHooks returns the PreApply hook to run before each manifest
// file, keyed by its index, so that each bundle's hook runs once before the
// last file of the bundle
func manifestPreApplyHooks(manifests []Manifest, hooks map[string]ManifestHook) map[int]ManifestHookFunc {
	out := map[int]ManifestHookFunc{}
	for name, index := range manifestLastFileIndexes(manifests) {
		hook, ok := hooks[name]
		if ok && hook.PreApply != nil {
			out[index] = hook.PreApply
		}
	}
	return out
}

// manifestPostApplyHooks returns the PostApply hook to run after each manifest
// file, keyed by its index, so that each bundle's hook runs once after the
// last file of the bundle
func manifestPostApplyHooks(manifests []Manifest, hooks map[string]ManifestHook) map[int]ManifestHookFunc {
	out := map[int]ManifestHookFunc{}
	for name, index := range manifestLastFileIndexes(manifests) {
		hook, ok := hooks[name]
		if ok && hook.PostApply != nil {
			out[index] = hook.PostApply
		}
	}
	return out
}

// manifestTransformHooks returns the Transform to run on each manifest file,
// keyed by its index, so that each bundle's transform runs on every file of
// the bundle
func manifestTransformHooks(manifests []Manifest, hooks map[string]ManifestHook) map[int]ManifestTransformFunc {
	out := map[int]ManifestTransformFunc{}
	for i, manifest := range manifests {
		hook, ok := hooks[manifest.Name]
		if ok && hook.Transform != nil {
			out[i] = hook.Transform
		}
	}
	return out
}

// manifestsForCluster returns the manifest files to apply to a cluster with
// the given nodes, along with the names of the skipped bundles. Bundles marked
// k3s_only are skipped when any node's kubelet version lacks a +k3s revision.
func manifestsForCluster(manifests []Manifest, nodeVersions []NodeVersion) ([]Manifest, []string) {
	allK3s := true
	for _, node := range nodeVersions {
		if !strings.Contains(node.Version, "+k3s") {
			allK3s = false
			break
		}
	}

	if allK3s {
		return manifests, []string{}
	}

	filtered := []Manifest{}
	skipped := []string{}
	seen := map[string]bool{}
	for _, manifest := range manifests {
		if !manifest.K3sOnly {
			filtered = append(filtered, manifest)
			continue
		}

		if !seen[manifest.Name] {
			seen[manifest.Name] = true
			skipped = append(skipped, manifest.Name)
		}
	}
	return filtered, skipped
}

// manifestApplySource decides where a manifest file is applied from. With a
// map of prefetched files, the file must be in it and its local path is used.
// Without one, a file whose bundle has a transform is fetched first, and any
// other file is applied from its url.
func manifestApplySource(manifest Manifest, prefetched map[string]string, hasTransform bool) (string, bool, error) {
	if prefetched != nil {
		path, ok := prefetched[manifest.Path]
		if !ok {
			return "", false, fmt.Errorf("Manifest %s for %s@%s was not prefetched", manifest.Path, manifest.Name, manifest.Version)
		}
		return path, false, nil
	}

	if hasTransform {
		return "", true, nil
	}
	return manifest.Path, false, nil
}

// fetchManifest downloads a manifest file into dir, applies the transform when
// one is given, and returns the path of the file to apply. The caller removes
// the returned file.
func fetchManifest(ctx context.Context, manifest Manifest, transform ManifestTransformFunc, dir string) (string, error) {
	download, err := os.CreateTemp(dir, "manifest-*.yaml")
	if err != nil {
		return "", fmt.Errorf("Unable to create a temporary file for %s: %w", manifest.Path, err)
	}
	downloadPath := download.Name()
	download.Close()

	err = downloadToFile(ctx, DownloadToFileInput{
		Description: fmt.Sprintf("%s@%s manifest %s", manifest.Name, manifest.Version, manifest.Path),
		URL:         manifest.Path,
		Filename:    downloadPath,
		Mode:        0600,
	})
	if err != nil {
		os.Remove(downloadPath)
		return "", err
	}

	if transform == nil {
		return downloadPath, nil
	}
	defer os.Remove(downloadPath)

	data, err := os.ReadFile(downloadPath)
	if err != nil {
		return "", fmt.Errorf("Unable to read %s: %w", manifest.Path, err)
	}

	transformed, err := transform(data)
	if err != nil {
		return "", fmt.Errorf("Unable to transform %s: %w", manifest.Path, err)
	}

	output, err := os.CreateTemp(dir, "manifest-*.yaml")
	if err != nil {
		return "", fmt.Errorf("Unable to create a temporary file for %s: %w", manifest.Path, err)
	}
	outputPath := output.Name()
	if _, err := output.Write(transformed); err != nil {
		output.Close()
		os.Remove(outputPath)
		return "", fmt.Errorf("Unable to write %s: %w", manifest.Path, err)
	}
	if err := output.Close(); err != nil {
		os.Remove(outputPath)
		return "", fmt.Errorf("Unable to write %s: %w", manifest.Path, err)
	}
	return outputPath, nil
}

// applyKubernetesManifests applies every bundled manifest file in order,
// running each bundle's PreApply hook before its last file and its PostApply
// hook after it. Bundles that only apply to k3s clusters are skipped when any
// node does not run k3s. When prefetched maps manifest urls to local files,
// those files are applied and nothing is downloaded.
func applyKubernetesManifests(ctx context.Context, clientset KubernetesClient, prefetched map[string]string) error {
	nodeVersions, err := clientset.GetNodeVersions(ctx, ListNodesInput{})
	if err != nil {
		return fmt.Errorf("Unable to list node versions: %w", err)
	}

	manifests, skipped := manifestsForCluster(KubernetesManifests, nodeVersions)
	for _, name := range skipped {
		common.LogVerboseQuiet(fmt.Sprintf("Skipping %s, as it is only installed on k3s clusters", name))
	}

	preApplyHooks := manifestPreApplyHooks(manifests, ManifestHooks)
	postApplyHooks := manifestPostApplyHooks(manifests, ManifestHooks)
	transformHooks := manifestTransformHooks(manifests, ManifestHooks)
	for i, manifest := range manifests {
		if preApply, ok := preApplyHooks[i]; ok {
			common.LogVerbose(fmt.Sprintf("Running pre-apply hook for %s@%s", manifest.Name, manifest.Version))
			if err := preApply(ctx, clientset); err != nil {
				return fmt.Errorf("Error running pre-apply hook for %s@%s: %w", manifest.Name, manifest.Version, err)
			}
		}

		transform, hasTransform := transformHooks[i]
		source, fetch, err := manifestApplySource(manifest, prefetched, hasTransform)
		if err != nil {
			return err
		}

		common.LogInfo2Quiet(fmt.Sprintf("Installing %s@%s", manifest.Name, manifest.Version))
		err = retryOperation(ctx, RetryInput{
			Description: fmt.Sprintf("install %s@%s", manifest.Name, manifest.Version),
			Operation: func(ctx context.Context) error {
				path := source
				if fetch {
					fetched, err := fetchManifest(ctx, manifest, transform, "")
					if err != nil {
						return err
					}
					defer os.Remove(fetched)
					path = fetched
				}

				return clientset.ApplyKubernetesManifest(ctx, ApplyKubernetesManifestInput{
					Manifest: path,
				})
			},
		})
		if err != nil {
			return fmt.Errorf("Unable to apply kubernetes manifest: %w", err)
		}

		if postApply, ok := postApplyHooks[i]; ok {
			common.LogVerbose(fmt.Sprintf("Running post-apply hook for %s@%s", manifest.Name, manifest.Version))
			if err := postApply(ctx, clientset); err != nil {
				return fmt.Errorf("Error running post-apply hook for %s@%s: %w", manifest.Name, manifest.Version, err)
			}
		}
	}
	return nil
}

// prefetchUpgradeArtifacts fetches every manifest file into dir, applying the
// transform of its bundle, and returns the local path of each keyed by its url
func prefetchUpgradeArtifacts(ctx context.Context, manifests []Manifest, dir string) (map[string]string, error) {
	transforms := manifestTransformHooks(manifests, ManifestHooks)
	prefetched := map[string]string{}
	for i, manifest := range manifests {
		path, err := fetchManifest(ctx, manifest, transforms[i], dir)
		if err != nil {
			return nil, fmt.Errorf("Unable to prefetch %s@%s: %w", manifest.Name, manifest.Version, err)
		}
		prefetched[manifest.Path] = path
	}
	return prefetched, nil
}
