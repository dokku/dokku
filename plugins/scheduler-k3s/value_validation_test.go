package scheduler_k3s

import (
	"testing"
)

func TestValidateHttpTriggerMetadata(t *testing.T) {
	valid := map[string]string{
		"scale_by":                         "request_rate",
		"scaledown_period_seconds":         "0",
		"request_rate_granularity_seconds": "1",
		"request_rate_target_value":        "100",
		"request_rate_window_seconds":      "60",
		"concurrency_target_value":         "100",
	}
	if err := validateHttpTriggerMetadata(valid); err != nil {
		t.Fatalf("expected valid metadata to pass, got %v", err)
	}

	cases := map[string]string{
		"scaledown_period_seconds":         "300\n---",
		"request_rate_granularity_seconds": "0",
		"request_rate_target_value":        "ten",
		"request_rate_window_seconds":      "-1",
		"concurrency_target_value":         "1.5",
	}
	for key, value := range cases {
		metadata := map[string]string{}
		for k, v := range valid {
			metadata[k] = v
		}
		metadata[key] = value
		if err := validateHttpTriggerMetadata(metadata); err == nil {
			t.Errorf("expected %s=%q to be rejected", key, value)
		}
	}
}

func TestValidateWorkingDir(t *testing.T) {
	for _, value := range []string{"", "/", "/app", "/workspace/src"} {
		if err := validateWorkingDir(value); err != nil {
			t.Errorf("expected %q to pass, got %v", value, err)
		}
	}
	for _, value := range []string{"app", "/app\nother: value", "/app\r", "/app\t"} {
		if err := validateWorkingDir(value); err == nil {
			t.Errorf("expected %q to be rejected", value)
		}
	}
}

func TestValidateLetsencryptEmail(t *testing.T) {
	for _, value := range []string{"", "user@example.com", "first.last+tag@sub.example.com"} {
		if err := validateLetsencryptEmail(value); err != nil {
			t.Errorf("expected %q to pass, got %v", value, err)
		}
	}
	for _, value := range []string{"user", "User <user@example.com>", "user@example.com\nother: value", " user@example.com"} {
		if err := validateLetsencryptEmail(value); err == nil {
			t.Errorf("expected %q to be rejected", value)
		}
	}
}

func TestValidateIngressClass(t *testing.T) {
	for _, value := range []string{"", "nginx", "traefik", "nginx-internal"} {
		if err := validateIngressClass(value); err != nil {
			t.Errorf("expected %q to pass, got %v", value, err)
		}
	}
	for _, value := range []string{"Nginx", "nginx class", "nginx\nother: value"} {
		if err := validateIngressClass(value); err == nil {
			t.Errorf("expected %q to be rejected", value)
		}
	}
}

func TestValidateKubernetesNames(t *testing.T) {
	if err := validateImagePullSecrets("registry.example-com"); err != nil {
		t.Errorf("expected image pull secret to pass, got %v", err)
	}
	if err := validateImagePullSecrets("secret\nother"); err == nil {
		t.Error("expected image pull secret with a newline to be rejected")
	}
	if err := validateNamespace("my-namespace"); err != nil {
		t.Errorf("expected namespace to pass, got %v", err)
	}
	for _, value := range []string{"my.namespace", "Namespace", "ns\nother"} {
		if err := validateNamespace(value); err == nil {
			t.Errorf("expected namespace %q to be rejected", value)
		}
	}
}

func TestValidateShmSize(t *testing.T) {
	for _, value := range []string{"", "64Mi", "1G", "512"} {
		if err := validateShmSize(value); err != nil {
			t.Errorf("expected %q to pass, got %v", value, err)
		}
	}
	for _, value := range []string{"lots", "64Mi\nother: value"} {
		if err := validateShmSize(value); err == nil {
			t.Errorf("expected %q to be rejected", value)
		}
	}
}

func TestValidateTriggerAuth(t *testing.T) {
	for _, value := range []string{"prometheus", "aws-sqs-queue"} {
		if err := validateTriggerAuthType(value); err != nil {
			t.Errorf("expected trigger type %q to pass, got %v", value, err)
		}
	}
	for _, value := range []string{"", "Prometheus", "type\nother"} {
		if err := validateTriggerAuthType(value); err == nil {
			t.Errorf("expected trigger type %q to be rejected", value)
		}
	}

	for _, value := range []string{"host", "awsAccessKeyID", "tls.crt", "user_name"} {
		if err := validateTriggerAuthMetadataKey(value); err != nil {
			t.Errorf("expected metadata key %q to pass, got %v", value, err)
		}
	}
	for _, value := range []string{"", "-key", "key: value", "key\nother"} {
		if err := validateTriggerAuthMetadataKey(value); err == nil {
			t.Errorf("expected metadata key %q to be rejected", value)
		}
	}
}

func TestValidateRoutePath(t *testing.T) {
	for _, value := range []string{"/api", "/api/v0", "/a.b~c", "/%20x"} {
		if err := validateRoutePath(value); err != nil {
			t.Errorf("expected %q to pass, got %v", value, err)
		}
	}
	for _, value := range []string{"", "/", "api", "/api/", "//api", "/a`b", "/a b", "/a;b", "/a{b}", "/a\nb"} {
		if err := validateRoutePath(value); err == nil {
			t.Errorf("expected %q to be rejected", value)
		}
	}
}

func TestValidatePropertyValue(t *testing.T) {
	if err := validatePropertyValue("letsencrypt-email-prod", "not-an-email"); err == nil {
		t.Error("expected an invalid letsencrypt email to be rejected")
	}
	if err := validatePropertyValue("shm-size", "big"); err == nil {
		t.Error("expected an invalid shm-size to be rejected")
	}
	if err := validatePropertyValue("deploy-timeout", "anything"); err != nil {
		t.Errorf("expected properties without a format to pass, got %v", err)
	}
}

func TestValidateAppValues(t *testing.T) {
	valid := func() *AppValues {
		return &AppValues{
			Global: GlobalValues{
				AppName:   "myapp",
				Namespace: "myapp",
				Image: GlobalImage{
					WorkingDir: "/app",
				},
				Network: GlobalNetwork{
					IngressClass: "nginx",
					Routes:       []GlobalRoute{{Path: "/api", Process: "api"}},
				},
				Keda: GlobalKedaValues{
					Authentications: map[string]KedaAuthentication{
						"prometheus": {Type: "prometheus", Secrets: map[string]string{"host": "aG9zdA=="}},
					},
				},
			},
		}
	}

	if err := validateAppValues(valid()); err != nil {
		t.Fatalf("expected valid values to pass, got %v", err)
	}

	mutations := map[string]func(*AppValues){
		"working dir":   func(v *AppValues) { v.Global.Image.WorkingDir = "/app\nother: value" },
		"namespace":     func(v *AppValues) { v.Global.Namespace = "ns\nother" },
		"pull secret":   func(v *AppValues) { v.Global.Image.ImagePullSecrets = "secret\nother" },
		"ingress class": func(v *AppValues) { v.Global.Network.IngressClass = "nginx\nother" },
		"issuer email":  func(v *AppValues) { v.Global.Issuer.Email = "user@example.com\nother" },
		"route path":    func(v *AppValues) { v.Global.Network.Routes[0].Path = "/api`) || Host(`other" },
		"trigger type": func(v *AppValues) {
			v.Global.Keda.Authentications["prometheus"] = KedaAuthentication{Type: "type\nother"}
		},
		"trigger key": func(v *AppValues) {
			v.Global.Keda.Authentications["prometheus"] = KedaAuthentication{Type: "prometheus", Secrets: map[string]string{"key: value": ""}}
		},
	}
	for name, mutate := range mutations {
		values := valid()
		mutate(values)
		if err := validateAppValues(values); err == nil {
			t.Errorf("expected invalid %s to be rejected", name)
		}
	}
}
