package scheduler_k3s

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	"k8s.io/client-go/discovery"
)

// ChartUpgradeStep is a single helm install or upgrade performed while moving
// a chart to its target version
type ChartUpgradeStep struct {
	// ApplyCRDs is whether the chart's CRDs are applied before the step
	ApplyCRDs bool

	// PostUpgrade are the hooks whose PostUpgrade runs after the step, in order
	PostUpgrade []ChartHook

	// PreUpgrade are the hooks whose PreUpgrade runs before the step, in order
	PreUpgrade []ChartHook

	// Values transforms the helm values for the step, when set
	Values ChartValuesFunc

	// Version is the chart version installed by the step
	Version string
}

// chartUpgradeSteps turns a plan into the ordered helm operations needed to
// reach its target. Each hook adds a step at its TargetVersion, unless it
// skips the intermediate upgrade, in which case its callbacks attach to the
// next step. A final step installs the target unless the last hook step
// already did.
func chartUpgradeSteps(plan ChartInstallPlan) []ChartUpgradeStep {
	applyCRDs := plan.Chart.UpgradeCRDs

	steps := []ChartUpgradeStep{}
	pendingPre := []ChartHook{}
	pendingPost := []ChartHook{}
	for _, hook := range plan.Hooks {
		if hook.SkipIntermediateUpgrade {
			if hook.PreUpgrade != nil {
				pendingPre = append(pendingPre, hook)
			}
			if hook.PostUpgrade != nil {
				pendingPost = append(pendingPost, hook)
			}
			continue
		}

		step := ChartUpgradeStep{
			ApplyCRDs:   applyCRDs,
			PreUpgrade:  pendingPre,
			PostUpgrade: pendingPost,
			Values:      hook.Values,
			Version:     hook.TargetVersion,
		}
		if hook.PreUpgrade != nil {
			step.PreUpgrade = append(step.PreUpgrade, hook)
		}
		if hook.PostUpgrade != nil {
			step.PostUpgrade = append(step.PostUpgrade, hook)
		}

		steps = append(steps, step)
		pendingPre = []ChartHook{}
		pendingPost = []ChartHook{}
	}

	if len(steps) > 0 && len(pendingPre) == 0 && len(pendingPost) == 0 {
		comparison, err := compareChartVersions(steps[len(steps)-1].Version, plan.Target.Version)
		if err == nil && comparison == 0 {
			return steps
		}
	}

	return append(steps, ChartUpgradeStep{
		ApplyCRDs:   applyCRDs,
		PreUpgrade:  pendingPre,
		PostUpgrade: pendingPost,
		Version:     plan.Target.Version,
	})
}

// chartStepValues returns the helm values for a step, applying the step's
// values transform to a copy of values when it has one. For cert-manager
// v1.15 and later, an installCRDs value is mapped onto crds.enabled, as those
// releases only read crds.enabled.
func chartStepValues(chart HelmChart, values map[string]interface{}, step ChartUpgradeStep) (map[string]interface{}, error) {
	stepValues := copyValues(values)
	if stepValues == nil {
		stepValues = map[string]interface{}{}
	}

	if step.Values != nil {
		var err error
		stepValues, err = step.Values(stepValues)
		if err != nil {
			return nil, err
		}
	}

	if chart.ReleaseName == "cert-manager" && certManagerUsesCRDsEnabled(step.Version) {
		stepValues = certManagerCRDValues(stepValues)
	}

	return stepValues, nil
}

// isIntermediateStep reports whether a step installs a version other than the
// target. Versions are compared by semver, so a leading v is insignificant,
// falling back to string comparison when either version does not parse.
func isIntermediateStep(stepVersion string, targetVersion string) bool {
	comparison, err := compareChartVersions(stepVersion, targetVersion)
	if err != nil {
		return stepVersion != targetVersion
	}
	return comparison != 0
}

// copyValues deep copies helm values so a step's transform cannot change the
// values used by other steps
func copyValues(values map[string]interface{}) map[string]interface{} {
	if values == nil {
		return nil
	}

	out := make(map[string]interface{}, len(values))
	for key, value := range values {
		out[key] = copyValue(value)
	}
	return out
}

// copyValue deep copies a single helm value
func copyValue(value interface{}) interface{} {
	switch typed := value.(type) {
	case map[string]interface{}:
		return copyValues(typed)
	case []interface{}:
		out := make([]interface{}, len(typed))
		for i, item := range typed {
			out[i] = copyValue(item)
		}
		return out
	default:
		return value
	}
}

// parseCRDDocuments decodes the CustomResourceDefinitions found in a set of
// yaml files, which may each hold several documents
func parseCRDDocuments(files [][]byte) ([]*unstructured.Unstructured, error) {
	crds := []*unstructured.Unstructured{}
	for _, file := range files {
		decoder := k8syaml.NewYAMLOrJSONDecoder(bytes.NewReader(file), 4096)
		for {
			object := map[string]interface{}{}
			err := decoder.Decode(&object)
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return nil, fmt.Errorf("Unable to decode CRD: %w", err)
			}
			if len(object) == 0 {
				continue
			}

			crd := &unstructured.Unstructured{Object: object}
			if crd.GetKind() != "CustomResourceDefinition" {
				continue
			}
			if crd.GetName() == "" {
				return nil, fmt.Errorf("CRD is missing a name")
			}
			crds = append(crds, crd)
		}
	}
	return crds, nil
}

// filterCRDGroups returns the CRDs that belong to one of groups, or every CRD
// when groups is empty
func filterCRDGroups(crds []*unstructured.Unstructured, groups []string) []*unstructured.Unstructured {
	if len(groups) == 0 {
		return crds
	}

	filtered := []*unstructured.Unstructured{}
	for _, crd := range crds {
		group, _, _ := unstructured.NestedString(crd.Object, "spec", "group")
		if slices.Contains(groups, group) {
			filtered = append(filtered, crd)
		}
	}
	return filtered
}

// crdKinds returns every kind the CRDs serve, as <group>/<version> <kind>
func crdKinds(crds []*unstructured.Unstructured) []string {
	kinds := []string{}
	for _, crd := range crds {
		group, _, _ := unstructured.NestedString(crd.Object, "spec", "group")
		kind, _, _ := unstructured.NestedString(crd.Object, "spec", "names", "kind")
		versions, _, _ := unstructured.NestedSlice(crd.Object, "spec", "versions")
		for _, version := range versions {
			entry, ok := version.(map[string]interface{})
			if !ok || entry["served"] != true {
				continue
			}
			kinds = append(kinds, fmt.Sprintf("%s/%v %s", group, entry["name"], kind))
		}
	}
	return kinds
}

// waitForServedCRDs waits until the API server lists every kind of the CRDs,
// which happens shortly after they are applied. A group that fails discovery
// is only an error when it keeps one of the kinds from being listed.
func waitForServedCRDs(ctx context.Context, client discovery.DiscoveryInterface, crds []*unstructured.Unstructured, interval time.Duration, timeout time.Duration) error {
	missing := crdKinds(crds)
	var lastErr error
	err := wait.PollUntilContextTimeout(ctx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		_, lists, err := client.ServerGroupsAndResources()
		lastErr = err

		served := map[string]bool{}
		for _, list := range lists {
			for _, resource := range list.APIResources {
				served[list.GroupVersion+" "+resource.Kind] = true
			}
		}
		missing = slices.DeleteFunc(crdKinds(crds), func(kind string) bool {
			return served[kind]
		})
		return len(missing) == 0, nil
	})
	if err != nil {
		return fmt.Errorf("The cluster does not serve %s: %w", strings.Join(missing, ", "), errors.Join(err, lastErr))
	}
	return nil
}
