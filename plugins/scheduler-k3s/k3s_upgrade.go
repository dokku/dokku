package scheduler_k3s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Masterminds/semver/v3"
	"github.com/dokku/dokku/plugins/common"
	appsv1 "k8s.io/api/apps/v1"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	policyv1 "k8s.io/api/policy/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/yaml"
)

const (
	// upgradeNamespace is the namespace system-upgrade-controller runs in
	upgradeNamespace = "system-upgrade"

	// upgradeServiceAccount is the service account upgrade Plans run as
	upgradeServiceAccount = "system-upgrade"

	// upgradeManagedByLabel marks the Plans dokku manages
	upgradeManagedByLabel = "app.kubernetes.io/managed-by"

	// upgradeManagedByValue is the upgradeManagedByLabel value of dokku Plans
	upgradeManagedByValue = "dokku"

	// upgradeServerPlanName is the name of the Plan upgrading server nodes
	upgradeServerPlanName = "dokku-k3s-server"

	// upgradeAgentPlanName is the name of the Plan upgrading agent nodes
	upgradeAgentPlanName = "dokku-k3s-agent"

	// upgradeImage is the image system-upgrade-controller upgrades k3s with
	upgradeImage = "rancher/k3s-upgrade"

	// upgradeNodeLabel selects the nodes a Plan may upgrade
	upgradeNodeLabel = "dokku.com/k3s-upgrade"

	// upgradeUncordonAnnotation marks a node an earlier upgrade left cordoned,
	// which the upgrade command uncordons
	upgradeUncordonAnnotation = "dokku.com/k3s-upgrade-uncordon"

	// upgradeJobPlanLabel is the label system-upgrade-controller sets on a Job to its Plan name
	upgradeJobPlanLabel = "upgrade.cattle.io/plan"

	// upgradeJobNodeLabel is the label system-upgrade-controller sets on a Job to its node name
	upgradeJobNodeLabel = "upgrade.cattle.io/node"

	// upgradeJobVersionLabel is the label system-upgrade-controller sets on a Job to its munged Plan version
	upgradeJobVersionLabel = "upgrade.cattle.io/version"

	// upgradePlanHashLabelPrefix prefixes the label holding a Plan's hash, on
	// both its Jobs and the nodes it has upgraded
	upgradePlanHashLabelPrefix = "plan.upgrade.cattle.io/"

	// controlPlaneLabel marks server nodes
	controlPlaneLabel = "node-role.kubernetes.io/control-plane"

	// sucDeploymentName is the system-upgrade-controller Deployment name
	sucDeploymentName = "system-upgrade-controller"

	// sucPodSelector selects only the system-upgrade-controller Deployment's pods
	sucPodSelector = "app.kubernetes.io/name=system-upgrade-controller,app.kubernetes.io/component=controller"

	// sucManifestFile is the name of the manifest file holding the system-upgrade-controller Deployment
	sucManifestFile = "system-upgrade-controller.yaml"

	// defaultUpgradeTimeout is the default time each upgrade phase may take
	defaultUpgradeTimeout = 30 * time.Minute

	// defaultK3sChannelsURL is the url of the k3s release channels
	defaultK3sChannelsURL = "https://update.k3s.io/v1-release/channels"

	// upgradeExternalClusterMessage is the error for a cluster that is not dokku-managed k3s
	upgradeExternalClusterMessage = "Only dokku-managed k3s clusters can be upgraded with scheduler-k3s:upgrade. Upgrade external clusters, k3s or not, with their own tooling"
)

const (
	// upgradeRoleServer is the server role of an upgrade Plan
	upgradeRoleServer = "server"

	// upgradeRoleAgent is the agent role of an upgrade Plan
	upgradeRoleAgent = "agent"
)

var (
	// upgradePollInterval is how often the upgrade waits poll the cluster
	upgradePollInterval = 5 * time.Second

	// upgradeCallTimeout bounds each cluster call made while waiting
	upgradeCallTimeout = 30 * time.Second

	// upgradeRestoreTimeout bounds restoring system-upgrade-controller after an error
	upgradeRestoreTimeout = 2 * time.Minute

	// sucDefaultJobActiveDeadline is the Job deadline the bundled
	// system-upgrade-controller ConfigMap sets for Plans that do not set one
	sucDefaultJobActiveDeadline = 900 * time.Second

	// upgradePostSettleMinimum is the least time each wait after the settle
	// wait is allowed, even when the settle wait used up the run's deadline
	upgradePostSettleMinimum = 2 * time.Minute
)

// errWaitTimeout is returned by waitUntil when the deadline passes
var errWaitTimeout = errors.New("timed out")

// upgradePlanName returns the Plan name of a role
func upgradePlanName(role string) string {
	if role == upgradeRoleServer {
		return upgradeServerPlanName
	}
	return upgradeAgentPlanName
}

// upgradePlanRole returns the role of a dokku Plan name
func upgradePlanRole(name string) string {
	if name == upgradeServerPlanName {
		return upgradeRoleServer
	}
	return upgradeRoleAgent
}

// isDokkuUpgradePlanName reports whether a Plan name is one dokku manages
func isDokkuUpgradePlanName(name string) bool {
	return name == upgradeServerPlanName || name == upgradeAgentPlanName
}

// nodeHasRole reports whether a node has an upgrade Plan role
func nodeHasRole(node corev1.Node, role string) bool {
	_, server := node.Labels[controlPlaneLabel]
	if role == upgradeRoleServer {
		return server && node.Labels[controlPlaneLabel] == "true"
	}
	return !server
}

// nodeReady reports whether a node's Ready condition is True
func nodeReady(node corev1.Node) bool {
	for _, condition := range node.Status.Conditions {
		if condition.Type == corev1.NodeReady {
			return condition.Status == corev1.ConditionTrue
		}
	}
	return false
}

// mungeUpgradeVersion returns the form of a version system-upgrade-controller
// stores in its Job version label
func mungeUpgradeVersion(version string) string {
	return strings.ReplaceAll(version, "+", "-")
}

// jobCondition reports whether a Job has a condition of a type with status True
func jobCondition(job batchv1.Job, conditionType batchv1.JobConditionType) bool {
	for _, condition := range job.Status.Conditions {
		if condition.Type == conditionType && condition.Status == corev1.ConditionTrue {
			return true
		}
	}
	return false
}

// jobSucceeded reports whether a Job completed
func jobSucceeded(job batchv1.Job) bool {
	return jobCondition(job, batchv1.JobComplete)
}

// jobFailed reports whether a Job failed
func jobFailed(job batchv1.Job) bool {
	return jobCondition(job, batchv1.JobFailed)
}

// jobFinished reports whether a Job completed or failed. A Job
// system-upgrade-controller has created but not unpaused has neither.
func jobFinished(job batchv1.Job) bool {
	return jobSucceeded(job) || jobFailed(job)
}

// dokkuUpgradePlans returns the Plans dokku manages
func dokkuUpgradePlans(plans []UpgradePlan) []UpgradePlan {
	out := []UpgradePlan{}
	for _, plan := range plans {
		if plan.Managed() {
			out = append(out, plan)
		}
	}
	return out
}

// currentUpgradeJobs returns the newest Job per Plan and node of every dokku
// Plan, considering only Jobs at the Plan's current version and dropping
// finished Jobs that are being deleted. An unfinished Job being deleted is
// kept, as it may still be upgrading k3s.
func currentUpgradeJobs(plans []UpgradePlan, jobs []batchv1.Job) []batchv1.Job {
	versions := map[string]string{}
	for _, plan := range dokkuUpgradePlans(plans) {
		versions[plan.Name] = mungeUpgradeVersion(plan.Version)
	}

	newest := map[string]batchv1.Job{}
	keys := []string{}
	for _, job := range jobs {
		planName := job.Labels[upgradeJobPlanLabel]
		version, ok := versions[planName]
		if !ok || job.Labels[upgradeJobVersionLabel] != version {
			continue
		}
		if jobFinished(job) && job.DeletionTimestamp != nil {
			continue
		}

		key := planName + "/" + job.Labels[upgradeJobNodeLabel]
		existing, ok := newest[key]
		if !ok {
			keys = append(keys, key)
			newest[key] = job
			continue
		}
		if existing.CreationTimestamp.Before(&job.CreationTimestamp) {
			newest[key] = job
		}
	}

	sort.Strings(keys)
	out := []batchv1.Job{}
	for _, key := range keys {
		out = append(out, newest[key])
	}
	return out
}

// activeUpgradeJobs returns the Jobs that have neither completed nor failed,
// including Jobs system-upgrade-controller has not unpaused yet
func activeUpgradeJobs(jobs []batchv1.Job) []batchv1.Job {
	out := []batchv1.Job{}
	for _, job := range jobs {
		if !jobFinished(job) {
			out = append(out, job)
		}
	}
	return out
}

// failedUpgradeJobs returns the Jobs that failed
func failedUpgradeJobs(jobs []batchv1.Job) []batchv1.Job {
	out := []batchv1.Job{}
	for _, job := range jobs {
		if jobFailed(job) {
			out = append(out, job)
		}
	}
	return out
}

// newestJobPerNode returns the newest of the given Jobs for each node
func newestJobPerNode(jobs []batchv1.Job) map[string]batchv1.Job {
	out := map[string]batchv1.Job{}
	for _, job := range jobs {
		node := job.Labels[upgradeJobNodeLabel]
		existing, ok := out[node]
		if !ok || existing.CreationTimestamp.Before(&job.CreationTimestamp) {
			out[node] = job
		}
	}
	return out
}

// nodesByName indexes nodes by name
func nodesByName(nodes []corev1.Node) map[string]corev1.Node {
	out := map[string]corev1.Node{}
	for _, node := range nodes {
		out[node.Name] = node
	}
	return out
}

// inFlight returns the nodes an upgrade is still working on: those whose
// newest current Job is unfinished, or succeeded while the node's plan-hash
// label does not yet equal that Job's hash, as system-upgrade-controller has
// not yet processed the completion
func inFlight(plans []UpgradePlan, jobs []batchv1.Job, nodes []corev1.Node) []string {
	byName := nodesByName(nodes)
	out := map[string]bool{}
	for _, job := range currentUpgradeJobs(plans, jobs) {
		nodeName := job.Labels[upgradeJobNodeLabel]
		if !jobFinished(job) {
			out[nodeName] = true
			continue
		}
		if !jobSucceeded(job) {
			continue
		}

		node, ok := byName[nodeName]
		if !ok {
			continue
		}
		hashLabel := upgradePlanHashLabelPrefix + job.Labels[upgradeJobPlanLabel]
		if node.Labels[hashLabel] != job.Labels[hashLabel] {
			out[nodeName] = true
		}
	}
	return sortedKeys(out)
}

// sortedKeys returns the keys of a set in order
func sortedKeys(set map[string]bool) []string {
	out := []string{}
	for key := range set {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

// needsSettling reports whether an earlier upgrade left anything to clean
// up: a dokku Plan, a node carrying the upgrade label or uncordon annotation,
// or a dokku Job that is being deleted
func needsSettling(plans []UpgradePlan, jobs []batchv1.Job, nodes []corev1.Node) bool {
	if len(dokkuUpgradePlans(plans)) > 0 {
		return true
	}

	for _, node := range nodes {
		if _, ok := node.Labels[upgradeNodeLabel]; ok {
			return true
		}
		if _, ok := node.Annotations[upgradeUncordonAnnotation]; ok {
			return true
		}
	}

	for _, job := range jobs {
		if isDokkuUpgradePlanName(job.Labels[upgradeJobPlanLabel]) && job.DeletionTimestamp != nil {
			return true
		}
	}
	return false
}

// settleWaitDone reports whether nothing is in flight and every node in
// startInFlight whose newest current Job succeeded is Ready
func settleWaitDone(startInFlight []string, plans []UpgradePlan, jobs []batchv1.Job, nodes []corev1.Node) bool {
	if len(inFlight(plans, jobs, nodes)) > 0 {
		return false
	}

	byName := nodesByName(nodes)
	newest := newestJobPerNode(currentUpgradeJobs(plans, jobs))
	for _, nodeName := range startInFlight {
		job, ok := newest[nodeName]
		if !ok || !jobSucceeded(job) {
			continue
		}
		node, ok := byName[nodeName]
		if ok && !nodeReady(node) {
			return false
		}
	}
	return true
}

// strandedUpgradeNodes returns the cordoned nodes an earlier upgrade left
// behind: unschedulable nodes that carry the upgrade label, the uncordon
// annotation, or whose newest Job failed, unless their newest Job succeeded
// or their plan-hash label shows system-upgrade-controller processed a
// success. jobs is the output of currentUpgradeJobs.
func strandedUpgradeNodes(plans []UpgradePlan, jobs []batchv1.Job, nodes []corev1.Node) []string {
	latestHashes := map[string]string{}
	for _, plan := range dokkuUpgradePlans(plans) {
		latestHashes[plan.Name] = plan.LatestHash
	}

	newest := newestJobPerNode(jobs)
	out := []string{}
	for _, node := range nodes {
		if !node.Spec.Unschedulable {
			continue
		}

		job, hasJob := newest[node.Name]
		if hasJob && jobSucceeded(job) {
			continue
		}

		processed := false
		for planName, hash := range latestHashes {
			if hash != "" && node.Labels[upgradePlanHashLabelPrefix+planName] == hash {
				processed = true
			}
		}
		if processed {
			continue
		}

		_, labelled := node.Labels[upgradeNodeLabel]
		annotated := node.Annotations[upgradeUncordonAnnotation] == "true"
		failed := hasJob && jobFailed(job)
		if labelled || annotated || failed {
			out = append(out, node.Name)
		}
	}
	sort.Strings(out)
	return out
}

// deployBlockedByUpgrade returns the dokku upgrade Jobs that have not
// finished, during which app deploys are refused
func deployBlockedByUpgrade(jobs []batchv1.Job) []string {
	out := []string{}
	for _, job := range jobs {
		if !isDokkuUpgradePlanName(job.Labels[upgradeJobPlanLabel]) {
			continue
		}
		if !jobFinished(job) {
			out = append(out, job.Name)
		}
	}
	sort.Strings(out)
	return out
}

// checkUpgradeCluster refuses clusters the upgrade command does not manage:
// any node not running k3s, or Plans another tool manages
func checkUpgradeCluster(nodeVersions []NodeVersion, plans []UpgradePlan) error {
	for _, node := range nodeVersions {
		if !strings.Contains(node.Version, "+k3s") {
			return fmt.Errorf("%s (node %s runs %s)", upgradeExternalClusterMessage, node.Name, node.Version)
		}
	}

	foreign := []string{}
	for _, plan := range plans {
		if !plan.Managed() {
			foreign = append(foreign, plan.Name)
		}
	}
	if len(foreign) > 0 {
		sort.Strings(foreign)
		return fmt.Errorf("The %s namespace holds upgrade Plans not managed by dokku (%s). Delete them, or upgrade the cluster with the tool that manages them, as two controllers would fight over node versions", upgradeNamespace, strings.Join(foreign, ", "))
	}
	return nil
}

// checkNodeReadiness refuses nodes that are NotReady or being deleted, except
// a NotReady node an upgrade is still working on, which is returned as exempt
func checkNodeReadiness(nodeVersions []NodeVersion, plans []UpgradePlan, jobs []batchv1.Job, nodes []corev1.Node) ([]string, error) {
	working := map[string]bool{}
	for _, name := range inFlight(plans, jobs, nodes) {
		working[name] = true
	}

	exempt := []string{}
	errs := []error{}
	for _, node := range nodeVersions {
		if node.Deleting {
			errs = append(errs, fmt.Errorf("Node %s is being deleted", node.Name))
			continue
		}
		if node.Ready {
			continue
		}
		if working[node.Name] {
			exempt = append(exempt, node.Name)
			continue
		}
		errs = append(errs, fmt.Errorf("Node %s is NotReady", node.Name))
	}

	if len(errs) > 0 {
		return nil, fmt.Errorf("%w\nFix the node, or remove a dead host with 'dokku scheduler-k3s:cluster:remove --force <node>', before upgrading", errors.Join(errs...))
	}
	sort.Strings(exempt)
	return exempt, nil
}

// checkNodeVersions refuses an upgrade when any node runs a newer version
// than the target, or a leftover dokku Plan targets a newer version, and
// returns the lowest node version
func checkNodeVersions(nodeVersions []NodeVersion, plans []UpgradePlan, target string) (string, error) {
	newer := []string{}
	lowest := ""
	for _, node := range nodeVersions {
		comparison, err := compareK3sVersions(node.Version, target)
		if err != nil {
			return "", fmt.Errorf("Unable to compare node %s version: %w", node.Name, err)
		}
		if comparison > 0 {
			newer = append(newer, fmt.Sprintf("%s (%s)", node.Name, node.Version))
		}

		if lowest == "" {
			lowest = node.Version
			continue
		}
		comparison, err = compareK3sVersions(node.Version, lowest)
		if err != nil {
			return "", fmt.Errorf("Unable to compare node %s version: %w", node.Name, err)
		}
		if comparison < 0 {
			lowest = node.Version
		}
	}

	if len(newer) > 0 {
		sort.Strings(newer)
		return "", fmt.Errorf("Nodes run a newer k3s version than the target %s, and k3s cannot be downgraded: %s", target, strings.Join(newer, ", "))
	}

	highest := ""
	for _, plan := range dokkuUpgradePlans(plans) {
		comparison, err := compareK3sVersions(plan.Version, target)
		if err != nil {
			return "", fmt.Errorf("Unable to compare the version of upgrade plan %s: %w", plan.Name, err)
		}
		if comparison <= 0 {
			continue
		}
		if highest == "" {
			highest = plan.Version
			continue
		}
		if comparison, err := compareK3sVersions(plan.Version, highest); err == nil && comparison > 0 {
			highest = plan.Version
		}
	}
	if highest != "" {
		return "", fmt.Errorf("An earlier upgrade to %s is still in place, which is newer than the target %s. Re-run with '--k3s-version %s' to finish it", highest, target, highest)
	}

	if lowest == "" {
		return "", errors.New("No nodes found in the cluster")
	}
	return lowest, nil
}

// stuckPendingReasons are the container waiting reasons that keep a pod
// pending until someone intervenes
var stuckPendingReasons = map[string]bool{
	"CreateContainerConfigError": true,
	"CreateContainerError":       true,
	"ErrImageNeverPull":          true,
	"ErrImagePull":               true,
	"ImageInspectError":          true,
	"ImagePullBackOff":           true,
	"InvalidImageName":           true,
	"RegistryUnavailable":        true,
}

// stuckPendingInitReasons are the init container waiting reasons that keep a
// pod pending until someone intervenes, in addition to stuckPendingReasons. An
// init container that keeps crashing keeps its pod pending, while an app
// container that keeps crashing leaves its pod running.
var stuckPendingInitReasons = map[string]bool{
	"CrashLoopBackOff": true,
}

// podStuckPending returns whether a pod bound to a node is pending and is
// expected to stay pending, as a container cannot start, so eviction still
// finds it pending and removes it regardless of PodDisruptionBudgets. A pod
// that is only briefly pending, such as one pulling its image, may be running
// by the time it is evicted
func podStuckPending(pod corev1.Pod) bool {
	if pod.Status.Phase != corev1.PodPending {
		return false
	}
	for _, status := range pod.Status.InitContainerStatuses {
		if status.State.Waiting != nil && (stuckPendingReasons[status.State.Waiting.Reason] || stuckPendingInitReasons[status.State.Waiting.Reason]) {
			return true
		}
	}
	for _, status := range pod.Status.ContainerStatuses {
		if status.State.Waiting != nil && stuckPendingReasons[status.State.Waiting.Reason] {
			return true
		}
	}
	return false
}

// drainBlockers returns the pods that would stop a drain of a node below the
// target. DaemonSet and mirror pods are ignored, as a drain does not evict
// them. Pods selected by a PodDisruptionBudget allowing no disruptions are
// returned in pdbBlockers, apart from terminating pods, whose replacement is
// checked on its own, and pods stuck pending, which eviction removes
// regardless of PodDisruptionBudgets, while pods without a controller, pods
// mounting a hostPath
// PersistentVolume that is not yet pinned to a node, and pods mounting a
// hostPath PersistentVolume whose node affinity does not name a single node, which
// a drain may move to another node the affinity selects, are returned in
// immediate, as waiting does not resolve them
func drainBlockers(pdbs []policyv1.PodDisruptionBudget, pods []corev1.Pod, pvs []corev1.PersistentVolume, nodeVersions []NodeVersion, target string) ([]string, []string) {
	below := map[string]bool{}
	for _, node := range nodeVersions {
		if comparison, err := compareK3sVersions(node.Version, target); err == nil && comparison < 0 {
			below[node.Name] = true
		}
	}
	if len(below) == 0 {
		return []string{}, []string{}
	}

	unpinnedClaims := unpinnedHostPathClaims(pvs)
	unknownAffinityClaims := unknownAffinityHostPathClaims(pvs)

	pdbBlockers := []string{}
	immediate := []string{}
	for _, pod := range pods {
		if pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed {
			continue
		}
		if _, mirror := pod.Annotations[corev1.MirrorPodAnnotationKey]; mirror {
			continue
		}

		controller := metav1.GetControllerOf(&pod)
		if controller != nil && controller.Kind == "DaemonSet" {
			continue
		}

		podName := pod.Namespace + "/" + pod.Name
		onBelowNode := below[pod.Spec.NodeName]
		unscheduled := pod.Spec.NodeName == ""

		if onBelowNode || unscheduled {
			for _, pvName := range podUnpinnedHostPathVolumes(pod, unpinnedClaims) {
				immediate = append(immediate, fmt.Sprintf("pod %s mounts hostPath PersistentVolume %s, which is not pinned to a node. Redeploy the app first", podName, pvName))
			}
			for _, pvName := range podUnpinnedHostPathVolumes(pod, unknownAffinityClaims) {
				immediate = append(immediate, fmt.Sprintf("pod %s mounts hostPath PersistentVolume %s, whose node affinity does not name a single node, so a drain may move the pod to another node without its data. Keep the default cordon mode", podName, pvName))
			}
		}

		if !onBelowNode {
			continue
		}

		if controller == nil {
			immediate = append(immediate, fmt.Sprintf("pod %s on node %s has no controller, so a drain cannot evict it", podName, pod.Spec.NodeName))
		}

		if pod.DeletionTimestamp != nil || podStuckPending(pod) {
			continue
		}

		for _, pdb := range pdbs {
			if pdb.Namespace != pod.Namespace || pdb.Status.DisruptionsAllowed > 0 || pdb.Spec.Selector == nil {
				continue
			}
			selector, err := metav1.LabelSelectorAsSelector(pdb.Spec.Selector)
			if err != nil || !selector.Matches(labels.Set(pod.Labels)) {
				continue
			}
			pdbBlockers = append(pdbBlockers, fmt.Sprintf("PodDisruptionBudget %s/%s allows no disruptions of pod %s on node %s", pdb.Namespace, pdb.Name, podName, pod.Spec.NodeName))
		}
	}

	sort.Strings(pdbBlockers)
	sort.Strings(immediate)
	return pdbBlockers, immediate
}

// unpinnedHostPathClaims returns the names of the hostPath PersistentVolumes
// that are not yet pinned to a node, keyed by the namespace and name of their
// claim
func unpinnedHostPathClaims(pvs []corev1.PersistentVolume) map[string]string {
	claims := map[string]string{}
	for _, pv := range pvs {
		if !hostPathPinnable(pv) {
			continue
		}
		claims[pv.Spec.ClaimRef.Namespace+"/"+pv.Spec.ClaimRef.Name] = pv.Name
	}
	return claims
}

// podUnpinnedHostPathVolumes returns the names of the hostPath
// PersistentVolumes in unpinnedClaims that a pod mounts
func podUnpinnedHostPathVolumes(pod corev1.Pod, unpinnedClaims map[string]string) []string {
	names := []string{}
	for _, volume := range pod.Spec.Volumes {
		if volume.PersistentVolumeClaim == nil {
			continue
		}
		if pvName, ok := unpinnedClaims[pod.Namespace+"/"+volume.PersistentVolumeClaim.ClaimName]; ok {
			names = append(names, pvName)
		}
	}
	return names
}

// drainTrafficWarning is shown when drain mode is on, as evicting the
// single-replica ingress controller or keda HTTP add-on interrupts traffic
const drainTrafficWarning = "Draining a node that runs the single-replica ingress controller or the keda HTTP add-on interceptor or scaler interrupts HTTP traffic until the pod reschedules. Set upgrade-drain to false to cordon nodes without evicting pods"

// drainBlockerError formats drain blockers as an error
func drainBlockerError(blockers []string) error {
	return fmt.Errorf("Draining nodes would be blocked:\n  %s\nFix these first, or set upgrade-drain to false to cordon nodes without draining them", strings.Join(blockers, "\n  "))
}

// step2Input is the cluster state the readiness, version and drain checks read
type step2Input struct {
	// Drain is whether upgrade-drain is on
	Drain bool

	// Jobs are the raw upgrade Jobs
	Jobs []batchv1.Job

	// NodeVersions are the node versions and health
	NodeVersions []NodeVersion

	// Nodes are the cluster nodes
	Nodes []corev1.Node

	// PDBs are the PodDisruptionBudgets of every namespace
	PDBs []policyv1.PodDisruptionBudget

	// Plans are the upgrade Plans
	Plans []UpgradePlan

	// Pods are the pods of every namespace
	Pods []corev1.Pod

	// PVs are the PersistentVolumes
	PVs []corev1.PersistentVolume

	// Target is the target k3s version
	Target string
}

// step2Result is the outcome of the readiness, version and drain checks
type step2Result struct {
	// DrainChecked is whether the drain checks ran
	DrainChecked bool

	// Exempt are the NotReady nodes let through as an upgrade is working on them
	Exempt []string

	// Lowest is the lowest node version
	Lowest string
}

// step2Checks runs the node readiness and version checks and, when drain is
// on and the drain checks are not skipped, the drain checks
func step2Checks(input step2Input, skipDrainChecks bool) (step2Result, error) {
	exempt, err := checkNodeReadiness(input.NodeVersions, input.Plans, input.Jobs, input.Nodes)
	if err != nil {
		return step2Result{}, err
	}

	lowest, err := checkNodeVersions(input.NodeVersions, input.Plans, input.Target)
	if err != nil {
		return step2Result{}, err
	}

	result := step2Result{Exempt: exempt, Lowest: lowest}
	if !input.Drain || skipDrainChecks {
		return result, nil
	}

	result.DrainChecked = true
	pdbBlockers, immediate := drainBlockers(input.PDBs, input.Pods, input.PVs, input.NodeVersions, input.Target)
	if blockers := append(immediate, pdbBlockers...); len(blockers) > 0 {
		return step2Result{}, drainBlockerError(blockers)
	}
	return result, nil
}

// upgradeWindowDays maps every day name system-upgrade-controller accepts
var upgradeWindowDays = map[string]bool{
	"0": true, "1": true, "2": true, "3": true, "4": true, "5": true, "6": true,
	"su": true, "sun": true, "sunday": true,
	"mo": true, "mon": true, "monday": true,
	"tu": true, "tue": true, "tuesday": true,
	"we": true, "wed": true, "wednesday": true,
	"th": true, "thu": true, "thursday": true,
	"fr": true, "fri": true, "friday": true,
	"sa": true, "sat": true, "saturday": true,
}

// upgradeTimePattern matches an HH:MM time of day
var upgradeTimePattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

// upgradePropertyDefaults are the upgrade properties and their defaults
var upgradePropertyDefaults = map[string]string{
	"upgrade-concurrency":       "1",
	"upgrade-drain":             "false",
	"upgrade-window-days":       "",
	"upgrade-window-end-time":   "",
	"upgrade-window-start-time": "",
	"upgrade-window-time-zone":  "",
}

// validateUpgradeProperty validates an upgrade property value, returning the
// value to store. An empty value unsets the property.
func validateUpgradeProperty(key string, value string) (string, error) {
	if value == "" {
		return "", nil
	}

	switch key {
	case "upgrade-concurrency":
		concurrency, err := strconv.Atoi(value)
		if err != nil || concurrency < 1 {
			return "", fmt.Errorf("Invalid value for %s: must be a positive integer", key)
		}
	case "upgrade-drain":
		if err := validateBooleanProperty(key, value); err != nil {
			return "", err
		}
	case "upgrade-window-days":
		days := []string{}
		for _, day := range strings.Split(value, ",") {
			day = strings.ToLower(strings.TrimSpace(day))
			if !upgradeWindowDays[day] {
				return "", fmt.Errorf("Invalid value for %s: %q is not a day, use 0-6 or a day name such as mon or monday", key, day)
			}
			days = append(days, day)
		}
		return strings.Join(days, ","), nil
	case "upgrade-window-start-time", "upgrade-window-end-time":
		if !upgradeTimePattern.MatchString(value) {
			return "", fmt.Errorf("Invalid value for %s: must be a time of day in HH:MM format", key)
		}
	case "upgrade-window-time-zone":
		if value == "Local" {
			return "", fmt.Errorf("Invalid value for %s: Local is the time zone of the host, which the system-upgrade-controller does not use, so set an IANA time zone name such as Europe/Paris, or UTC", key)
		}
		if _, err := time.LoadLocation(value); err != nil {
			return "", fmt.Errorf("Invalid value for %s: %w", key, err)
		}
	default:
		return "", fmt.Errorf("Unknown upgrade property %s", key)
	}
	return value, nil
}

// validateUpgradeWindow checks that the window days, start time and end time
// are set together
func validateUpgradeWindow(props map[string]string) error {
	keys := []string{"upgrade-window-days", "upgrade-window-start-time", "upgrade-window-end-time", "upgrade-window-time-zone"}
	set := []string{}
	for _, key := range keys {
		if props[key] != "" {
			set = append(set, key)
		}
	}
	if len(set) == 0 {
		return nil
	}

	missing := []string{}
	for _, key := range keys[:3] {
		if props[key] == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("The upgrade window is incomplete: %s must be set along with %s", strings.Join(missing, ", "), strings.Join(set, ", "))
	}
	return nil
}

// getUpgradeProperties reads the stored upgrade properties, without defaults
func getUpgradeProperties() map[string]string {
	props := map[string]string{}
	for key := range upgradePropertyDefaults {
		props[key] = common.PropertyGet("scheduler-k3s", "--global", key)
	}
	return props
}

// getComputedUpgradeProperty returns an upgrade property or its default
func getComputedUpgradeProperty(key string) string {
	return common.PropertyGetDefault("scheduler-k3s", "--global", key, upgradePropertyDefaults[key])
}

// upgradePlanInput is the input for the buildK3sUpgradePlan function
type upgradePlanInput struct {
	// Concurrency is how many agent nodes are upgraded at once
	Concurrency int

	// Drain is whether nodes are drained rather than cordoned
	Drain bool

	// Prepare is whether the agent Plan waits for the server Plan
	Prepare bool

	// PrepareTimeout is how long an agent Job waiting for the server Plan may
	// run, used only with Prepare
	PrepareTimeout time.Duration

	// Version is the k3s version the Plan upgrades to
	Version string

	// WindowDays are the days of the upgrade window
	WindowDays []string

	// WindowEndTime is the end time of the upgrade window
	WindowEndTime string

	// WindowStartTime is the start time of the upgrade window
	WindowStartTime string

	// WindowTimeZone is the time zone of the upgrade window
	WindowTimeZone string
}

// newUpgradePlanInput builds the Plan input from the upgrade properties
func newUpgradePlanInput(props map[string]string, version string, prepare bool) upgradePlanInput {
	concurrency, err := strconv.Atoi(props["upgrade-concurrency"])
	if err != nil || concurrency < 1 {
		concurrency = 1
	}

	input := upgradePlanInput{
		Concurrency:     concurrency,
		Drain:           props["upgrade-drain"] == "true",
		Prepare:         prepare,
		Version:         version,
		WindowEndTime:   props["upgrade-window-end-time"],
		WindowStartTime: props["upgrade-window-start-time"],
		WindowTimeZone:  props["upgrade-window-time-zone"],
	}
	if props["upgrade-window-days"] != "" {
		input.WindowDays = strings.Split(props["upgrade-window-days"], ",")
	}
	return input
}

// prepareJobActiveDeadlineSecs returns the Job deadline of an agent Plan that
// waits for the server Plan, in seconds: the timeout, rounded up, but at
// least the controller default, so agent Jobs do not hit the deadline while
// the server nodes are upgraded
func prepareJobActiveDeadlineSecs(timeout time.Duration) int64 {
	if timeout < sucDefaultJobActiveDeadline {
		timeout = sucDefaultJobActiveDeadline
	}
	return int64((timeout + time.Second - 1) / time.Second)
}

// buildK3sUpgradePlan builds the system-upgrade-controller Plan upgrading the
// nodes of a role that carry the upgrade label. Both Plans tolerate every
// taint, such as the CriticalAddonsOnly taint that nodes added with
// --taint-scheduling carry or taints set with kubelet arguments or kubectl,
// as the system-upgrade-controller pins each upgrade Job to its node
func buildK3sUpgradePlan(role string, input upgradePlanInput) *unstructured.Unstructured {
	roleExpression := map[string]interface{}{
		"key":      controlPlaneLabel,
		"operator": "In",
		"values":   []interface{}{"true"},
	}
	concurrency := int64(input.Concurrency)
	if role == upgradeRoleServer {
		concurrency = 1
	} else {
		roleExpression = map[string]interface{}{
			"key":      controlPlaneLabel,
			"operator": "DoesNotExist",
		}
	}
	if concurrency < 1 {
		concurrency = 1
	}

	spec := map[string]interface{}{
		"concurrency": concurrency,
		"nodeSelector": map[string]interface{}{
			"matchExpressions": []interface{}{
				roleExpression,
				map[string]interface{}{
					"key":      upgradeNodeLabel,
					"operator": "In",
					"values":   []interface{}{"true"},
				},
			},
		},
		"serviceAccountName": upgradeServiceAccount,
		"upgrade": map[string]interface{}{
			"image": upgradeImage,
		},
		"version": input.Version,
	}

	if input.Drain {
		spec["drain"] = map[string]interface{}{
			"deleteEmptydirData": true,
			"ignoreDaemonSets":   true,
			"timeout":            "5m",
		}
	} else {
		spec["cordon"] = true
	}

	spec["tolerations"] = []interface{}{
		map[string]interface{}{"operator": "Exists"},
	}

	if role == upgradeRoleAgent && input.Prepare {
		spec["prepare"] = map[string]interface{}{
			"image": upgradeImage,
			"args":  []interface{}{"prepare", upgradeServerPlanName},
		}
		spec["jobActiveDeadlineSecs"] = prepareJobActiveDeadlineSecs(input.PrepareTimeout)
	}

	if len(input.WindowDays) > 0 {
		days := []interface{}{}
		for _, day := range input.WindowDays {
			days = append(days, strings.ToLower(day))
		}
		window := map[string]interface{}{
			"days":      days,
			"startTime": input.WindowStartTime,
			"endTime":   input.WindowEndTime,
		}
		if input.WindowTimeZone != "" {
			window["timeZone"] = input.WindowTimeZone
		}
		spec["window"] = window
	}

	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "upgrade.cattle.io/v1",
		"kind":       "Plan",
		"metadata": map[string]interface{}{
			"name":      upgradePlanName(role),
			"namespace": upgradeNamespace,
			"labels": map[string]interface{}{
				upgradeManagedByLabel: upgradeManagedByValue,
			},
		},
		"spec": spec,
	}}
}

// nodesToLabel returns the nodes of a role running a version below the step
func nodesToLabel(nodes []corev1.Node, role string, step string) []string {
	out := []string{}
	for _, node := range nodes {
		if !nodeHasRole(node, role) {
			continue
		}
		if comparison, err := compareK3sVersions(node.Status.NodeInfo.KubeletVersion, step); err == nil && comparison < 0 {
			out = append(out, node.Name)
		}
	}
	sort.Strings(out)
	return out
}

// cordonedNodesToUncordon returns the nodes below version that are already
// unschedulable and do not carry the upgrade label, such as nodes an operator
// cordoned. The system-upgrade-controller uncordons a node after its upgrade
// Job succeeds, so these nodes become schedulable once they are upgraded.
// Labelled nodes are left out, as a re-run already uncordons them.
func cordonedNodesToUncordon(nodes []corev1.Node, version string) []string {
	out := []string{}
	for _, node := range nodes {
		if !node.Spec.Unschedulable {
			continue
		}
		if _, labelled := node.Labels[upgradeNodeLabel]; labelled {
			continue
		}
		if comparison, err := compareK3sVersions(node.Status.NodeInfo.KubeletVersion, version); err == nil && comparison < 0 {
			out = append(out, node.Name)
		}
	}
	sort.Strings(out)
	return out
}

// warnCordonedNodes warns that cordoned nodes are uncordoned once upgraded
func warnCordonedNodes(names []string) {
	if len(names) == 0 {
		return
	}
	common.LogWarn(fmt.Sprintf("These nodes are already unschedulable and will be uncordoned after their upgrade: %s. Cordon them again once the upgrade finishes to keep them unschedulable", strings.Join(names, ", ")))
}

// upgradeSettled reports whether a Plan's phase is done: every node of its
// role runs at least the step version, no current Job of the Plan is
// unfinished, and every labelled node of its role is Ready and carries the
// Plan's latest hash, which system-upgrade-controller sets when it uncordons
// the node
func upgradeSettled(nodes []corev1.Node, jobs []batchv1.Job, plan UpgradePlan, step string) bool {
	if plan.LatestHash == "" {
		return false
	}

	role := upgradePlanRole(plan.Name)
	for _, node := range nodes {
		if !nodeHasRole(node, role) {
			continue
		}
		comparison, err := compareK3sVersions(node.Status.NodeInfo.KubeletVersion, step)
		if err != nil || comparison < 0 {
			return false
		}
		if _, labelled := node.Labels[upgradeNodeLabel]; !labelled {
			continue
		}
		if !nodeReady(node) || node.Labels[upgradePlanHashLabelPrefix+plan.Name] != plan.LatestHash {
			return false
		}
	}

	return len(activeUpgradeJobs(currentUpgradeJobs([]UpgradePlan{plan}, jobs))) == 0
}

// sucNeedsRestore reports whether the system-upgrade-controller Deployment is
// scaled to 0, as an interrupted upgrade leaves it
func sucNeedsRestore(deployment appsv1.Deployment) bool {
	return deployment.Spec.Replicas != nil && *deployment.Spec.Replicas == 0
}

// sucUnschedulableToleration lets system-upgrade-controller run on cordoned servers
var sucUnschedulableToleration = corev1.Toleration{
	Key:      "node.kubernetes.io/unschedulable",
	Operator: corev1.TolerationOpExists,
	Effect:   corev1.TaintEffectNoSchedule,
}

// sucHasUnschedulableToleration reports whether the system-upgrade-controller
// Deployment tolerates cordoned nodes
func sucHasUnschedulableToleration(deployment appsv1.Deployment) bool {
	for _, toleration := range deployment.Spec.Template.Spec.Tolerations {
		if toleration.Key == sucUnschedulableToleration.Key && toleration.Operator == sucUnschedulableToleration.Operator && toleration.Effect == sucUnschedulableToleration.Effect {
			return true
		}
	}
	return false
}

// yamlDocumentSeparator matches the separator lines of a multi-document yaml file
var yamlDocumentSeparator = regexp.MustCompile(`(?m)^---[ \t]*$`)

// addSUCUnschedulableToleration adds the unschedulable toleration to the
// system-upgrade-controller Deployment in a manifest file, leaving every other
// document, and a file without that Deployment, unchanged
func addSUCUnschedulableToleration(data []byte) ([]byte, error) {
	separators := yamlDocumentSeparator.FindAllIndex(data, -1)
	bounds := [][2]int{}
	start := 0
	for _, separator := range separators {
		bounds = append(bounds, [2]int{start, separator[0]})
		start = separator[1]
	}
	bounds = append(bounds, [2]int{start, len(data)})

	out := []byte{}
	previousEnd := 0
	changed := false
	for _, bound := range bounds {
		out = append(out, data[previousEnd:bound[0]]...)
		document := data[bound[0]:bound[1]]
		previousEnd = bound[1]

		rewritten, ok, err := addTolerationToSUCDocument(document)
		if err != nil {
			return nil, err
		}
		if ok {
			changed = true
			document = rewritten
		}
		out = append(out, document...)
	}

	if !changed {
		return data, nil
	}
	return out, nil
}

// addTolerationToSUCDocument adds the unschedulable toleration to a yaml
// document when it is the system-upgrade-controller Deployment without it,
// reporting whether the document changed
func addTolerationToSUCDocument(document []byte) ([]byte, bool, error) {
	if strings.TrimSpace(string(document)) == "" {
		return nil, false, nil
	}

	object := map[string]interface{}{}
	if err := yaml.Unmarshal(document, &object); err != nil {
		return nil, false, nil
	}
	resource := unstructured.Unstructured{Object: object}
	if resource.GetKind() != "Deployment" || resource.GetName() != sucDeploymentName {
		return nil, false, nil
	}

	deployment := appsv1.Deployment{}
	if err := json.Unmarshal(mustJSON(object), &deployment); err != nil {
		return nil, false, fmt.Errorf("Unable to parse the %s Deployment: %w", sucDeploymentName, err)
	}
	if sucHasUnschedulableToleration(deployment) {
		return nil, false, nil
	}

	tolerations, _, err := unstructured.NestedSlice(object, "spec", "template", "spec", "tolerations")
	if err != nil {
		return nil, false, fmt.Errorf("Unable to read the %s Deployment tolerations: %w", sucDeploymentName, err)
	}
	tolerations = append(tolerations, map[string]interface{}{
		"key":      sucUnschedulableToleration.Key,
		"operator": string(sucUnschedulableToleration.Operator),
		"effect":   string(sucUnschedulableToleration.Effect),
	})
	if err := unstructured.SetNestedSlice(object, tolerations, "spec", "template", "spec", "tolerations"); err != nil {
		return nil, false, fmt.Errorf("Unable to set the %s Deployment tolerations: %w", sucDeploymentName, err)
	}

	encoded, err := yaml.Marshal(object)
	if err != nil {
		return nil, false, fmt.Errorf("Unable to encode the %s Deployment: %w", sucDeploymentName, err)
	}
	return append([]byte("\n"), encoded...), true, nil
}

// mustJSON encodes a decoded yaml object as json, which always succeeds for
// values decoded from yaml
func mustJSON(object map[string]interface{}) []byte {
	data, err := json.Marshal(object)
	if err != nil {
		return []byte("{}")
	}
	return data
}

// bundledTraefikWarnings warns about the traefik HelmCharts k3s deploys on
// servers joined without disabling traefik, more strongly when the traefik.io
// CRDs belong to the bundled traefik-crd release
func bundledTraefikWarnings(helmCharts []unstructured.Unstructured, crds []unstructured.Unstructured) []string {
	bundled := false
	for _, helmChart := range helmCharts {
		if helmChart.GetName() == "traefik" && helmChart.GetNamespace() == "kube-system" {
			bundled = true
		}
	}
	if !bundled {
		return []string{}
	}

	warnings := []string{"k3s deploys its bundled traefik chart (helmcharts.helm.cattle.io/traefik in kube-system) on servers joined without '--disable traefik'. Follow the bundled traefik cleanup steps in the k3s scheduler docs"}
	owned := []string{}
	for _, crd := range crds {
		if !strings.HasSuffix(crd.GetName(), ".traefik.io") {
			continue
		}
		if crd.GetAnnotations()["meta.helm.sh/release-name"] == "traefik-crd" {
			owned = append(owned, crd.GetName())
		}
	}
	if len(owned) > 0 {
		sort.Strings(owned)
		warnings = append(warnings, fmt.Sprintf("The traefik.io CRDs %s are owned by the bundled traefik-crd release. Detach them as the k3s scheduler docs describe before removing the bundled charts, or every IngressRoute and Middleware is deleted with them", strings.Join(owned, ", ")))
	}
	return warnings
}

// releaseMonth returns the year and month of a time as a single comparable number
func releaseMonth(t time.Time) int {
	t = t.UTC()
	return t.Year()*12 + int(t.Month())
}

// k3sMinor returns the minor version of a k3s version
func k3sMinor(version string) (uint64, error) {
	parsed, err := semver.NewVersion(version)
	if err != nil {
		return 0, fmt.Errorf("Invalid k3s version %q: %w", version, err)
	}
	return parsed.Minor(), nil
}

// k3sUpgradeSteps returns the k3s versions an upgrade from lowest to target
// moves through, one Kubernetes minor at a time, ending at the target. Each
// intermediate minor is the newest release of that minor published no later
// than the month of the step after it, as k3s-upgrade refuses a target built
// in an earlier month than the running binary. Under skipVersionCheck, the
// intermediate minors come from the latest release of each k3s channel
// instead, and the releases are not listed. Neither lookup runs when no
// intermediate minor is needed. The releases are listed back to the lowest
// version's minor.
func k3sUpgradeSteps(ctx context.Context, lowest string, target string, releases func(ctx context.Context, minMinor uint64) ([]k3sRelease, error), channels func(ctx context.Context) (map[string]string, error), skipVersionCheck bool) ([]string, error) {
	comparison, err := compareK3sVersions(lowest, target)
	if err != nil {
		return nil, err
	}
	if comparison >= 0 {
		return []string{}, nil
	}

	lowestMinor, err := k3sMinor(lowest)
	if err != nil {
		return nil, err
	}
	targetMinor, err := k3sMinor(target)
	if err != nil {
		return nil, err
	}
	if targetMinor <= lowestMinor+1 {
		return []string{target}, nil
	}

	stepHint := fmt.Sprintf("Upgrade one minor version at a time with '--k3s-version', for example to the newest v1.%d release", lowestMinor+1)
	intermediates := make([]string, targetMinor-lowestMinor-1)
	if skipVersionCheck {
		latest, err := channels(ctx)
		if err != nil {
			return nil, fmt.Errorf("Unable to read the k3s release channels: %w. %s", err, stepHint)
		}
		for minor := lowestMinor + 1; minor < targetMinor; minor++ {
			channel := fmt.Sprintf("v1.%d", minor)
			version, ok := latest[channel]
			if !ok || version == "" {
				return nil, fmt.Errorf("The k3s release channels have no %s channel. %s", channel, stepHint)
			}
			if _, err := parseK3sVersion(version); err != nil {
				return nil, fmt.Errorf("The k3s %s channel lists an invalid version: %w. %s", channel, err, stepHint)
			}
			intermediates[minor-lowestMinor-1] = version
		}
		return append(intermediates, target), nil
	}

	list, err := releases(ctx, lowestMinor)
	if err != nil {
		return nil, fmt.Errorf("%w. %s", err, stepHint)
	}

	nextMonth := 0
	for _, release := range list {
		if release.Tag == target {
			nextMonth = releaseMonth(release.Published)
		}
	}
	if nextMonth == 0 {
		return nil, fmt.Errorf("k3s version %s does not exist (it has no GitHub release), pass --skip-version-check to skip this check", target)
	}

	for minor := targetMinor - 1; minor > lowestMinor; minor-- {
		var best *semver.Version
		bestTag := ""
		bestMonth := 0
		for _, release := range list {
			if release.Prerelease {
				continue
			}
			parsed, err := parseK3sVersion(release.Tag)
			if err != nil || parsed.Minor() != minor {
				continue
			}
			month := releaseMonth(release.Published)
			if month > nextMonth {
				continue
			}
			if best != nil {
				comparison, err := compareK3sVersions(release.Tag, bestTag)
				if err != nil || comparison <= 0 {
					continue
				}
			}
			best = parsed
			bestTag = release.Tag
			bestMonth = month
		}
		if best == nil {
			return nil, fmt.Errorf("No v1.%d k3s release was published by the month of the next upgrade step. %s", minor, stepHint)
		}
		intermediates[minor-lowestMinor-1] = bestTag
		nextMonth = bestMonth
	}
	return append(intermediates, target), nil
}

// k3sChannelsResponse is the part of the k3s release channels the upgrade reads
type k3sChannelsResponse struct {
	// Data are the channels
	Data []struct {
		// Name is the channel name, such as v1.36
		Name string `json:"name"`

		// Latest is the newest release of the channel
		Latest string `json:"latest"`
	} `json:"data"`
}

// fetchK3sChannels returns the latest release of every k3s channel, keyed by channel name
func fetchK3sChannels(ctx context.Context, url string, client *http.Client) (map[string]string, error) {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}

	var response k3sChannelsResponse
	err := retryOperation(ctx, RetryInput{
		Description: "read the k3s release channels",
		Operation: func(ctx context.Context) error {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return err
			}
			req.Header.Set("Accept", "application/json")

			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return fmt.Errorf("Invalid status code: %d", resp.StatusCode)
			}

			response = k3sChannelsResponse{}
			return json.NewDecoder(resp.Body).Decode(&response)
		},
	})
	if err != nil {
		return nil, err
	}

	channels := map[string]string{}
	for _, channel := range response.Data {
		channels[channel.Name] = channel.Latest
	}
	return channels, nil
}

// checkStepBuildMonths refuses an upgrade in which a version moves to one
// published in an earlier month, as k3s-upgrade refuses a target built in an
// earlier month than the running binary. Each running node version is checked
// against the first step above it, and each step against the next.
func checkStepBuildMonths(ctx context.Context, checker versionChecker, nodeVersions []NodeVersion, steps []string, skip bool) error {
	if skip || len(steps) == 0 {
		return nil
	}

	months := map[string]int{}
	month := func(version string) (int, error) {
		if value, ok := months[version]; ok {
			return value, nil
		}
		published, err := checker.ReleasePublished(ctx, version)
		if err != nil {
			return 0, err
		}
		months[version] = releaseMonth(published)
		return months[version], nil
	}

	refuse := func(from string, to string) error {
		return fmt.Errorf("k3s %s was published in a later month than %s, and k3s-upgrade refuses to move to a binary built in an earlier month. Pass a newer target with '--k3s-version'", from, to)
	}

	seen := map[string]bool{}
	for _, node := range nodeVersions {
		if seen[node.Version] {
			continue
		}
		seen[node.Version] = true

		for _, step := range steps {
			comparison, err := compareK3sVersions(node.Version, step)
			if err != nil {
				return err
			}
			if comparison >= 0 {
				continue
			}

			nodeMonth, err := month(node.Version)
			if err != nil {
				return err
			}
			stepMonth, err := month(step)
			if err != nil {
				return err
			}
			if nodeMonth > stepMonth {
				return refuse(node.Version, step)
			}
			break
		}
	}

	for i := 0; i < len(steps)-1; i++ {
		current, err := month(steps[i])
		if err != nil {
			return err
		}
		next, err := month(steps[i+1])
		if err != nil {
			return err
		}
		if current > next {
			return refuse(steps[i], steps[i+1])
		}
	}
	return nil
}

// isRetryableUpgradeError reports whether an error reading the cluster during
// an upgrade wait is retried: transport errors, a per-call timeout, 429 and
// 5xx responses, and a missing Plan CRD, which all happen while the API server
// restarts. A cancelled context, as a signal leaves the command's context, is
// not retried.
func isRetryableUpgradeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, errPlanCRDNotFound) {
		return true
	}

	var status k8serrors.APIStatus
	if errors.As(err, &status) {
		code := status.Status().Code
		return code == http.StatusTooManyRequests || code >= 500
	}
	return true
}

// withUpgradeCallTimeout runs a single cluster call with its own context,
// bounded by upgradeCallTimeout
func withUpgradeCallTimeout(ctx context.Context, call func(ctx context.Context) error) error {
	callCtx, cancel := context.WithTimeout(ctx, upgradeCallTimeout)
	defer cancel()
	return call(callCtx)
}

// waitUntil evaluates cond until it returns true or an error, or the
// deadline passes. It returns ctx.Err() without evaluating when ctx is done,
// and otherwise always evaluates cond at least once with a short per-call
// context before comparing the time to the deadline.
func waitUntil(ctx context.Context, deadline time.Time, cond func(ctx context.Context) (bool, error)) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		callCtx, cancel := context.WithTimeout(ctx, upgradeCallTimeout)
		done, err := cond(callCtx)
		cancel()
		if err != nil {
			return err
		}
		if done {
			return nil
		}

		if !time.Now().Before(deadline) {
			return errWaitTimeout
		}

		wait := upgradePollInterval
		if remaining := time.Until(deadline); remaining < wait {
			wait = remaining
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(wait):
		}
	}
}

// upgradeListers lists the cluster state the upgrade waits read
type upgradeListers interface {
	// ListNodes lists the cluster nodes
	ListNodes(ctx context.Context, input ListNodesInput) ([]corev1.Node, error)

	// ListUpgradePlanJobs lists the upgrade Jobs
	ListUpgradePlanJobs(ctx context.Context) ([]batchv1.Job, error)

	// ListUpgradePlans lists the upgrade Plans
	ListUpgradePlans(ctx context.Context) ([]UpgradePlan, error)
}

// upgradeState is a snapshot of the cluster state the upgrade reads
type upgradeState struct {
	// Jobs are the raw upgrade Jobs
	Jobs []batchv1.Job

	// Nodes are the cluster nodes
	Nodes []corev1.Node

	// Plans are the upgrade Plans
	Plans []UpgradePlan
}

// listUpgradeState lists the Plans, Jobs and nodes. A missing Plan CRD is
// returned as an error, for the caller to decide how to treat it.
func listUpgradeState(ctx context.Context, listers upgradeListers) (upgradeState, error) {
	plans, err := listers.ListUpgradePlans(ctx)
	if err != nil {
		return upgradeState{}, err
	}
	jobs, err := listers.ListUpgradePlanJobs(ctx)
	if err != nil {
		return upgradeState{}, err
	}
	nodes, err := listers.ListNodes(ctx, ListNodesInput{})
	if err != nil {
		return upgradeState{}, err
	}
	return upgradeState{Jobs: jobs, Nodes: nodes, Plans: plans}, nil
}

// unschedulableNodeNames returns the names of the unschedulable nodes
func unschedulableNodeNames(nodes []corev1.Node) []string {
	out := []string{}
	for _, node := range nodes {
		if node.Spec.Unschedulable {
			out = append(out, node.Name)
		}
	}
	sort.Strings(out)
	return out
}

// upgradeTimeoutError explains a wait that timed out
func upgradeTimeoutError(what string, nodes []corev1.Node) error {
	unschedulable := unschedulableNodeNames(nodes)
	cordoned := "none"
	if len(unschedulable) > 0 {
		cordoned = strings.Join(unschedulable, ", ")
	}
	return fmt.Errorf("Timed out waiting for %s. Unschedulable nodes: %s. Check 'kubectl -n %s get plans,jobs', and note that k3s-upgrade refuses a target binary built in an earlier month than the running one. Fix the cause and re-run 'dokku scheduler-k3s:upgrade'", what, cordoned, upgradeNamespace)
}

// restartLogger logs once that the API server is restarting
type restartLogger struct {
	// logged is whether the message was logged
	logged bool
}

// log logs the restart message the first time it is called
func (r *restartLogger) log(err error) {
	if r.logged {
		return
	}
	r.logged = true
	common.LogVerbose(fmt.Sprintf("The Kubernetes API server is restarting, waiting for it: %v", err))
}

// waitForUpgrade waits until a Plan's phase is settled, failing at once when
// a current Job of the Plan fails
func waitForUpgrade(ctx context.Context, deadline time.Time, listers upgradeListers, planName string, step string) error {
	restarting := restartLogger{}
	lastNodes := []corev1.Node{}
	err := waitUntil(ctx, deadline, func(ctx context.Context) (bool, error) {
		state, err := listUpgradeState(ctx, listers)
		if err != nil {
			if isRetryableUpgradeError(err) {
				restarting.log(err)
				return false, nil
			}
			return false, err
		}
		lastNodes = state.Nodes

		var plan *UpgradePlan
		for i := range state.Plans {
			if state.Plans[i].Name == planName && state.Plans[i].Managed() {
				plan = &state.Plans[i]
			}
		}
		if plan == nil {
			return false, nil
		}

		for _, job := range failedUpgradeJobs(currentUpgradeJobs([]UpgradePlan{*plan}, state.Jobs)) {
			return false, fmt.Errorf("Upgrade job %s for node %s failed. Check 'kubectl -n %s logs job/%s', and note that k3s-upgrade refuses a target binary built in an earlier month than the running one. Fix the cause and re-run 'dokku scheduler-k3s:upgrade'", job.Name, job.Labels[upgradeJobNodeLabel], upgradeNamespace, job.Name)
		}

		return upgradeSettled(state.Nodes, state.Jobs, *plan, step), nil
	})
	if errors.Is(err, errWaitTimeout) {
		return upgradeTimeoutError(fmt.Sprintf("the %s phase of the upgrade to %s", upgradePlanRole(planName), step), lastNodes)
	}
	return err
}

// waitForSettle waits until an earlier upgrade has nothing in flight and every
// node it was working on whose Job succeeded is Ready. Nodes in flight at any
// successful poll join exempt as nodes to wait for. Failed Jobs do not end the
// wait.
func waitForSettle(ctx context.Context, deadline time.Time, listers upgradeListers, exempt []string) error {
	restarting := restartLogger{}
	startInFlight := map[string]bool{}
	for _, name := range exempt {
		startInFlight[name] = true
	}

	lastNodes := []corev1.Node{}
	err := waitUntil(ctx, deadline, func(ctx context.Context) (bool, error) {
		state, err := listUpgradeState(ctx, listers)
		if err != nil {
			if isRetryableUpgradeError(err) {
				restarting.log(err)
				return false, nil
			}
			return false, err
		}
		lastNodes = state.Nodes

		for _, name := range inFlight(state.Plans, state.Jobs, state.Nodes) {
			startInFlight[name] = true
		}
		return settleWaitDone(sortedKeys(startInFlight), state.Plans, state.Jobs, state.Nodes), nil
	})
	if errors.Is(err, errWaitTimeout) {
		return upgradeTimeoutError("an earlier upgrade to finish", lastNodes)
	}
	return err
}

// waitForPodsGone waits until no pod matching selector is left in namespace
func waitForPodsGone(ctx context.Context, deadline time.Time, clientset kubernetes.Interface, namespace string, selector string) error {
	err := waitUntil(ctx, deadline, func(ctx context.Context) (bool, error) {
		pods, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
		if err != nil {
			if isRetryableUpgradeError(err) {
				return false, nil
			}
			return false, err
		}
		return len(pods.Items) == 0, nil
	})
	if errors.Is(err, errWaitTimeout) {
		return fmt.Errorf("Timed out waiting for the pods matching %s in namespace %s to stop", selector, namespace)
	}
	return err
}

// waitForSUC waits until the system-upgrade-controller Deployment has a ready replica
func waitForSUC(ctx context.Context, deadline time.Time, clientset KubernetesClient) error {
	err := waitUntil(ctx, deadline, func(ctx context.Context) (bool, error) {
		deployment, err := clientset.GetDeployment(ctx, GetDeploymentInput{Name: sucDeploymentName, Namespace: upgradeNamespace})
		if err != nil {
			if isRetryableUpgradeError(err) {
				return false, nil
			}
			return false, err
		}
		return deployment.Status.ReadyReplicas >= 1, nil
	})
	if errors.Is(err, errWaitTimeout) {
		return fmt.Errorf("Timed out waiting for the %s Deployment to become ready", sucDeploymentName)
	}
	return err
}

// waitForUpgradePlansGone waits until no dokku Plan is left
func waitForUpgradePlansGone(ctx context.Context, deadline time.Time, clientset KubernetesClient) error {
	err := waitUntil(ctx, deadline, func(ctx context.Context) (bool, error) {
		plans, err := clientset.ListUpgradePlans(ctx)
		if errors.Is(err, errPlanCRDNotFound) {
			return true, nil
		}
		if err != nil {
			if isRetryableUpgradeError(err) {
				return false, nil
			}
			return false, err
		}
		return len(dokkuUpgradePlans(plans)) == 0, nil
	})
	if errors.Is(err, errWaitTimeout) {
		return errors.New("Timed out waiting for the dokku upgrade Plans to be deleted")
	}
	return err
}

// waitForJobsGone waits until none of the named upgrade Jobs is left
func waitForJobsGone(ctx context.Context, deadline time.Time, clientset KubernetesClient, names []string) error {
	if len(names) == 0 {
		return nil
	}

	wanted := map[string]bool{}
	for _, name := range names {
		wanted[name] = true
	}

	err := waitUntil(ctx, deadline, func(ctx context.Context) (bool, error) {
		jobs, err := clientset.ListUpgradePlanJobs(ctx)
		if err != nil {
			if isRetryableUpgradeError(err) {
				return false, nil
			}
			return false, err
		}
		for _, job := range jobs {
			if wanted[job.Name] {
				return false, nil
			}
		}
		return true, nil
	})
	if errors.Is(err, errWaitTimeout) {
		return errors.New("Timed out waiting for the deleted upgrade Jobs to be removed")
	}
	return err
}

// sucManifestPath returns the prefetched path of the manifest file holding
// the system-upgrade-controller Deployment
func sucManifestPath(prefetched map[string]string) (string, error) {
	for url, path := range prefetched {
		if strings.HasSuffix(url, "/"+sucManifestFile) {
			return path, nil
		}
	}
	return "", fmt.Errorf("The %s manifest was not prefetched", sucManifestFile)
}

// ensureSUCTolerations applies the prefetched system-upgrade-controller
// manifest when the live Deployment does not tolerate cordoned nodes, as an
// install from before the toleration was added does not
func ensureSUCTolerations(ctx context.Context, clientset KubernetesClient, prefetched map[string]string) error {
	deployment, err := clientset.GetDeployment(ctx, GetDeploymentInput{Name: sucDeploymentName, Namespace: upgradeNamespace})
	if err != nil {
		return fmt.Errorf("Unable to read the %s Deployment: %w", sucDeploymentName, err)
	}
	if sucHasUnschedulableToleration(deployment) {
		return nil
	}

	path, err := sucManifestPath(prefetched)
	if err != nil {
		return err
	}

	common.LogVerbose(fmt.Sprintf("Adding the unschedulable toleration to the %s Deployment", sucDeploymentName))
	return clientset.ApplyKubernetesManifest(ctx, ApplyKubernetesManifestInput{Manifest: path})
}

// scaleSUC scales the system-upgrade-controller Deployment, retrying
// retryable errors until the deadline
func scaleSUC(ctx context.Context, deadline time.Time, clientset KubernetesClient, replicas int32) error {
	var lastErr error
	err := waitUntil(ctx, deadline, func(ctx context.Context) (bool, error) {
		lastErr = clientset.ScaleDeployment(ctx, ScaleDeploymentInput{Name: sucDeploymentName, Namespace: upgradeNamespace, Replicas: replicas})
		if lastErr == nil {
			return true, nil
		}
		if isRetryableUpgradeError(lastErr) {
			return false, nil
		}
		return false, lastErr
	})
	if errors.Is(err, errWaitTimeout) {
		return fmt.Errorf("Unable to scale the %s Deployment to %d: %w", sucDeploymentName, replicas, lastErr)
	}
	if err != nil {
		return fmt.Errorf("Unable to scale the %s Deployment to %d: %w", sucDeploymentName, replicas, err)
	}
	return nil
}

// startSUC makes sure system-upgrade-controller tolerates cordoned nodes and
// scales it to 1. A failure to add the toleration does not stop the scale-up,
// as a running controller without it is better than a stopped one, and is
// returned alongside any scale error.
func startSUC(ctx context.Context, deadline time.Time, clientset KubernetesClient, prefetched map[string]string) (error, error) {
	callCtx, cancel := context.WithDeadline(ctx, deadline)
	tolerationErr := ensureSUCTolerations(callCtx, clientset, prefetched)
	cancel()

	return tolerationErr, scaleSUC(ctx, deadline, clientset, 1)
}

// scaleUpSystemUpgradeController scales the system-upgrade-controller
// Deployment to 1 when an interrupted upgrade left it at 0, as applying its
// manifest leaves the replica count alone
func scaleUpSystemUpgradeController(ctx context.Context, clientset KubernetesClient) error {
	deployment, err := clientset.GetDeployment(ctx, GetDeploymentInput{Name: sucDeploymentName, Namespace: upgradeNamespace})
	if err != nil {
		if k8serrors.IsNotFound(err) {
			return nil
		}
		return fmt.Errorf("Unable to read the %s Deployment: %w", sucDeploymentName, err)
	}
	if !sucNeedsRestore(deployment) {
		return nil
	}

	common.LogVerbose(fmt.Sprintf("Scaling the %s Deployment back to 1", sucDeploymentName))
	return clientset.ScaleDeployment(ctx, ScaleDeploymentInput{Name: sucDeploymentName, Namespace: upgradeNamespace, Replicas: 1})
}

// removeUpgradeLabels removes the upgrade label from every node carrying it
func removeUpgradeLabels(ctx context.Context, clientset KubernetesClient, nodes []corev1.Node) error {
	for _, node := range nodes {
		if _, ok := node.Labels[upgradeNodeLabel]; !ok {
			continue
		}
		err := withUpgradeCallTimeout(ctx, func(ctx context.Context) error {
			return clientset.RemoveNodeLabel(ctx, RemoveNodeMetadataInput{Name: node.Name, Key: upgradeNodeLabel})
		})
		if err != nil && !k8serrors.IsNotFound(err) {
			return fmt.Errorf("Unable to remove the %s label from node %s: %w", upgradeNodeLabel, node.Name, err)
		}
	}
	return nil
}

// removeTempDir removes a temporary directory, logging a failure
func removeTempDir(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		common.LogWarn(fmt.Sprintf("Unable to remove %s: %v", dir, err))
	}
}

// UpgradeInput is the input for the CommandUpgrade function
type UpgradeInput struct {
	// K3sVersion is the k3s release to upgrade to, defaulting to DefaultK3sVersion
	K3sVersion string

	// NoWait is whether the command returns once the upgrade Plans are applied
	NoWait bool

	// SkipVersionCheck skips every check that needs network access
	SkipVersionCheck bool

	// Timeout is how long each upgrade phase may take, defaulting to 30m
	Timeout string
}

// k3sUpgradeRun holds the state of one scheduler-k3s:upgrade run
type k3sUpgradeRun struct {
	// cache holds every chart loaded during the run
	cache *chartCache

	// checker checks that k3s versions exist
	checker versionChecker

	// clientset is the Kubernetes client
	clientset KubernetesClient

	// deadline bounds the settling of an earlier upgrade
	deadline time.Time

	// ingressClass is the ingress class configured for the cluster
	ingressClass string

	// input is the command input
	input UpgradeInput

	// prefetched maps each bundled manifest url to its local file
	prefetched map[string]string

	// props are the stored upgrade properties
	props map[string]string

	// target is the k3s version the run upgrades to
	target string

	// timeout is how long each phase may take
	timeout time.Duration
}

// upgradeValidation is the outcome of the upgrade validation
type upgradeValidation struct {
	// Exempt are the NotReady nodes an earlier upgrade is still working on
	Exempt []string

	// Steps are the k3s versions the upgrade moves through
	Steps []string
}

// upgradeCommand returns the command that upgrades to a k3s version, or to the
// version pinned by dokku when it is empty. On a cluster that already runs the
// version, the command installs what is missing without upgrading a node.
func upgradeCommand(k3sVersion string) string {
	if k3sVersion == "" {
		return "dokku scheduler-k3s:upgrade"
	}
	return "dokku scheduler-k3s:upgrade --k3s-version " + k3sVersion
}

// runK3sUpgrade upgrades every node of a dokku-managed k3s cluster to the
// target k3s version through system-upgrade-controller Plans, one Kubernetes
// minor at a time, upgrading charts around each step
func runK3sUpgrade(ctx context.Context, input UpgradeInput) error {
	if err := isK3sInstalled(); err != nil || !isK3sKubernetes() {
		return errors.New(upgradeExternalClusterMessage)
	}

	timeout := defaultUpgradeTimeout
	if input.Timeout != "" {
		parsed, err := time.ParseDuration(input.Timeout)
		if err != nil || parsed <= 0 {
			return fmt.Errorf("Invalid --timeout %q, expected a positive duration such as 30m", input.Timeout)
		}
		timeout = parsed
	}

	target := input.K3sVersion
	if target == "" {
		target = DefaultK3sVersion
	}
	if _, err := parseK3sVersion(target); err != nil {
		return err
	}

	props := getUpgradeProperties()
	keys := []string{}
	for key := range props {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if _, err := validateUpgradeProperty(key, props[key]); err != nil {
			return err
		}
	}
	if err := validateUpgradeWindow(props); err != nil {
		return err
	}

	clientset, err := NewKubernetesClient()
	if err != nil {
		return fmt.Errorf("Unable to create kubernetes client: %w", err)
	}

	run := &k3sUpgradeRun{
		cache:        newChartCache(),
		checker:      newCachingVersionChecker(newVersionChecker()),
		clientset:    clientset,
		ingressClass: getComputedIngressClass(),
		input:        input,
		props:        props,
		target:       target,
		timeout:      timeout,
	}

	common.LogInfo1(fmt.Sprintf("Validating the upgrade to k3s %s", target))
	nodeVersions, err := clientset.GetNodeVersions(ctx, ListNodesInput{})
	if err != nil {
		return fmt.Errorf("Unable to list node versions: %w", err)
	}

	state, err := run.listState(ctx)
	if err != nil {
		return err
	}

	if err := checkUpgradeCluster(nodeVersions, state.Plans); err != nil {
		return err
	}
	run.warnBundledTraefik(ctx)

	settle := needsSettling(state.Plans, state.Jobs, state.Nodes)
	validation, err := run.validate(ctx, nodeVersions, state, settle)
	if err != nil {
		return err
	}

	dir, err := os.MkdirTemp("", "dokku-k3s-upgrade-")
	if err != nil {
		return fmt.Errorf("Unable to create a temporary directory: %w", err)
	}
	defer removeTempDir(dir)

	common.LogInfo2Quiet("Fetching bundled manifests")
	manifests, _ := manifestsForCluster(KubernetesManifests, nodeVersions)
	run.prefetched, err = prefetchUpgradeArtifacts(ctx, manifests, dir)
	if err != nil {
		return err
	}

	inProgress, err := run.settleEarlierWork(ctx, settle, validation.Exempt)
	if err != nil {
		return err
	}
	if inProgress {
		common.LogWarn("An earlier upgrade is still in progress. Re-run 'dokku scheduler-k3s:upgrade' to finish it")
		return nil
	}

	if settle {
		validation, err = run.revalidate(ctx)
		if err != nil {
			return err
		}
	}
	run.cache.Freeze()

	applied, err := run.upgradeSteps(ctx, validation.Steps)
	if err != nil {
		return err
	}
	if run.input.NoWait && applied {
		common.LogInfo2Quiet(fmt.Sprintf("Upgrade plans to %s applied. Re-run 'dokku scheduler-k3s:upgrade' to finish the upgrade once the nodes are upgraded", target))
		return nil
	}

	if err := run.removePlans(ctx); err != nil {
		return err
	}

	err = withGatewayKinds(run.ingressClass, func() error {
		wait := newGatewayWaitInput(ctx, clientset, run.ingressClass)
		wait.Action = "upgraded"
		wait.K3sVersion = target
		wait.RerunCommand = upgradeCommand(input.K3sVersion)
		return waitForGatewayKinds(ctx, wait)
	}, func() error {
		common.LogInfo2Quiet("Upgrading helm charts")
		err := installHelmCharts(ctx, clientset, InstallHelmChartsInput{
			ChartCache:   run.cache,
			IngressClass: run.ingressClass,
			LogDecisions: true,
		})
		if err != nil {
			return fmt.Errorf("Unable to install helm charts: %w", err)
		}

		if err := reapplyClusterIssuers(ctx); err != nil {
			return err
		}

		common.LogInfo2Quiet("Applying node sysctls")
		if err := CreateOrUpdateNodeSysctls(ctx); err != nil {
			return fmt.Errorf("Unable to apply node sysctls: %w", rerunPendingReleaseError(err, "scheduler-k3s:upgrade"))
		}
		return nil
	})
	if err != nil {
		return err
	}

	common.LogInfo2Quiet(fmt.Sprintf("Every node runs k3s %s or newer", target))
	return nil
}

// listState lists the Plans, Jobs and nodes, treating a missing Plan CRD as no Plans
func (r *k3sUpgradeRun) listState(ctx context.Context) (upgradeState, error) {
	plans, err := r.clientset.ListUpgradePlans(ctx)
	if errors.Is(err, errPlanCRDNotFound) {
		plans = []UpgradePlan{}
	} else if err != nil {
		return upgradeState{}, fmt.Errorf("Unable to list upgrade plans: %w", err)
	}

	jobs, err := r.clientset.ListUpgradePlanJobs(ctx)
	if err != nil {
		return upgradeState{}, fmt.Errorf("Unable to list upgrade jobs: %w", err)
	}

	nodes, err := r.clientset.ListNodes(ctx, ListNodesInput{})
	if err != nil {
		return upgradeState{}, fmt.Errorf("Unable to list nodes: %w", err)
	}
	return upgradeState{Jobs: jobs, Nodes: nodes, Plans: plans}, nil
}

// warnBundledTraefik warns about k3s's bundled traefik charts
func (r *k3sUpgradeRun) warnBundledTraefik(ctx context.Context) {
	helmCharts, err := r.clientset.ListHelmCharts(ctx, "kube-system")
	if err != nil {
		common.LogWarn(fmt.Sprintf("Unable to check for k3s's bundled traefik chart: %v", err))
		return
	}
	crds, err := r.clientset.ListCRDs(ctx)
	if err != nil {
		common.LogWarn(fmt.Sprintf("Unable to check for k3s's bundled traefik chart: %v", err))
		return
	}
	for _, warning := range bundledTraefikWarnings(helmCharts, crds) {
		common.LogWarn(warning)
	}
}

// drainEnabled reports whether upgrade-drain is on
func (r *k3sUpgradeRun) drainEnabled() bool {
	return r.props["upgrade-drain"] == "true"
}

// listDrainState lists the PodDisruptionBudgets, pods and PersistentVolumes the drain checks read
func (r *k3sUpgradeRun) listDrainState(ctx context.Context) ([]policyv1.PodDisruptionBudget, []corev1.Pod, []corev1.PersistentVolume, error) {
	pdbs, err := r.clientset.ListPodDisruptionBudgets(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("Unable to list pod disruption budgets: %w", err)
	}
	pods, err := r.clientset.ListPods(ctx, ListPodsInput{})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("Unable to list pods: %w", err)
	}
	pvs, err := r.clientset.ListPersistentVolumes(ctx)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("Unable to list persistent volumes: %w", err)
	}
	return pdbs, pods, pvs, nil
}

// validate runs the node checks, builds the upgrade steps, checks that every
// step exists and that the build months only move forward, and plans the
// charts over the whole path, all without changing the cluster
func (r *k3sUpgradeRun) validate(ctx context.Context, nodeVersions []NodeVersion, state upgradeState, skipDrainChecks bool) (upgradeValidation, error) {
	input := step2Input{
		Drain:        r.drainEnabled(),
		Jobs:         state.Jobs,
		NodeVersions: nodeVersions,
		Nodes:        state.Nodes,
		Plans:        state.Plans,
		Target:       r.target,
	}
	if input.Drain && !skipDrainChecks {
		var err error
		input.PDBs, input.Pods, input.PVs, err = r.listDrainState(ctx)
		if err != nil {
			return upgradeValidation{}, err
		}
	}

	result, err := step2Checks(input, skipDrainChecks)
	if err != nil {
		return upgradeValidation{}, err
	}
	if result.DrainChecked {
		common.LogWarn(drainTrafficWarning)
	}

	steps, err := r.checkSteps(ctx, nodeVersions, result.Lowest)
	if err != nil {
		return upgradeValidation{}, err
	}
	warnCordonedNodes(cordonedNodesToUncordon(state.Nodes, r.target))

	return upgradeValidation{Exempt: result.Exempt, Steps: steps}, nil
}

// checkSteps builds the upgrade steps, checks that each exists and that build
// months only move forward, and plans the charts over the path
func (r *k3sUpgradeRun) checkSteps(ctx context.Context, nodeVersions []NodeVersion, lowest string) ([]string, error) {
	skip := r.input.SkipVersionCheck
	channels := func(ctx context.Context) (map[string]string, error) {
		return fetchK3sChannels(ctx, defaultK3sChannelsURL, nil)
	}
	steps, err := k3sUpgradeSteps(ctx, lowest, r.target, r.checker.ListReleases, channels, skip)
	if err != nil {
		return nil, err
	}

	if len(steps) > 0 {
		common.LogVerbose(fmt.Sprintf("Upgrading from %s through %s", lowest, strings.Join(steps, ", ")))
	} else {
		common.LogVerbose(fmt.Sprintf("Every node already runs k3s %s or newer", r.target))
	}

	if r.input.NoWait && len(steps) > 1 {
		return nil, fmt.Errorf("The upgrade from %s to %s needs %d steps, one Kubernetes minor version at a time, and --no-wait only supports a single step. Run without --no-wait, or upgrade one minor version at a time with '--k3s-version'", lowest, r.target, len(steps))
	}

	if !skip {
		for _, step := range steps {
			if err := r.checker.UpgradeImageExists(ctx, step); err != nil {
				return nil, err
			}
		}
	}

	if err := checkStepBuildMonths(ctx, r.checker, nodeVersions, steps, skip); err != nil {
		return nil, err
	}

	sources := newChartPlanSources(ctx, r.cache)
	err = upgradeChartPreflight(func() error {
		if err := checkIngressPreflight(ctx, r.clientset, checkIngressPreflightInput{ClusterVersion: lowest, IngressClass: r.ingressClass, RerunCommand: upgradeCommand(r.input.K3sVersion)}, sources); err != nil {
			return err
		}
		return planChartPath(ctx, PlanChartInstallsInput{
			Charts:       HelmCharts,
			Clientset:    r.clientset,
			Enabled:      sources.Enabled,
			IngressClass: r.ingressClass,
			LoadChart:    sources.LoadChart,
			PendingHooks: sources.PendingHooks,
			ReleaseState: sources.ReleaseState,
			Values: func(chart HelmChart) (map[string]interface{}, error) {
				return chartValues(chart, r.ingressClass)
			},
		}, append([]string{lowest}, steps...))
	})
	if err != nil {
		return nil, err
	}
	return steps, nil
}

// upgradeChartPreflight runs planCharts, the chart preflight over the upgrade
// path, and checks the node sysctls releases the upgrade applies once every
// node is upgraded, returning every problem together so that the upgrade
// refuses them before anything is changed
func upgradeChartPreflight(planCharts func() error) error {
	errs := []error{}
	if err := planCharts(); err != nil {
		errs = append(errs, err)
	}
	if err := nodeSysctlsReleasesCheck("scheduler-k3s:upgrade"); err != nil {
		errs = append(errs, err)
	}
	if len(errs) == 0 {
		return nil
	}
	return fmt.Errorf("Chart preflight over the upgrade path failed:\n%w", errors.Join(errs...))
}

// revalidate re-runs the node checks, steps and chart preflight once an
// earlier upgrade has been settled, before any chart or k3s version changes
func (r *k3sUpgradeRun) revalidate(ctx context.Context) (upgradeValidation, error) {
	common.LogInfo2Quiet("Validating the upgrade again")
	nodeVersions, err := r.clientset.GetNodeVersions(ctx, ListNodesInput{})
	if err != nil {
		return upgradeValidation{}, fmt.Errorf("Unable to list node versions: %w", err)
	}
	state, err := r.listState(ctx)
	if err != nil {
		return upgradeValidation{}, err
	}

	input := step2Input{
		Jobs:         state.Jobs,
		NodeVersions: nodeVersions,
		Nodes:        state.Nodes,
		Plans:        state.Plans,
		Target:       r.target,
	}
	result, err := step2Checks(input, true)
	if err != nil {
		return upgradeValidation{}, err
	}

	if r.drainEnabled() {
		common.LogWarn(drainTrafficWarning)
		if err := r.waitForDrainBlockers(ctx, nodeVersions); err != nil {
			return upgradeValidation{}, err
		}
	}

	steps, err := r.checkSteps(ctx, nodeVersions, result.Lowest)
	if err != nil {
		return upgradeValidation{}, err
	}
	return upgradeValidation{Steps: steps}, nil
}

// waitForDrainBlockers refuses at once on drain blockers waiting does not
// resolve, and waits until the post-settle deadline for PodDisruptionBudgets to
// allow disruptions, as pods let back onto uncordoned nodes may still be
// starting. Errors listing the cluster that isRetryableUpgradeError accepts
// are retried until the deadline.
func (r *k3sUpgradeRun) waitForDrainBlockers(ctx context.Context, nodeVersions []NodeVersion) error {
	restarting := restartLogger{}
	lastBlockers := []string{}
	var lastErr error
	err := waitUntil(ctx, r.postSettleDeadline(), func(ctx context.Context) (bool, error) {
		pdbs, pods, pvs, err := r.listDrainState(ctx)
		if err != nil {
			if isRetryableUpgradeError(err) {
				restarting.log(err)
				lastErr = err
				return false, nil
			}
			return false, err
		}
		lastErr = nil
		pdbBlockers, immediate := drainBlockers(pdbs, pods, pvs, nodeVersions, r.target)
		if len(immediate) > 0 {
			return false, drainBlockerError(append(immediate, pdbBlockers...))
		}
		lastBlockers = pdbBlockers
		return len(pdbBlockers) == 0, nil
	})
	if errors.Is(err, errWaitTimeout) && lastErr != nil {
		return lastErr
	}
	if errors.Is(err, errWaitTimeout) {
		return drainBlockerError(lastBlockers)
	}
	return err
}

// applyManifests applies the prefetched bundled manifests
func (r *k3sUpgradeRun) applyManifests(ctx context.Context) error {
	common.LogInfo2Quiet("Applying bundled manifests")
	return applyKubernetesManifests(ctx, r.clientset, r.prefetched)
}

// postSettleDeadline returns the deadline of a wait that follows the settle
// wait: the run's deadline, but at least upgradePostSettleMinimum from now, so
// a settle wait ending close to the deadline leaves the cleanup time to finish
func (r *k3sUpgradeRun) postSettleDeadline() time.Time {
	minimum := time.Now().Add(upgradePostSettleMinimum)
	if r.deadline.After(minimum) {
		return r.deadline
	}
	return minimum
}

// startSUC scales system-upgrade-controller to 1 and waits for it, logging a
// failure to add its toleration as a warning
func (r *k3sUpgradeRun) startSUC(ctx context.Context) error {
	tolerationErr, err := startSUC(ctx, r.postSettleDeadline(), r.clientset, r.prefetched)
	if tolerationErr != nil {
		common.LogWarn(fmt.Sprintf("Unable to add the unschedulable toleration to %s: %v", sucDeploymentName, tolerationErr))
	}
	if err != nil {
		return err
	}
	return waitForSUC(ctx, r.postSettleDeadline(), r.clientset)
}

// stopSUC scales system-upgrade-controller to 0 and waits for its pods to stop
func (r *k3sUpgradeRun) stopSUC(ctx context.Context) error {
	if err := scaleSUC(ctx, r.postSettleDeadline(), r.clientset, 0); err != nil {
		return err
	}
	return waitForPodsGone(ctx, r.postSettleDeadline(), r.clientset.Client, upgradeNamespace, sucPodSelector)
}

// restoreSUC scales system-upgrade-controller back to 1 after an error, on a
// fresh context as a signal cancels the command's context, and returns the
// error joined with any failure to restore it
func (r *k3sUpgradeRun) restoreSUC(cause error) error {
	ctx, cancel := context.WithTimeout(context.Background(), upgradeRestoreTimeout)
	defer cancel()

	tolerationErr, err := startSUC(ctx, time.Now().Add(upgradeRestoreTimeout), r.clientset, r.prefetched)
	errs := []error{cause}
	if tolerationErr != nil {
		errs = append(errs, fmt.Errorf("Unable to add the unschedulable toleration to %s: %w", sucDeploymentName, tolerationErr))
	}
	if err != nil {
		errs = append(errs, fmt.Errorf("Unable to restore %s, scale it with 'kubectl -n %s scale deploy/%s --replicas=1': %w", sucDeploymentName, upgradeNamespace, sucDeploymentName, err))
	}
	return errors.Join(errs...)
}

// reportInProgress reports whether an earlier upgrade is still working, for --no-wait
func (r *k3sUpgradeRun) reportInProgress(ctx context.Context, exempt []string) (bool, error) {
	state, err := listUpgradeState(ctx, r.clientset)
	if err != nil {
		if isRetryableUpgradeError(err) {
			return true, nil
		}
		return false, err
	}
	if len(inFlight(state.Plans, state.Jobs, state.Nodes)) > 0 {
		return true, nil
	}
	return !settleWaitDone(exempt, state.Plans, state.Jobs, state.Nodes), nil
}

// settleEarlierWork finishes or cleans up what an earlier upgrade left behind
// and applies the bundled manifests. It waits for in-flight upgrade Jobs, then
// stops system-upgrade-controller while it uncordons the nodes failed Jobs
// left cordoned, deletes failed Jobs and the old Plans, and restarts it. With
// --no-wait it returns true, changing nothing, when an earlier upgrade is
// still in progress.
func (r *k3sUpgradeRun) settleEarlierWork(ctx context.Context, settle bool, exempt []string) (bool, error) {
	r.deadline = time.Now().Add(r.timeout)
	if !settle {
		return false, r.applyManifests(ctx)
	}

	common.LogInfo2Quiet("Settling an earlier upgrade")
	_, deploymentErr := r.clientset.GetDeployment(ctx, GetDeploymentInput{Name: sucDeploymentName, Namespace: upgradeNamespace})
	if deploymentErr != nil && !k8serrors.IsNotFound(deploymentErr) {
		return false, fmt.Errorf("Unable to read the %s Deployment: %w", sucDeploymentName, deploymentErr)
	}
	_, plansErr := r.clientset.ListUpgradePlans(ctx)
	if plansErr != nil && !errors.Is(plansErr, errPlanCRDNotFound) {
		return false, fmt.Errorf("Unable to list upgrade plans: %w", plansErr)
	}
	if deploymentErr != nil || plansErr != nil {
		if err := r.applyManifests(ctx); err != nil {
			return false, err
		}
	}

	deployment, err := r.clientset.GetDeployment(ctx, GetDeploymentInput{Name: sucDeploymentName, Namespace: upgradeNamespace})
	if err != nil {
		return false, fmt.Errorf("Unable to read the %s Deployment: %w", sucDeploymentName, err)
	}
	if sucNeedsRestore(deployment) || deploymentErr != nil {
		if err := r.startSUC(ctx); err != nil {
			return false, err
		}
	}

	var state upgradeState
	for {
		if r.input.NoWait {
			inProgress, err := r.reportInProgress(ctx, exempt)
			if err != nil || inProgress {
				return inProgress, err
			}
		} else if err := waitForSettle(ctx, r.deadline, r.clientset, exempt); err != nil {
			return false, err
		}

		if err := r.stopSUC(ctx); err != nil {
			return false, r.restoreSUC(err)
		}

		callCtx, cancel := context.WithTimeout(ctx, upgradeCallTimeout)
		state, err = listUpgradeState(callCtx, r.clientset)
		cancel()
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, r.restoreSUC(ctxErr)
		}
		if err != nil && !isRetryableUpgradeError(err) {
			return false, r.restoreSUC(err)
		}

		notReady := []string{}
		if err == nil {
			for _, node := range state.Nodes {
				if !nodeReady(node) {
					notReady = append(notReady, node.Name)
				}
			}
			if settleWaitDone(notReady, state.Plans, state.Jobs, state.Nodes) {
				break
			}
		}

		common.LogVerbose("The earlier upgrade changed while system-upgrade-controller was stopping, waiting again")
		if err := r.startSUC(ctx); err != nil {
			return false, r.restoreSUC(err)
		}
		if r.input.NoWait {
			return true, nil
		}
		exempt = notReady
	}

	if err := r.cleanUpSettled(ctx, state); err != nil {
		return false, r.restoreSUC(err)
	}

	if err := r.startSUC(ctx); err != nil {
		return false, r.restoreSUC(err)
	}
	return false, r.applyManifests(ctx)
}

// checkSUCStopped refuses to continue when system-upgrade-controller was
// restarted while the upgrade relies on it being stopped
func (r *k3sUpgradeRun) checkSUCStopped(ctx context.Context) error {
	deployment, err := r.clientset.GetDeployment(ctx, GetDeploymentInput{Name: sucDeploymentName, Namespace: upgradeNamespace})
	if err != nil {
		return fmt.Errorf("Unable to read the %s Deployment: %w", sucDeploymentName, err)
	}
	if !sucNeedsRestore(deployment) {
		return fmt.Errorf("%s was restarted while the upgrade was cleaning up, for example by hand or by 'dokku scheduler-k3s:ensure-charts' run from another Dokku server. Re-run 'dokku scheduler-k3s:upgrade'", sucDeploymentName)
	}
	return nil
}

// cleanUpSettled uncordons the nodes failed or deleted Jobs left cordoned,
// removes the upgrade label, deletes failed Jobs and every dokku Plan, and
// waits until they are gone, while system-upgrade-controller is stopped. Each
// cluster call has its own upgradeCallTimeout, while the waits are bounded by
// the post-settle deadline.
func (r *k3sUpgradeRun) cleanUpSettled(ctx context.Context, state upgradeState) error {
	if err := withUpgradeCallTimeout(ctx, r.checkSUCStopped); err != nil {
		return err
	}
	current := currentUpgradeJobs(state.Plans, state.Jobs)
	stranded := strandedUpgradeNodes(state.Plans, current, state.Nodes)
	strandedSet := map[string]bool{}
	for _, name := range stranded {
		strandedSet[name] = true
		err := withUpgradeCallTimeout(ctx, func(ctx context.Context) error {
			return r.clientset.AnnotateNode(ctx, AnnotateNodeInput{Name: name, Key: upgradeUncordonAnnotation, Value: "true"})
		})
		if err != nil && !k8serrors.IsNotFound(err) {
			return fmt.Errorf("Unable to annotate node %s: %w", name, err)
		}
	}

	if err := withUpgradeCallTimeout(ctx, r.checkSUCStopped); err != nil {
		return err
	}
	if err := removeUpgradeLabels(ctx, r.clientset, state.Nodes); err != nil {
		return err
	}
	for _, name := range stranded {
		common.LogVerbose(fmt.Sprintf("Uncordoning node %s, left cordoned by an earlier upgrade", name))
		err := withUpgradeCallTimeout(ctx, func(ctx context.Context) error {
			return r.clientset.UncordonNode(ctx, UncordonNodeInput{Name: name, ClearAnnotation: upgradeUncordonAnnotation})
		})
		if err != nil && !k8serrors.IsNotFound(err) {
			return fmt.Errorf("Unable to uncordon node %s: %w", name, err)
		}
	}
	for _, node := range state.Nodes {
		if strandedSet[node.Name] {
			continue
		}
		if _, ok := node.Annotations[upgradeUncordonAnnotation]; !ok {
			continue
		}
		err := withUpgradeCallTimeout(ctx, func(ctx context.Context) error {
			return r.clientset.RemoveNodeAnnotation(ctx, RemoveNodeMetadataInput{Name: node.Name, Key: upgradeUncordonAnnotation})
		})
		if err != nil && !k8serrors.IsNotFound(err) {
			return fmt.Errorf("Unable to remove the %s annotation from node %s: %w", upgradeUncordonAnnotation, node.Name, err)
		}
	}

	deleted := []string{}
	for _, job := range failedUpgradeJobs(current) {
		err := withUpgradeCallTimeout(ctx, func(ctx context.Context) error {
			return r.clientset.DeleteJob(ctx, DeleteJobInput{Name: job.Name, Namespace: upgradeNamespace})
		})
		if err != nil && !k8serrors.IsNotFound(err) {
			return fmt.Errorf("Unable to delete failed upgrade job %s: %w", job.Name, err)
		}
		deleted = append(deleted, job.Name)
	}

	if err := withUpgradeCallTimeout(ctx, r.checkSUCStopped); err != nil {
		return err
	}
	for _, plan := range dokkuUpgradePlans(state.Plans) {
		err := withUpgradeCallTimeout(ctx, func(ctx context.Context) error {
			return r.clientset.DeleteUpgradePlan(ctx, plan.Name)
		})
		if err != nil {
			return err
		}
	}
	for _, job := range state.Jobs {
		if isDokkuUpgradePlanName(job.Labels[upgradeJobPlanLabel]) && job.DeletionTimestamp != nil {
			deleted = append(deleted, job.Name)
		}
	}

	if err := waitForUpgradePlansGone(ctx, r.postSettleDeadline(), r.clientset); err != nil {
		return err
	}
	return waitForJobsGone(ctx, r.postSettleDeadline(), r.clientset, deleted)
}

// upgradeSteps upgrades the charts and then the server and agent nodes for
// each step, returning whether any Plan was applied
func (r *k3sUpgradeRun) upgradeSteps(ctx context.Context, steps []string) (bool, error) {
	applied := false
	for _, step := range steps {
		common.LogInfo1(fmt.Sprintf("Upgrading k3s to %s", step))
		common.LogInfo2Quiet("Upgrading helm charts for the running Kubernetes version")
		err := installHelmCharts(ctx, r.clientset, InstallHelmChartsInput{
			ChartCache:       r.cache,
			DeferUnavailable: true,
			IngressClass:     r.ingressClass,
		})
		if err != nil {
			return applied, fmt.Errorf("Unable to install helm charts: %w", err)
		}

		serverApplied := false
		for _, role := range []string{upgradeRoleServer, upgradeRoleAgent} {
			nodes, err := r.clientset.ListNodes(ctx, ListNodesInput{})
			if err != nil {
				return applied, fmt.Errorf("Unable to list nodes: %w", err)
			}

			names := nodesToLabel(nodes, role, step)
			if len(names) == 0 {
				common.LogVerbose(fmt.Sprintf("No %s node runs a version below %s", role, step))
				continue
			}
			roleNodes := []corev1.Node{}
			for _, node := range nodes {
				if nodeHasRole(node, role) {
					roleNodes = append(roleNodes, node)
				}
			}
			warnCordonedNodes(cordonedNodesToUncordon(roleNodes, step))

			common.LogInfo2Quiet(fmt.Sprintf("Upgrading %s nodes to %s: %s", role, step, strings.Join(names, ", ")))
			prepare := r.input.NoWait && role == upgradeRoleAgent && serverApplied
			planInput := newUpgradePlanInput(r.props, step, prepare)
			planInput.PrepareTimeout = r.timeout
			plan := buildK3sUpgradePlan(role, planInput)
			if err := r.clientset.ApplyUpgradePlan(ctx, plan); err != nil {
				return applied, err
			}

			for _, name := range names {
				if err := r.clientset.LabelNode(ctx, LabelNodeInput{Name: name, Key: upgradeNodeLabel, Value: "true"}); err != nil {
					return applied, fmt.Errorf("Unable to label node %s: %w", name, err)
				}
			}
			applied = true
			if role == upgradeRoleServer {
				serverApplied = true
			}

			if r.input.NoWait {
				continue
			}
			if err := waitForUpgrade(ctx, time.Now().Add(r.timeout), r.clientset, upgradePlanName(role), step); err != nil {
				return applied, err
			}
		}
	}
	return applied, nil
}

// removePlans removes the upgrade label from every node and deletes the dokku Plans
func (r *k3sUpgradeRun) removePlans(ctx context.Context) error {
	nodes, err := r.clientset.ListNodes(ctx, ListNodesInput{})
	if err != nil {
		return fmt.Errorf("Unable to list nodes: %w", err)
	}
	if err := removeUpgradeLabels(ctx, r.clientset, nodes); err != nil {
		return err
	}

	plans, err := r.clientset.ListUpgradePlans(ctx)
	if errors.Is(err, errPlanCRDNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("Unable to list upgrade plans: %w", err)
	}
	for _, plan := range dokkuUpgradePlans(plans) {
		if err := r.clientset.DeleteUpgradePlan(ctx, plan.Name); err != nil {
			return err
		}
	}
	return nil
}
