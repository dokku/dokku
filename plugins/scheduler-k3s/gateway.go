package scheduler_k3s

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dokku/dokku/plugins/common"
	"helm.sh/helm/v3/pkg/release"
	corev1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/wait"
)

const (
	// GatewayAPIVersion is the group version of the Gateway API resources dokku uses
	GatewayAPIVersion = "gateway.networking.k8s.io/v1"

	// GatewayName is the name of the Gateway every app attaches to
	GatewayName = "dokku"

	// GatewayReleaseName is the helm release holding the Gateway
	GatewayReleaseName = "dokku-gateway"

	// ClusterIssuersReleaseName is the helm release holding the letsencrypt
	// ClusterIssuers
	ClusterIssuersReleaseName = "cluster-issuers"

	// ClusterIssuersNamespace is the namespace of the ClusterIssuers release
	ClusterIssuersNamespace = "cert-manager"

	// gatewayKubeVersion is the Kubernetes version range k3s bundles the
	// Gateway API CRDs in
	gatewayKubeVersion = ">=1.37.0-0"

	// gatewayCRDNamespace is the namespace of the gateway-api-crd release
	gatewayCRDNamespace = "kube-system"

	// gatewayCRDReleaseName is the helm release k3s installs the Gateway API
	// CRDs with
	gatewayCRDReleaseName = "gateway-api-crd"

	// gatewayCRDPodSelector selects the pods of the job k3s installs the
	// Gateway API CRDs with
	gatewayCRDPodSelector = "helmcharts.helm.cattle.io/chart=" + gatewayCRDReleaseName

	// gatewayKindsInterval is how often the Gateway API kinds are looked up
	// while waiting for k3s to install them
	gatewayKindsInterval = 2 * time.Second

	// gatewayKindsTimeout is how long k3s may take to install the Gateway API CRDs
	gatewayKindsTimeout = 5 * time.Minute

	// gatewayGoneInterval is how often an uninstalled Gateway is checked for
	gatewayGoneInterval = 2 * time.Second

	// gatewayGoneTimeout is how long an uninstalled Gateway may take to go
	gatewayGoneTimeout = 5 * time.Minute
)

// minimumGatewayChartVersions are the oldest chart versions that work with
// the Gateway API resources dokku creates, keyed by release name. Older
// versions are only selected on a Kubernetes version k3s does not support
// Gateway API ingress classes on, so they only matter on external clusters.
var minimumGatewayChartVersions = map[string]string{
	"cert-manager": "v1.21.0",
	"traefik":      "43.0.0",
}

// GatewayChartValues are the values of the chart holding the Gateway
type GatewayChartValues struct {
	Global GatewayGlobalValues `yaml:"global"`
}

// GatewayGlobalValues are the global values of the chart holding the Gateway
type GatewayGlobalValues struct {
	// ControllerName is the controller of the GatewayClass, empty when the
	// controller's own chart creates the GatewayClass
	ControllerName string `yaml:"controller_name"`

	// EnvoyProxy is whether the GatewayClass is configured with an EnvoyProxy
	EnvoyProxy bool `yaml:"envoy_proxy"`

	// HTTPPort is the port of the Gateway's own HTTP listener
	HTTPPort int32 `yaml:"http_port"`

	// IngressClass is the ingress class, which also names the GatewayClass
	IngressClass string `yaml:"ingress_class"`

	// Name is the name of the Gateway
	Name string `yaml:"name"`

	// Namespace is the namespace of the Gateway
	Namespace string `yaml:"namespace"`
}

// gatewayNamespace returns the namespace of the Gateway of an ingress class,
// which is the namespace of its controller, empty for any other class
func gatewayNamespace(ingressClass string) string {
	if !isGatewayClass(ingressClass) {
		return ""
	}
	chart, _ := selectedIngressChart(ingressClass, HelmCharts)
	return chart.Namespace
}

// gatewayChartValues returns the values of the chart holding the Gateway of
// an ingress class
func gatewayChartValues(ingressClass string) GatewayChartValues {
	gateway := ingressClassDefinitions[ingressClass].Gateway
	return GatewayChartValues{
		Global: GatewayGlobalValues{
			ControllerName: gateway.ControllerName,
			EnvoyProxy:     ingressClass == IngressClassEnvoyGateway,
			HTTPPort:       gateway.HTTPPort,
			IngressClass:   ingressClass,
			Name:           GatewayName,
			Namespace:      gatewayNamespace(ingressClass),
		},
	}
}

// requiredGatewayKinds returns the Gateway API kinds a cluster must serve for
// an ingress class. Traefik watches TCPRoutes whether or not any exist, and
// serves no route until it can.
func requiredGatewayKinds(ingressClass string) []string {
	if !isGatewayClass(ingressClass) {
		return nil
	}
	if ingressClass == IngressClassTraefikGateway {
		return []string{"ListenerSet", "TCPRoute"}
	}
	return []string{"ListenerSet"}
}

// verifiedGatewayKinds returns the Gateway API kinds a cluster that bundles the
// CRDs is checked for. Without a Gateway API ingress class, these are the kinds
// any of them needs, so that switching to one works.
func verifiedGatewayKinds(ingressClass string) []string {
	if isGatewayClass(ingressClass) {
		return requiredGatewayKinds(ingressClass)
	}

	kinds := []string{}
	for _, name := range ingressClassNames() {
		for _, kind := range requiredGatewayKinds(name) {
			if !slices.Contains(kinds, kind) {
				kinds = append(kinds, kind)
			}
		}
	}
	return kinds
}

// servedGatewayKinds returns the Gateway API kinds the cluster serves
func servedGatewayKinds(clientset KubernetesClient) (map[string]bool, error) {
	kinds := map[string]bool{}
	resources, err := clientset.Client.Discovery().ServerResourcesForGroupVersion(GatewayAPIVersion)
	if k8serrors.IsNotFound(err) {
		return kinds, nil
	}
	if err != nil {
		return nil, fmt.Errorf("Error listing the served Gateway API kinds: %w", err)
	}

	for _, resource := range resources.APIResources {
		kinds[resource.Kind] = true
	}
	return kinds, nil
}

// missingGatewayKinds returns the kinds an ingress class needs that are not served
func missingGatewayKinds(ingressClass string, served map[string]bool) []string {
	missing := []string{}
	for _, kind := range requiredGatewayKinds(ingressClass) {
		if !served[kind] {
			missing = append(missing, kind)
		}
	}
	return missing
}

// checkGatewayKubernetesVersion returns an error when a k3s version does not
// bundle the Gateway API CRDs an ingress class needs
func checkGatewayKubernetesVersion(ingressClass string, k3sVersion string) error {
	if !isGatewayClass(ingressClass) {
		return nil
	}

	ok, err := kubeVersionSatisfied(gatewayKubeVersion, k3sVersion)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("The %s ingress-class requires Kubernetes 1.37 or newer on k3s, but the k3s version is %s", ingressClass, k3sVersion)
	}
	return nil
}

// GatewayRequirementsInput is the input for checkGatewayRequirements
type GatewayRequirementsInput struct {
	// Charts are the charts dokku may install
	Charts []HelmChart

	// ClusterVersion is the lowest Kubernetes version running in the cluster
	ClusterVersion string

	// Enabled returns whether a chart is enabled
	Enabled func(chart HelmChart) (bool, error)

	// ExternalCluster is whether the cluster is not a dokku-managed k3s cluster
	ExternalCluster bool

	// IngressClass is the ingress class configured for the cluster
	IngressClass string

	// ServedKinds returns the Gateway API kinds the cluster serves
	ServedKinds func() (map[string]bool, error)
}

// checkGatewayRequirements returns an error when the cluster cannot serve a
// Gateway API ingress class, before anything in the cluster is changed
func checkGatewayRequirements(input GatewayRequirementsInput) error {
	if !isGatewayClass(input.IngressClass) {
		return nil
	}

	if !input.ExternalCluster {
		if err := checkGatewayKubernetesVersion(input.IngressClass, input.ClusterVersion); err != nil {
			return fmt.Errorf("%w. Set ingress-class to nginx or traefik, run 'dokku scheduler-k3s:upgrade', and then switch to %s", err, input.IngressClass)
		}
	}

	served, err := input.ServedKinds()
	if err != nil {
		return err
	}
	if missing := missingGatewayKinds(input.IngressClass, served); len(missing) > 0 {
		fix := "Enable the gateway-api-crd component bundled with k3s, or install the Gateway API v1.7.0 CRDs or newer"
		if input.ExternalCluster {
			fix = "Install the Gateway API v1.7.0 CRDs or newer"
		}
		return fmt.Errorf("The %s ingress-class requires a cluster that serves %s in %s. %s", input.IngressClass, strings.Join(missing, " and "), GatewayAPIVersion, fix)
	}

	errs := []error{}
	for _, chart := range input.Charts {
		minimum, ok := minimumGatewayChartVersions[chart.ReleaseName]
		if !ok || !chartSelectedByIngressClass(chart, input.IngressClass) {
			continue
		}
		enabled, err := input.Enabled(chart)
		if err != nil {
			return err
		}
		if !enabled {
			continue
		}

		target, err := resolveChartTarget(chart, input.ClusterVersion)
		if err != nil {
			return err
		}
		if !target.Compatible() {
			continue
		}
		comparison, err := compareChartVersions(target.Version, minimum)
		if err != nil {
			return err
		}
		if comparison < 0 {
			errs = append(errs, fmt.Errorf("The %s ingress-class requires chart %s@%s or newer, but %s is the newest version that supports Kubernetes %s", input.IngressClass, chart.ReleaseName, minimum, target.Version, input.ClusterVersion))
		}
	}
	return errors.Join(errs...)
}

// GatewayWaitInput is the input for waitForGatewayKinds
type GatewayWaitInput struct {
	// Action is what was done to k3s before the wait, such as installed
	Action string

	// IngressClass is the ingress class configured for the cluster
	IngressClass string

	// InstallChart returns whether k3s has a chart to install the CRDs with,
	// which it has unless the component is disabled
	InstallChart func() (bool, error)

	// InstallPods returns the pods of the job k3s installs the CRDs with
	InstallPods func() ([]corev1.Pod, error)

	// Interval is how often the cluster is checked
	Interval time.Duration

	// K3sVersion is the lowest k3s version the nodes run
	K3sVersion string

	// ReleaseState returns the state of a helm release
	ReleaseState releaseStateReader

	// RerunCommand is the command that finishes the work after a failed wait
	RerunCommand string

	// ServedKinds returns the Gateway API kinds the cluster serves
	ServedKinds func() (map[string]bool, error)

	// Timeout is how long the Gateway API CRDs may take
	Timeout time.Duration
}

// newGatewayWaitInput returns the input for waiting for the Gateway API CRDs of
// the live cluster
func newGatewayWaitInput(ctx context.Context, clientset KubernetesClient, ingressClass string) GatewayWaitInput {
	return GatewayWaitInput{
		IngressClass: ingressClass,
		InstallChart: func() (bool, error) {
			return gatewayCRDChartExists(ctx, clientset)
		},
		InstallPods: func() ([]corev1.Pod, error) {
			return gatewayCRDInstallPods(ctx, clientset)
		},
		Interval:     gatewayKindsInterval,
		ReleaseState: silentReleaseState,
		ServedKinds: func() (map[string]bool, error) {
			return servedGatewayKinds(clientset)
		},
		Timeout: gatewayKindsTimeout,
	}
}

// withGatewayKinds runs steps, which install the charts, along with waitForKinds,
// which waits for the Gateway API CRDs. A Gateway API ingress class needs the CRDs
// for its charts, so it waits first. Any other class waits last, so that
// missing CRDs leave none of the steps undone.
func withGatewayKinds(ingressClass string, waitForKinds func() error, steps func() error) error {
	first, last := steps, waitForKinds
	if isGatewayClass(ingressClass) {
		first, last = waitForKinds, steps
	}
	if err := first(); err != nil {
		return err
	}
	return last()
}

// pollGatewayKinds waits until the cluster serves the Gateway API kinds and the
// release k3s installs them with is deployed, unless k3s has no chart to
// install, as when the component is disabled. A failed release is waited for as
// well, as k3s retries it.
func pollGatewayKinds(ctx context.Context, input GatewayWaitInput) error {
	problem, fix := "", ""
	err := wait.PollUntilContextTimeout(ctx, input.Interval, input.Timeout, true, func(ctx context.Context) (bool, error) {
		problem, fix = gatewayKindsProblem(input)
		return problem == "", nil
	})
	if err != nil {
		return fmt.Errorf("the Gateway API CRDs are not ready (%w): %s. %s, and then run '%s'", err, problem, fix, input.RerunCommand)
	}
	return nil
}

// servedOrInstallingKinds returns the Gateway API kinds the cluster serves. When
// a kind the ingress class needs is missing while k3s has a chart to install,
// as after an earlier wait failed, it waits for the install first.
func servedOrInstallingKinds(ctx context.Context, input GatewayWaitInput) (map[string]bool, error) {
	served, err := input.ServedKinds()
	if err != nil || len(missingGatewayKinds(input.IngressClass, served)) == 0 {
		return served, err
	}

	installing, err := input.InstallChart()
	if err != nil {
		return nil, err
	}
	if !installing {
		return served, nil
	}

	common.LogInfo2Quiet("Waiting for the Gateway API CRDs")
	if err := pollGatewayKinds(ctx, input); err != nil {
		return nil, fmt.Errorf("The %s ingress-class cannot be used yet, as %w", input.IngressClass, err)
	}
	return input.ServedKinds()
}

// waitForGatewayKinds waits for the Gateway API CRDs, which k3s installs after
// its API server is up. There is no wait on a k3s version that does not bundle
// them.
func waitForGatewayKinds(ctx context.Context, input GatewayWaitInput) error {
	bundled, err := kubeVersionSatisfied(gatewayKubeVersion, input.K3sVersion)
	if err != nil || !bundled {
		return err
	}

	common.LogInfo2Quiet("Waiting for the Gateway API CRDs")
	if err := pollGatewayKinds(ctx, input); err != nil {
		return fmt.Errorf("k3s %s was %s, but %w", input.K3sVersion, input.Action, err)
	}
	return nil
}

// gatewayCRDChartExists returns whether k3s has a chart to install the Gateway
// API CRDs with
func gatewayCRDChartExists(ctx context.Context, clientset KubernetesClient) (bool, error) {
	charts, err := clientset.ListHelmCharts(ctx, gatewayCRDNamespace)
	if err != nil {
		return false, fmt.Errorf("Error listing the charts k3s installs: %w", err)
	}
	return slices.ContainsFunc(charts, func(chart unstructured.Unstructured) bool {
		return chart.GetName() == gatewayCRDReleaseName
	}), nil
}

// gatewayCRDInstallPods returns the pods of the job k3s installs the Gateway API
// CRDs with
func gatewayCRDInstallPods(ctx context.Context, clientset KubernetesClient) ([]corev1.Pod, error) {
	return clientset.ListPods(ctx, ListPodsInput{
		LabelSelector: gatewayCRDPodSelector,
		Namespace:     gatewayCRDNamespace,
	})
}

// unschedulableReason returns the name of the first pod that no node can run
// and the scheduler's reason, both empty when there is none
func unschedulableReason(pods []corev1.Pod) (string, string) {
	for _, pod := range pods {
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodScheduled && condition.Status == corev1.ConditionFalse && condition.Reason == corev1.PodReasonUnschedulable {
				return pod.Name, strings.TrimSuffix(condition.Message, ".")
			}
		}
	}
	return "", ""
}

// gatewayKindsProblem returns why the Gateway API CRDs are not ready and how to
// fix it, both empty when they are ready. An install job no node can run
// explains missing CRDs better than the CRDs themselves do.
func gatewayKindsProblem(input GatewayWaitInput) (string, string) {
	problem, fix := gatewayKindsState(input)
	if problem == "" {
		return "", ""
	}

	pods, err := input.InstallPods()
	if err != nil {
		return problem, fix
	}
	if name, reason := unschedulableReason(pods); name != "" {
		return fmt.Sprintf("No node can run pod %s in namespace %s, which installs them: %s", name, gatewayCRDNamespace, reason),
			"Add a node that can run it, or let it run on tainted server nodes as described under 'Gateway API CRDs' in the k3s scheduler documentation"
	}
	return problem, fix
}

// gatewayKindsState returns what is missing from the release and the kinds of
// the Gateway API CRDs and how to fix it, both empty when nothing is
func gatewayKindsState(input GatewayWaitInput) (string, string) {
	inspect := fmt.Sprintf("Check the job installing them with 'kubectl -n %s describe pods -l %s' and 'kubectl -n %s logs job/helm-install-%s'", gatewayCRDNamespace, gatewayCRDPodSelector, gatewayCRDNamespace, gatewayCRDReleaseName)
	state, err := input.ReleaseState(gatewayCRDNamespace, gatewayCRDReleaseName)
	if err != nil {
		return fmt.Sprintf("Unable to get release state for %s: %s", gatewayCRDReleaseName, err.Error()), "Check that the cluster is reachable"
	}
	if state.Latest.Name != "" && state.Latest.Status != release.StatusDeployed {
		return fmt.Sprintf("Release %s in namespace %s is %s", gatewayCRDReleaseName, gatewayCRDNamespace, state.Latest.Status), inspect
	}

	installing, err := input.InstallChart()
	if err != nil {
		return err.Error(), "Check that the cluster is reachable"
	}
	if installing && state.Latest.Name == "" {
		return fmt.Sprintf("k3s has not installed its %s chart yet", gatewayCRDReleaseName), inspect
	}

	served, err := input.ServedKinds()
	if err != nil {
		return err.Error(), "Check that the cluster is reachable"
	}
	missing := []string{}
	for _, kind := range verifiedGatewayKinds(input.IngressClass) {
		if !served[kind] {
			missing = append(missing, kind)
		}
	}
	if len(missing) > 0 {
		problem := fmt.Sprintf("The cluster does not serve %s in %s", strings.Join(missing, " and "), GatewayAPIVersion)
		if installing {
			return problem, inspect
		}
		return problem, "Remove gateway-api-crd from the disabled k3s components on every server node and restart k3s, or install the Gateway API v1.7.0 CRDs or newer"
	}
	return "", ""
}

// releaseStateReader returns the state of a helm release in a namespace
type releaseStateReader func(namespace string, releaseName string) (ReleaseState, error)

// helmReleaseState reads the state of a helm release in a namespace
func helmReleaseState(namespace string, releaseName string) (ReleaseState, error) {
	helmAgent, err := NewHelmAgent(namespace, DeployLogPrinter)
	if err != nil {
		return ReleaseState{}, fmt.Errorf("Error creating helm agent: %w", err)
	}
	return helmAgent.ReleaseState(releaseName)
}

// checkIngressReleases returns an error for each release dokku installs
// alongside the charts, the Gateway and the ClusterIssuers, whose newest
// revision is left pending, as installing it would fail after the charts
// have already changed
func checkIngressReleases(ingressClass string, releaseState releaseStateReader) error {
	errs := []error{}
	check := func(namespace string, releaseName string) {
		state, err := releaseState(namespace, releaseName)
		if err != nil {
			errs = append(errs, fmt.Errorf("Unable to get release state for %s: %w", releaseName, err))
			return
		}
		if state.LatestPending() {
			errs = append(errs, errors.New(pendingReleaseHint(state.Latest)))
		}
	}

	if isGatewayClass(ingressClass) {
		check(gatewayNamespace(ingressClass), GatewayReleaseName)
	}
	check(ClusterIssuersNamespace, ClusterIssuersReleaseName)
	return errors.Join(errs...)
}

// shouldApplyClusterIssuers reports whether the letsencrypt ClusterIssuers are
// reapplied after the charts, which is when they were applied before and
// cert-manager is deployed
func shouldApplyClusterIssuers(releaseState releaseStateReader) (bool, error) {
	for _, releaseName := range []string{"cert-manager", ClusterIssuersReleaseName} {
		state, err := releaseState(ClusterIssuersNamespace, releaseName)
		if err != nil {
			return false, fmt.Errorf("Unable to get release state for %s: %w", releaseName, err)
		}
		if state.Deployed.Name == "" {
			return false, nil
		}
	}
	return true, nil
}

// reapplyClusterIssuers applies the letsencrypt ClusterIssuers again once the
// charts are installed, so that their solver matches the ingress class
func reapplyClusterIssuers(ctx context.Context) error {
	apply, err := shouldApplyClusterIssuers(helmReleaseState)
	if err != nil || !apply {
		return err
	}

	common.LogInfo2Quiet("Applying cluster issuers")
	if err := applyClusterIssuers(ctx); err != nil {
		return fmt.Errorf("Unable to apply cluster issuers: %w", err)
	}
	return nil
}

// GatewayOperations are the cluster operations used to install and remove the Gateway
type GatewayOperations struct {
	// Install installs or upgrades the Gateway release of an ingress class
	Install func(ctx context.Context, ingressClass string) error

	// ReleaseState returns the state of a helm release
	ReleaseState releaseStateReader

	// Uninstall uninstalls a helm release
	Uninstall func(namespace string, releaseName string) error

	// WaitGone waits until what the controller of an ingress class created
	// for the Gateway is gone
	WaitGone func(ctx context.Context, ingressClass string) error
}

// newGatewayOperations returns the operations against the live cluster
func newGatewayOperations(clientset KubernetesClient) GatewayOperations {
	return GatewayOperations{
		Install:      installGatewayChart,
		ReleaseState: helmReleaseState,
		Uninstall: func(namespace string, releaseName string) error {
			helmAgent, err := NewHelmAgent(namespace, DeployLogPrinter)
			if err != nil {
				return fmt.Errorf("Error creating helm agent: %w", err)
			}
			return helmAgent.UninstallChart(releaseName)
		},
		WaitGone: func(ctx context.Context, ingressClass string) error {
			return waitForGatewayGone(ctx, clientset, ingressClass, gatewayGoneInterval, gatewayGoneTimeout)
		},
	}
}

// removeGateway uninstalls the Gateway release in a namespace, when it exists
func removeGateway(operations GatewayOperations, namespace string) error {
	state, err := operations.ReleaseState(namespace, GatewayReleaseName)
	if err != nil {
		return fmt.Errorf("Unable to get release state for %s: %w", GatewayReleaseName, err)
	}
	if state.Latest.Name == "" {
		return nil
	}

	common.LogVerbose(fmt.Sprintf("Uninstalling %s from namespace %s", GatewayReleaseName, namespace))
	if err := operations.Uninstall(namespace, GatewayReleaseName); err != nil {
		return fmt.Errorf("Error uninstalling %s: %w", GatewayReleaseName, err)
	}
	return nil
}

// removeReplacedGateway removes the Gateway served by an ingress chart that is
// about to be uninstalled. A controller that creates its own proxy for a
// Gateway has to be running to remove it, so for such a controller this waits
// until the proxy is gone, even when the Gateway release is already gone, as
// an earlier run may have been interrupted while waiting.
func removeReplacedGateway(ctx context.Context, operations GatewayOperations, replaced HelmChart) error {
	if err := removeGateway(operations, replaced.Namespace); err != nil {
		return err
	}

	for _, ingressClass := range ingressClassNames() {
		if ingressClassDefinitions[ingressClass].Chart != replaced.ReleaseName || !isGatewayOnlyChart(replaced.ReleaseName) {
			continue
		}
		if err := operations.WaitGone(ctx, ingressClass); err != nil {
			return fmt.Errorf("Error waiting for the Gateway of chart %s to be removed: %w", replaced.ReleaseName, err)
		}
	}
	return nil
}

// reconcileGateway installs the Gateway of a Gateway API ingress class, or
// removes the one left behind by a chart that serves both kinds of class
func reconcileGateway(ctx context.Context, operations GatewayOperations, ingressClass string) error {
	if isGatewayClass(ingressClass) {
		return operations.Install(ctx, ingressClass)
	}

	chart, ok := selectedIngressChart(ingressClass, HelmCharts)
	if !ok {
		return nil
	}
	return removeGateway(operations, chart.Namespace)
}

// waitForGatewayGone polls until the proxy Services, the Gateway and the
// GatewayClass of an ingress class are gone, or the timeout passes. The
// GatewayClass is only waited for when it is not owned by the controller's
// own chart, which is still installed at this point.
func waitForGatewayGone(ctx context.Context, clientset KubernetesClient, ingressClass string, interval time.Duration, timeout time.Duration) error {
	namespace := gatewayNamespace(ingressClass)
	if err := waitForLoadBalancersGone(ctx, clientset, namespace, interval, timeout); err != nil {
		return err
	}

	remaining := ""
	err := wait.PollUntilContextTimeout(ctx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		remaining = "Gateway " + GatewayName
		_, err := clientset.DynamicClient.Resource(gatewayGVR).Namespace(namespace).Get(ctx, GatewayName, metav1.GetOptions{})
		if !k8serrors.IsNotFound(err) {
			return false, err
		}

		if ingressClassDefinitions[ingressClass].Gateway.ControllerName == "" {
			return true, nil
		}
		remaining = "GatewayClass " + ingressClass
		_, err = clientset.DynamicClient.Resource(gatewayClassGVR).Get(ctx, ingressClass, metav1.GetOptions{})
		if !k8serrors.IsNotFound(err) {
			return false, err
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("%s was not removed: %w", remaining, err)
	}
	return nil
}

// traefikGatewayChanged reports whether a run moves an already deployed
// Traefik between its IngressRoute and Gateway API ingress classes, which
// uninstalls no chart but still leaves apps with routes of the old class
func traefikGatewayChanged(plans []ChartInstallPlan) bool {
	path := []string{"providers", "kubernetesGateway", "enabled"}
	enabled := func(values map[string]interface{}) bool {
		value, _ := valueAtPath(values, path).(bool)
		return value
	}

	return slices.ContainsFunc(plans, func(plan ChartInstallPlan) bool {
		return plan.Chart.ReleaseName == "traefik" &&
			plan.InstalledRevision.Name != "" &&
			enabled(plan.InstalledRevision.Values) != enabled(plan.Values)
	})
}

// installGatewayChart installs or upgrades the release holding the Gateway of
// an ingress class
func installGatewayChart(ctx context.Context, ingressClass string) error {
	chartDir, err := os.MkdirTemp("", "dokku-gateway-chart-")
	if err != nil {
		return fmt.Errorf("Error creating gateway chart directory: %w", err)
	}
	defer os.RemoveAll(chartDir)

	if err := os.MkdirAll(filepath.Join(chartDir, "templates"), os.FileMode(0755)); err != nil {
		return fmt.Errorf("Error creating gateway chart templates directory: %w", err)
	}

	err = writeYaml(WriteYamlInput{
		Object: &Chart{
			ApiVersion: "v2",
			AppVersion: "1.0.0",
			Icon:       "https://dokku.com/assets/dokku-logo.svg",
			Name:       GatewayReleaseName,
			Version:    "0.0.1",
		},
		Path: filepath.Join(chartDir, "Chart.yaml"),
	})
	if err != nil {
		return fmt.Errorf("Error writing gateway chart: %w", err)
	}

	b, err := templates.ReadFile("templates/gateway-chart/templates/gateway.yaml")
	if err != nil {
		return fmt.Errorf("Error reading gateway template: %w", err)
	}

	filename := filepath.Join(chartDir, "templates", "gateway.yaml")
	if err := os.WriteFile(filename, b, os.FileMode(0644)); err != nil {
		return fmt.Errorf("Error writing gateway template: %w", err)
	}
	if os.Getenv("DOKKU_TRACE") == "1" {
		common.CatFile(filename)
	}

	values := gatewayChartValues(ingressClass)
	err = writeYaml(WriteYamlInput{
		Object: values,
		Path:   filepath.Join(chartDir, "values.yaml"),
	})
	if err != nil {
		return fmt.Errorf("Error writing gateway values: %w", err)
	}

	namespace := values.Global.Namespace
	helmAgent, err := NewHelmAgent(namespace, DeployLogPrinter)
	if err != nil {
		return fmt.Errorf("Error creating helm agent: %w", err)
	}

	common.LogVerboseQuiet(fmt.Sprintf("Applying the %s Gateway in namespace %s", ingressClass, namespace))
	err = installOrUpgradeChartUnlessPending(ctx, helmAgent, ChartInput{
		ChartPath:   chartDir,
		Namespace:   namespace,
		ReleaseName: GatewayReleaseName,
	})
	if err != nil {
		return fmt.Errorf("Error installing the gateway chart: %w", err)
	}
	return nil
}
