package scheduler_k3s

import (
	"crypto/rand"
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"gopkg.in/yaml.v3"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

type Chart struct {
	ApiVersion string `yaml:"apiVersion"`
	AppVersion string `yaml:"appVersion"`
	Name       string `yaml:"name"`
	Version    string `yaml:"version"`
	Icon       string `yaml:"icon"`
}

type ClusterIssuerValues struct {
	ClusterIssuers map[string]ClusterIssuer `yaml:"cluster_issuers"`
}

type ClusterKedaValues struct {
	Global struct {
		Annotations ProcessAnnotations `yaml:"annotations,omitempty"`
	} `yaml:"global"`
	Secrets map[string]string `yaml:"secrets"`
	Type    string            `yaml:"type"`
}

type AppValues struct {
	Global    GlobalValues             `yaml:"global"`
	Processes map[string]ProcessValues `yaml:"processes"`
}

type GlobalValues struct {
	Annotations     ProcessAnnotations `yaml:"annotations,omitempty"`
	AppName         string             `yaml:"app_name"`
	DeploymentID    string             `yaml:"deployment_id"`
	Image           GlobalImage        `yaml:"image"`
	Issuer          AppIssuer          `yaml:"issuer"`
	Labels          ProcessLabels      `yaml:"labels,omitempty"`
	Keda            GlobalKedaValues   `yaml:"keda"`
	Namespace       string             `yaml:"namespace"`
	Network         GlobalNetwork      `yaml:"network"`
	SecurityContext SecurityContext    `yaml:"security_context,omitempty"`

	// SystemCharts describes the installed system charts, keyed by release
	// name, so templates can render resources the installed versions accept
	SystemCharts map[string]SystemChartValues `yaml:"system_charts,omitempty"`
}

type GlobalImage struct {
	ImagePullSecrets string `yaml:"image_pull_secrets"`
	Name             string `yaml:"name"`
	Type             string `yaml:"type"`
	WorkingDir       string `yaml:"working_dir"`
}

type GlobalNetwork struct {
	// Gateway is the Gateway to attach to, unset unless the ingress class
	// uses Gateway API
	Gateway *GlobalGateway `yaml:"gateway,omitempty"`

	// IngressClass is the default ingress class to use
	IngressClass string `yaml:"ingress_class"`

	// PrimaryPort is the primary port to use
	PrimaryPort int32 `yaml:"primary_port"`

	// PrimaryServicePort is the primary service port to use
	PrimaryServicePort int32 `yaml:"primary_service_port"`

	// Routes are the path-based routes declared via proxy:route:set
	Routes []GlobalRoute `yaml:"routes,omitempty"`
}

// GlobalRoute is one path-based route declared via proxy:route:set. The
// chart templates iterate this slice to emit additional Ingress paths /
// IngressRoute Rules per route.
type GlobalRoute struct {
	// Process is the Procfile process type the route targets.
	Process string `yaml:"process"`

	// Path is the URL path prefix to match.
	Path string `yaml:"path"`

	// Port is the upstream container port the route forwards to.
	Port int32 `yaml:"port"`

	// StripPrefix controls whether the matched prefix is stripped before
	// forwarding the request upstream.
	StripPrefix bool `yaml:"strip_prefix"`

	// Slug is a deterministic kebab-case identifier derived from Path. It is
	// used as a stable name fragment for generated CRDs.
	Slug string `yaml:"slug"`

	// Priority is the traefik router priority used for the route on wildcard
	// domains, from wildcardRoutePriorities. Exact-host routes leave it to
	// traefik's default.
	Priority int `yaml:"priority,omitempty"`
}

// GlobalKedaValues contains the global keda configuration
type GlobalKedaValues struct {
	// Authentications is a map of authentication objects to use for keda
	Authentications map[string]KedaAuthentication `yaml:"authentications"`

	// GlobalAuthentications is a map of global authentication objects to use for keda
	GlobalAuthentications map[string]KedaAuthentication `yaml:"global_authentications"`
}

// KedaAuthentication contains the authentication configuration for keda
type KedaAuthentication struct {
	// Name is the name of the authentication object
	Name string `yaml:"name"`

	// Kind is the kind of authentication object
	Kind KedaAuthenticationKind `yaml:"kind,omitempty"`

	// Type is the type of authentication to use
	Type string `yaml:"type"`

	// Secrets is a map of secrets to use for authentication
	Secrets map[string]string `yaml:"secrets,omitempty"`
}

type KedaAuthenticationKind string

const (
	KedaAuthenticationKind_ClusterTriggerAuthentication KedaAuthenticationKind = "ClusterTriggerAuthentication"
	KedaAuthenticationKind_TriggerAuthentication        KedaAuthenticationKind = "TriggerAuthentication"
)

type ProcessValues struct {
	Annotations  ProcessAnnotations  `yaml:"annotations,omitempty"`
	Args         []string            `yaml:"args,omitempty"`
	Autoscaling  ProcessAutoscaling  `yaml:"autoscaling,omitempty"`
	Cron         ProcessCron         `yaml:"cron,omitempty"`
	DeploymentID string              `yaml:"deployment_id,omitempty"`
	Healthchecks ProcessHealthchecks `yaml:"healthchecks,omitempty"`
	Labels       ProcessLabels       `yaml:"labels,omitempty"`
	ProcessType  ProcessType         `yaml:"process_type"`
	Replicas     int32               `yaml:"replicas"`
	Resources    ProcessResourcesMap `yaml:"resources,omitempty"`
	Web          ProcessWeb          `yaml:"web,omitempty"`

	// SecurityContext is used instead of the global security context when set,
	// including when it is empty
	SecurityContext *SecurityContext `yaml:"security_context,omitempty"`

	// Volumes holds one entry per container mount. The chart renders a
	// volumeMounts entry for each of them and a pod volume for each distinct
	// Name, so mounting one storage entry at two container paths belongs here
	// twice: Kubernetes allows repeated volumeMounts names but requires pod
	// volume names to be unique.
	Volumes []ProcessVolume `yaml:"volumes,omitempty"`
}

// ProcessVolume is one container mount together with the source backing it.
// Entries sharing a Name must agree on their source - they describe one pod
// volume bound at several paths.
type ProcessVolume struct {
	Name            string                        `yaml:"name"`
	MountPath       string                        `yaml:"mount_path"`
	SubPath         string                        `yaml:"sub_path,omitempty"`
	ReadOnly        bool                          `yaml:"read_only,omitempty"`
	EmptyDir        *ProcessVolumeEmptyDir        `yaml:"empty_dir,omitempty"`
	PersistentClaim *ProcessVolumePersistentClaim `yaml:"persistent_claim,omitempty"`
}

type ProcessVolumeEmptyDir struct {
	Medium    string `yaml:"medium"`
	SizeLimit string `yaml:"size_limit"`
}

type ProcessVolumePersistentClaim struct {
	ClaimName string `yaml:"claim_name"`
}

type ProcessAnnotations struct {
	CertificateAnnotations               map[string]string `yaml:"certificate,omitempty"`
	CronJobAnnotations                   map[string]string `yaml:"cronjob,omitempty"`
	DeploymentAnnotations                map[string]string `yaml:"deployment,omitempty"`
	HTTPRouteAnnotations                 map[string]string `yaml:"httproute,omitempty"`
	IngressAnnotations                   map[string]string `yaml:"ingress,omitempty"`
	JobAnnotations                       map[string]string `yaml:"job,omitempty"`
	KedaScalingObjectAnnotations         map[string]string `yaml:"keda_scaled_object,omitempty"`
	KedaHTTPScaledObjectAnnotations      map[string]string `yaml:"keda_http_scaled_object,omitempty"`
	KedaInterceptorProxyAnnotations      map[string]string `yaml:"keda_interceptor_proxy,omitempty"`
	KedaSecretAnnotations                map[string]string `yaml:"keda_secret,omitempty"`
	KedaTriggerAuthenticationAnnotations map[string]string `yaml:"keda_trigger_authentication,omitempty"`
	ListenerSetAnnotations               map[string]string `yaml:"listenerset,omitempty"`
	PodAnnotations                       map[string]string `yaml:"pod,omitempty"`
	SecretAnnotations                    map[string]string `yaml:"secret,omitempty"`
	ServiceAccountAnnotations            map[string]string `yaml:"serviceaccount,omitempty"`
	ServiceAnnotations                   map[string]string `yaml:"service,omitempty"`
	TraefikIngressRouteAnnotations       map[string]string `yaml:"traefik_ingressroute,omitempty"`
	TraefikMiddlewareAnnotations         map[string]string `yaml:"traefik_middleware,omitempty"`
}

// ProcessAutoscaling contains the autoscaling configuration for a process
type ProcessAutoscaling struct {
	// CooldownPeriodSeconds is the number of seconds after a scaling event before another can be triggered
	CooldownPeriodSeconds int `yaml:"cooldown_period_seconds,omitempty"`

	// Enabled is a flag to enable autoscaling
	Enabled bool `yaml:"enabled"`

	// MaxReplicas is the maximum number of replicas to scale to
	MaxReplicas int `yaml:"max_replicas,omitempty"`

	// MinReplicas is the minimum number of replicas to scale to
	MinReplicas int `yaml:"min_replicas"`

	// PollingIntervalSeconds is the number of seconds between polling for new metrics
	PollingIntervalSeconds int `yaml:"polling_interval_seconds,omitempty"`

	// HPAName overrides the name of the HorizontalPodAutoscaler keda creates,
	// set when the default name would exceed the Kubernetes name length limit
	HPAName string `yaml:"hpa_name,omitempty"`

	// HttpTrigger is the http trigger config to use for autoscaling
	HttpTrigger ProcessAutoscalingTrigger `yaml:"http_trigger,omitempty"`

	// Triggers is a list of triggers to use for autoscaling
	Triggers []ProcessAutoscalingTrigger `yaml:"triggers,omitempty"`

	// Type is the type of autoscaling to use
	Type string `yaml:"type"`
}

// ProcessAutoscalingTrigger is a trigger to use for autoscaling
type ProcessAutoscalingTrigger struct {
	// Name is the name of the trigger
	Name string `yaml:"name"`

	// Type is the type of trigger to use
	Type string `yaml:"type"`

	// Metadata is a map of key-value pairs that can be used to store arbitrary trigger data
	Metadata map[string]string `yaml:"metadata,omitempty"`

	// MetricType is the metric target type for cpu and memory triggers
	MetricType string `yaml:"metricType,omitempty"`

	// AuthenticationRef is a reference to an authentication object
	AuthenticationRef *ProcessAutoscalingTriggerAuthenticationRef `yaml:"authenticationRef,omitempty"`
}

// ProcessAutoscalingTriggerAuthenticationRef is a reference to an authentication object
type ProcessAutoscalingTriggerAuthenticationRef struct {
	// Name is the name of the authentication object
	Name string `yaml:"name"`

	// Kind is the kind of authentication object
	Kind string `yaml:"kind,omitempty"`
}

type ProcessHealthchecks struct {
	Liveness        ProcessHealthcheck `yaml:"liveness,omitempty"`
	Readiness       ProcessHealthcheck `yaml:"readiness,omitempty"`
	Startup         ProcessHealthcheck `yaml:"startup,omitempty"`
	MinReadySeconds int32              `yaml:"min_ready_seconds,omitempty"`
}

type ProcessHealthcheck struct {
	Exec      *ExecHealthcheck `yaml:"exec,omitempty"`
	HTTPGet   *HTTPHealthcheck `yaml:"httpGet,omitempty"`
	TCPSocket *TCPHealthcheck  `yaml:"tcpSocket,omitempty"`

	InitialDelaySeconds           int32  `yaml:"initialDelaySeconds,omitempty"`
	TimeoutSeconds                int32  `yaml:"timeoutSeconds,omitempty"`
	PeriodSeconds                 int32  `yaml:"periodSeconds,omitempty"`
	SuccessThreshold              int32  `yaml:"successThreshold,omitempty"`
	FailureThreshold              int32  `yaml:"failureThreshold,omitempty"`
	TerminationGracePeriodSeconds *int64 `yaml:"terminationGracePeriodSeconds,omitempty"`
}

type ExecHealthcheck struct {
	Command []string `yaml:"command,omitempty"`
}

type HTTPHealthcheck struct {
	Path        string       `yaml:"path,omitempty"`
	Port        int32        `yaml:"port,omitempty"`
	Host        string       `yaml:"host,omitempty"`
	Scheme      URIScheme    `yaml:"scheme,omitempty"`
	HTTPHeaders []HTTPHeader `yaml:"httpHeaders,omitempty"`
}

type TCPHealthcheck struct {
	Port int32  `yaml:"port,omitempty"`
	Host string `yaml:"host,omitempty"`
}

type HTTPHeader struct {
	Name  string `yaml:"name"`
	Value string `yaml:"value"`
}

type URIScheme string

const (
	URISchemeHTTP  URIScheme = "HTTP"
	URISchemeHTTPS URIScheme = "HTTPS"
)

type ProcessLabels struct {
	CertificateLabels               map[string]string `yaml:"certificate,omitempty"`
	CronJobLabels                   map[string]string `yaml:"cronjob,omitempty"`
	DeploymentLabels                map[string]string `yaml:"deployment,omitempty"`
	HTTPRouteLabels                 map[string]string `yaml:"httproute,omitempty"`
	IngressLabels                   map[string]string `yaml:"ingress,omitempty"`
	JobLabels                       map[string]string `yaml:"job,omitempty"`
	KedaScalingObjectLabels         map[string]string `yaml:"keda_scaled_object,omitempty"`
	KedaHTTPScaledObjectLabels      map[string]string `yaml:"keda_http_scaled_object,omitempty"`
	KedaInterceptorProxyLabels      map[string]string `yaml:"keda_interceptor_proxy,omitempty"`
	KedaSecretLabels                map[string]string `yaml:"keda_secret,omitempty"`
	KedaTriggerAuthenticationLabels map[string]string `yaml:"keda_trigger_authentication,omitempty"`
	ListenerSetLabels               map[string]string `yaml:"listenerset,omitempty"`
	PodLabels                       map[string]string `yaml:"pod,omitempty"`
	SecretLabels                    map[string]string `yaml:"secret,omitempty"`
	ServiceAccountLabels            map[string]string `yaml:"serviceaccount,omitempty"`
	ServiceLabels                   map[string]string `yaml:"service,omitempty"`
	TraefikIngressRouteLabels       map[string]string `yaml:"traefik_ingressroute,omitempty"`
	TraefikMiddlewareLabels         map[string]string `yaml:"traefik_middleware,omitempty"`
}

type ProcessWeb struct {
	Domains []ProcessDomains `yaml:"domains,omitempty"`

	// Gateway holds the Gateway API resources of the process, unset unless
	// the ingress class uses Gateway API
	Gateway *ProcessGateway `yaml:"gateway,omitempty"`

	PortMaps  []ProcessPortMap  `yaml:"port_maps,omitempty"`
	Redirects []ProcessRedirect `yaml:"redirects,omitempty"`
	TLS       ProcessTls        `yaml:"tls"`
}

type ProcessDomains struct {
	Name string `yaml:"name"`
	Slug string `yaml:"slug"`
}

// ProcessRedirect is one domain redirect declared via proxy:redirect:set. The
// chart templates iterate this slice to emit an Ingress or IngressRoute per
// redirect source, and include each source in the web certificate.
type ProcessRedirect struct {
	// Source is the hostname that is redirected.
	Source string `yaml:"source"`

	// Destination is the hostname requests are redirected to.
	Destination string `yaml:"destination"`

	// Code is the http status code used for the redirect.
	Code int `yaml:"code"`

	// Permanent is true when Code is a permanent redirect code.
	Permanent bool `yaml:"permanent"`

	// Slug is a deterministic identifier derived from Source. It is used as a
	// stable name fragment for generated resources.
	Slug string `yaml:"slug"`
}

type ProcessResourcesMap struct {
	Limits   ProcessResources `yaml:"limits,omitempty"`
	Requests ProcessResources `yaml:"requests,omitempty"`
}

type ProcessResources struct {
	NvidiaGPU string `yaml:"nvidia.com/gpu,omitempty"`
	CPU       string `yaml:"cpu,omitempty"`
	Memory    string `yaml:"memory,omitempty"`
}

type ProcessType string

const (
	ProcessType_Cron   ProcessType = "cron"
	ProcessType_Job    ProcessType = "job"
	ProcessType_Web    ProcessType = "web"
	ProcessType_Worker ProcessType = "worker"
)

type ProcessCron struct {
	ID                    string                       `yaml:"id"`
	Hash                  string                       `yaml:"hash"`
	Schedule              string                       `yaml:"schedule"`
	Suffix                string                       `yaml:"suffix"`
	Suspend               bool                         `yaml:"suspend"`
	ConcurrencyPolicy     ProcessCronConcurrencyPolicy `yaml:"concurrency_policy"`
	ActiveDeadlineSeconds int64                        `yaml:"active_deadline_seconds"`
}

type ProcessCronConcurrencyPolicy string

const (
	ProcessCronConcurrencyPolicy_Allow   ProcessCronConcurrencyPolicy = "Allow"
	ProcessCronConcurrencyPolicy_Forbid  ProcessCronConcurrencyPolicy = "Forbid"
	ProcessCronConcurrencyPolicy_Replace ProcessCronConcurrencyPolicy = "Replace"
)

type ProcessPortMap struct {
	ContainerPort int32           `yaml:"container_port"`
	HostPort      int32           `yaml:"host_port"`
	Scheme        string          `yaml:"scheme"`
	Protocol      PortmapProtocol `yaml:"protocol"`
	Name          string          `yaml:"name"`
}

type PortmapProtocol string

const (
	PortmapProtocol_TCP PortmapProtocol = "TCP"
	PortmapProtocol_UDP PortmapProtocol = "UDP"
)

type NameSorter []ProcessPortMap

func (a NameSorter) Len() int           { return len(a) }
func (a NameSorter) Swap(i, j int)      { a[i], a[j] = a[j], a[i] }
func (a NameSorter) Less(i, j int) bool { return a[i].Name < a[j].Name }

type ProcessTls struct {
	Enabled         bool   `yaml:"enabled"`
	IssuerKind      string `yaml:"issuer_kind"`
	IssuerName      string `yaml:"issuer_name"`
	UseImportedCert bool   `yaml:"use_imported_cert"`
}

type AppIssuer struct {
	Email   string `yaml:"email"`
	Enabled bool   `yaml:"enabled"`
	// Gateway is whether the issuer solves challenges with Gateway API
	Gateway      bool   `yaml:"gateway"`
	IngressClass string `yaml:"ingress_class"`
	Name         string `yaml:"name"`
	Server       string `yaml:"server"`
}

type ClusterIssuer struct {
	Email   string `yaml:"email"`
	Enabled bool   `yaml:"enabled"`
	// Gateway is whether the issuer solves challenges with Gateway API
	Gateway      bool   `yaml:"gateway"`
	IngressClass string `yaml:"ingress_class"`
	Name         string `yaml:"name"`
	Server       string `yaml:"server"`
}

type Job struct {
	Annotations           map[string]string
	AppName               string
	Command               []string
	DeploymentID          int64
	Entrypoint            string
	Env                   map[string]string
	ID                    string
	Image                 string
	ImagePullSecrets      string
	ImageSourceType       string
	Interactive           bool
	Labels                map[string]string
	Namespace             string
	ProcessType           string
	Schedule              string
	SecurityContext       SecurityContext
	Suffix                string
	RemoveContainer       bool
	WorkingDir            string
	ActiveDeadlineSeconds int64
	// RetryOnDisruption replaces a pod evicted or preempted instead of failing the job
	RetryOnDisruption bool
}

// disruptionPodFailurePolicy returns a pod failure policy that does not count a pod failure
// caused by a disruption, such as an eviction during a node drain, against the backoff limit,
// so the job creates a replacement pod
func disruptionPodFailurePolicy() *batchv1.PodFailurePolicy {
	return &batchv1.PodFailurePolicy{
		Rules: []batchv1.PodFailurePolicyRule{
			{
				Action: batchv1.PodFailurePolicyActionIgnore,
				OnPodConditions: []batchv1.PodFailurePolicyOnPodConditionsPattern{
					{
						Type:   corev1.DisruptionTarget,
						Status: corev1.ConditionTrue,
					},
				},
			},
		},
	}
}

// SecurityContext contains the security context for a process
type SecurityContext struct {
	// Capabilities contains the capabilities for a process
	Capabilities SecurityContextCapabilities `yaml:"capabilities,omitempty"`
	// Privileged contains the privileged flag for a process
	Privileged bool `yaml:"privileged,omitempty"`
	// Sysctls contains the namespaced kernel sysctls for a process
	Sysctls []Sysctl `yaml:"sysctls,omitempty"`
}

// Sysctl contains a single kernel sysctl key/value pair
type Sysctl struct {
	// Name is the name of the sysctl
	Name string `yaml:"name"`
	// Value is the value the sysctl is set to
	Value string `yaml:"value"`
}

// ToCoreV1PodSecurityContext converts the sysctls to a corev1.PodSecurityContext,
// returning nil when no sysctls are configured so an empty security context does
// not churn the pod template hash and trigger a spurious rollout.
func (s SecurityContext) ToCoreV1PodSecurityContext() *corev1.PodSecurityContext {
	if len(s.Sysctls) == 0 {
		return nil
	}

	sysctls := make([]corev1.Sysctl, len(s.Sysctls))
	for i, sysctl := range s.Sysctls {
		sysctls[i] = corev1.Sysctl{Name: sysctl.Name, Value: sysctl.Value}
	}

	return &corev1.PodSecurityContext{Sysctls: sysctls}
}

// ToCoreV1SecurityContext converts the security context to a corev1.SecurityContext
func (s SecurityContext) ToCoreV1SecurityContext() corev1.SecurityContext {
	securityContext := corev1.SecurityContext{
		Capabilities: &corev1.Capabilities{},
		Privileged:   ptr.To(s.Privileged),
	}

	if len(s.Capabilities.Add) > 0 {
		capabilities := make([]corev1.Capability, len(s.Capabilities.Add))
		for i, cap := range s.Capabilities.Add {
			capabilities[i] = corev1.Capability(cap)
		}
		securityContext.Capabilities.Add = capabilities
	}
	if len(s.Capabilities.Drop) > 0 {
		capabilities := make([]corev1.Capability, len(s.Capabilities.Drop))
		for i, cap := range s.Capabilities.Drop {
			capabilities[i] = corev1.Capability(cap)
		}
		securityContext.Capabilities.Drop = capabilities
	}

	return securityContext
}

// SecurityContextCapabilities contains the capabilities for a process
type SecurityContextCapabilities struct {
	// Add contains the add capabilities for a process
	Add []string `yaml:"add,omitempty"`
	// Drop contains the drop capabilities for a process
	Drop []string `yaml:"drop,omitempty"`
}

func templateKubernetesJob(input Job) (batchv1.Job, error) {
	labels := map[string]string{
		"app.kubernetes.io/instance": fmt.Sprintf("%s-%s", input.AppName, input.ProcessType),
		"app.kubernetes.io/name":     input.ProcessType,
		"app.kubernetes.io/part-of":  input.AppName,
	}
	annotations := map[string]string{
		"app.kubernetes.io/version": fmt.Sprint(input.DeploymentID),
		"dokku.com/builder-type":    input.ImageSourceType,
		"dokku.com/managed":         "true",
	}
	maps.Copy(annotations, input.Annotations)

	maps.Copy(labels, input.Labels)
	secretName := GetConfigSecretName(input.AppName)

	env := []corev1.EnvVar{}
	for key, value := range input.Env {
		env = append(env, corev1.EnvVar{
			Name:  key,
			Value: value,
		})
	}

	suffix := input.Suffix
	if suffix == "" {
		n := 5
		b := make([]byte, n)
		if _, err := rand.Read(b); err != nil {
			return batchv1.Job{}, fmt.Errorf("Error generating random suffix: %w", err)
		}
		suffix = strings.ToLower(fmt.Sprintf("%X", b))
	}
	annotations["dokku.com/job-suffix"] = suffix

	podAnnotations := annotations
	podAnnotations["kubectl.kubernetes.io/default-container"] = fmt.Sprintf("%s-%s", input.AppName, input.ProcessType)
	dokkuAnnotations := maps.Clone(annotations)

	globalAnnotations, err := getGlobalAnnotations(input.AppName)
	if err != nil {
		return batchv1.Job{}, fmt.Errorf("Error getting global annotations: %w", err)
	}
	for key, value := range globalAnnotations.JobAnnotations {
		annotations[key] = value
	}
	for key, value := range globalAnnotations.PodAnnotations {
		podAnnotations[key] = value
	}

	processAnnotations, err := getAnnotations(input.AppName, common.SettingScopes(input.ProcessType, ""))
	if err != nil {
		return batchv1.Job{}, fmt.Errorf("Error getting process annotations: %w", err)
	}
	for key, value := range processAnnotations.JobAnnotations {
		annotations[key] = value
	}
	for key, value := range processAnnotations.PodAnnotations {
		podAnnotations[key] = value
	}
	maps.Copy(annotations, dokkuAnnotations)
	maps.Copy(podAnnotations, dokkuAnnotations)

	securityContext := input.SecurityContext.ToCoreV1SecurityContext()

	var podFailurePolicy *batchv1.PodFailurePolicy
	if input.RetryOnDisruption {
		podFailurePolicy = disruptionPodFailurePolicy()
	}

	job := batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:        fmt.Sprintf("%s-%s-%s", input.AppName, input.ProcessType, suffix),
			Namespace:   input.Namespace,
			Labels:      labels,
			Annotations: annotations,
		},
		Spec: batchv1.JobSpec{
			ActiveDeadlineSeconds: ptr.To(input.ActiveDeadlineSeconds),
			BackoffLimit:          ptr.To(int32(0)),
			PodFailurePolicy:      podFailurePolicy,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      labels,
					Annotations: podAnnotations,
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Args: input.Command,
							Name: fmt.Sprintf("%s-%s", input.AppName, input.ProcessType),
							Env:  env,
							EnvFrom: []corev1.EnvFromSource{
								{
									SecretRef: &corev1.SecretEnvSource{
										LocalObjectReference: corev1.LocalObjectReference{
											Name: secretName,
										},
										Optional: ptr.To(true),
									},
								},
							},
							Image:           input.Image,
							ImagePullPolicy: corev1.PullAlways,
							Resources: corev1.ResourceRequirements{
								Limits:   corev1.ResourceList{},
								Requests: corev1.ResourceList{},
							},
							SecurityContext: &securityContext,
							WorkingDir:      input.WorkingDir,
						},
					},
					RestartPolicy:      corev1.RestartPolicyNever,
					SecurityContext:    input.SecurityContext.ToCoreV1PodSecurityContext(),
					ServiceAccountName: input.AppName,
				},
			},
		},
	}

	if input.Entrypoint != "" {
		job.Spec.Template.Spec.Containers[0].Command = []string{input.Entrypoint}
	}

	if input.Interactive {
		job.Spec.Template.Spec.Containers[0].Stdin = true
		job.Spec.Template.Spec.Containers[0].StdinOnce = true
		job.Spec.Template.Spec.Containers[0].TTY = true
	}

	if input.RemoveContainer {
		job.Spec.TTLSecondsAfterFinished = ptr.To(int32(60))
	}

	if input.ImagePullSecrets != "" {
		job.Spec.Template.Spec.ImagePullSecrets = []corev1.LocalObjectReference{
			{
				Name: input.ImagePullSecrets,
			},
		}
	}

	processResources, err := getProcessResources(input.AppName, input.ProcessType, "")
	if err != nil {
		return job, fmt.Errorf("Error getting process resources: %w", err)
	}
	if processResources.Limits.CPU != "" {
		cpuQuantity, _ := resource.ParseQuantity(processResources.Limits.CPU)
		job.Spec.Template.Spec.Containers[0].Resources.Limits["cpu"] = cpuQuantity
	}
	if processResources.Limits.Memory != "" {
		memoryQuantity, _ := resource.ParseQuantity(processResources.Limits.Memory)
		job.Spec.Template.Spec.Containers[0].Resources.Limits["memory"] = memoryQuantity
	}
	if processResources.Limits.NvidiaGPU != "" {
		nvidiaGpuQuantity, _ := resource.ParseQuantity(processResources.Limits.NvidiaGPU)
		job.Spec.Template.Spec.Containers[0].Resources.Limits["nvidia.com/gpu"] = nvidiaGpuQuantity
	}
	if processResources.Requests.CPU != "" {
		cpuQuantity, _ := resource.ParseQuantity(processResources.Requests.CPU)
		job.Spec.Template.Spec.Containers[0].Resources.Requests["cpu"] = cpuQuantity
	}
	if processResources.Requests.Memory != "" {
		memoryQuantity, _ := resource.ParseQuantity(processResources.Requests.Memory)
		job.Spec.Template.Spec.Containers[0].Resources.Requests["memory"] = memoryQuantity
	}

	return job, nil
}

type WriteYamlInput struct {
	Object interface{}
	Path   string
}

func writeYaml(input WriteYamlInput) error {
	common.LogDebug(fmt.Sprintf("Printing resource: %s", input.Path))
	data, err := yaml.Marshal(input.Object)
	if err != nil {
		return fmt.Errorf("Error marshalling chart: %w", err)
	}

	err = os.WriteFile(input.Path, data, os.FileMode(0644))
	if err != nil {
		return fmt.Errorf("Error writing chart: %w", err)
	}

	if os.Getenv("DOKKU_TRACE") == "1" {
		common.CatFile(input.Path)
	}

	return nil
}
