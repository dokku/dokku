package scheduler_k3s

import (
	"context"
	"fmt"
	"strings"

	"github.com/dokku/dokku/plugins/common"
)

// ManifestHookFunc is the signature for a function that runs around the
// application of a manifest bundle
type ManifestHookFunc func(ctx context.Context, clientset KubernetesClient) error

// ManifestHook attaches behaviour to the application of a manifest bundle
type ManifestHook struct {
	// PreApply runs once before the first file of the bundle is applied
	PreApply ManifestHookFunc
}

// ManifestHooks is keyed by ManifestDependency.Name
var ManifestHooks = map[string]ManifestHook{
	"system-upgrade-controller": {
		PreApply: replaceSystemUpgradeClusterRoleBinding,
	},
}

// manifestPreApplyHooks returns the PreApply hook to run before each manifest
// file, keyed by its index, so that each bundle's hook runs once before its
// first file
func manifestPreApplyHooks(manifests []Manifest, hooks map[string]ManifestHook) map[int]ManifestHookFunc {
	out := map[int]ManifestHookFunc{}
	seen := map[string]bool{}
	for i, manifest := range manifests {
		if seen[manifest.Name] {
			continue
		}
		seen[manifest.Name] = true

		hook, ok := hooks[manifest.Name]
		if ok && hook.PreApply != nil {
			out[i] = hook.PreApply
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

// applyKubernetesManifests applies every bundled manifest file in order,
// running each bundle's PreApply hook before its first file. Bundles that
// only apply to k3s clusters are skipped when any node does not run k3s.
func applyKubernetesManifests(ctx context.Context, clientset KubernetesClient) error {
	nodeVersions, err := clientset.GetNodeVersions(ctx, ListNodesInput{})
	if err != nil {
		return fmt.Errorf("Unable to list node versions: %w", err)
	}

	manifests, skipped := manifestsForCluster(KubernetesManifests, nodeVersions)
	for _, name := range skipped {
		common.LogVerboseQuiet(fmt.Sprintf("Skipping %s, as it is only installed on k3s clusters", name))
	}

	preApplyHooks := manifestPreApplyHooks(manifests, ManifestHooks)
	for i, manifest := range manifests {
		if preApply, ok := preApplyHooks[i]; ok {
			common.LogVerbose(fmt.Sprintf("Running pre-apply hook for %s@%s", manifest.Name, manifest.Version))
			if err := preApply(ctx, clientset); err != nil {
				return fmt.Errorf("Error running pre-apply hook for %s@%s: %w", manifest.Name, manifest.Version, err)
			}
		}

		common.LogInfo2Quiet(fmt.Sprintf("Installing %s@%s", manifest.Name, manifest.Version))
		err := retryOperation(ctx, RetryInput{
			Description: fmt.Sprintf("install %s@%s", manifest.Name, manifest.Version),
			Operation: func(ctx context.Context) error {
				return clientset.ApplyKubernetesManifest(ctx, ApplyKubernetesManifestInput{
					Manifest: manifest.Path,
				})
			},
		})
		if err != nil {
			return fmt.Errorf("Unable to apply kubernetes manifest: %w", err)
		}
	}
	return nil
}
