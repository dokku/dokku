package scheduler_k3s

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/storage"
)

func TestNormalizeAppVersion(t *testing.T) {
	cases := map[string]string{
		"":                       "",
		"v3.8.0":                 "3.8.0",
		"2.10.6":                 "2.10.6",
		"0.54.0-distroless-libc": "0.54.0-distroless-libc",
		"latest":                 "",
		"v1.15":                  "",
	}

	for input, want := range cases {
		if got := normalizeAppVersion(input); got != want {
			t.Errorf("normalizeAppVersion(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestSystemChartValues(t *testing.T) {
	charts := []HelmChart{{ReleaseName: "traefik"}, {ReleaseName: "keda"}, {ReleaseName: "vector"}}
	releases := map[string]Release{
		"traefik": {Name: "traefik", Version: "43.1.0", AppVersion: "v3.8.0"},
		"vector":  {Name: "vector", Version: "0.63.0", AppVersion: "nightly"},
	}

	got := systemChartValues(charts, releases)
	want := map[string]SystemChartValues{
		"traefik": {AppVersion: "3.8.0", Installed: true, Version: "43.1.0"},
		"keda":    {Installed: false},
		"vector":  {AppVersion: "", Installed: true, Version: "0.63.0"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("systemChartValues = %#v, want %#v", got, want)
	}
}

// requirementValues builds app values for requirement tests
func requirementValues(ingressClass string, process ProcessValues) *AppValues {
	return &AppValues{
		Global: GlobalValues{
			AppName: "myapp",
			Network: GlobalNetwork{IngressClass: ingressClass},
		},
		Processes: map[string]ProcessValues{"web": process},
	}
}

// requirementAPIs flattens the requirements for comparison
func requirementAPIs(requirements []SystemRequirement) []string {
	out := []string{}
	for _, requirement := range requirements {
		out = append(out, requirement.key())
	}
	return out
}

func TestSystemChartRequirements(t *testing.T) {
	domains := []ProcessDomains{{Name: "app.example.com"}}
	tls := ProcessTls{Enabled: true}

	cases := []struct {
		name   string
		values *AppValues
		mounts []AppMountPair
		want   []string
	}{
		{
			name:   "an app without domains needs nothing",
			values: requirementValues("nginx", ProcessValues{}),
			want:   []string{},
		},
		{
			name:   "nginx domains need the nginx ingress class",
			values: requirementValues("nginx", ProcessValues{Web: ProcessWeb{Domains: domains}}),
			want:   []string{"|nginx|"},
		},
		{
			name:   "traefik domains need the traefik CRDs",
			values: requirementValues("traefik", ProcessValues{Web: ProcessWeb{Domains: domains}}),
			want:   []string{"traefik.io/v1alpha1,traefik.containo.us/v1alpha1||"},
		},
		{
			name:   "letsencrypt certificates need cert-manager",
			values: requirementValues("nginx", ProcessValues{Web: ProcessWeb{Domains: domains, TLS: tls}}),
			want:   []string{"|nginx|", "cert-manager.io/v1||"},
		},
		{
			name:   "imported certificates do not need cert-manager",
			values: requirementValues("nginx", ProcessValues{Web: ProcessWeb{Domains: domains, TLS: ProcessTls{Enabled: true, UseImportedCert: true}}}),
			want:   []string{"|nginx|"},
		},
		{
			name: "keda autoscaling needs keda",
			values: requirementValues("nginx", ProcessValues{Autoscaling: ProcessAutoscaling{
				Enabled: true,
				Type:    "keda",
			}}),
			want: []string{"keda.sh/v1alpha1||"},
		},
		{
			name: "http autoscaling needs the http add-on",
			values: requirementValues("nginx", ProcessValues{Autoscaling: ProcessAutoscaling{
				Enabled:     true,
				Type:        "keda",
				HttpTrigger: ProcessAutoscalingTrigger{Type: "http"},
			}}),
			want: []string{"keda.sh/v1alpha1||", "http.keda.sh/v1alpha1||"},
		},
		{
			name:   "mounted storage needs its storage class",
			values: requirementValues("nginx", ProcessValues{}),
			mounts: []AppMountPair{
				{Entry: &storage.Entry{StorageClass: "longhorn"}},
				{Entry: &storage.Entry{StorageClass: "longhorn"}},
				{Entry: &storage.Entry{}},
				{},
			},
			want: []string{"||longhorn"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := requirementAPIs(systemChartRequirements(tc.values, tc.mounts))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("requirements = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestSystemChartRequirementsIncludesAppIssuer(t *testing.T) {
	values := requirementValues("nginx", ProcessValues{})
	values.Global.Issuer.Enabled = true

	got := requirementAPIs(systemChartRequirements(values, nil))
	if !reflect.DeepEqual(got, []string{"cert-manager.io/v1||"}) {
		t.Errorf("requirements = %v", got)
	}
}

func TestUnmetSystemRequirements(t *testing.T) {
	requirements := []SystemRequirement{
		{APIVersions: []string{"traefik.io/v1alpha1", "traefik.containo.us/v1alpha1"}, Reason: "traefik"},
		{APIVersions: []string{"keda.sh/v1alpha1"}, Reason: "keda"},
		{IngressClass: "nginx", Reason: "nginx"},
		{StorageClass: "longhorn", Reason: "longhorn"},
	}

	served := ServedClusterResources{
		APIVersions:    map[string]bool{"traefik.containo.us/v1alpha1": true},
		IngressClasses: map[string]bool{"nginx": true},
		StorageClasses: map[string]bool{"local-path": true},
	}

	reasons := []string{}
	for _, requirement := range unmetSystemRequirements(requirements, served) {
		reasons = append(reasons, requirement.Reason)
	}
	if !reflect.DeepEqual(reasons, []string{"keda", "longhorn"}) {
		t.Errorf("unmet = %v, want [keda longhorn]", reasons)
	}
}

func TestSystemRequirementsError(t *testing.T) {
	if err := systemRequirementsError("myapp", nil); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	err := systemRequirementsError("myapp", []SystemRequirement{
		{APIVersions: []string{"keda.sh/v1alpha1"}, Reason: "the app uses keda autoscaling", Fix: installChartFix("keda")},
		{StorageClass: "longhorn", Reason: "the app mounts storage using the longhorn storage class", Fix: storageClassFix("longhorn")},
	})
	if err == nil {
		t.Fatalf("expected an error")
	}

	for _, want := range []string{
		"Unable to deploy myapp, the cluster is missing components the app needs:",
		"- the app uses keda autoscaling requires the keda.sh/v1alpha1 API. Enable and install it with `dokku scheduler-k3s:charts:enable keda` and `dokku scheduler-k3s:ensure-charts`",
		"- the app mounts storage using the longhorn storage class requires the longhorn StorageClass. Enable and install it with `dokku scheduler-k3s:charts:enable longhorn`",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err.Error(), want)
		}
	}

	if fix := storageClassFix("ceph"); strings.Contains(fix, "charts:enable") {
		t.Errorf("non-longhorn storage classes should not suggest enabling a chart: %s", fix)
	}
}

func TestNormalizeKedaTrigger(t *testing.T) {
	cases := []struct {
		name  string
		input ProcessAutoscalingTrigger
		want  ProcessAutoscalingTrigger
	}{
		{
			name:  "cpu metadata type moves to metricType",
			input: ProcessAutoscalingTrigger{Type: "cpu", Metadata: map[string]string{"type": "Utilization", "value": "50"}},
			want:  ProcessAutoscalingTrigger{Type: "cpu", MetricType: "Utilization", Metadata: map[string]string{"value": "50"}},
		},
		{
			name:  "memory metadata type moves to metricType",
			input: ProcessAutoscalingTrigger{Type: "memory", Metadata: map[string]string{"type": "AverageValue", "value": "512Mi"}},
			want:  ProcessAutoscalingTrigger{Type: "memory", MetricType: "AverageValue", Metadata: map[string]string{"value": "512Mi"}},
		},
		{
			name:  "cpu without a metadata type is unchanged",
			input: ProcessAutoscalingTrigger{Type: "cpu", Metadata: map[string]string{"value": "50"}},
			want:  ProcessAutoscalingTrigger{Type: "cpu", Metadata: map[string]string{"value": "50"}},
		},
		{
			name:  "other scalers keep metadata type",
			input: ProcessAutoscalingTrigger{Type: "prometheus", Metadata: map[string]string{"type": "something"}},
			want:  ProcessAutoscalingTrigger{Type: "prometheus", Metadata: map[string]string{"type": "something"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := normalizeKedaTrigger(tc.input); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("normalizeKedaTrigger = %#v, want %#v", got, tc.want)
			}
		})
	}
}

func TestClampMaxReplicas(t *testing.T) {
	cases := []struct{ min, max, want int }{
		{min: 0, max: 0, want: 0},
		{min: 3, max: 0, want: 0},
		{min: 100, max: 0, want: 0},
		{min: 150, max: 0, want: 150},
		{min: 150, max: -1, want: 150},
		{min: 0, max: 5, want: 5},
		{min: 3, max: 2, want: 3},
		{min: 2, max: 10, want: 10},
	}

	for _, tc := range cases {
		if got := clampMaxReplicas(tc.min, tc.max); got != tc.want {
			t.Errorf("clampMaxReplicas(%d, %d) = %d, want %d", tc.min, tc.max, got, tc.want)
		}
	}
}

func TestKedaHPAName(t *testing.T) {
	if got := kedaHPAName("myapp", "web"); got != "" {
		t.Errorf("short names should not be overridden, got %q", got)
	}

	fits := strings.Repeat("a", 50) + "-web"
	if got := kedaHPAName(strings.Repeat("a", 50), "web"); got != "" {
		t.Errorf("%s fits within the limit, got %q", fits, got)
	}

	longApp := strings.Repeat("a", 60)
	first := kedaHPAName(longApp, "web")
	second := kedaHPAName(longApp, "worker")
	for _, name := range []string{first, second} {
		if name == "" {
			t.Fatalf("expected an override for a long name")
		}
		if len(name) > kubernetesNameMaxLength {
			t.Errorf("%q is %d characters", name, len(name))
		}
		if !strings.HasPrefix(name, kedaHPAPrefix) {
			t.Errorf("%q should keep the keda-hpa- prefix", name)
		}
	}
	if first == second {
		t.Errorf("long names that share a prefix must not collide: %q", first)
	}
	if kedaHPAName(longApp, "web") != first {
		t.Errorf("hpa names must be stable across deploys")
	}
}
