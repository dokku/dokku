package scheduler_k3s

import (
	"strings"
	"testing"
)

const kustomizeRenderedDeployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  annotations:
    dokku.com/managed: "true"
  labels:
    app.kubernetes.io/instance: demo-web
    app.kubernetes.io/name: web
    app.kubernetes.io/part-of: demo
  name: demo-web
  namespace: default
spec:
  replicas: 1
  selector:
    matchLabels:
      app.kubernetes.io/instance: demo-web
      app.kubernetes.io/name: web
      app.kubernetes.io/part-of: demo
  template:
    metadata:
      labels:
        app.kubernetes.io/instance: demo-web
        app.kubernetes.io/name: web
        app.kubernetes.io/part-of: demo
    spec:
      containers:
      - envFrom:
        - secretRef:
            name: config-demo
        image: dokku/demo:latest
        name: demo-web
      imagePullSecrets:
      - name: pull-secret-demo
      serviceAccountName: demo
      volumes:
      - name: data
        persistentVolumeClaim:
          claimName: demo-data
`

const kustomizeRenderedService = `apiVersion: v1
kind: Service
metadata:
  labels:
    app.kubernetes.io/instance: demo-web
    app.kubernetes.io/name: web
    app.kubernetes.io/part-of: demo
  name: demo-web
  namespace: default
spec:
  ports:
  - name: http
    port: 5000
    targetPort: 5000
  selector:
    app.kubernetes.io/instance: demo-web
    app.kubernetes.io/name: web
    app.kubernetes.io/part-of: demo
`

const kustomizeRenderedIngress = `apiVersion: networking.k8s.io/v1
kind: Ingress
metadata:
  annotations:
    dokku.com/managed: "true"
  labels:
    app.kubernetes.io/part-of: demo
  name: demo-web-demo-example-com
  namespace: default
spec:
  rules:
  - host: demo.example.com
    http:
      paths:
      - backend:
          service:
            name: demo-web
            port:
              name: http
        path: /
        pathType: Prefix
`

func kustomizeRendered() string {
	return strings.Join([]string{kustomizeRenderedDeployment, kustomizeRenderedService, kustomizeRenderedIngress}, "---\n")
}

func runKustomizeValidation(t *testing.T, output string, allowSnippets bool) (string, error) {
	t.Helper()

	result, err := validateKustomizeOutput(KustomizeValidationInput{
		AppName:       "demo",
		Namespace:     "default",
		Rendered:      []byte(kustomizeRendered()),
		Output:        []byte(output),
		AllowSnippets: allowSnippets,
	})
	return string(result), err
}

func TestValidateKustomizeOutputAllowed(t *testing.T) {
	tests := []struct {
		name   string
		output string
	}{
		{
			name:   "unchanged",
			output: kustomizeRendered(),
		},
		{
			name:   "replicas patch",
			output: strings.Replace(kustomizeRendered(), "replicas: 1", "replicas: 3", 1),
		},
		{
			name: "added configmap mounted with envFrom",
			output: strings.Replace(kustomizeRendered(), `        - secretRef:
            name: config-demo
`, `        - secretRef:
            name: config-demo
        - configMapRef:
            name: demo-extra
`, 1) + "---\n" + `apiVersion: v1
kind: ConfigMap
metadata:
  name: demo-extra
data:
  KEY: value
`,
		},
		{
			name: "added pod disruption budget",
			output: kustomizeRendered() + "---\n" + `apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: demo-web
spec:
  minAvailable: 1
  selector:
    matchLabels:
      app.kubernetes.io/part-of: demo
      app.kubernetes.io/name: web
`,
		},
		{
			name: "added hpa targeting the app deployment",
			output: kustomizeRendered() + "---\n" + `apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: demo-web
spec:
  maxReplicas: 3
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: demo-web
`,
		},
		{
			name:   "removed ingress",
			output: strings.Join([]string{kustomizeRenderedDeployment, kustomizeRenderedService}, "---\n"),
		},
		{
			name:   "custom label on the deployment",
			output: strings.Replace(kustomizeRendered(), "    app.kubernetes.io/part-of: demo\n  name: demo-web\n  namespace: default\nspec:\n  replicas", "    app.kubernetes.io/part-of: demo\n    example.com/team: payments\n  name: demo-web\n  namespace: default\nspec:\n  replicas", 1),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := runKustomizeValidation(t, tt.output, false); err != nil {
				t.Fatalf("expected output to be accepted, got %v", err)
			}
		})
	}
}

func TestValidateKustomizeOutputRejected(t *testing.T) {
	tests := []struct {
		name    string
		output  string
		wantErr string
	}{
		{
			name: "added role binding",
			output: kustomizeRendered() + "---\n" + `apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: demo
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: admin
subjects:
- kind: ServiceAccount
  name: demo
`,
			wantErr: "adding RoleBinding resources is not allowed",
		},
		{
			name: "added service",
			output: kustomizeRendered() + "---\n" + `apiVersion: v1
kind: Service
metadata:
  name: demo-extra
spec:
  selector:
    app.kubernetes.io/part-of: other
`,
			wantErr: "adding Service resources is not allowed",
		},
		{
			name:    "changed service selector",
			output:  strings.Replace(kustomizeRendered(), "  selector:\n    app.kubernetes.io/instance: demo-web\n    app.kubernetes.io/name: web\n    app.kubernetes.io/part-of: demo\n", "  selector:\n    app.kubernetes.io/instance: other-web\n    app.kubernetes.io/name: web\n    app.kubernetes.io/part-of: other\n", 1),
			wantErr: "Service demo-web: spec.selector cannot be changed",
		},
		{
			name:    "changed pod labels",
			output:  strings.Replace(kustomizeRendered(), "      labels:\n        app.kubernetes.io/instance: demo-web\n        app.kubernetes.io/name: web\n        app.kubernetes.io/part-of: demo\n", "      labels:\n        app.kubernetes.io/instance: other-web\n        app.kubernetes.io/name: web\n        app.kubernetes.io/part-of: other\n", 1),
			wantErr: "Deployment demo-web pod labels: app.kubernetes.io/part-of cannot be changed",
		},
		{
			name:    "env from a secret the app does not own",
			output:  strings.Replace(kustomizeRendered(), "            name: config-demo\n", "            name: config-demo\n        - secretRef:\n            name: config-other\n", 1),
			wantErr: "secret config-other is not part of the app",
		},
		{
			name:    "host path volume",
			output:  strings.Replace(kustomizeRendered(), "      volumes:\n", "      volumes:\n      - name: host\n        hostPath:\n          path: /\n", 1),
			wantErr: "volume host of type hostPath is not allowed",
		},
		{
			name:    "privileged container",
			output:  strings.Replace(kustomizeRendered(), "        name: demo-web\n", "        name: demo-web\n        securityContext:\n          privileged: true\n", 1),
			wantErr: "container demo-web securityContext cannot be changed",
		},
		{
			name:    "host network",
			output:  strings.Replace(kustomizeRendered(), "      serviceAccountName: demo\n", "      hostNetwork: true\n      serviceAccountName: demo\n", 1),
			wantErr: "pod hostNetwork cannot be changed",
		},
		{
			name:    "changed ingress host",
			output:  strings.Replace(kustomizeRendered(), "host: demo.example.com", "host: other.example.com", 1),
			wantErr: "hosts cannot be changed",
		},
		{
			name:    "changed namespace",
			output:  strings.Replace(kustomizeRendered(), "  name: demo-web\n  namespace: default\nspec:\n  ports", "  name: demo-web\n  namespace: other\nspec:\n  ports", 1),
			wantErr: "Service demo-web: namespace cannot be changed",
		},
		{
			name: "added pdb without app selector",
			output: kustomizeRendered() + "---\n" + `apiVersion: policy/v1
kind: PodDisruptionBudget
metadata:
  name: demo-web
spec:
  minAvailable: 1
  selector:
    matchLabels:
      app.kubernetes.io/part-of: other
`,
			wantErr: "spec.selector.matchLabels must include app.kubernetes.io/part-of: demo",
		},
		{
			name: "added configmap in another namespace",
			output: kustomizeRendered() + "---\n" + `apiVersion: v1
kind: ConfigMap
metadata:
  name: demo-extra
  namespace: other
`,
			wantErr: "must be in namespace default",
		},
		{
			name:    "added snippet annotation",
			output:  strings.Replace(kustomizeRendered(), "    dokku.com/managed: \"true\"\n  labels:\n    app.kubernetes.io/part-of: demo\n  name: demo-web-demo", "    dokku.com/managed: \"true\"\n    nginx.ingress.kubernetes.io/server-snippet: return 200;\n  labels:\n    app.kubernetes.io/part-of: demo\n  name: demo-web-demo", 1),
			wantErr: "nginx.ingress.kubernetes.io/server-snippet cannot be changed",
		},
		{
			name: "hpa targeting another deployment",
			output: kustomizeRendered() + "---\n" + `apiVersion: autoscaling/v2
kind: HorizontalPodAutoscaler
metadata:
  name: demo-web
spec:
  maxReplicas: 3
  scaleTargetRef:
    apiVersion: apps/v1
    kind: Deployment
    name: other-web
`,
			wantErr: "spec.scaleTargetRef must name one of the app's deployments",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := runKustomizeValidation(t, tt.output, false)
			if err == nil {
				t.Fatalf("expected output to be rejected")
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestValidateKustomizeOutputAllowsSnippetsWhenEnabled(t *testing.T) {
	output := strings.Replace(kustomizeRendered(), "    dokku.com/managed: \"true\"\n  labels:\n    app.kubernetes.io/part-of: demo\n  name: demo-web-demo", "    dokku.com/managed: \"true\"\n    nginx.ingress.kubernetes.io/server-snippet: return 200;\n  labels:\n    app.kubernetes.io/part-of: demo\n  name: demo-web-demo", 1)
	if _, err := runKustomizeValidation(t, output, true); err != nil {
		t.Fatalf("expected output to be accepted, got %v", err)
	}
}

func TestValidateKustomizeOutputStampsAddedResources(t *testing.T) {
	output := kustomizeRendered() + "---\n" + `apiVersion: v1
kind: ConfigMap
metadata:
  name: demo-extra
  labels:
    app.kubernetes.io/part-of: other
    example.com/team: payments
`
	result, err := runKustomizeValidation(t, output, false)
	if err != nil {
		t.Fatalf("expected output to be accepted, got %v", err)
	}

	objects, err := parseKustomizeManifests([]byte(result))
	if err != nil {
		t.Fatalf("parse result: %v", err)
	}

	for _, obj := range objects {
		if obj.GetKind() != "ConfigMap" {
			continue
		}
		if obj.GetNamespace() != "default" {
			t.Errorf("expected namespace default, got %q", obj.GetNamespace())
		}
		labels := obj.GetLabels()
		if labels["app.kubernetes.io/part-of"] != "demo" {
			t.Errorf("expected part-of demo, got %q", labels["app.kubernetes.io/part-of"])
		}
		if labels["example.com/team"] != "payments" {
			t.Errorf("expected custom label to be kept, got %v", labels)
		}
		return
	}
	t.Fatalf("configmap missing from result:\n%s", result)
}

func TestValidateKustomizeRootPath(t *testing.T) {
	for _, value := range []string{"", "config/kustomize", "deploy/kustomize", "kustomize"} {
		if err := validateKustomizeRootPath(value); err != nil {
			t.Errorf("expected %q to be accepted, got %v", value, err)
		}
	}

	for _, value := range []string{"/etc", "../other", "config/../../other", ".."} {
		if err := validateKustomizeRootPath(value); err == nil {
			t.Errorf("expected %q to be rejected", value)
		}
	}
}

// TestValidateKustomizeOutputAcceptsRenderedChart passes dokku's own rendered
// templates through unchanged, so the checks never reject a chart dokku produces.
func TestValidateKustomizeOutputAcceptsRenderedChart(t *testing.T) {
	pairs := []AppMountPair{
		{
			Entry:      storageEntryK3s("demo-pvc"),
			Attachment: storageAttachment("/data", ""),
		},
	}

	manifests := []string{
		renderProcessChart(t, "deployment.yaml", "web", ProcessValues{
			ProcessType: ProcessType_Web,
			Replicas:    1,
			Volumes:     ToProcessVolumes(pairs, "web"),
		}),
		renderProcessChart(t, "cron-job.yaml", "cron-1", ProcessValues{
			ProcessType: ProcessType_Cron,
			Replicas:    1,
			Cron: ProcessCron{
				ID:       "abc123",
				Hash:     "abc123",
				Schedule: "*/5 * * * *",
				Suffix:   "aaaaa",
			},
			Volumes: ToProcessVolumes(pairs, ""),
		}),
	}
	rendered := strings.Join(manifests, "\n---\n")

	result, err := validateKustomizeOutput(KustomizeValidationInput{
		AppName:   "demo",
		Namespace: "default",
		Rendered:  []byte(rendered),
		Output:    []byte(rendered),
	})
	if err != nil {
		t.Fatalf("expected rendered chart to be accepted, got %v\n%s", err, rendered)
	}

	objects, err := parseKustomizeManifests([]byte(result))
	if err != nil {
		t.Fatalf("parse result: %v", err)
	}
	if len(objects) < 2 {
		t.Fatalf("expected the deployment and cron job in the result, got %d objects", len(objects))
	}
}
