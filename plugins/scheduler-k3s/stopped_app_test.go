package scheduler_k3s

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/dokku/plugins/cron"
	. "github.com/onsi/gomega"
	"helm.sh/helm/v3/pkg/release"
	appsv1 "k8s.io/api/apps/v1"
	autoscalingv1 "k8s.io/api/autoscaling/v1"
	batchv1 "k8s.io/api/batch/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"
	clienttesting "k8s.io/client-go/testing"
	"k8s.io/utils/ptr"
)

const (
	stoppedTestApp       = "node-js-app"
	stoppedTestNamespace = "default"
)

// appCronJob returns the CronJob of one of the test app's cron tasks
func appCronJob(cronID string, suspended bool) *batchv1.CronJob {
	return &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{
			Name:      "cron-" + cronID,
			Namespace: stoppedTestNamespace,
			Labels: map[string]string{
				"app.kubernetes.io/part-of": stoppedTestApp,
				"dokku.com/cron-hash":       cronIDLabelValue(cronID),
			},
		},
		Spec: batchv1.CronJobSpec{Suspend: ptr.To(suspended)},
	}
}

// appDeployment returns the web Deployment of the test app
func appDeployment(replicas int32, available int32) *appsv1.Deployment {
	return &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      stoppedTestApp + "-web",
			Namespace: stoppedTestNamespace,
			Labels: map[string]string{
				"app.kubernetes.io/name":    "web",
				"app.kubernetes.io/part-of": stoppedTestApp,
			},
		},
		Spec:   appsv1.DeploymentSpec{Replicas: ptr.To(replicas)},
		Status: appsv1.DeploymentStatus{AvailableReplicas: available},
	}
}

// cronJobSuspended returns whether the CronJob of a cron task is suspended
func cronJobSuspended(client *fake.Clientset, cronID string) bool {
	cronJob, err := client.BatchV1().CronJobs(stoppedTestNamespace).Get(context.Background(), "cron-"+cronID, metav1.GetOptions{})
	Expect(err).NotTo(HaveOccurred())
	return ptr.Deref(cronJob.Spec.Suspend, false)
}

// cronJobUpdates returns how often a CronJob was updated
func cronJobUpdates(client *fake.Clientset) int {
	updates := 0
	for _, action := range client.Actions() {
		if action.Matches("patch", "cronjobs") {
			updates++
		}
	}
	return updates
}

// captureStderr returns what fn writes to stderr
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	original := os.Stderr
	reader, writer, err := os.Pipe()
	Expect(err).NotTo(HaveOccurred())
	os.Stderr = writer
	defer func() { os.Stderr = original }()

	fn()

	Expect(writer.Close()).To(Succeed())
	output, err := io.ReadAll(reader)
	Expect(err).NotTo(HaveOccurred())
	return string(output)
}

func TestCronWriteWithoutTasksNeedsNoCluster(t *testing.T) {
	setupChartMigrationTest(t)
	t.Setenv("DOKKU_ROOT", t.TempDir())
	t.Setenv("KUBECONFIG", "/nonexistent/kubeconfig")

	Expect(TriggerSchedulerCronWrite("k3s", stoppedTestApp)).To(Succeed())
}

func TestSuspendOnlyUpdatesChangedCronJobs(t *testing.T) {
	RegisterTestingT(t)
	client := fake.NewSimpleClientset(appCronJob("a", true), appCronJob("b", false))
	clientset := KubernetesClient{Client: client}
	selector := "app.kubernetes.io/part-of=" + stoppedTestApp

	Expect(clientset.SuspendCronJobs(context.Background(), SuspendCronJobsInput{Namespace: stoppedTestNamespace, LabelSelector: selector})).To(Succeed())
	Expect(cronJobUpdates(client)).To(Equal(1))
	Expect(cronJobSuspended(client, "a")).To(BeTrue())
	Expect(cronJobSuspended(client, "b")).To(BeTrue())
}

func TestCronWriteListsOnceAndUpdatesOnlyChangedCronJobs(t *testing.T) {
	setupChartMigrationTest(t)
	unlabelled := appCronJob("unlabelled", true)
	delete(unlabelled.Labels, "dokku.com/cron-hash")
	otherApp := appCronJob("other-app", true)
	otherApp.Labels["app.kubernetes.io/part-of"] = "other-app"
	unset := appCronJob("unset", false)
	unset.Spec.Suspend = nil
	client := fake.NewSimpleClientset(appCronJob("a", true), appCronJob("b", false), appCronJob("c", true), appCronJob("d", false), appCronJob("removed", true), unset, unlabelled, otherApp)
	tasks := []cron.CronTask{{ID: "a"}, {ID: "a"}, {ID: "b"}, {ID: "c", Maintenance: true}, {ID: "d", Maintenance: true}, {ID: "unset"}, {ID: "other-app"}, {ID: "no-cronjob"}}

	Expect(writeCronTasks(context.Background(), KubernetesClient{Client: client}, stoppedTestNamespace, stoppedTestApp, tasks)).To(Succeed())
	Expect(client.Actions()).To(HaveLen(3))
	Expect(cronJobUpdates(client)).To(Equal(2))
	for cronID, suspended := range map[string]bool{"a": false, "b": false, "c": true, "d": true, "removed": true, "unset": false, "unlabelled": true, "other-app": true} {
		Expect(cronJobSuspended(client, cronID)).To(Equal(suspended), cronID)
	}
}

func TestCronWriteLeavesOutADeletedCronJob(t *testing.T) {
	setupChartMigrationTest(t)
	client := fake.NewSimpleClientset(appCronJob("a", true), appCronJob("b", true))
	client.PrependReactor("patch", "cronjobs", func(action clienttesting.Action) (bool, runtime.Object, error) {
		name := action.(clienttesting.PatchAction).GetName()
		return name == "cron-a", nil, k8serrors.NewNotFound(batchv1.Resource("cronjobs"), name)
	})

	Expect(writeCronTasks(context.Background(), KubernetesClient{Client: client}, stoppedTestNamespace, stoppedTestApp, []cron.CronTask{{ID: "a"}, {ID: "b"}})).To(Succeed())
	Expect(cronJobSuspended(client, "b")).To(BeFalse())
}

func TestStopDuringCronWriteKeepsTheAppSuspended(t *testing.T) {
	for _, stopAfter := range []int{1, 2, 3} {
		t.Run(fmt.Sprintf("after %d tasks", stopAfter), func(t *testing.T) {
			setupChartMigrationTest(t)
			client := fake.NewSimpleClientset(appCronJob("a", true), appCronJob("b", true), appCronJob("c", true))
			resumed := 0
			client.PrependReactor("patch", "cronjobs", func(action clienttesting.Action) (bool, runtime.Object, error) {
				if strings.Contains(string(action.(clienttesting.PatchAction).GetPatch()), "false") {
					resumed++
					if resumed == stopAfter {
						Expect(markAppStopped(stoppedTestApp)).To(Succeed())
					}
				}
				return false, nil, nil
			})

			output := captureStderr(t, func() {
				Expect(writeCronTasks(context.Background(), KubernetesClient{Client: client}, stoppedTestNamespace, stoppedTestApp, []cron.CronTask{{ID: "a"}, {ID: "b"}, {ID: "c"}})).To(Succeed())
			})
			Expect(output).To(ContainSubstring("node-js-app is stopped"))
			Expect(resumed).To(Equal(stopAfter))
			for _, cronID := range []string{"a", "b", "c"} {
				Expect(cronJobSuspended(client, cronID)).To(BeTrue(), cronID)
			}
		})
	}
}

func TestStopDuringADeployStopsTheAppAgain(t *testing.T) {
	cases := []struct {
		name          string
		stoppedBefore bool
		stopDuring    bool
		releases      []release.Status
		startDuring   bool
		wantStop      bool
		wantScaled    int
		wantSuspended bool
	}{
		{name: "no stop", releases: []release.Status{release.StatusDeployed}},
		{name: "stopped before the deploy", stoppedBefore: true, releases: []release.Status{release.StatusDeployed}},
		{name: "stopped during the deploy", stopDuring: true, releases: []release.Status{release.StatusDeployed}, wantStop: true, wantScaled: 2, wantSuspended: true},
		{name: "stopped before and during the deploy", stoppedBefore: true, stopDuring: true, releases: []release.Status{release.StatusDeployed}, wantStop: true, wantScaled: 2, wantSuspended: true},
		{name: "a newer deploy is being installed", stopDuring: true, releases: []release.Status{release.StatusPendingUpgrade}, wantStop: true},
		{name: "a newer deploy starts meanwhile", stopDuring: true, releases: []release.Status{release.StatusDeployed, release.StatusPendingUpgrade}, wantStop: true, wantScaled: 1},
		{name: "a newer deploy finishes meanwhile", stopDuring: true, releases: []release.Status{release.StatusDeployed}, startDuring: true, wantStop: true, wantScaled: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupChartMigrationTest(t)
			worker := appDeployment(1, 1)
			worker.Name = stoppedTestApp + "-worker"
			worker.Labels["app.kubernetes.io/name"] = "worker"
			client := fake.NewSimpleClientset(appDeployment(1, 1), worker, appCronJob("a", false))
			scaled := 0
			client.PrependReactor("update", "deployments", func(action clienttesting.Action) (bool, runtime.Object, error) {
				scale := action.(clienttesting.UpdateAction).GetObject().(*autoscalingv1.Scale)
				Expect(scale.Spec.Replicas).To(BeZero())
				scaled++
				if tc.startDuring {
					Expect(clearAppStopped(stoppedTestApp)).To(Succeed())
				}
				return true, scale, nil
			})

			if tc.stoppedBefore {
				Expect(markAppStopped(stoppedTestApp)).To(Succeed())
			}
			before := lastStop(stoppedTestApp)
			if tc.stopDuring {
				Expect(markAppStopped(stoppedTestApp)).To(Succeed())
			}
			stop := lastStop(stoppedTestApp)

			releases := tc.releases
			releaseState := func(namespace string, releaseName string) (ReleaseState, error) {
				Expect([]string{namespace, releaseName}).To(Equal([]string{stoppedTestNamespace, stoppedTestApp}))
				status := releases[0]
				if len(releases) > 1 {
					releases = releases[1:]
				}
				return ReleaseState{Latest: Release{Name: releaseName, Status: status}}, nil
			}
			output := captureStderr(t, func() {
				Expect(stopAfterDeploy(KubernetesClient{Client: client}, stoppedTestNamespace, stoppedTestApp, before, releaseState)).To(Equal(tc.wantStop))
			})

			Expect(strings.Contains(output, "was stopped during the deploy")).To(Equal(tc.wantStop))
			Expect(scaled).To(Equal(tc.wantScaled))
			Expect(cronJobSuspended(client, "a")).To(Equal(tc.wantSuspended))
			if !tc.startDuring {
				Expect(lastStop(stoppedTestApp)).To(Equal(stop))
			}
			if !tc.wantStop {
				Expect(client.Actions()).To(HaveLen(1))
			}
		})
	}
}

func TestStopAgainAfterADeployReportsFailures(t *testing.T) {
	setupChartMigrationTest(t)
	Expect(markAppStopped(stoppedTestApp)).To(Succeed())
	client := fake.NewSimpleClientset(appDeployment(1, 1))
	output := captureStderr(t, func() {
		Expect(stopAfterDeploy(KubernetesClient{Client: client}, stoppedTestNamespace, stoppedTestApp, "", func(string, string) (ReleaseState, error) {
			return ReleaseState{}, errors.New("connection refused")
		})).To(BeTrue())
	})
	Expect(output).To(ContainSubstring("Unable to stop node-js-app again after the deploy, stop the app with 'dokku ps:stop node-js-app': Error reading the release state: connection refused"))
}

func TestStopAppIsRecorded(t *testing.T) {
	for name, objects := range map[string][]runtime.Object{
		"web and cron": {appDeployment(1, 1), appCronJob("a", false)},
		"only cron":    {appCronJob("a", false)},
	} {
		t.Run(name, func(t *testing.T) {
			setupChartMigrationTest(t)
			client := fake.NewSimpleClientset(objects...)
			client.PrependReactor("update", "deployments/scale", func(clienttesting.Action) (bool, runtime.Object, error) {
				return true, nil, nil
			})

			Expect(appStopped(stoppedTestApp)).To(BeFalse())
			Expect(stopApp(context.Background(), KubernetesClient{Client: client}, stoppedTestNamespace, stoppedTestApp)).To(Succeed())
			Expect(appStopped(stoppedTestApp)).To(BeTrue())
			Expect(cronJobSuspended(client, "a")).To(BeTrue())
		})
	}
}

func TestCronWriteKeepsAStoppedAppSuspended(t *testing.T) {
	setupChartMigrationTest(t)
	client := fake.NewSimpleClientset(appCronJob("a", true), appCronJob("b", false), appCronJob("c", false), appCronJob("d", true))
	clientset := KubernetesClient{Client: client}
	tasks := []cron.CronTask{{ID: "a"}, {ID: "b"}, {ID: "c", Maintenance: true}}
	write := func() {
		Expect(writeCronTasks(context.Background(), clientset, stoppedTestNamespace, stoppedTestApp, tasks)).To(Succeed())
	}

	Expect(markAppStopped(stoppedTestApp)).To(Succeed())
	output := captureStderr(t, write)
	Expect(strings.Count(output, "node-js-app is stopped, so its cron tasks stay suspended until it is started with 'dokku ps:start node-js-app'")).To(Equal(1))
	for _, cronID := range []string{"a", "b", "c"} {
		Expect(cronJobSuspended(client, cronID)).To(BeTrue(), cronID)
	}

	Expect(clearAppStopped(stoppedTestApp)).To(Succeed())
	output = captureStderr(t, write)
	Expect(output).NotTo(ContainSubstring("is stopped"))
	Expect(cronJobSuspended(client, "a")).To(BeFalse())
	Expect(cronJobSuspended(client, "b")).To(BeFalse())
	Expect(cronJobSuspended(client, "c")).To(BeTrue())
}

func TestCronWriteResumesAnIdleApp(t *testing.T) {
	setupChartMigrationTest(t)
	Expect(common.PropertyWrite("ps", stoppedTestApp, "restore", "false")).To(Succeed())
	client := fake.NewSimpleClientset(appCronJob("a", true))

	Expect(writeCronTasks(context.Background(), KubernetesClient{Client: client}, stoppedTestNamespace, stoppedTestApp, []cron.CronTask{{ID: "a"}})).To(Succeed())
	Expect(cronJobSuspended(client, "a")).To(BeFalse())
}

func TestFailedDeployKeepsAStoppedAppSuspended(t *testing.T) {
	deployErr := errors.New("deploy failed")

	t.Run("stopped", func(t *testing.T) {
		setupChartMigrationTest(t)
		Expect(markAppStopped(stoppedTestApp)).To(Succeed())
		client := fake.NewSimpleClientset(appCronJob("a", false))
		Expect(suspendAfterFailedDeploy(KubernetesClient{Client: client}, stoppedTestNamespace, stoppedTestApp, deployErr)).To(Equal(deployErr))
		Expect(cronJobSuspended(client, "a")).To(BeTrue())
		Expect(appStopped(stoppedTestApp)).To(BeTrue())
	})

	t.Run("not stopped", func(t *testing.T) {
		setupChartMigrationTest(t)
		client := fake.NewSimpleClientset(appCronJob("a", false))
		Expect(suspendAfterFailedDeploy(KubernetesClient{Client: client}, stoppedTestNamespace, stoppedTestApp, deployErr)).To(Equal(deployErr))
		Expect(cronJobSuspended(client, "a")).To(BeFalse())
	})

	t.Run("failed update", func(t *testing.T) {
		setupChartMigrationTest(t)
		Expect(markAppStopped(stoppedTestApp)).To(Succeed())
		client := fake.NewSimpleClientset(appCronJob("a", false))
		client.PrependReactor("patch", "cronjobs", func(clienttesting.Action) (bool, runtime.Object, error) {
			return true, nil, errors.New("update refused")
		})
		output := captureStderr(t, func() {
			Expect(suspendAfterFailedDeploy(KubernetesClient{Client: client}, stoppedTestNamespace, stoppedTestApp, deployErr)).To(Equal(deployErr))
		})
		Expect(output).To(ContainSubstring("update refused"))
	})
}

func TestAppStatus(t *testing.T) {
	RegisterTestingT(t)

	for _, testCase := range []struct {
		replicas, available int32
		stopped             bool
		running             string
	}{
		{replicas: 1, available: 1, stopped: true, running: "mixed"},
		{replicas: 1, available: 1, stopped: false, running: "true"},
		{replicas: 2, available: 1, stopped: false, running: "mixed"},
		{replicas: 1, available: 0, stopped: false, running: "false"},
		{replicas: 0, available: 0, stopped: true, running: "false"},
	} {
		count, running := appStatus([]appsv1.Deployment{*appDeployment(testCase.replicas, testCase.available)}, testCase.stopped)
		Expect(count).To(Equal(int(testCase.replicas)))
		Expect(running).To(Equal(testCase.running), "%+v", testCase)
	}
}
