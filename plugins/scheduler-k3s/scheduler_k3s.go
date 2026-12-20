package scheduler_k3s

import (
	"embed"
	"sync"

	certmanagerv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	kedav1alpha1 "github.com/kedacore/keda/v2/apis/keda/v1alpha1"
	traefikv1alpha1 "github.com/traefik/traefik/v2/pkg/provider/kubernetes/crd/traefikio/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/serializer"
	kjson "k8s.io/apimachinery/pkg/runtime/serializer/json"
)

var (
	// DefaultProperties is a map of all valid k3s properties with corresponding default property values
	DefaultProperties = map[string]string{
		"cert-issuer-kind":       "",
		"cert-issuer-name":       "",
		"deploy-timeout":         "",
		"letsencrypt-email-prod": "",
		"letsencrypt-email-stag": "",
		"letsencrypt-server":     "",
		"kustomize-root-path":    "",
		"image-pull-secrets":     "",
		"namespace":              "",
		"rollback-on-failure":    "",
		"shm-size":               "",
	}

	// GlobalProperties is a map of all valid global k3s properties
	GlobalProperties = map[string]bool{
		"allow-snippet-annotations":    true,
		"allow-unrestricted-kustomize": true,
		"cert-issuer-kind":             true,
		"cert-issuer-name":             true,
		"deploy-timeout":               true,
		"image-pull-secrets":           true,
		"ingress-class":                true,
		"kube-context":                 true,
		"kubeconfig-path":              true,
		"kustomize-root-path":          true,
		"letsencrypt-server":           true,
		"letsencrypt-email-prod":       true,
		"letsencrypt-email-stag":       true,
		"namespace":                    true,
		"network-interface":            true,
		"node-sysctls-image":           true,
		"node-sysctls-pause-image":     true,
		"rollback-on-failure":          true,
		"shm-size":                     true,
		"token":                        true,
		"upgrade-concurrency":          true,
		"upgrade-drain":                true,
		"upgrade-window-days":          true,
		"upgrade-window-end-time":      true,
		"upgrade-window-start-time":    true,
		"upgrade-window-time-zone":     true,
	}
)

const DefaultIngressClass = IngressClassTraefikGateway
const GlobalProcessType = "--global"
const KubeConfigPath = "/etc/rancher/k3s/k3s.yaml"
const DefaultKubeContext = ""
const TriggerAuthPropertyPrefix = "trigger-auth."
const LetsencryptServerProd = "https://acme-v02.api.letsencrypt.org/directory"
const LetsencryptServerStag = "https://acme-staging-v02.api.letsencrypt.org/directory"

// CertIssuerKindIssuer is the namespaced cert-manager issuer kind
const CertIssuerKindIssuer = "Issuer"

// CertIssuerKindClusterIssuer is the cluster-scoped cert-manager issuer kind, and
// the default kind used when an app references a manually managed issuer
const CertIssuerKindClusterIssuer = "ClusterIssuer"

// CertIssuerNameDisabled is the reserved cert-issuer-name value that opts a single
// app out of a globally configured manually managed issuer
const CertIssuerNameDisabled = "false"

// LetsencryptServerDisabled is the letsencrypt-server value that disables all
// automatic certificate issuance for an app
const LetsencryptServerDisabled = "false"

// AnnotationResourceTypes lists the kubernetes resource types that scheduler-k3s
// supports user-provided annotations for. The order here is also the iteration order
// used when rendering reports.
var AnnotationResourceTypes = []string{
	"certificate",
	"cronjob",
	"deployment",
	"httproute",
	"ingress",
	"job",
	"keda_scaled_object",
	"keda_secret",
	"keda_trigger_authentication",
	"listenerset",
	"pod",
	"secret",
	"service",
	"serviceaccount",
	"traefik_ingressroute",
	"traefik_middleware",
}

// LabelResourceTypes lists the kubernetes resource types that scheduler-k3s
// supports user-provided labels for. Differs from AnnotationResourceTypes because
// keda resources do not currently flow user labels through.
var LabelResourceTypes = []string{
	"certificate",
	"cronjob",
	"deployment",
	"httproute",
	"ingress",
	"job",
	"listenerset",
	"pod",
	"secret",
	"service",
	"serviceaccount",
	"traefik_ingressroute",
	"traefik_middleware",
}

// reservedAnnotationPrefixes lists property name prefixes that are not annotations
// even though their trailing segment may collide with an AnnotationResourceTypes value
// (e.g. "chart.cert-manager.deployment"). The annotations report uses this list to
// exclude such properties when scanning the property store.
var reservedAnnotationPrefixes = []string{
	"chart.",
	"chart-enabled.",
	chartPendingHooksPropertyPrefix,
	"chart-overrides.",
	"labels.",
	"node-profile-",
	"node-sysctls.",
	TriggerAuthPropertyPrefix,
}

var (
	runtimeScheme  = runtime.NewScheme()
	codecs         = serializer.NewCodecFactory(runtimeScheme)
	deserializer   = codecs.UniversalDeserializer()
	jsonSerializer = kjson.NewSerializerWithOptions(kjson.DefaultMetaFactory, runtimeScheme, runtimeScheme, kjson.SerializerOptions{})
)

var k8sNativeSchemeOnce sync.Once

// NodeProfile is a profile for a node in the k3s cluster
type NodeProfile struct {
	// Name is the name of the node profile
	Name string `json:"name"`
	// Role is the role of the node
	Role string `json:"role"`
	// AllowUknownHosts is whether to allow unknown hosts
	AllowUknownHosts bool `json:"allow_unknown_hosts,omitempty"`
	// TaintScheduling is whether to taint the node for scheduling
	TaintScheduling bool `json:"taint_scheduling,omitempty"`
	// KubeletArgs is a list of kubelet arguments
	KubeletArgs []string `json:"kubelet_args,omitempty"`
}

// NodeProfileLabel is the node label recording the node profile a node was added with
const NodeProfileLabel = "dokku.com/node-profile"

// InsecureAllowUnknownHostsAnnotation is the node annotation recording whether cluster:add
// skipped ssh host key checking for the node
const InsecureAllowUnknownHostsAnnotation = "dokku.com/insecure-allow-unknown-hosts"

// NodeSysctlsNamespace is the namespace the node sysctls daemonsets are installed into
const NodeSysctlsNamespace = "kube-system"

// DefaultNodeSysctlsImage is the image used to apply sysctls on each node
const DefaultNodeSysctlsImage = "busybox:1.36"

// DefaultNodeSysctlsPauseImage is the image keeping the node sysctls daemonset pods running
const DefaultNodeSysctlsPauseImage = "registry.k8s.io/pause:3.9"

// ServerLabels are the labels for a server node
var ServerLabels = map[string]string{
	"svccontroller.k3s.cattle.io/enablelb": "true",
}

// WorkerLabels are the labels for a worker node
var WorkerLabels = map[string]string{
	"node-role.kubernetes.io/worker": "worker",
}

//go:embed all:templates
var templates embed.FS

func init() {
	k8sNativeSchemeOnce.Do(func() {
		_ = appsv1.AddToScheme(runtimeScheme)
		_ = batchv1.AddToScheme(runtimeScheme)
		_ = certmanagerv1.AddToScheme(runtimeScheme)
		_ = corev1.AddToScheme(runtimeScheme)
		_ = traefikv1alpha1.AddToScheme(runtimeScheme)
		_ = kedav1alpha1.AddToScheme(runtimeScheme)
	})
}
