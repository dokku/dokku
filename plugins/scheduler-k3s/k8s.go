package scheduler_k3s

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/dokku/dokku/plugins/common"
	"github.com/fatih/color"
	"github.com/go-openapi/jsonpointer"
	kedav1alpha1 "github.com/kedacore/keda/v2/apis/keda/v1alpha1"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	policyv1 "k8s.io/api/policy/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	clientcmdapi "k8s.io/client-go/tools/clientcmd/api"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/kubectl/pkg/drain"
	"k8s.io/kubectl/pkg/util/term"
	"k8s.io/utils/ptr"
)

func getGlobalKubeconfigPath() string {
	return common.PropertyGet("scheduler-k3s", "--global", "kubeconfig-path")
}

func getComputedKubeconfigPath() string {
	kubeconfigPath := getGlobalKubeconfigPath()
	if kubeconfigPath == "" {
		kubeconfigPath = KubeConfigPath
	}

	return kubeconfigPath
}

func getGlobalKubeContext() string {
	return common.PropertyGet("scheduler-k3s", "--global", "kube-context")
}

func getComputedKubeContext() string {
	kubeContext := getGlobalKubeContext()
	if kubeContext == "" {
		kubeContext = DefaultKubeContext
	}

	return kubeContext
}

type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string {
	return e.Message
}

type NilResponseError struct {
	Message string
}

func (e *NilResponseError) Error() string {
	return e.Message
}

// KubernetesClient is a wrapper around the Kubernetes client
type KubernetesClient struct {
	// Client is the Kubernetes client
	Client kubernetes.Interface

	// DynamicClient is the Kubernetes dynamic client
	DynamicClient dynamic.Interface

	// KubeConfigPath is the path to the Kubernetes config
	KubeConfigPath string

	// RestClient is the Kubernetes REST client
	RestClient rest.Interface

	// RestConfig is the Kubernetes REST config
	RestConfig rest.Config
}

// NewKubernetesClient creates a new Kubernetes client
func NewKubernetesClient() (KubernetesClient, error) {
	kubeconfigPath := getComputedKubeconfigPath()
	kubeContext := getComputedKubeContext()
	clientConfig := KubernetesClientConfig(kubeconfigPath, kubeContext)
	restConf, err := clientConfig.ClientConfig()
	if err != nil {
		return KubernetesClient{}, err
	}

	restConf.GroupVersion = &schema.GroupVersion{
		Group:   "api",
		Version: "v1",
	}

	client, err := kubernetes.NewForConfig(restConf)
	if err != nil {
		return KubernetesClient{}, err
	}

	restConf.NegotiatedSerializer = runtime.NewSimpleNegotiatedSerializer(runtime.SerializerInfo{})

	restClient, err := rest.RESTClientFor(restConf)
	if err != nil {
		return KubernetesClient{}, err
	}

	dynamicClient, err := dynamic.NewForConfig(restConf)
	if err != nil {
		return KubernetesClient{}, err
	}

	return KubernetesClient{
		Client:         client,
		DynamicClient:  dynamicClient,
		KubeConfigPath: kubeconfigPath,
		RestConfig:     *restConf,
		RestClient:     restClient,
	}, nil
}

// KubernetesClientConfig returns a Kubernetes client config
func KubernetesClientConfig(kubeconfigPath string, kubecontext string) clientcmd.ClientConfig {
	configOverrides := clientcmd.ConfigOverrides{ClusterInfo: clientcmdapi.Cluster{Server: ""}}
	if kubecontext != "" {
		configOverrides.CurrentContext = kubecontext
	}

	return clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		&clientcmd.ClientConfigLoadingRules{ExplicitPath: kubeconfigPath},
		&configOverrides,
	)
}

func (k KubernetesClient) Ping() error {
	_, err := k.Client.Discovery().ServerVersion()
	return err
}

// NodeVersion contains a node's kubelet version and health
type NodeVersion struct {
	// Name is the Kubernetes node name
	Name string
	// Version is the kubelet version reported by the node
	Version string
	// Ready is whether the node's Ready condition is True
	Ready bool
	// Deleting is whether the node has a deletion timestamp
	Deleting bool
}

// GetNodeVersions returns the kubelet version, Ready condition and deletion state of every matching node
func (k KubernetesClient) GetNodeVersions(ctx context.Context, input ListNodesInput) ([]NodeVersion, error) {
	nodes, err := k.ListNodes(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to list nodes: %w", err)
	}

	versions := make([]NodeVersion, 0, len(nodes))
	for _, node := range nodes {
		ready := false
		for _, condition := range node.Status.Conditions {
			if condition.Type == corev1.NodeReady {
				ready = condition.Status == corev1.ConditionTrue
				break
			}
		}

		versions = append(versions, NodeVersion{
			Name:     node.Name,
			Version:  node.Status.NodeInfo.KubeletVersion,
			Ready:    ready,
			Deleting: node.DeletionTimestamp != nil,
		})
	}

	return versions, nil
}

// GetLowestNodeVersionInput contains all the information needed to get the lowest node version
type GetLowestNodeVersionInput struct {
	// LabelSelector is the Kubernetes label selector
	LabelSelector string
	// OnlyReady skips nodes whose Ready condition is not True or that are being deleted
	OnlyReady bool
}

// GetLowestNodeVersion returns the lowest kubelet version of the matching
// nodes, as reported by the kubelet, comparing k3s respins by their k3sN
// revision and skipping versions that cannot be parsed
func (k KubernetesClient) GetLowestNodeVersion(ctx context.Context, input GetLowestNodeVersionInput) (string, error) {
	nodes, err := k.GetNodeVersions(ctx, ListNodesInput{LabelSelector: input.LabelSelector})
	if err != nil {
		return "", err
	}

	if input.OnlyReady {
		readyNodes := []NodeVersion{}
		for _, node := range nodes {
			if node.Ready && !node.Deleting {
				readyNodes = append(readyNodes, node)
			}
		}
		nodes = readyNodes
	}

	if len(nodes) == 0 {
		return "", fmt.Errorf("no nodes found in the cluster")
	}

	lowestVersion := ""
	for _, node := range nodes {
		if node.Version == "" {
			continue
		}

		if _, err := semver.NewVersion(node.Version); err != nil {
			common.LogWarn(fmt.Sprintf("Failed to parse version %s for node %s: %v", node.Version, node.Name, err))
			continue
		}

		if lowestVersion == "" {
			lowestVersion = node.Version
			continue
		}

		result, err := compareK3sVersions(node.Version, lowestVersion)
		if err != nil {
			common.LogWarn(fmt.Sprintf("Failed to compare version %s for node %s: %v", node.Version, node.Name, err))
			continue
		}
		if result < 0 {
			lowestVersion = node.Version
		}
	}

	if lowestVersion == "" {
		return "", fmt.Errorf("no valid kubelet versions found")
	}

	return lowestVersion, nil
}

// AnnotateNodeInput contains all the information needed to annotates a Kubernetes node
type AnnotateNodeInput struct {
	// Name is the Kubernetes node name
	Name string
	// Key is the annotation key
	Key string
	// Value is the annotation value
	Value string
}

// AnnotateNode annotates a Kubernetes node
func (k KubernetesClient) AnnotateNode(ctx context.Context, input AnnotateNodeInput) error {
	node, err := k.Client.CoreV1().Nodes().Get(ctx, input.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}

	if node == nil {
		return &NotFoundError{"node is nil"}
	}

	keyPath := fmt.Sprintf("/metadata/annotations/%s", jsonpointer.Escape(input.Key))
	patch := fmt.Sprintf(`[{"op":"add", "path":"%s", "value":"%s" }]`, keyPath, input.Value)
	_, err = k.Client.CoreV1().Nodes().Patch(ctx, node.Name, types.JSONPatchType, []byte(patch), metav1.PatchOptions{})
	if err != nil {
		return fmt.Errorf("failed to annotate node: %w", err)
	}

	return nil
}

type ApplyKubernetesManifestInput struct {
	// Manifest is the path to the Kubernetes manifest
	Manifest string
}

// ApplyKubernetesManifest applies a manifest with kubectl, stopping kubectl
// and returning the context error once ctx is done
func (k KubernetesClient) ApplyKubernetesManifest(ctx context.Context, input ApplyKubernetesManifestInput) error {
	args := []string{
		"apply",
		"-f",
		input.Manifest,
	}

	if kubeContext := getComputedKubeContext(); kubeContext != "" {
		args = append([]string{"--context", kubeContext}, args...)
	}

	if kubeconfigPath := getComputedKubeconfigPath(); kubeconfigPath != "" {
		args = append([]string{"--kubeconfig", kubeconfigPath}, args...)
	}

	upgradeCmd, err := common.CallExecCommandWithContext(ctx, common.ExecCommandInput{
		Command:     "kubectl",
		Args:        args,
		StreamStdio: true,
	})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("Unable to call kubectl command: %w", ctxErr)
	}
	if err != nil {
		return fmt.Errorf("Unable to call kubectl command: %w", err)
	}
	if upgradeCmd.ExitCode != 0 {
		return fmt.Errorf("Invalid exit code from kubectl command: %d", upgradeCmd.ExitCode)
	}

	return nil
}

// CreateJobInput contains all the information needed to create a Kubernetes job
type CreateJobInput struct {
	// Job is the Kubernetes job
	Job batchv1.Job

	// Namespace is the Kubernetes namespace
	Namespace string
}

// CreateJob creates a Kubernetes job
func (k KubernetesClient) CreateJob(ctx context.Context, input CreateJobInput) (batchv1.Job, error) {
	job, err := k.Client.BatchV1().Jobs(input.Namespace).Create(ctx, &input.Job, metav1.CreateOptions{})
	if err != nil {
		return batchv1.Job{}, err
	}

	if job == nil {
		return batchv1.Job{}, &NotFoundError{"job is nil"}
	}

	return *job, err
}

// CreateNamespaceInput contains all the information needed to create a Kubernetes namespace
type CreateNamespaceInput struct {
	// Name is the name of the Kubernetes namespace
	Name corev1.Namespace
}

// CreateNamespace creates a Kubernetes namespace
func (k KubernetesClient) CreateNamespace(ctx context.Context, input CreateNamespaceInput) (corev1.Namespace, error) {
	namespaces, err := k.ListNamespaces(ctx)
	if err != nil {
		return corev1.Namespace{}, err
	}

	for _, namespace := range namespaces {
		if namespace.Name == input.Name.Name {
			return namespace, nil
		}
	}

	namespace, err := k.Client.CoreV1().Namespaces().Create(ctx, &input.Name, metav1.CreateOptions{})
	if err != nil {
		return corev1.Namespace{}, err
	}

	if namespace == nil {
		return corev1.Namespace{}, &NotFoundError{"namespace is nil"}
	}

	return *namespace, err
}

// DeleteDeploymentInput contains all the information needed to delete one or more Kubernetes deployments
type DeleteDeploymentInput struct {
	// Name is the Kubernetes deployment name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string

	// LabelSelector is the Kubernetes label selector
	LabelSelector string
}

// DeleteDeployment deletes a Kubernetes deployment by name or label selector,
// using foreground propagation so dependent ReplicaSets and Pods are removed
// before the call returns.
func (k KubernetesClient) DeleteDeployment(ctx context.Context, input DeleteDeploymentInput) error {
	if input.Name == "" && input.LabelSelector == "" {
		return fmt.Errorf("name or label selector is required")
	}

	if input.Name != "" && input.LabelSelector != "" {
		return fmt.Errorf("name and label selector cannot be used together")
	}

	deleteOptions := metav1.DeleteOptions{
		PropagationPolicy: ptr.To(metav1.DeletePropagationForeground),
	}

	if input.Name != "" {
		return k.Client.AppsV1().Deployments(input.Namespace).Delete(ctx, input.Name, deleteOptions)
	}

	deployments, err := k.ListDeployments(ctx, ListDeploymentsInput{
		Namespace:     input.Namespace,
		LabelSelector: input.LabelSelector,
	})
	if err != nil {
		return fmt.Errorf("Error listing deployments: %w", err)
	}

	for _, deployment := range deployments {
		if err := k.Client.AppsV1().Deployments(input.Namespace).Delete(ctx, deployment.Name, deleteOptions); err != nil {
			return fmt.Errorf("Error deleting deployment %s: %w", deployment.Name, err)
		}
	}

	return nil
}

// DeleteIngressInput contains all the information needed to delete a Kubernetes ingress
type DeleteIngressInput struct {
	// Name is the Kubernetes ingress name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string
}

// DeleteIngress deletes a Kubernetes ingress
func (k KubernetesClient) DeleteIngress(ctx context.Context, input DeleteIngressInput) error {
	return k.Client.NetworkingV1().Ingresses(input.Namespace).Delete(ctx, input.Name, metav1.DeleteOptions{})
}

// DeleteJobInput contains all the information needed to delete a Kubernetes job
type DeleteJobInput struct {
	// Name is the Kubernetes job name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string
}

// DeleteJob deletes a Kubernetes job
func (k KubernetesClient) DeleteJob(ctx context.Context, input DeleteJobInput) error {
	return k.Client.BatchV1().Jobs(input.Namespace).Delete(ctx, input.Name, metav1.DeleteOptions{
		PropagationPolicy: ptr.To(metav1.DeletePropagationForeground),
	})
}

// DeleteNodeInput contains all the information needed to delete a Kubernetes node
type DeleteNodeInput struct {
	// Name is the Kubernetes node name
	Name string
}

// DeleteNode deletes a Kubernetes node
func (k KubernetesClient) DeleteNode(ctx context.Context, input DeleteNodeInput) error {
	return k.Client.CoreV1().Nodes().Delete(ctx, input.Name, metav1.DeleteOptions{})
}

// DrainNodeInput contains all the information needed to cordon and drain a Kubernetes node
type DrainNodeInput struct {
	// DisableEviction deletes pods instead of evicting them, which bypasses
	// PodDisruptionBudgets
	DisableEviction bool
	// Name is the Kubernetes node name
	Name string
	// Force also deletes pods that have no controller
	Force bool
	// SkipWaitForDeleteTimeoutSeconds skips waiting for pods whose deletion
	// timestamp is older than this many seconds, such as pods stuck
	// terminating on a NotReady node; zero waits for every pod
	SkipWaitForDeleteTimeoutSeconds int
	// Timeout bounds the drain; a zero value defaults to five minutes
	Timeout time.Duration
	// UncordonOnFailure uncordons the node again when the drain fails, unless
	// the node was already cordoned before the drain
	UncordonOnFailure bool
}

// newDrainHelper builds the kubectl drain helper for a drain, ignoring DaemonSet pods and
// deleting emptyDir data, with a five minute timeout when the input sets none
func newDrainHelper(ctx context.Context, client kubernetes.Interface, input DrainNodeInput) *drain.Helper {
	timeout := input.Timeout
	if timeout == 0 {
		timeout = 5 * time.Minute
	}

	return &drain.Helper{
		Ctx:                             ctx,
		Client:                          client,
		Force:                           input.Force,
		GracePeriodSeconds:              -1,
		IgnoreAllDaemonSets:             true,
		DeleteEmptyDirData:              true,
		DisableEviction:                 input.DisableEviction,
		SkipWaitForDeleteTimeoutSeconds: input.SkipWaitForDeleteTimeoutSeconds,
		Timeout:                         timeout,
		Out:                             os.Stdout,
		ErrOut:                          os.Stderr,
	}
}

// DrainNode cordons a Kubernetes node and evicts its pods, ignoring DaemonSet pods and
// deleting emptyDir data. A failed drain uncordons the node again when requested,
// unless the node was already cordoned before the drain.
func (k KubernetesClient) DrainNode(ctx context.Context, input DrainNodeInput) error {
	node, err := k.Client.CoreV1().Nodes().Get(ctx, input.Name, metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("failed to get node: %w", err)
	}

	helper := newDrainHelper(ctx, k.Client, input)
	wasCordoned := node.Spec.Unschedulable
	if err := drain.RunCordonOrUncordon(helper, node, true); err != nil {
		return fmt.Errorf("failed to cordon node: %w", err)
	}

	drainErr := drain.RunNodeDrain(helper, input.Name)
	if drainErr == nil {
		return nil
	}

	if input.UncordonOnFailure && !wasCordoned {
		if err := k.UncordonNode(context.Background(), UncordonNodeInput{Name: input.Name}); err != nil {
			return errors.Join(fmt.Errorf("failed to drain node: %w", drainErr), fmt.Errorf("failed to uncordon node: %w", err))
		}
	}

	return fmt.Errorf("failed to drain node: %w", drainErr)
}

// UncordonNodeInput contains all the information needed to uncordon a Kubernetes node
type UncordonNodeInput struct {
	// Name is the Kubernetes node name
	Name string
	// ClearAnnotation is an optional annotation key removed in the same patch
	ClearAnnotation string
}

// UncordonNode marks a Kubernetes node schedulable, optionally removing an annotation in the same patch
func (k KubernetesClient) UncordonNode(ctx context.Context, input UncordonNodeInput) error {
	patch := map[string]interface{}{
		"spec": map[string]interface{}{
			"unschedulable": nil,
		},
	}
	if input.ClearAnnotation != "" {
		patch["metadata"] = map[string]interface{}{
			"annotations": map[string]interface{}{
				input.ClearAnnotation: nil,
			},
		}
	}

	data, err := json.Marshal(patch)
	if err != nil {
		return fmt.Errorf("failed to marshal uncordon patch: %w", err)
	}

	_, err = k.Client.CoreV1().Nodes().Patch(ctx, input.Name, types.MergePatchType, data, metav1.PatchOptions{})
	if err != nil {
		return fmt.Errorf("failed to uncordon node: %w", err)
	}

	return nil
}

// GetPersistentVolumeInput contains all the information needed to get a Kubernetes persistent volume
type GetPersistentVolumeInput struct {
	// Name is the Kubernetes persistent volume name
	Name string
}

// GetPersistentVolume gets a Kubernetes persistent volume
func (k KubernetesClient) GetPersistentVolume(ctx context.Context, input GetPersistentVolumeInput) (corev1.PersistentVolume, error) {
	pv, err := k.Client.CoreV1().PersistentVolumes().Get(ctx, input.Name, metav1.GetOptions{})
	if err != nil {
		return corev1.PersistentVolume{}, err
	}

	if pv == nil {
		return corev1.PersistentVolume{}, &NotFoundError{"persistent volume is nil"}
	}

	return *pv, nil
}

// PinPersistentVolumeInput contains all the information needed to pin a persistent volume to a node
type PinPersistentVolumeInput struct {
	// Name is the Kubernetes persistent volume name
	Name string
	// Hostname is the kubernetes.io/hostname label value of the node
	Hostname string
}

// PinPersistentVolume sets a required node affinity on kubernetes.io/hostname on a persistent volume
// that has none. An existing affinity is immutable, so the API server rejects a change to it.
func (k KubernetesClient) PinPersistentVolume(ctx context.Context, input PinPersistentVolumeInput) error {
	patch := map[string]interface{}{
		"spec": map[string]interface{}{
			"nodeAffinity": hostnameNodeAffinity(input.Hostname),
		},
	}

	data, err := json.Marshal(patch)
	if err != nil {
		return fmt.Errorf("failed to marshal persistent volume patch: %w", err)
	}

	_, err = k.Client.CoreV1().PersistentVolumes().Patch(ctx, input.Name, types.MergePatchType, data, metav1.PatchOptions{})
	if err != nil {
		return fmt.Errorf("failed to pin persistent volume: %w", err)
	}

	return nil
}

// hostnameNodeAffinity returns a volume node affinity requiring the given kubernetes.io/hostname
func hostnameNodeAffinity(hostname string) *corev1.VolumeNodeAffinity {
	return &corev1.VolumeNodeAffinity{
		Required: &corev1.NodeSelector{
			NodeSelectorTerms: []corev1.NodeSelectorTerm{
				{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{
							Key:      "kubernetes.io/hostname",
							Operator: corev1.NodeSelectorOpIn,
							Values:   []string{hostname},
						},
					},
				},
			},
		},
	}
}

// DeletePodInput contains all the information needed to delete a Kubernetes pod
type DeletePodInput struct {
	// Name is the Kubernetes pod name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string

	// LabelSelector is the Kubernetes label selector
	LabelSelector string
}

// DeletePod deletes a Kubernetes pod
func (k KubernetesClient) DeletePod(ctx context.Context, input DeletePodInput) error {
	if input.Name == "" && input.LabelSelector == "" {
		return fmt.Errorf("name or label selector is required")
	}

	if input.Name != "" && input.LabelSelector != "" {
		return fmt.Errorf("name and label selector cannot be used together")
	}

	if input.Name != "" {
		return k.Client.CoreV1().Pods(input.Namespace).Delete(ctx, input.Name, metav1.DeleteOptions{})
	}

	// get the pods with the label selector
	pods, err := k.ListPods(ctx, ListPodsInput{
		Namespace:     input.Namespace,
		LabelSelector: input.LabelSelector,
	})
	if err != nil {
		return fmt.Errorf("Error listing pods: %w", err)
	}

	for _, pod := range pods {
		err := k.Client.CoreV1().Pods(input.Namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{})
		if err != nil {
			return fmt.Errorf("Error deleting pod %s: %w", pod.Name, err)
		}
	}

	return nil
}

// DeleteSecretInput contains all the information needed to delete a Kubernetes secret
type DeleteSecretInput struct {
	// Name is the Kubernetes secret name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string
}

// DeleteSecret deletes a Kubernetes secret
func (k KubernetesClient) DeleteSecret(ctx context.Context, input DeleteSecretInput) error {
	return k.Client.CoreV1().Secrets(input.Namespace).Delete(ctx, input.Name, metav1.DeleteOptions{})
}

// ExecCommandInput contains all the information needed to execute a command in a Kubernetes pod
type ExecCommandInput struct {
	// Command is the command to execute
	Command []string

	// ContainerName is the Kubernetes container name
	ContainerName string

	// Entrypoint is the command entrypoint
	Entrypoint string

	// Name is the Kubernetes pod name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string

	// Stderr is the error writer
	Stderr io.Writer

	// Stdout is the output writer
	Stdout io.Writer
}

// ExecCommand executes a command in a Kubernetes pod
func (k KubernetesClient) ExecCommand(ctx context.Context, input ExecCommandInput) error {
	coreclient, err := corev1client.NewForConfig(&k.RestConfig)
	if err != nil {
		return fmt.Errorf("Error creating corev1 client: %w", err)
	}

	req := coreclient.RESTClient().Post().
		Resource("pods").
		Namespace(input.Namespace).
		Name(input.Name).
		SubResource("exec")

	req.Param("container", input.ContainerName)
	req.Param("stdin", "true")
	req.Param("stdout", "true")
	req.Param("stderr", "true")

	if input.Entrypoint != "" {
		req.Param("command", input.Entrypoint)
	}
	for _, cmd := range input.Command {
		req.Param("command", cmd)
	}

	var stdout io.Writer
	if input.Stdout == nil {
		stdout = os.Stdout
	} else {
		stdout = input.Stdout
	}

	var stderr io.Writer
	if input.Stderr == nil {
		stderr = os.Stderr
	} else {
		stderr = input.Stderr
	}

	t := term.TTY{
		In:  os.Stdin,
		Out: stdout,
		Raw: true,
	}

	size := t.GetSize()
	sizeQueue := t.MonitorSize(size)
	actuallyTty := (sizeQueue != nil) || common.ToBool(os.Getenv("DOKKU_FORCE_TTY"))

	if actuallyTty {
		req.Param("tty", "true")
	} else {
		req.Param("tty", "false")
		t = term.TTY{
			In:  os.Stdin,
			Out: stdout,
			Raw: false,
		}
		size = t.GetSize()
		sizeQueue = t.MonitorSize(size)
	}

	return t.Safe(func() error {
		exec, err := remotecommand.NewSPDYExecutor(&k.RestConfig, "POST", req.URL())
		if err != nil {
			return fmt.Errorf("Error creating executor: %w", err)
		}

		return exec.StreamWithContext(ctx, remotecommand.StreamOptions{
			Stdin:  os.Stdin,
			Stdout: stdout,
			Stderr: stderr,
			Tty:    actuallyTty,
			TerminalSizeQueue: &terminalSizeQueueAdapter{
				delegate: sizeQueue,
			},
		})
	})
}

// terminalSizeQueueAdapter is an adapter for the terminal size queue to the remotecommand.TerminalSizeQueue interface
type terminalSizeQueueAdapter struct {
	delegate term.TerminalSizeQueue
}

// Next returns the next terminal size
func (a *terminalSizeQueueAdapter) Next() *remotecommand.TerminalSize {
	next := a.delegate.Next()
	if next == nil {
		return nil
	}
	return &remotecommand.TerminalSize{
		Width:  next.Width,
		Height: next.Height,
	}
}

// GetPodLogsInput contains all the information needed to get the logs for a Kubernetes pod
type GetLogsInput struct {
	// Name is the Kubernetes pod name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string
}

// GetLogs gets the logs for a Kubernetes pod
func (k KubernetesClient) GetLogs(ctx context.Context, input GetLogsInput) ([]byte, error) {
	logOptions := corev1.PodLogOptions{}

	request := k.Client.CoreV1().Pods(input.Namespace).GetLogs(input.Name, &logOptions)

	readCloser, err := request.Stream(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get logs: %w", err)
	}
	defer readCloser.Close()

	bytes, err := io.ReadAll(readCloser)
	if err != nil {
		return nil, fmt.Errorf("failed to read logs: %w", err)
	}

	return bytes, nil
}

// GetNodeInput contains all the information needed to get a Kubernetes node
type GetNodeInput struct {
	// Name is the Kubernetes node name
	Name string
}

// GetNode gets a Kubernetes node
func (k KubernetesClient) GetNode(ctx context.Context, input GetNodeInput) (Node, error) {
	if input.Name == "" {
		return Node{}, errors.New("node name is required")
	}

	node, err := k.Client.CoreV1().Nodes().Get(ctx, input.Name, metav1.GetOptions{})
	if err != nil {
		return Node{}, err
	}

	if node == nil {
		return Node{}, &NotFoundError{"node is nil"}
	}

	return kubernetesNodeToNode(*node), err
}

// GetJobInput contains all the information needed to get a Kubernetes job
type GetPodInput struct {
	// Name is the Kubernetes pod name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string
}

// GetPod gets a Kubernetes pod
func (k KubernetesClient) GetPod(ctx context.Context, input GetPodInput) (corev1.Pod, error) {
	pod, err := k.Client.CoreV1().Pods(input.Namespace).Get(ctx, input.Name, metav1.GetOptions{})
	if err != nil {
		return corev1.Pod{}, err
	}

	if pod == nil {
		return corev1.Pod{}, &NotFoundError{"pod is nil"}
	}

	return *pod, err
}

// GetSecretInput contains all the information needed to get a Kubernetes secret
type GetSecretInput struct {
	// Name is the Kubernetes secret name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string
}

// GetSecret gets a Kubernetes secret
func (k KubernetesClient) GetSecret(ctx context.Context, input GetSecretInput) (corev1.Secret, error) {
	secret, err := k.Client.CoreV1().Secrets(input.Namespace).Get(ctx, input.Name, metav1.GetOptions{})
	if err != nil {
		return corev1.Secret{}, err
	}

	if secret == nil {
		return corev1.Secret{}, &NotFoundError{"secret is nil"}
	}

	return *secret, err
}

// CertIssuerExistsInput contains all the information needed to look up a cert-manager issuer
type CertIssuerExistsInput struct {
	// Kind is the cert-manager issuer kind, either Issuer or ClusterIssuer
	Kind string

	// Name is the cert-manager issuer name
	Name string

	// Namespace is the namespace to search for a namespaced Issuer. It is ignored
	// for a cluster-scoped ClusterIssuer.
	Namespace string
}

// CertIssuerExists reports whether a cert-manager issuer of the given kind and name
// exists. A missing issuer returns false with no error, while an unreachable cluster,
// an absent cert-manager CRD, or insufficient permissions return an error so callers
// can distinguish "not there" from "could not tell".
func (k KubernetesClient) CertIssuerExists(ctx context.Context, input CertIssuerExistsInput) (bool, error) {
	resource := "clusterissuers"
	namespace := ""
	if input.Kind == CertIssuerKindIssuer {
		resource = "issuers"
		namespace = input.Namespace
	}

	gvr := schema.GroupVersionResource{
		Group:    "cert-manager.io",
		Version:  "v1",
		Resource: resource,
	}

	_, err := k.DynamicClient.Resource(gvr).Namespace(namespace).Get(ctx, input.Name, metav1.GetOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return false, nil
		}
		return false, err
	}

	return true, nil
}

// LabelNodeInput contains all the information needed to label a Kubernetes node
type LabelNodeInput struct {
	// Name is the Kubernetes node name
	Name string
	// Key is the label key
	Key string
	// Value is the label value
	Value string
}

// LabelNode labels a Kubernetes node
func (k KubernetesClient) LabelNode(ctx context.Context, input LabelNodeInput) error {
	node, err := k.Client.CoreV1().Nodes().Get(ctx, input.Name, metav1.GetOptions{})
	if err != nil {
		return err
	}

	if node == nil {
		return &NotFoundError{"node is nil"}
	}

	keyPath := fmt.Sprintf("/metadata/labels/%s", jsonpointer.Escape(input.Key))
	patch := fmt.Sprintf(`[{"op":"add", "path":"%s", "value":"%s" }]`, keyPath, input.Value)
	_, err = k.Client.CoreV1().Nodes().Patch(ctx, node.Name, types.JSONPatchType, []byte(patch), metav1.PatchOptions{})
	if err != nil {
		return fmt.Errorf("failed to label node: %w", err)
	}

	return nil
}

// ListClusterTriggerAuthenticationsInput contains all the information needed to list Kubernetes trigger authentications
type ListClusterTriggerAuthenticationsInput struct {
	// Namespace is the Kubernetes namespace
	Namespace string

	// LabelSelector is the Kubernetes label selector
	LabelSelector string
}

// ListClusterTriggerAuthentications lists Kubernetes trigger authentications
func (k KubernetesClient) ListClusterTriggerAuthentications(ctx context.Context, input ListClusterTriggerAuthenticationsInput) ([]kedav1alpha1.ClusterTriggerAuthentication, error) {
	listOptions := metav1.ListOptions{LabelSelector: input.LabelSelector}

	gvr := schema.GroupVersionResource{
		Group:    "keda.sh",
		Version:  "v1alpha1",
		Resource: "clustertriggerauthentications",
	}

	response, err := k.DynamicClient.Resource(gvr).Namespace(input.Namespace).List(ctx, listOptions)
	if err != nil {
		return []kedav1alpha1.ClusterTriggerAuthentication{}, err
	}

	if response == nil {
		return []kedav1alpha1.ClusterTriggerAuthentication{}, &NilResponseError{"cluster trigger authentications is nil"}
	}

	triggerAuthentications := []kedav1alpha1.ClusterTriggerAuthentication{}
	for _, triggerAuthentication := range response.Items {
		var ta kedav1alpha1.ClusterTriggerAuthentication
		err := runtime.DefaultUnstructuredConverter.FromUnstructured(triggerAuthentication.Object, &ta)
		if err != nil {
			return []kedav1alpha1.ClusterTriggerAuthentication{}, err
		}

		triggerAuthentications = append(triggerAuthentications, ta)
	}

	return triggerAuthentications, nil
}

// ListCronJobsInput contains all the information needed to list Kubernetes cron jobs
type ListCronJobsInput struct {
	// LabelSelector is the Kubernetes label selector
	LabelSelector string

	// Namespace is the Kubernetes namespace
	Namespace string
}

// ListCronJobs lists Kubernetes cron jobs
func (k KubernetesClient) ListCronJobs(ctx context.Context, input ListCronJobsInput) ([]batchv1.CronJob, error) {
	listOptions := metav1.ListOptions{}
	if input.LabelSelector != "" {
		listOptions.LabelSelector = input.LabelSelector
	}

	cronJobs, err := k.Client.BatchV1().CronJobs(input.Namespace).List(ctx, listOptions)
	if err != nil {
		return []batchv1.CronJob{}, err
	}

	if cronJobs == nil {
		return []batchv1.CronJob{}, &NilResponseError{"cron jobs is nil"}
	}

	return cronJobs.Items, err
}

// ListDeploymentsInput contains all the information needed to list Kubernetes deployments
type ListDeploymentsInput struct {
	// Namespace is the Kubernetes namespace
	Namespace string

	// LabelSelector is the Kubernetes label selector
	LabelSelector string
}

// ListDeployments lists Kubernetes deployments
func (k KubernetesClient) ListDeployments(ctx context.Context, input ListDeploymentsInput) ([]appsv1.Deployment, error) {
	listOptions := metav1.ListOptions{LabelSelector: input.LabelSelector}
	deployments, err := k.Client.AppsV1().Deployments(input.Namespace).List(ctx, listOptions)
	if err != nil {
		return []appsv1.Deployment{}, err
	}

	if deployments == nil {
		return []appsv1.Deployment{}, &NilResponseError{"deployments list is nil"}
	}

	return deployments.Items, nil
}

// ListIngressesInput contains all the information needed to list Kubernetes ingresses
type ListIngressesInput struct {
	// Namespace is the Kubernetes namespace
	Namespace string

	// LabelSelector is the Kubernetes label selector
	LabelSelector string
}

// ListIngresses lists Kubernetes ingresses
func (k KubernetesClient) ListIngresses(ctx context.Context, input ListIngressesInput) ([]networkingv1.Ingress, error) {
	listOptions := metav1.ListOptions{LabelSelector: input.LabelSelector}
	ingresses, err := k.Client.NetworkingV1().Ingresses(input.Namespace).List(ctx, listOptions)
	if err != nil {
		return []networkingv1.Ingress{}, err
	}

	if ingresses == nil {
		return []networkingv1.Ingress{}, &NilResponseError{"ingresses is nil"}
	}

	return ingresses.Items, nil
}

// ListNamespaces lists Kubernetes namespaces
func (k KubernetesClient) ListNamespaces(ctx context.Context) ([]corev1.Namespace, error) {
	namespaces, err := k.Client.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		return []corev1.Namespace{}, err
	}
	if namespaces == nil {
		return []corev1.Namespace{}, &NilResponseError{"namespaces list is nil"}
	}

	return namespaces.Items, nil
}

// ListNodesInput contains all the information needed to list Kubernetes nodes
type ListNodesInput struct {
	// LabelSelector is the Kubernetes label selector
	LabelSelector string
}

// ListNodes lists Kubernetes nodes
func (k KubernetesClient) ListNodes(ctx context.Context, input ListNodesInput) ([]corev1.Node, error) {
	listOptions := metav1.ListOptions{}
	if input.LabelSelector != "" {
		common.LogDebug(fmt.Sprintf("Using label selector: %s", input.LabelSelector))
		listOptions.LabelSelector = input.LabelSelector
	}
	nodeList, err := k.Client.CoreV1().Nodes().List(ctx, listOptions)
	if err != nil {
		return []corev1.Node{}, err
	}

	if nodeList == nil {
		return []corev1.Node{}, &NilResponseError{"pod list is nil"}
	}

	return nodeList.Items, err
}

// ListPodsInput contains all the information needed to list Kubernetes pods
type ListPodsInput struct {
	// Namespace is the Kubernetes namespace
	Namespace string

	// LabelSelector is the Kubernetes label selector
	LabelSelector string
}

// ListPods lists Kubernetes pods
func (k KubernetesClient) ListPods(ctx context.Context, input ListPodsInput) ([]corev1.Pod, error) {
	listOptions := metav1.ListOptions{LabelSelector: input.LabelSelector}
	podList, err := k.Client.CoreV1().Pods(input.Namespace).List(ctx, listOptions)
	if err != nil {
		return []corev1.Pod{}, err
	}

	if podList == nil {
		return []corev1.Pod{}, &NilResponseError{"pod list is nil"}
	}

	return podList.Items, err
}

// ListServicesInput contains all the information needed to list Kubernetes services
type ListServicesInput struct {
	// Namespace is the Kubernetes namespace
	Namespace string

	// LabelSelector is the Kubernetes label selector
	LabelSelector string
}

// ListServices lists Kubernetes services
func (k KubernetesClient) ListServices(ctx context.Context, input ListServicesInput) ([]corev1.Service, error) {
	listOptions := metav1.ListOptions{LabelSelector: input.LabelSelector}
	services, err := k.Client.CoreV1().Services(input.Namespace).List(ctx, listOptions)
	if err != nil {
		return []corev1.Service{}, err
	}

	if services == nil {
		return []corev1.Service{}, &NilResponseError{"services list is nil"}
	}

	return services.Items, nil
}

// ListTriggerAuthenticationsInput contains all the information needed to list Kubernetes trigger authentications
type ListTriggerAuthenticationsInput struct {
	// Namespace is the Kubernetes namespace
	Namespace string

	// LabelSelector is the Kubernetes label selector
	LabelSelector string
}

// ListTriggerAuthentications lists Kubernetes trigger authentications
func (k KubernetesClient) ListTriggerAuthentications(ctx context.Context, input ListTriggerAuthenticationsInput) ([]kedav1alpha1.TriggerAuthentication, error) {
	listOptions := metav1.ListOptions{LabelSelector: input.LabelSelector}

	gvr := schema.GroupVersionResource{
		Group:    "keda.sh",
		Version:  "v1alpha1",
		Resource: "triggerauthentications",
	}

	response, err := k.DynamicClient.Resource(gvr).Namespace(input.Namespace).List(ctx, listOptions)
	if err != nil {
		return []kedav1alpha1.TriggerAuthentication{}, err
	}

	if response == nil {
		return []kedav1alpha1.TriggerAuthentication{}, &NilResponseError{"trigger authentications is nil"}
	}

	triggerAuthentications := []kedav1alpha1.TriggerAuthentication{}
	for _, triggerAuthentication := range response.Items {
		var ta kedav1alpha1.TriggerAuthentication
		err := runtime.DefaultUnstructuredConverter.FromUnstructured(triggerAuthentication.Object, &ta)
		if err != nil {
			return []kedav1alpha1.TriggerAuthentication{}, err
		}

		triggerAuthentications = append(triggerAuthentications, ta)
	}

	return triggerAuthentications, nil
}

// ResumeCronJobsInput contains all the information needed to resume a Kubernetes cron job
type ResumeCronJobsInput struct {
	// LabelSelector is the Kubernetes label selector
	LabelSelector string

	// Namespace is the Kubernetes namespace
	Namespace string
}

// ResumeCronJobs resumes a Kubernetes cron job
func (k KubernetesClient) ResumeCronJobs(ctx context.Context, input ResumeCronJobsInput) error {
	cronJobs, err := k.Client.BatchV1().CronJobs(input.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: input.LabelSelector,
	})
	if err != nil {
		return err
	}

	for _, cronJob := range cronJobs.Items {
		cronJob.Spec.Suspend = ptr.To(false)
		_, err := k.Client.BatchV1().CronJobs(input.Namespace).Update(ctx, &cronJob, metav1.UpdateOptions{})
		if err != nil {
			return err
		}
	}

	return nil
}

// ScaleDeploymentInput contains all the information needed to scale a Kubernetes deployment
type ScaleDeploymentInput struct {
	// Name is the Kubernetes deployment name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string

	// Replicas is the number of replicas to scale to
	Replicas int32
}

// ScaleDeployment scales a Kubernetes deployment
func (k KubernetesClient) ScaleDeployment(ctx context.Context, input ScaleDeploymentInput) error {
	_, err := k.Client.AppsV1().Deployments(input.Namespace).UpdateScale(ctx, input.Name, &autoscalingv1.Scale{
		ObjectMeta: metav1.ObjectMeta{
			Name:      input.Name,
			Namespace: input.Namespace,
		},
		Spec: autoscalingv1.ScaleSpec{
			Replicas: input.Replicas,
		},
	}, metav1.UpdateOptions{})
	if err != nil {
		return err
	}

	return nil
}

// SetDeploymentImagePullSecretsInput contains all the information needed to overwrite a Deployment's imagePullSecrets list
type SetDeploymentImagePullSecretsInput struct {
	// Name is the Kubernetes deployment name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string

	// ImagePullSecrets is the desired list of imagePullSecret names. May be empty.
	ImagePullSecrets []string
}

// SetDeploymentImagePullSecrets overwrites the deployment pod template's imagePullSecrets list with exactly
// the names supplied in input.ImagePullSecrets. Strategic-merge patches honor patchMergeKey semantics, which
// is precisely what causes leaked entries to accumulate in the first place. To force a hard replace we use
// a JSON merge patch on the imagePullSecrets path; JSON merge patch replaces array fields wholesale.
func (k KubernetesClient) SetDeploymentImagePullSecrets(ctx context.Context, input SetDeploymentImagePullSecretsInput) error {
	type patchPodSpec struct {
		ImagePullSecrets []corev1.LocalObjectReference `json:"imagePullSecrets"`
	}
	type patchPodTemplate struct {
		Spec patchPodSpec `json:"spec"`
	}
	type patchSpec struct {
		Template patchPodTemplate `json:"template"`
	}
	type patchBody struct {
		Spec patchSpec `json:"spec"`
	}

	refs := make([]corev1.LocalObjectReference, 0, len(input.ImagePullSecrets))
	for _, name := range input.ImagePullSecrets {
		refs = append(refs, corev1.LocalObjectReference{Name: name})
	}

	body := patchBody{
		Spec: patchSpec{
			Template: patchPodTemplate{
				Spec: patchPodSpec{
					ImagePullSecrets: refs,
				},
			},
		},
	}

	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("error marshalling deployment patch: %w", err)
	}

	_, err = k.Client.AppsV1().Deployments(input.Namespace).Patch(ctx, input.Name, types.MergePatchType, data, metav1.PatchOptions{})
	if err != nil {
		return fmt.Errorf("error patching deployment imagePullSecrets: %w", err)
	}

	return nil
}

type StreamLogsInput struct {
	// ContainerName is the Kubernetes container name
	ContainerName string

	// Follow is whether to follow the logs
	Follow bool

	// LabelSelector is the Kubernetes label selector
	LabelSelector []string

	// Namespace is the Kubernetes namespace
	Namespace string

	// Quiet is whether to suppress output
	Quiet bool

	// SinceSeconds is the number of seconds to go back
	SinceSeconds int64

	// TailLines is the number of lines to tail
	TailLines int64
}

func (k KubernetesClient) StreamLogs(ctx context.Context, input StreamLogsInput) error {
	ctx, cancel := context.WithCancel(ctx)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGHUP,
		syscall.SIGINT,
		syscall.SIGQUIT,
		syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
	}()

	if err := k.Ping(); err != nil {
		return fmt.Errorf("kubernetes api not available: %w", err)
	}

	labelSelector := input.LabelSelector
	processIndex := 0
	if input.ContainerName != "" {
		parts := strings.SplitN(input.ContainerName, ".", 2)
		if len(parts) == 2 {
			var err error
			input.ContainerName = parts[0]
			processIndex, err = strconv.Atoi(parts[1])
			if err != nil {
				return fmt.Errorf("Error parsing process index: %w", err)
			}
		}
		labelSelector = append(labelSelector, fmt.Sprintf("app.kubernetes.io/name=%s", input.ContainerName))
	}

	pods, err := k.ListPods(ctx, ListPodsInput{
		Namespace:     input.Namespace,
		LabelSelector: strings.Join(labelSelector, ","),
	})
	if err != nil {
		return fmt.Errorf("Error listing pods: %w", err)
	}
	if len(pods) == 0 {
		return fmt.Errorf("No pods found matching specified labels")
	}

	if os.Getenv("FORCE_TTY") == "1" {
		color.NoColor = false
	}

	logOptions := corev1.PodLogOptions{
		Follow: input.Follow,
	}
	if input.TailLines > 0 {
		logOptions.TailLines = ptr.To(input.TailLines)
	}
	if input.SinceSeconds != 0 {
		// round up to the nearest second
		sec := int64(time.Duration(input.SinceSeconds * int64(time.Second)).Seconds())
		logOptions.SinceSeconds = &sec
	}

	requests := make([]rest.ResponseWrapper, len(pods))
	for i := 0; i < len(pods); i++ {
		if processIndex > 0 && i != (processIndex-1) {
			continue
		}

		podName := pods[i].Name
		requests[i] = k.Client.CoreV1().Pods(input.Namespace).GetLogs(podName, &logOptions)
	}

	reader, writer := io.Pipe()
	wg := &sync.WaitGroup{}
	wg.Add(len(requests))

	colors := []color.Attribute{
		color.FgRed,
		color.FgYellow,
		color.FgGreen,
		color.FgCyan,
		color.FgBlue,
		color.FgMagenta,
	}

	for i := 0; i < len(requests); i++ {
		request := requests[i]
		podName := pods[i].Name
		podColor := colors[i%len(colors)]
		dynoText := color.New(podColor).SprintFunc()
		prefix := dynoText(fmt.Sprintf("app[%s]: ", podName))

		go func(ctx context.Context, request rest.ResponseWrapper, prefix string) {
			defer wg.Done()

			out := k.addPrefixingWriter(writer, prefix, input.Quiet)
			if err := streamLogsFromRequest(ctx, request, out); err != nil {
				// check if error is context canceled
				if errors.Is(err, context.Canceled) {
					writer.Close()
					return
				}

				writer.CloseWithError(err)
				return
			}
		}(ctx, request, prefix)
	}

	go func() {
		wg.Wait()
		writer.Close()
	}()

	_, err = io.Copy(os.Stdout, reader)
	return err
}

func (k KubernetesClient) addPrefixingWriter(writer *io.PipeWriter, prefix string, quiet bool) io.Writer {
	if quiet {
		return writer
	}

	return &common.PrefixingWriter{
		Prefix: []byte(prefix),
		Writer: writer,
	}
}

func streamLogsFromRequest(ctx context.Context, request rest.ResponseWrapper, out io.Writer) error {
	readCloser, err := request.Stream(ctx)
	if err != nil {
		return err
	}
	defer readCloser.Close()

	r := bufio.NewReader(readCloser)
	for {
		bytes, err := r.ReadBytes('\n')

		if _, err := out.Write(bytes); err != nil {
			return err
		}

		if err != nil {
			if err != io.EOF {
				return err
			}
			return nil
		}
	}
}

// SuspendCronJobsInput contains all the information needed to suspend a Kubernetes cron job
type SuspendCronJobsInput struct {
	// LabelSelector is the Kubernetes label selector
	LabelSelector string

	// Namespace is the Kubernetes namespace
	Namespace string
}

// SuspendCronJobs suspends a Kubernetes cron job
func (k KubernetesClient) SuspendCronJobs(ctx context.Context, input SuspendCronJobsInput) error {
	cronJobs, err := k.Client.BatchV1().CronJobs(input.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: input.LabelSelector,
	})
	if err != nil {
		return err
	}

	for _, cronJob := range cronJobs.Items {
		cronJob.Spec.Suspend = ptr.To(true)
		_, err := k.Client.BatchV1().CronJobs(input.Namespace).Update(ctx, &cronJob, metav1.UpdateOptions{})
		if err != nil {
			return err
		}
	}

	return nil
}

// customResourceDefinitionGVR is the resource the apiextensions API serves
// CustomResourceDefinitions from
var customResourceDefinitionGVR = schema.GroupVersionResource{
	Group:    "apiextensions.k8s.io",
	Version:  "v1",
	Resource: "customresourcedefinitions",
}

// ApplyCRDsInput contains all the information needed to apply CustomResourceDefinitions
type ApplyCRDsInput struct {
	// CRDs are the CustomResourceDefinitions to apply
	CRDs []*unstructured.Unstructured

	// FieldManager is the server-side apply field manager
	FieldManager string
}

// ApplyCRDs server-side applies CustomResourceDefinitions, taking ownership of
// any field another manager set. CRDs are too large for client-side apply's
// last-applied annotation, so server-side apply is the only way to update them.
func (k KubernetesClient) ApplyCRDs(ctx context.Context, input ApplyCRDsInput) error {
	fieldManager := input.FieldManager
	if fieldManager == "" {
		fieldManager = "dokku"
	}

	for _, crd := range input.CRDs {
		_, err := k.DynamicClient.Resource(customResourceDefinitionGVR).Apply(ctx, crd.GetName(), crd, metav1.ApplyOptions{
			FieldManager: fieldManager,
			Force:        true,
		})
		if err != nil {
			return fmt.Errorf("Unable to apply CRD %s: %w", crd.GetName(), err)
		}
	}
	return nil
}

// ClusterRoleBindingInput identifies a Kubernetes cluster role binding
type ClusterRoleBindingInput struct {
	// Name is the cluster role binding name
	Name string
}

// GetClusterRoleBinding gets a Kubernetes cluster role binding
func (k KubernetesClient) GetClusterRoleBinding(ctx context.Context, input ClusterRoleBindingInput) (rbacv1.ClusterRoleBinding, error) {
	binding, err := k.Client.RbacV1().ClusterRoleBindings().Get(ctx, input.Name, metav1.GetOptions{})
	if err != nil {
		return rbacv1.ClusterRoleBinding{}, err
	}
	if binding == nil {
		return rbacv1.ClusterRoleBinding{}, &NilResponseError{
			Message: fmt.Sprintf("cluster role binding %s response is nil", input.Name),
		}
	}
	return *binding, nil
}

// DeleteClusterRoleBinding deletes a Kubernetes cluster role binding
func (k KubernetesClient) DeleteClusterRoleBinding(ctx context.Context, input ClusterRoleBindingInput) error {
	return k.Client.RbacV1().ClusterRoleBindings().Delete(ctx, input.Name, metav1.DeleteOptions{})
}

// errPlanCRDNotFound is returned when the system-upgrade-controller Plan CRD is not served
var errPlanCRDNotFound = errors.New("the upgrade.cattle.io Plan CRD is not installed")

// upgradePlanGVR is the resource system-upgrade-controller serves Plans as
var upgradePlanGVR = schema.GroupVersionResource{
	Group:    "upgrade.cattle.io",
	Version:  "v1",
	Resource: "plans",
}

// helmChartGVR is the resource the k3s helm controller serves HelmCharts as
var helmChartGVR = schema.GroupVersionResource{
	Group:    "helm.cattle.io",
	Version:  "v1",
	Resource: "helmcharts",
}

// UpgradePlan is a system-upgrade-controller Plan as read by the upgrade command
type UpgradePlan struct {
	// Name is the Plan name
	Name string

	// Labels are the Plan labels
	Labels map[string]string

	// LatestHash is the Plan's status.latestHash
	LatestHash string

	// Version is the Plan's spec.version
	Version string
}

// Managed reports whether the Plan is managed by dokku
func (p UpgradePlan) Managed() bool {
	return p.Labels[upgradeManagedByLabel] == upgradeManagedByValue
}

// ListUpgradePlans lists the system-upgrade-controller Plans in the system-upgrade
// namespace, returning errPlanCRDNotFound when the Plan CRD is not served
func (k KubernetesClient) ListUpgradePlans(ctx context.Context) ([]UpgradePlan, error) {
	response, err := k.DynamicClient.Resource(upgradePlanGVR).Namespace(upgradeNamespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil, errPlanCRDNotFound
		}
		return nil, err
	}

	if response == nil {
		return nil, &NilResponseError{"plans list is nil"}
	}

	plans := []UpgradePlan{}
	for _, item := range response.Items {
		version, _, _ := unstructured.NestedString(item.Object, "spec", "version")
		latestHash, _, _ := unstructured.NestedString(item.Object, "status", "latestHash")
		plans = append(plans, UpgradePlan{
			Name:       item.GetName(),
			Labels:     item.GetLabels(),
			LatestHash: latestHash,
			Version:    version,
		})
	}
	return plans, nil
}

// ApplyUpgradePlan server-side applies a system-upgrade-controller Plan
func (k KubernetesClient) ApplyUpgradePlan(ctx context.Context, plan *unstructured.Unstructured) error {
	_, err := k.DynamicClient.Resource(upgradePlanGVR).Namespace(plan.GetNamespace()).Apply(ctx, plan.GetName(), plan, metav1.ApplyOptions{
		FieldManager: "dokku",
		Force:        true,
	})
	if err != nil {
		return fmt.Errorf("Unable to apply upgrade plan %s: %w", plan.GetName(), err)
	}
	return nil
}

// DeleteUpgradePlan deletes a system-upgrade-controller Plan, ignoring a Plan that does not exist
func (k KubernetesClient) DeleteUpgradePlan(ctx context.Context, name string) error {
	err := k.DynamicClient.Resource(upgradePlanGVR).Namespace(upgradeNamespace).Delete(ctx, name, metav1.DeleteOptions{})
	if err != nil && !k8serrors.IsNotFound(err) {
		return fmt.Errorf("Unable to delete upgrade plan %s: %w", name, err)
	}
	return nil
}

// ListUpgradePlanJobs lists the Jobs system-upgrade-controller created for any Plan
func (k KubernetesClient) ListUpgradePlanJobs(ctx context.Context) ([]batchv1.Job, error) {
	jobs, err := k.Client.BatchV1().Jobs(upgradeNamespace).List(ctx, metav1.ListOptions{
		LabelSelector: upgradeJobPlanLabel,
	})
	if err != nil {
		return nil, err
	}

	if jobs == nil {
		return nil, &NilResponseError{"jobs list is nil"}
	}

	return jobs.Items, nil
}

// GetDeploymentInput contains all the information needed to get a Kubernetes deployment
type GetDeploymentInput struct {
	// Name is the Kubernetes deployment name
	Name string

	// Namespace is the Kubernetes namespace
	Namespace string
}

// GetDeployment gets a Kubernetes deployment. A missing deployment returns an
// error for which k8serrors.IsNotFound is true.
func (k KubernetesClient) GetDeployment(ctx context.Context, input GetDeploymentInput) (appsv1.Deployment, error) {
	deployment, err := k.Client.AppsV1().Deployments(input.Namespace).Get(ctx, input.Name, metav1.GetOptions{})
	if err != nil {
		return appsv1.Deployment{}, err
	}

	if deployment == nil {
		return appsv1.Deployment{}, &NilResponseError{"deployment is nil"}
	}

	return *deployment, nil
}

// ListPodDisruptionBudgets lists the PodDisruptionBudgets of every namespace
func (k KubernetesClient) ListPodDisruptionBudgets(ctx context.Context) ([]policyv1.PodDisruptionBudget, error) {
	pdbs, err := k.Client.PolicyV1().PodDisruptionBudgets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	if pdbs == nil {
		return nil, &NilResponseError{"pod disruption budgets list is nil"}
	}

	return pdbs.Items, nil
}

// ListPersistentVolumes lists every PersistentVolume
func (k KubernetesClient) ListPersistentVolumes(ctx context.Context) ([]corev1.PersistentVolume, error) {
	pvs, err := k.Client.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	if pvs == nil {
		return nil, &NilResponseError{"persistent volumes list is nil"}
	}

	return pvs.Items, nil
}

// ListHelmCharts lists the k3s helm controller HelmCharts in a namespace,
// returning none when the HelmChart CRD is not served
func (k KubernetesClient) ListHelmCharts(ctx context.Context, namespace string) ([]unstructured.Unstructured, error) {
	response, err := k.DynamicClient.Resource(helmChartGVR).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return []unstructured.Unstructured{}, nil
		}
		return nil, err
	}

	if response == nil {
		return nil, &NilResponseError{"helm charts list is nil"}
	}

	return response.Items, nil
}

// ListCRDs lists every CustomResourceDefinition
func (k KubernetesClient) ListCRDs(ctx context.Context) ([]unstructured.Unstructured, error) {
	response, err := k.DynamicClient.Resource(customResourceDefinitionGVR).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}

	if response == nil {
		return nil, &NilResponseError{"custom resource definitions list is nil"}
	}

	return response.Items, nil
}

// RemoveNodeMetadataInput contains all the information needed to remove a label or annotation from a node
type RemoveNodeMetadataInput struct {
	// Name is the Kubernetes node name
	Name string

	// Key is the label or annotation key
	Key string
}

// removeNodeMetadata sets a node label or annotation to null with a merge patch,
// which is a no-op on a node without it
func (k KubernetesClient) removeNodeMetadata(ctx context.Context, field string, input RemoveNodeMetadataInput) error {
	patch := map[string]interface{}{
		"metadata": map[string]interface{}{
			field: map[string]interface{}{
				input.Key: nil,
			},
		},
	}

	data, err := json.Marshal(patch)
	if err != nil {
		return fmt.Errorf("failed to marshal node patch: %w", err)
	}

	_, err = k.Client.CoreV1().Nodes().Patch(ctx, input.Name, types.MergePatchType, data, metav1.PatchOptions{})
	return err
}

// RemoveNodeLabel removes a label from a node, doing nothing when the node does not carry it
func (k KubernetesClient) RemoveNodeLabel(ctx context.Context, input RemoveNodeMetadataInput) error {
	if err := k.removeNodeMetadata(ctx, "labels", input); err != nil {
		return fmt.Errorf("failed to remove node label: %w", err)
	}
	return nil
}

// RemoveNodeAnnotation removes an annotation from a node, doing nothing when the node does not carry it
func (k KubernetesClient) RemoveNodeAnnotation(ctx context.Context, input RemoveNodeMetadataInput) error {
	if err := k.removeNodeMetadata(ctx, "annotations", input); err != nil {
		return fmt.Errorf("failed to remove node annotation: %w", err)
	}
	return nil
}
