package scheduler_k3s

import (
	"context"
	"crypto/ecdsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dokku/dokku/plugins/common"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
)

// certManagerStepHooks steps cert-manager through every minor release, as
// cert-manager only supports upgrading one minor version at a time. See
// https://cert-manager.io/docs/installation/upgrade/
func certManagerStepHooks() []ChartHook {
	hooks := []ChartHook{{TargetVersion: "v1.14.7", Values: certManagerLegacyCRDValues}}
	for _, version := range []string{"v1.15.5", "v1.16.5", "v1.17.4", "v1.18.6", "v1.19.6", "v1.20.5", "v1.21.4"} {
		hooks = append(hooks, ChartHook{TargetVersion: version})
	}
	return hooks
}

// certManagerLegacyCRDValues swaps the crds values for installCRDs on
// cert-manager releases before v1.15, which do not understand crds.enabled
// and would otherwise remove the CRDs, deleting every certificate. An
// explicit installCRDs is kept; otherwise it follows crds.enabled when set,
// and defaults to true.
func certManagerLegacyCRDValues(values map[string]interface{}) (map[string]interface{}, error) {
	if _, ok := values["installCRDs"]; !ok {
		values["installCRDs"] = certManagerInstallCRDs(values["crds"])
	}
	delete(values, "crds")
	return values, nil
}

// certManagerInstallCRDs derives the legacy installCRDs value from the crds
// values, defaulting to true when crds.enabled is not set
func certManagerInstallCRDs(crds interface{}) interface{} {
	crdValues, ok := crds.(map[string]interface{})
	if !ok {
		return true
	}

	enabled, ok := crdValues["enabled"]
	if !ok || enabled == nil {
		return true
	}

	return certManagerBoolValue(enabled)
}

// certManagerBoolValue parses a string holding a boolean, as an override set
// before values were typed may hold, returning any other value unchanged
func certManagerBoolValue(value interface{}) interface{} {
	if text, ok := value.(string); ok {
		if parsed, err := strconv.ParseBool(text); err == nil {
			return parsed
		}
	}
	return value
}

// certManagerCRDsEnabledFrom is the first cert-manager release that reads
// crds.enabled and fails its crd-check when installCRDs is also set
const certManagerCRDsEnabledFrom = "v1.15.0"

// certManagerUsesCRDsEnabled reports whether a cert-manager chart version
// reads crds.enabled rather than installCRDs
func certManagerUsesCRDsEnabled(version string) bool {
	comparison, err := compareChartVersions(version, certManagerCRDsEnabledFrom)
	return err == nil && comparison >= 0
}

// certManagerCRDValues maps a legacy installCRDs value onto crds.enabled for
// cert-manager v1.15 and later, which would otherwise ignore an installCRDs
// of false, as crds.enabled is set to true by default, or refuse to render
// when both are true. A values map without installCRDs is returned unchanged.
func certManagerCRDValues(values map[string]interface{}) map[string]interface{} {
	installCRDs, ok := values["installCRDs"]
	if !ok {
		return values
	}

	crds, ok := values["crds"].(map[string]interface{})
	if !ok {
		crds = map[string]interface{}{}
	}
	if installCRDs != nil {
		crds["enabled"] = certManagerBoolValue(installCRDs)
	}
	values["crds"] = crds
	delete(values, "installCRDs")
	return values
}

const (
	// longhornNamespace is the namespace the longhorn chart is installed into
	longhornNamespace = "longhorn-system"

	// longhornVersionTimeout is how long to wait for longhorn to report an upgrade complete
	longhornVersionTimeout = 15 * time.Minute
)

// longhornSettingGVR is the resource longhorn stores its settings as
var longhornSettingGVR = schema.GroupVersionResource{
	Group:    "longhorn.io",
	Version:  "v1beta2",
	Resource: "settings",
}

// longhornStepHooks steps longhorn through every minor release, as longhorn
// only supports upgrading one minor version at a time. Each step waits for
// longhorn to finish its own upgrade before the next one starts. See
// https://longhorn.io/docs/1.13.1/deploy/upgrade/
func longhornStepHooks() []ChartHook {
	hooks := []ChartHook{}
	for _, version := range []string{"1.6.4", "1.7.3", "1.8.2", "1.9.2", "1.10.5", "1.11.2", "1.12.2", "1.13.1"} {
		hook := ChartHook{
			TargetVersion: version,
			PostUpgrade:   waitForLonghornVersion(version),
		}
		switch version {
		case "1.10.5":
			hook.Preflight = verifyLonghornStoredVersionsPreflight
			hook.PreUpgrade = verifyLonghornStoredVersionsPreUpgrade
		case "1.12.2":
			hook.PostUpgrade = chainChartHooks(waitForLonghornVersion(version), recreateLonghornWebhooksForECCA)
		}
		hooks = append(hooks, hook)
	}
	return hooks
}

// chainChartHooks runs hooks in order, stopping at the first error
func chainChartHooks(hooks ...ChartHookFunc) ChartHookFunc {
	return func(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error {
		for _, hook := range hooks {
			if err := hook(ctx, clientset, chart, installedRevision); err != nil {
				return err
			}
		}
		return nil
	}
}

// longhornVersionReached reports whether a longhorn current-longhorn-version
// setting value is at least the target version
func longhornVersionReached(value string, target string) bool {
	comparison, err := compareChartVersions(value, target)
	if err != nil {
		return false
	}
	return comparison >= 0
}

// waitForLonghornVersion waits until longhorn reports that it runs version.
// Helm considers the release ready as soon as its workloads are, while
// longhorn keeps upgrading its engines and volumes afterwards, and starting
// the next minor upgrade before that finishes is not supported.
func waitForLonghornVersion(version string) ChartHookFunc {
	return func(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error {
		common.LogVerbose(fmt.Sprintf("Waiting for longhorn to report version %s", version))
		lastValue := ""
		err := wait.PollUntilContextTimeout(ctx, 10*time.Second, longhornVersionTimeout, true, func(ctx context.Context) (bool, error) {
			setting, err := clientset.DynamicClient.Resource(longhornSettingGVR).Namespace(chart.Namespace).Get(ctx, "current-longhorn-version", metav1.GetOptions{})
			if err != nil {
				if k8serrors.IsNotFound(err) {
					return false, nil
				}
				return false, err
			}

			lastValue, _, _ = unstructured.NestedString(setting.Object, "value")
			return longhornVersionReached(lastValue, version), nil
		})
		if err != nil {
			return fmt.Errorf("Longhorn did not report version %s, last reported %q: %w", version, lastValue, err)
		}
		return nil
	}
}

// longhornCRDsPendingMigration returns the longhorn CRDs that still store
// objects at a version other than v1beta2
func longhornCRDsPendingMigration(crds []unstructured.Unstructured) []string {
	pending := []string{}
	for _, crd := range crds {
		if !strings.HasSuffix(crd.GetName(), ".longhorn.io") {
			continue
		}

		storedVersions, _, _ := unstructured.NestedStringSlice(crd.Object, "status", "storedVersions")
		if !slices.Equal(storedVersions, []string{"v1beta2"}) {
			pending = append(pending, crd.GetName())
		}
	}
	slices.Sort(pending)
	return pending
}

// longhornStoredVersionsMigratedFrom is the longhorn step at or after which
// longhorn has migrated its stored objects to v1beta2 during its own upgrade
const longhornStoredVersionsMigratedFrom = "1.9.2"

// longhornStoredVersionsMigrated reports whether the deployed longhorn is at
// or past the step that migrates its stored objects
func longhornStoredVersionsMigrated(installedRevision Release) bool {
	if installedRevision.Name == "" {
		return false
	}
	comparison, err := compareChartVersions(installedRevision.Version, longhornStoredVersionsMigratedFrom)
	return err == nil && comparison >= 0
}

// verifyLonghornStoredVersionsPreflight checks the stored CRD versions while
// the chart is planned, when the deployed longhorn has already migrated them
func verifyLonghornStoredVersionsPreflight(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error {
	if !longhornStoredVersionsMigrated(installedRevision) {
		return nil
	}
	return verifyLonghornStoredVersions(ctx, clientset, chart, installedRevision)
}

// verifyLonghornStoredVersionsPreUpgrade checks the stored CRD versions right
// before the upgrade to longhorn 1.10, when the deployed longhorn predates the
// step that migrates them, as that migration only happens during the run
func verifyLonghornStoredVersionsPreUpgrade(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error {
	if longhornStoredVersionsMigrated(installedRevision) {
		return nil
	}
	return verifyLonghornStoredVersions(ctx, clientset, chart, installedRevision)
}

// verifyLonghornStoredVersions stops the upgrade to longhorn 1.10, which
// removes the v1beta1 API, while any longhorn CRD still stores v1beta1
// objects, as those objects would become unreadable
func verifyLonghornStoredVersions(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error {
	crds, err := clientset.DynamicClient.Resource(customResourceDefinitionGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("Unable to list CRDs: %w", err)
	}

	pending := longhornCRDsPendingMigration(crds.Items)
	if len(pending) > 0 {
		return fmt.Errorf("Longhorn CRDs still store v1beta1 objects and must be migrated before upgrading to longhorn 1.10, see https://github.com/longhorn/longhorn/releases/tag/v1.10.0 for the migration steps: %s", strings.Join(pending, ", "))
	}
	return nil
}

// isECPrivateKey reports whether PEM data holds an elliptic curve private key
func isECPrivateKey(data []byte) bool {
	block, _ := pem.Decode(data)
	if block == nil {
		return false
	}

	if block.Type == "EC PRIVATE KEY" {
		return true
	}

	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return false
	}
	_, ok := key.(*ecdsa.PrivateKey)
	return ok
}

// recreateLonghornWebhooksForECCA works around longhorn 1.12 rejecting the
// elliptic curve webhook CA that earlier releases generated. When the CA
// holds an EC key, the webhook configurations are removed and the managers
// restarted so that longhorn issues a new CA and registers its webhooks again.
func recreateLonghornWebhooksForECCA(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error {
	secret, err := clientset.GetSecret(ctx, GetSecretInput{Name: "longhorn-webhook-ca", Namespace: chart.Namespace})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("Unable to read the longhorn webhook CA: %w", err)
	}

	if !isECPrivateKey(secret.Data["tls.key"]) {
		return nil
	}

	common.LogVerbose("Recreating the longhorn webhooks for a new webhook CA")
	admission := clientset.Client.AdmissionregistrationV1()
	if err := admission.MutatingWebhookConfigurations().Delete(ctx, "longhorn-webhook-mutator", metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
		return fmt.Errorf("Unable to delete the longhorn mutating webhook: %w", err)
	}
	if err := admission.ValidatingWebhookConfigurations().Delete(ctx, "longhorn-webhook-validator", metav1.DeleteOptions{}); err != nil && !k8serrors.IsNotFound(err) {
		return fmt.Errorf("Unable to delete the longhorn validating webhook: %w", err)
	}

	if err := clientset.DeletePod(ctx, DeletePodInput{Namespace: chart.Namespace, LabelSelector: "app=longhorn-manager"}); err != nil {
		return fmt.Errorf("Unable to restart the longhorn managers: %w", err)
	}
	return nil
}

// traefikIngressRouteGVR is the resource traefik v3 serves IngressRoutes as
var traefikIngressRouteGVR = schema.GroupVersionResource{
	Group:    "traefik.io",
	Version:  "v1alpha1",
	Resource: "ingressroutes",
}

// traefikV2WildcardPattern matches the wildcard host rule dokku rendered for
// traefik v2, capturing the domain after the wildcard label
var traefikV2WildcardPattern = regexp.MustCompile("HostRegexp\\(`\\{subdomain:\\[\\^\\.\\]\\+\\}\\.([^`]+)`\\)")

// rewriteTraefikV2Wildcard rewrites traefik v2 wildcard host rules in a router
// rule to the traefik v3 syntax dokku renders, reporting whether it changed
func rewriteTraefikV2Wildcard(match string) (string, bool) {
	rewritten := traefikV2WildcardPattern.ReplaceAllStringFunc(match, func(rule string) string {
		domain := traefikV2WildcardPattern.FindStringSubmatch(rule)[1]
		return "HostRegexp(`^[^.]+\\." + regexp.QuoteMeta(domain) + "$`)"
	})
	return rewritten, rewritten != match
}

// rewriteIngressRouteWildcards rewrites the wildcard rules of an IngressRoute,
// reporting whether any rule changed
func rewriteIngressRouteWildcards(route *unstructured.Unstructured) (bool, error) {
	routes, found, err := unstructured.NestedSlice(route.Object, "spec", "routes")
	if err != nil || !found {
		return false, err
	}

	changed := false
	for i, entry := range routes {
		rule, ok := entry.(map[string]interface{})
		if !ok {
			continue
		}
		match, ok := rule["match"].(string)
		if !ok {
			continue
		}
		if rewritten, ok := rewriteTraefikV2Wildcard(match); ok {
			rule["match"] = rewritten
			routes[i] = rule
			changed = true
		}
	}

	if !changed {
		return false, nil
	}
	return true, unstructured.SetNestedSlice(route.Object, routes, "spec", "routes")
}

// rewriteTraefikWildcardRoutes rewrites the wildcard rules of dokku-managed
// IngressRoutes after the upgrade to traefik v3, which reads HostRegexp as a
// plain regular expression and no longer matches the v2 rules. Apps pick up
// the same syntax on their next deploy.
func rewriteTraefikWildcardRoutes(ctx context.Context, clientset KubernetesClient, chart HelmChart, installedRevision Release) error {
	routes, err := clientset.DynamicClient.Resource(traefikIngressRouteGVR).Namespace(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("Unable to list traefik IngressRoutes: %w", err)
	}

	for i := range routes.Items {
		route := &routes.Items[i]
		if route.GetAnnotations()["dokku.com/managed"] != "true" {
			continue
		}

		changed, err := rewriteIngressRouteWildcards(route)
		if err != nil {
			return fmt.Errorf("Unable to rewrite IngressRoute %s/%s: %w", route.GetNamespace(), route.GetName(), err)
		}
		if !changed {
			continue
		}

		common.LogVerbose(fmt.Sprintf("Rewriting wildcard rules for IngressRoute %s/%s", route.GetNamespace(), route.GetName()))
		if _, err := clientset.DynamicClient.Resource(traefikIngressRouteGVR).Namespace(route.GetNamespace()).Update(ctx, route, metav1.UpdateOptions{}); err != nil {
			return fmt.Errorf("Unable to update IngressRoute %s/%s: %w", route.GetNamespace(), route.GetName(), err)
		}
	}
	return nil
}

// systemUpgradeClusterRoleBinding is the binding system-upgrade-controller
// grants its service account
const systemUpgradeClusterRoleBinding = "system-upgrade"

// clusterRoleBindingNeedsReplacement reports whether the system-upgrade
// binding still grants cluster-admin. Newer releases bind a narrower role,
// and a binding's roleRef cannot be changed in place.
func clusterRoleBindingNeedsReplacement(binding rbacv1.ClusterRoleBinding) bool {
	return binding.RoleRef.Kind == "ClusterRole" && binding.RoleRef.Name == "cluster-admin"
}

// replaceSystemUpgradeClusterRoleBinding deletes the cluster-admin binding
// older system-upgrade-controller releases created, so that applying the
// newer manifest can create its binding
func replaceSystemUpgradeClusterRoleBinding(ctx context.Context, clientset KubernetesClient) error {
	binding, err := clientset.GetClusterRoleBinding(ctx, ClusterRoleBindingInput{Name: systemUpgradeClusterRoleBinding})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("Unable to read the %s cluster role binding: %w", systemUpgradeClusterRoleBinding, err)
	}

	if !clusterRoleBindingNeedsReplacement(binding) {
		return nil
	}

	common.LogVerbose(fmt.Sprintf("Replacing the %s cluster role binding", systemUpgradeClusterRoleBinding))
	if err := clientset.DeleteClusterRoleBinding(ctx, ClusterRoleBindingInput{Name: systemUpgradeClusterRoleBinding}); err != nil && !k8serrors.IsNotFound(err) {
		return fmt.Errorf("Unable to delete the %s cluster role binding: %w", systemUpgradeClusterRoleBinding, err)
	}
	return nil
}
