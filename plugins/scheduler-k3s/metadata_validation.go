package scheduler_k3s

import (
	"fmt"
	"sort"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"k8s.io/apimachinery/pkg/util/validation"
)

// dokkuManagedPrefix is the key prefix dokku uses for its own labels and annotations
const dokkuManagedPrefix = "dokku.com/"

// nginxIngressAnnotationPrefix is the prefix of ingress-nginx annotations
const nginxIngressAnnotationPrefix = "nginx.ingress.kubernetes.io/"

// ReservedLabelKeys lists the label keys dokku sets on the resources it renders.
// Keys under dokku.com/ are also reserved.
var ReservedLabelKeys = []string{
	"app.kubernetes.io/instance",
	"app.kubernetes.io/managed-by",
	"app.kubernetes.io/name",
	"app.kubernetes.io/part-of",
	"app.kubernetes.io/version",
}

// ReservedAnnotationKeys lists the annotation keys dokku sets on the resources it
// renders. Keys under dokku.com/ are also reserved.
var ReservedAnnotationKeys = []string{
	"acme.cert-manager.io/http01-parentrefkind",
	"acme.cert-manager.io/http01-parentrefname",
	"acme.cert-manager.io/http01-parentrefnamespace",
	"app.kubernetes.io/version",
	"httpscaledobject.keda.sh/skip-scaledobject-creation",
	"kubectl.kubernetes.io/default-container",
	"nginx.ingress.kubernetes.io/force-ssl-redirect",
	"nginx.ingress.kubernetes.io/proxy-body-size",
	"nginx.ingress.kubernetes.io/proxy-buffer-size",
	"nginx.ingress.kubernetes.io/proxy-buffering",
	"nginx.ingress.kubernetes.io/proxy-buffers-number",
	"nginx.ingress.kubernetes.io/proxy-buffers-size",
	"nginx.ingress.kubernetes.io/proxy-connect-timeout",
	"nginx.ingress.kubernetes.io/proxy-http-version",
	"nginx.ingress.kubernetes.io/proxy-read-timeout",
	"nginx.ingress.kubernetes.io/proxy-send-timeout",
	"nginx.ingress.kubernetes.io/rewrite-target",
}

// isReservedLabelKey reports whether a label key is managed by dokku
func isReservedLabelKey(key string) bool {
	if strings.HasPrefix(key, dokkuManagedPrefix) {
		return true
	}

	for _, reserved := range ReservedLabelKeys {
		if key == reserved {
			return true
		}
	}

	return false
}

// isReservedAnnotationKey reports whether an annotation key is managed by dokku.
// Snippet annotations are handled separately by isSnippetAnnotationKey.
func isReservedAnnotationKey(key string) bool {
	if strings.HasPrefix(key, dokkuManagedPrefix) {
		return true
	}

	for _, reserved := range ReservedAnnotationKeys {
		if key == reserved {
			return true
		}
	}

	return false
}

// isSnippetAnnotationKey reports whether an annotation key holds ingress-nginx snippet configuration
func isSnippetAnnotationKey(key string) bool {
	return strings.HasPrefix(key, nginxIngressAnnotationPrefix) && strings.HasSuffix(key, "-snippet")
}

// validateMetadataKey checks a label or annotation key and value that a user wants to store
func validateMetadataKey(field metadataField, key string, value string, allowSnippets bool) error {
	if errs := validation.IsQualifiedName(key); len(errs) > 0 {
		return fmt.Errorf("Invalid %s key %s: %s", field.Singular, key, strings.Join(errs, "; "))
	}

	if field.Name == labelsField.Name {
		if isReservedLabelKey(key) {
			return fmt.Errorf("Label key %s is managed by dokku and cannot be set", key)
		}

		if errs := validation.IsValidLabelValue(value); len(errs) > 0 {
			return fmt.Errorf("Invalid label value for %s: %s", key, strings.Join(errs, "; "))
		}

		return nil
	}

	if isSnippetAnnotationKey(key) {
		if allowSnippets {
			return nil
		}
		return fmt.Errorf("Annotation key %s requires the global allow-snippet-annotations property to be set to true", key)
	}

	if isReservedAnnotationKey(key) {
		return fmt.Errorf("Annotation key %s is managed by dokku and cannot be set", key)
	}

	return nil
}

// globalOnlyProperties lists scheduler-k3s properties that cannot be set on an app
var globalOnlyProperties = map[string]bool{
	"allow-snippet-annotations":    true,
	"allow-unrestricted-kustomize": true,
	"token":                        true,
	"upgrade-concurrency":          true,
	"upgrade-drain":                true,
	"upgrade-window-days":          true,
	"upgrade-window-end-time":      true,
	"upgrade-window-start-time":    true,
	"upgrade-window-time-zone":     true,
}

// validateBooleanProperty checks that a property value is empty, true or false
func validateBooleanProperty(property string, value string) error {
	if value == "" || value == "true" || value == "false" {
		return nil
	}

	return fmt.Errorf("Invalid value for %s: must be true or false", property)
}

// getGlobalAllowSnippetAnnotations returns whether snippet annotations may be set
func getGlobalAllowSnippetAnnotations() bool {
	return common.PropertyGetDefault("scheduler-k3s", "--global", "allow-snippet-annotations", "false") == "true"
}

// validateStoredMetadataField checks every stored key of one metadata field for an app or the global scope
func validateStoredMetadataField(field metadataField, appName string, allowSnippets bool) error {
	properties, err := matchingMetadataProperties(field, appName, "", "")
	if err != nil {
		return err
	}

	sort.Slice(properties, func(i, j int) bool {
		return properties[i].PropertyName < properties[j].PropertyName
	})

	for _, property := range properties {
		values, err := common.PropertyMapGet("scheduler-k3s", appName, property.PropertyName)
		if err != nil {
			return fmt.Errorf("Unable to read %s: %w", field.Name, err)
		}

		keys := make([]string, 0, len(values))
		for key := range values {
			keys = append(keys, key)
		}
		sort.Strings(keys)

		for _, key := range keys {
			if err := validateMetadataKey(field, key, values[key], allowSnippets); err != nil {
				scope := "app"
				if appName == "--global" {
					scope = "global"
				}
				return fmt.Errorf("Stored %s %s %s (process-type %s, resource-type %s): %w", scope, field.Singular, key, property.ProcessType, property.ResourceType, err)
			}
		}
	}

	return nil
}

// validateStoredMetadata checks the stored labels and annotations used for an app's deploy
func validateStoredMetadata(appName string) error {
	allowSnippets := getGlobalAllowSnippetAnnotations()
	for _, scope := range []string{"--global", appName} {
		for _, field := range []metadataField{labelsField, annotationsField} {
			if err := validateStoredMetadataField(field, scope, allowSnippets); err != nil {
				return err
			}
		}
	}

	return nil
}

// validateAppDeployInputs checks the stored configuration an app deploy renders into
// kubernetes manifests, so a deploy fails before any build or rollout work is done
func validateAppDeployInputs(appName string) error {
	if err := validateStoredMetadata(appName); err != nil {
		return err
	}

	if err := validateIngressNginxProperties(appName); err != nil {
		return err
	}

	if err := validateKustomizeRootPath(getComputedKustomizeRootPath(appName)); err != nil {
		return err
	}

	return nil
}
