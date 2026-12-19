package scheduler_k3s

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	k8syaml "k8s.io/apimachinery/pkg/util/yaml"
	"sigs.k8s.io/yaml"
)

// KustomizeAddableKinds lists the kinds a kustomization may add to an app's rendered chart
var KustomizeAddableKinds = map[string]bool{
	"ConfigMap":               true,
	"HorizontalPodAutoscaler": true,
	"NetworkPolicy":           true,
	"PodDisruptionBudget":     true,
	"Secret":                  true,
	"ServiceMonitor":          true,
}

// kustomizeVolumeTypes lists the pod volume types a kustomization may add
var kustomizeVolumeTypes = map[string]bool{
	"configMap":             true,
	"emptyDir":              true,
	"persistentVolumeClaim": true,
	"projected":             true,
	"secret":                true,
}

// KustomizeValidationInput is the input for validateKustomizeOutput
type KustomizeValidationInput struct {
	// AppName is the name of the app the chart was rendered for
	AppName string

	// Namespace is the namespace the app is deployed into
	Namespace string

	// Rendered is the chart output before kustomize ran
	Rendered []byte

	// Output is the kustomize output
	Output []byte

	// AllowSnippets is whether ingress-nginx snippet annotations may be changed
	AllowSnippets bool
}

// kustomizeObjectKey identifies a resource independent of its namespace
func kustomizeObjectKey(obj *unstructured.Unstructured) string {
	return fmt.Sprintf("%s/%s/%s", obj.GroupVersionKind().Group, obj.GetKind(), obj.GetName())
}

// kustomizeObjectName returns a readable name for a resource in error messages
func kustomizeObjectName(obj *unstructured.Unstructured) string {
	return fmt.Sprintf("%s %s", obj.GetKind(), obj.GetName())
}

// parseKustomizeManifests decodes a multi-document manifest into resources
func parseKustomizeManifests(manifest []byte) ([]*unstructured.Unstructured, error) {
	decoder := k8syaml.NewYAMLOrJSONDecoder(bytes.NewReader(manifest), 4096)
	objects := []*unstructured.Unstructured{}
	for {
		raw := map[string]interface{}{}
		if err := decoder.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, fmt.Errorf("Unable to parse manifest: %w", err)
		}
		if len(raw) == 0 {
			continue
		}

		obj := &unstructured.Unstructured{Object: raw}
		if obj.GetKind() == "List" {
			items, _, _ := unstructured.NestedSlice(raw, "items")
			for _, item := range items {
				if m, ok := item.(map[string]interface{}); ok {
					objects = append(objects, &unstructured.Unstructured{Object: m})
				}
			}
			continue
		}
		objects = append(objects, obj)
	}

	return objects, nil
}

// validateKustomizeOutput checks that a kustomization only changes what an app may
// change in its own rendered chart, and returns the output with every added resource
// placed in the app namespace and labelled as part of the app
func validateKustomizeOutput(input KustomizeValidationInput) ([]byte, error) {
	rendered, err := parseKustomizeManifests(input.Rendered)
	if err != nil {
		return nil, err
	}
	output, err := parseKustomizeManifests(input.Output)
	if err != nil {
		return nil, err
	}

	renderedByKey := map[string]*unstructured.Unstructured{}
	for _, obj := range rendered {
		renderedByKey[kustomizeObjectKey(obj)] = obj
	}

	refs := collectPodReferences(rendered)
	addedNames := map[string]map[string]bool{"ConfigMap": {}, "Secret": {}}
	deploymentNames := map[string]bool{}
	for _, obj := range output {
		if obj.GetKind() == "Deployment" {
			deploymentNames[obj.GetName()] = true
		}
		if _, ok := renderedByKey[kustomizeObjectKey(obj)]; ok {
			continue
		}
		if names, ok := addedNames[obj.GetKind()]; ok && obj.GroupVersionKind().Group == "" {
			names[obj.GetName()] = true
		}
	}
	for name := range addedNames["ConfigMap"] {
		refs.configMaps[name] = true
	}
	for name := range addedNames["Secret"] {
		refs.secrets[name] = true
	}

	errs := []string{}
	for _, obj := range output {
		original, ok := renderedByKey[kustomizeObjectKey(obj)]
		if ok {
			errs = append(errs, validateKustomizeChangedObject(input, original, obj, refs)...)
			continue
		}

		errs = append(errs, validateKustomizeAddedObject(input, obj, deploymentNames)...)
	}

	if len(errs) > 0 {
		return nil, fmt.Errorf("Kustomize output is not allowed:\n%s", strings.Join(errs, "\n"))
	}

	documents := make([][]byte, 0, len(output))
	for _, obj := range output {
		document, err := yaml.Marshal(obj.Object)
		if err != nil {
			return nil, fmt.Errorf("Unable to serialize kustomize output: %w", err)
		}
		documents = append(documents, document)
	}

	return bytes.Join(documents, []byte("---\n")), nil
}

// validateKustomizeChangedObject checks a resource dokku rendered against its kustomized form
func validateKustomizeChangedObject(input KustomizeValidationInput, original *unstructured.Unstructured, obj *unstructured.Unstructured, refs podReferences) []string {
	name := kustomizeObjectName(obj)
	errs := []string{}

	if normalizedNamespace(original.GetNamespace(), input.Namespace) != normalizedNamespace(obj.GetNamespace(), input.Namespace) {
		errs = append(errs, fmt.Sprintf("%s: namespace cannot be changed", name))
	}

	errs = append(errs, compareManagedKeys(name+" labels", original.GetLabels(), obj.GetLabels(), isReservedLabelKey)...)
	errs = append(errs, compareManagedKeys(name+" annotations", original.GetAnnotations(), obj.GetAnnotations(), isReservedAnnotationKey)...)
	if !input.AllowSnippets {
		errs = append(errs, compareManagedKeys(name+" annotations", original.GetAnnotations(), obj.GetAnnotations(), isSnippetAnnotationKey)...)
	}

	lockedFields := map[string][][]string{
		"BackendTrafficPolicy": {{"spec", "targetRef"}, {"spec", "targetRefs"}, {"spec", "targetSelectors"}},
		"Certificate":          {{"spec", "dnsNames"}},
		"Deployment":           {{"spec", "selector"}},
		"HTTPRoute":            {{"spec", "parentRefs"}, {"spec", "hostnames"}, {"spec", "rules"}},
		"HTTPScaledObject":     {{"spec", "hosts"}, {"spec", "pathPrefixes"}, {"spec", "scaleTargetRef"}},
		"IngressRoute":         {{"spec", "routes"}},
		"ListenerSet":          {{"spec", "parentRef"}, {"spec", "listeners"}},
		"ReferenceGrant":       {{"spec"}},
		"ScaledObject":         {{"spec", "scaleTargetRef"}},
		"Service":              {{"spec", "selector"}, {"spec", "type"}, {"spec", "externalIPs"}, {"spec", "externalName"}},
	}
	for _, path := range lockedFields[obj.GetKind()] {
		if obj.GetKind() == "IngressRoute" {
			if !reflect.DeepEqual(ingressRouteMatches(original), ingressRouteMatches(obj)) {
				errs = append(errs, fmt.Sprintf("%s: spec.routes match rules cannot be changed", name))
			}
			continue
		}
		if obj.GetKind() == "HTTPRoute" && path[1] == "rules" {
			if !reflect.DeepEqual(httpRouteMatches(original), httpRouteMatches(obj)) {
				errs = append(errs, fmt.Sprintf("%s: spec.rules matches cannot be changed", name))
			}
			continue
		}
		if !nestedFieldEqual(original.Object, obj.Object, path...) {
			errs = append(errs, fmt.Sprintf("%s: %s cannot be changed", name, strings.Join(path, ".")))
		}
	}

	if obj.GetKind() == "Ingress" && !reflect.DeepEqual(ingressHosts(original), ingressHosts(obj)) {
		errs = append(errs, fmt.Sprintf("%s: hosts cannot be changed", name))
	}

	if path := podTemplatePath(obj.GetKind()); path != nil {
		originalTemplate, _, _ := unstructured.NestedMap(original.Object, path...)
		template, _, _ := unstructured.NestedMap(obj.Object, path...)
		errs = append(errs, validateKustomizePodTemplate(name, originalTemplate, template, refs, input.AllowSnippets)...)
	}

	return errs
}

// validateKustomizeAddedObject checks a resource that the kustomization added and
// places it in the app namespace labelled as part of the app
func validateKustomizeAddedObject(input KustomizeValidationInput, obj *unstructured.Unstructured, deploymentNames map[string]bool) []string {
	name := kustomizeObjectName(obj)
	if !KustomizeAddableKinds[obj.GetKind()] {
		return []string{fmt.Sprintf("%s: adding %s resources is not allowed", name, obj.GetKind())}
	}

	errs := []string{}
	if namespace := obj.GetNamespace(); namespace != "" && namespace != input.Namespace {
		errs = append(errs, fmt.Sprintf("%s: must be in namespace %s", name, input.Namespace))
	}
	obj.SetNamespace(input.Namespace)

	labels := map[string]string{}
	for key, value := range obj.GetLabels() {
		if !isReservedLabelKey(key) {
			labels[key] = value
		}
	}
	labels["app.kubernetes.io/part-of"] = input.AppName
	obj.SetLabels(labels)

	if !input.AllowSnippets {
		for key := range obj.GetAnnotations() {
			if isSnippetAnnotationKey(key) {
				errs = append(errs, fmt.Sprintf("%s: annotation %s is not allowed", name, key))
			}
		}
	}

	selectorPaths := map[string][]string{
		"NetworkPolicy":       {"spec", "podSelector", "matchLabels"},
		"PodDisruptionBudget": {"spec", "selector", "matchLabels"},
		"ServiceMonitor":      {"spec", "selector", "matchLabels"},
	}
	if path, ok := selectorPaths[obj.GetKind()]; ok {
		matchLabels, _, _ := unstructured.NestedStringMap(obj.Object, path...)
		if matchLabels["app.kubernetes.io/part-of"] != input.AppName {
			errs = append(errs, fmt.Sprintf("%s: %s must include app.kubernetes.io/part-of: %s", name, strings.Join(path, "."), input.AppName))
		}
	}

	switch obj.GetKind() {
	case "ServiceMonitor":
		if namespaceSelector, found, _ := unstructured.NestedMap(obj.Object, "spec", "namespaceSelector"); found && len(namespaceSelector) > 0 {
			matchNames, _, _ := unstructured.NestedStringSlice(namespaceSelector, "matchNames")
			any, _, _ := unstructured.NestedBool(namespaceSelector, "any")
			if any || len(matchNames) != 1 || matchNames[0] != input.Namespace {
				errs = append(errs, fmt.Sprintf("%s: spec.namespaceSelector may only select namespace %s", name, input.Namespace))
			}
		}
	case "HorizontalPodAutoscaler":
		kind, _, _ := unstructured.NestedString(obj.Object, "spec", "scaleTargetRef", "kind")
		target, _, _ := unstructured.NestedString(obj.Object, "spec", "scaleTargetRef", "name")
		if kind != "Deployment" || !deploymentNames[target] {
			errs = append(errs, fmt.Sprintf("%s: spec.scaleTargetRef must name one of the app's deployments", name))
		}
	}

	return errs
}

// validateKustomizePodTemplate checks a kustomized pod template against the one dokku rendered
func validateKustomizePodTemplate(name string, original map[string]interface{}, template map[string]interface{}, refs podReferences, allowSnippets bool) []string {
	errs := []string{}

	originalLabels, _, _ := unstructured.NestedStringMap(original, "metadata", "labels")
	labels, _, _ := unstructured.NestedStringMap(template, "metadata", "labels")
	errs = append(errs, compareManagedKeys(name+" pod labels", originalLabels, labels, isReservedLabelKey)...)

	originalAnnotations, _, _ := unstructured.NestedStringMap(original, "metadata", "annotations")
	annotations, _, _ := unstructured.NestedStringMap(template, "metadata", "annotations")
	errs = append(errs, compareManagedKeys(name+" pod annotations", originalAnnotations, annotations, isReservedAnnotationKey)...)
	if !allowSnippets {
		errs = append(errs, compareManagedKeys(name+" pod annotations", originalAnnotations, annotations, isSnippetAnnotationKey)...)
	}

	originalSpec, _, _ := unstructured.NestedMap(original, "spec")
	spec, _, _ := unstructured.NestedMap(template, "spec")

	for _, field := range []string{"securityContext", "hostNetwork", "hostPID", "hostIPC", "serviceAccountName", "serviceAccount"} {
		if !nestedFieldEqual(originalSpec, spec, field) {
			errs = append(errs, fmt.Sprintf("%s: pod %s cannot be changed", name, field))
		}
	}

	var defaultContainerSecurityContext interface{}
	if containers, _, _ := unstructured.NestedSlice(originalSpec, "containers"); len(containers) > 0 {
		if container, ok := containers[0].(map[string]interface{}); ok {
			defaultContainerSecurityContext = container["securityContext"]
		}
	}
	originalContainerSecurityContexts := map[string]interface{}{}
	for _, field := range []string{"initContainers", "containers"} {
		containers, _, _ := unstructured.NestedSlice(originalSpec, field)
		for _, entry := range containers {
			if container, ok := entry.(map[string]interface{}); ok {
				containerName, _ := container["name"].(string)
				originalContainerSecurityContexts[containerName] = container["securityContext"]
			}
		}
	}
	for _, field := range []string{"initContainers", "containers", "ephemeralContainers"} {
		containers, _, _ := unstructured.NestedSlice(spec, field)
		for _, entry := range containers {
			container, ok := entry.(map[string]interface{})
			if !ok {
				continue
			}
			containerName, _ := container["name"].(string)
			expected, found := originalContainerSecurityContexts[containerName]
			if !found {
				expected = defaultContainerSecurityContext
			}
			if !reflect.DeepEqual(expected, container["securityContext"]) {
				errs = append(errs, fmt.Sprintf("%s: container %s securityContext cannot be changed", name, containerName))
			}
		}
	}

	originalVolumes, _, _ := unstructured.NestedSlice(originalSpec, "volumes")
	volumes, _, _ := unstructured.NestedSlice(spec, "volumes")
	for _, entry := range volumes {
		volume, ok := entry.(map[string]interface{})
		if !ok {
			continue
		}
		volumeName, _ := volume["name"].(string)
		volumeType := podVolumeType(volume)
		if kustomizeVolumeTypes[volumeType] {
			continue
		}

		matched := false
		for _, originalEntry := range originalVolumes {
			if reflect.DeepEqual(originalEntry, entry) {
				matched = true
				break
			}
		}
		if !matched {
			errs = append(errs, fmt.Sprintf("%s: volume %s of type %s is not allowed", name, volumeName, volumeType))
		}
	}

	used := newPodReferences()
	addPodSpecReferences(spec, used)
	errs = append(errs, unownedReferences(name, "secret", used.secrets, refs.secrets)...)
	errs = append(errs, unownedReferences(name, "configMap", used.configMaps, refs.configMaps)...)
	errs = append(errs, unownedReferences(name, "persistentVolumeClaim", used.claims, refs.claims)...)

	return errs
}

// podReferences holds the names of objects that pod specs refer to
type podReferences struct {
	secrets    map[string]bool
	configMaps map[string]bool
	claims     map[string]bool
}

func newPodReferences() podReferences {
	return podReferences{
		secrets:    map[string]bool{},
		configMaps: map[string]bool{},
		claims:     map[string]bool{},
	}
}

// collectPodReferences gathers every object name the rendered pod templates refer to
func collectPodReferences(objects []*unstructured.Unstructured) podReferences {
	refs := newPodReferences()
	for _, obj := range objects {
		path := podTemplatePath(obj.GetKind())
		if path == nil {
			continue
		}
		spec, _, _ := unstructured.NestedMap(obj.Object, append(path, "spec")...)
		addPodSpecReferences(spec, refs)
	}

	return refs
}

// addPodSpecReferences records the secrets, configMaps and claims a pod spec refers to
func addPodSpecReferences(spec map[string]interface{}, refs podReferences) {
	if spec == nil {
		return
	}

	pullSecrets, _, _ := unstructured.NestedSlice(spec, "imagePullSecrets")
	for _, entry := range pullSecrets {
		if m, ok := entry.(map[string]interface{}); ok {
			if name, ok := m["name"].(string); ok {
				refs.secrets[name] = true
			}
		}
	}

	volumes, _, _ := unstructured.NestedSlice(spec, "volumes")
	for _, entry := range volumes {
		volume, ok := entry.(map[string]interface{})
		if !ok {
			continue
		}
		if name, found, _ := unstructured.NestedString(volume, "secret", "secretName"); found {
			refs.secrets[name] = true
		}
		if name, found, _ := unstructured.NestedString(volume, "configMap", "name"); found {
			refs.configMaps[name] = true
		}
		if name, found, _ := unstructured.NestedString(volume, "persistentVolumeClaim", "claimName"); found {
			refs.claims[name] = true
		}
		sources, _, _ := unstructured.NestedSlice(volume, "projected", "sources")
		for _, sourceEntry := range sources {
			source, ok := sourceEntry.(map[string]interface{})
			if !ok {
				continue
			}
			if name, found, _ := unstructured.NestedString(source, "secret", "name"); found {
				refs.secrets[name] = true
			}
			if name, found, _ := unstructured.NestedString(source, "configMap", "name"); found {
				refs.configMaps[name] = true
			}
		}
	}

	for _, field := range []string{"initContainers", "containers", "ephemeralContainers"} {
		containers, _, _ := unstructured.NestedSlice(spec, field)
		for _, entry := range containers {
			container, ok := entry.(map[string]interface{})
			if !ok {
				continue
			}
			envFrom, _, _ := unstructured.NestedSlice(container, "envFrom")
			for _, sourceEntry := range envFrom {
				source, ok := sourceEntry.(map[string]interface{})
				if !ok {
					continue
				}
				if name, found, _ := unstructured.NestedString(source, "secretRef", "name"); found {
					refs.secrets[name] = true
				}
				if name, found, _ := unstructured.NestedString(source, "configMapRef", "name"); found {
					refs.configMaps[name] = true
				}
			}
			env, _, _ := unstructured.NestedSlice(container, "env")
			for _, varEntry := range env {
				envVar, ok := varEntry.(map[string]interface{})
				if !ok {
					continue
				}
				if name, found, _ := unstructured.NestedString(envVar, "valueFrom", "secretKeyRef", "name"); found {
					refs.secrets[name] = true
				}
				if name, found, _ := unstructured.NestedString(envVar, "valueFrom", "configMapKeyRef", "name"); found {
					refs.configMaps[name] = true
				}
			}
		}
	}
}

// unownedReferences lists the referenced names that the app does not own
func unownedReferences(name string, kind string, used map[string]bool, owned map[string]bool) []string {
	names := []string{}
	for ref := range used {
		if !owned[ref] {
			names = append(names, ref)
		}
	}
	sort.Strings(names)

	errs := []string{}
	for _, ref := range names {
		errs = append(errs, fmt.Sprintf("%s: %s %s is not part of the app", name, kind, ref))
	}
	return errs
}

// podTemplatePath returns the path to the pod template of a workload kind dokku renders
func podTemplatePath(kind string) []string {
	switch kind {
	case "Deployment":
		return []string{"spec", "template"}
	case "CronJob":
		return []string{"spec", "jobTemplate", "spec", "template"}
	}

	return nil
}

// podVolumeType returns the source type of a pod volume
func podVolumeType(volume map[string]interface{}) string {
	for key := range volume {
		if key != "name" {
			return key
		}
	}
	return ""
}

// compareManagedKeys reports managed keys that were added, removed or changed
func compareManagedKeys(scope string, original map[string]string, changed map[string]string, managed func(string) bool) []string {
	keys := map[string]bool{}
	for key := range original {
		keys[key] = true
	}
	for key := range changed {
		keys[key] = true
	}

	sorted := []string{}
	for key := range keys {
		if managed(key) {
			sorted = append(sorted, key)
		}
	}
	sort.Strings(sorted)

	errs := []string{}
	for _, key := range sorted {
		originalValue, originalFound := original[key]
		value, found := changed[key]
		if originalFound != found || originalValue != value {
			errs = append(errs, fmt.Sprintf("%s: %s cannot be changed", scope, key))
		}
	}
	return errs
}

// nestedFieldEqual reports whether a field is identical in two objects
func nestedFieldEqual(original map[string]interface{}, changed map[string]interface{}, path ...string) bool {
	originalValue, originalFound, _ := unstructured.NestedFieldNoCopy(original, path...)
	value, found, _ := unstructured.NestedFieldNoCopy(changed, path...)
	return originalFound == found && reflect.DeepEqual(originalValue, value)
}

// normalizedNamespace returns the namespace a resource lands in
func normalizedNamespace(namespace string, defaultNamespace string) string {
	if namespace == "" {
		return defaultNamespace
	}
	return namespace
}

// ingressHosts returns the sorted rule and tls hosts of an ingress
func ingressHosts(obj *unstructured.Unstructured) []string {
	hosts := []string{}
	rules, _, _ := unstructured.NestedSlice(obj.Object, "spec", "rules")
	for _, entry := range rules {
		if rule, ok := entry.(map[string]interface{}); ok {
			if host, ok := rule["host"].(string); ok {
				hosts = append(hosts, "rule:"+host)
			}
		}
	}
	tls, _, _ := unstructured.NestedSlice(obj.Object, "spec", "tls")
	for _, entry := range tls {
		if item, ok := entry.(map[string]interface{}); ok {
			tlsHosts, _, _ := unstructured.NestedStringSlice(item, "hosts")
			for _, host := range tlsHosts {
				hosts = append(hosts, "tls:"+host)
			}
		}
	}
	sort.Strings(hosts)
	return hosts
}

// ingressRouteMatches returns the sorted route match rules of a traefik IngressRoute
func ingressRouteMatches(obj *unstructured.Unstructured) []string {
	matches := []string{}
	routes, _, _ := unstructured.NestedSlice(obj.Object, "spec", "routes")
	for _, entry := range routes {
		if route, ok := entry.(map[string]interface{}); ok {
			if match, ok := route["match"].(string); ok {
				matches = append(matches, match)
			}
		}
	}
	sort.Strings(matches)
	return matches
}

// httpRouteMatches returns the matches of every rule of an HTTPRoute
func httpRouteMatches(obj *unstructured.Unstructured) []interface{} {
	matches := []interface{}{}
	rules, _, _ := unstructured.NestedSlice(obj.Object, "spec", "rules")
	for _, entry := range rules {
		rule, _ := entry.(map[string]interface{})
		matches = append(matches, rule["matches"])
	}
	return matches
}

// getGlobalAllowUnrestrictedKustomize returns whether kustomize output checks are skipped
func getGlobalAllowUnrestrictedKustomize() bool {
	return common.PropertyGetDefault("scheduler-k3s", "--global", "allow-unrestricted-kustomize", "false") == "true"
}

// validateKustomizeRootPath checks that a kustomize root path stays within the app source
func validateKustomizeRootPath(value string) error {
	if value == "" {
		return nil
	}

	if filepath.IsAbs(value) {
		return fmt.Errorf("Invalid kustomize-root-path %s: must be a relative path", value)
	}

	for _, segment := range strings.Split(filepath.ToSlash(value), "/") {
		if segment == ".." {
			return fmt.Errorf("Invalid kustomize-root-path %s: must not contain ..", value)
		}
	}

	return nil
}
