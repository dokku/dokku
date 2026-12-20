package scheduler_k3s

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"

	"gopkg.in/yaml.v3"
)

// chartGatewayOverlay returns the values merged over a chart's values file
// when the ingress class uses the Gateway API, empty when the chart has none
func chartGatewayOverlay(chart HelmChart) (map[string]interface{}, error) {
	overlay := map[string]interface{}{}
	contents, err := templates.ReadFile(fmt.Sprintf("templates/helm-config/%s.gateway.yaml", chart.ReleaseName))
	if errors.Is(err, os.ErrNotExist) {
		return overlay, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Error reading gateway values file %s: %w", chart.ReleaseName, err)
	}

	if err := yaml.Unmarshal(contents, &overlay); err != nil {
		return nil, fmt.Errorf("Error unmarshalling gateway values file %s: %w", chart.ReleaseName, err)
	}
	return overlay, nil
}

// gatewayValuesChanged reports whether the values at any path the chart's
// gateway overlay sets differ between the deployed release and the values
// planned for it. The paths are compared whatever the ingress class is, so
// that moving away from a Gateway API class counts as a change too.
func gatewayValuesChanged(chart HelmChart, deployed Release, planned func(chart HelmChart) (map[string]interface{}, error)) (bool, error) {
	overlay, err := chartGatewayOverlay(chart)
	if err != nil || len(overlay) == 0 {
		return false, err
	}

	values, err := planned(chart)
	if err != nil {
		return false, err
	}

	for _, path := range valuePaths(overlay) {
		same, err := sameValue(valueAtPath(deployed.Values, path), valueAtPath(values, path))
		if err != nil {
			return false, fmt.Errorf("Unable to compare the values of chart %s: %w", chart.ReleaseName, err)
		}
		if !same {
			return true, nil
		}
	}
	return false, nil
}

// valuePaths returns the path of every value in values that is not a map
func valuePaths(values map[string]interface{}) [][]string {
	paths := [][]string{}
	for key, value := range values {
		nested, ok := value.(map[string]interface{})
		if !ok {
			paths = append(paths, []string{key})
			continue
		}
		for _, path := range valuePaths(nested) {
			paths = append(paths, append([]string{key}, path...))
		}
	}
	return paths
}

// valueAtPath returns the value at path, or nil when it is not set
func valueAtPath(values map[string]interface{}, path []string) interface{} {
	var current interface{} = values
	for _, key := range path {
		nested, ok := current.(map[string]interface{})
		if !ok {
			return nil
		}
		current = nested[key]
	}
	return current
}

// sameValue compares two values as JSON, as the values of a deployed release
// are decoded from JSON while planned values are decoded from YAML
func sameValue(a interface{}, b interface{}) (bool, error) {
	normalized := make([]interface{}, 2)
	for i, value := range []interface{}{a, b} {
		encoded, err := json.Marshal(value)
		if err != nil {
			return false, err
		}
		if err := json.Unmarshal(encoded, &normalized[i]); err != nil {
			return false, err
		}
	}
	return reflect.DeepEqual(normalized[0], normalized[1]), nil
}
