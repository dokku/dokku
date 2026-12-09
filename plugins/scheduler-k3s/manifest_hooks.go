package scheduler_k3s

import (
	"context"
	"fmt"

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

// applyKubernetesManifests applies every bundled manifest file in order,
// running each bundle's PreApply hook before its first file
func applyKubernetesManifests(ctx context.Context, clientset KubernetesClient) error {
	preApplyHooks := manifestPreApplyHooks(KubernetesManifests, ManifestHooks)
	for i, manifest := range KubernetesManifests {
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
