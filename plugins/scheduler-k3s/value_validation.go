package scheduler_k3s

import (
	"errors"
	"fmt"
	"net/mail"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"
)

// httpTriggerIntegerMetadata lists the http autoscaling trigger metadata keys
// that hold whole numbers, along with the smallest value each accepts
var httpTriggerIntegerMetadata = map[string]int{
	"concurrency_target_value":         1,
	"request_rate_granularity_seconds": 1,
	"request_rate_target_value":        1,
	"request_rate_window_seconds":      1,
	"scaledown_period_seconds":         0,
}

// triggerAuthMetadataKeyRegex matches the keys accepted for keda trigger
// authentication metadata
var triggerAuthMetadataKeyRegex = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)

// validateHttpTriggerMetadata ensures the numeric http autoscaling trigger
// metadata values are whole numbers within range
func validateHttpTriggerMetadata(metadata map[string]string) error {
	keys := make([]string, 0, len(httpTriggerIntegerMetadata))
	for key := range httpTriggerIntegerMetadata {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		value, ok := metadata[key]
		if !ok {
			continue
		}

		minimum := httpTriggerIntegerMetadata[key]
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < minimum {
			return fmt.Errorf("Invalid http trigger metadata %s: %q must be an integer of at least %d", key, value, minimum)
		}
	}

	return nil
}

// validateWorkingDir ensures an image working directory is a single absolute path
func validateWorkingDir(value string) error {
	if value == "" {
		return nil
	}

	if !path.IsAbs(value) || common.ContainsControlCharacter(value) {
		return fmt.Errorf("Invalid image working directory: %q must be an absolute path without control characters", value)
	}

	return nil
}

// validateLetsencryptEmail ensures a letsencrypt email is a plain email address
func validateLetsencryptEmail(value string) error {
	if value == "" {
		return nil
	}

	address, err := mail.ParseAddress(value)
	if err != nil || address.Address != value || address.Name != "" {
		return fmt.Errorf("Invalid letsencrypt email: %q must be a plain email address", value)
	}

	return nil
}

// validateIngressClass ensures an ingress class is a legal Kubernetes object name
func validateIngressClass(value string) error {
	if value == "" {
		return nil
	}

	if errs := validation.IsDNS1123Subdomain(value); len(errs) > 0 {
		return fmt.Errorf("Invalid ingress-class: %q, %s", value, strings.Join(errs, ", "))
	}

	return nil
}

// validateImagePullSecrets ensures an image pull secret refers to a legal Kubernetes object name
func validateImagePullSecrets(value string) error {
	if value == "" {
		return nil
	}

	if errs := validation.IsDNS1123Subdomain(value); len(errs) > 0 {
		return fmt.Errorf("Invalid image-pull-secrets: %q, %s", value, strings.Join(errs, ", "))
	}

	return nil
}

// validateNamespace ensures a namespace is a legal Kubernetes namespace name
func validateNamespace(value string) error {
	if value == "" {
		return nil
	}

	if errs := validation.IsDNS1123Label(value); len(errs) > 0 {
		return fmt.Errorf("Invalid namespace: %q, %s", value, strings.Join(errs, ", "))
	}

	return nil
}

// validateShmSize ensures a shm-size value is a Kubernetes quantity
func validateShmSize(value string) error {
	if value == "" {
		return nil
	}

	if _, err := resource.ParseQuantity(value); err != nil {
		return fmt.Errorf("Invalid shm-size: %q, %w", value, err)
	}

	return nil
}

// validateTriggerAuthType ensures a keda trigger authentication type is a legal Kubernetes name
func validateTriggerAuthType(value string) error {
	if value == "" {
		return errors.New("Missing trigger type argument")
	}

	if errs := validation.IsDNS1123Label(value); len(errs) > 0 {
		return fmt.Errorf("Invalid trigger type: %q, %s", value, strings.Join(errs, ", "))
	}

	return nil
}

// validateTriggerAuthMetadataKey ensures a keda trigger authentication metadata key
// only contains letters, digits, dashes, underscores and periods
func validateTriggerAuthMetadataKey(value string) error {
	if !triggerAuthMetadataKeyRegex.MatchString(value) {
		return fmt.Errorf("Invalid trigger metadata key: %q, must start with a letter or digit and only contain letters, digits, '-', '_' and '.'", value)
	}

	return nil
}

// routePathRegex matches the route paths accepted by proxy:route:set
var routePathRegex = regexp.MustCompile(`^(/[A-Za-z0-9._~%-]+)+$`)

// validateRoutePath ensures a route path only holds path segments made of
// unreserved and percent-encoded characters
func validateRoutePath(value string) error {
	if !routePathRegex.MatchString(value) {
		return fmt.Errorf("Invalid route path: %q", value)
	}

	return nil
}

// validatePropertyValue validates a scheduler-k3s property value that has a
// fixed format, returning nil for properties without one
func validatePropertyValue(property string, value string) error {
	switch property {
	case "image-pull-secrets":
		return validateImagePullSecrets(value)
	case "ingress-class":
		return validateIngressClass(value)
	case "letsencrypt-email-prod", "letsencrypt-email-stag":
		return validateLetsencryptEmail(value)
	case "namespace":
		return validateNamespace(value)
	case "shm-size":
		return validateShmSize(value)
	}

	return nil
}

// validateAppValues checks the values an app chart is rendered from, so that
// values stored before their format was checked are caught before rendering
func validateAppValues(values *AppValues) error {
	global := values.Global
	if err := validateWorkingDir(global.Image.WorkingDir); err != nil {
		return err
	}
	if err := validateImagePullSecrets(global.Image.ImagePullSecrets); err != nil {
		return err
	}
	if err := validateNamespace(global.Namespace); err != nil {
		return err
	}
	if err := validateIngressClass(global.Network.IngressClass); err != nil {
		return err
	}
	if err := validateLetsencryptEmail(global.Issuer.Email); err != nil {
		return err
	}
	if err := validateIngressClass(global.Issuer.IngressClass); err != nil {
		return err
	}

	for _, route := range global.Network.Routes {
		if err := validateRoutePath(route.Path); err != nil {
			return err
		}
	}

	for _, auth := range global.Keda.Authentications {
		if err := validateTriggerAuthType(auth.Type); err != nil {
			return err
		}
		for key := range auth.Secrets {
			if err := validateTriggerAuthMetadataKey(key); err != nil {
				return err
			}
		}
	}

	return nil
}
