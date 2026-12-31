package scheduler_k3s

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"text/template"
	"time"

	appjson "github.com/dokku/dokku/plugins/app-json"
	"github.com/dokku/dokku/plugins/common"
	dockeroptions "github.com/dokku/dokku/plugins/docker-options"
	"github.com/dokku/dokku/plugins/logs"
	nginxvhosts "github.com/dokku/dokku/plugins/nginx-vhosts"
	"github.com/gosimple/slug"
	"github.com/kballard/go-shellquote"
	kedav1alpha1 "github.com/kedacore/keda/v2/apis/keda/v1alpha1"
	"golang.org/x/sync/errgroup"
	"gopkg.in/yaml.v3"
	helmchart "helm.sh/helm/v3/pkg/chart"
	"helm.sh/helm/v3/pkg/chartutil"
	corev1 "k8s.io/api/core/v1"
	v1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/apimachinery/pkg/util/wait"
	utilexec "k8s.io/client-go/util/exec"
	"k8s.io/kubernetes/pkg/client/conditions"
	"k8s.io/utils/ptr"
	"mvdan.cc/sh/v3/shell"
)

// EnterPodInput contains all the information needed to enter a pod
type EnterPodInput struct {
	// AllowCompletion is whether to allow the command to complete
	AllowCompletion bool

	// Clientset is the kubernetes clientset
	Clientset KubernetesClient

	// Command is the command to run
	Command []string

	// Entrypoint is the entrypoint to run
	Entrypoint string

	// SelectedContainerName is the container name to enter
	SelectedContainerName string

	// SelectedPod is the pod to enter
	SelectedPod v1.Pod

	// WaitTimeout is the timeout to wait for the pod to be ready
	WaitTimeout float64
}

// Node contains information about a node
type Node struct {
	// Name is the name of the node
	Name string

	// Roles is the roles of the node
	Roles []string

	// Ready is whether the node is ready
	Ready bool

	// RemoteHost is the remote host
	RemoteHost string

	// Version is the version of the node
	Version string

	// Labels are the labels on the node
	Labels map[string]string `json:"-"`

	// Annotations are the annotations on the node
	Annotations map[string]string `json:"-"`
}

// String returns a string representation of the node
func (n Node) String() string {
	return fmt.Sprintf("%s|%s|%s|%s", n.Name, strconv.FormatBool(n.Ready), strings.Join(n.Roles, ","), n.Version)
}

// StartCommandInput contains all the information needed to get the start command
type StartCommandInput struct {
	// AppName is the name of the app
	AppName string
	// ProcessType is the process type
	ProcessType string
	// ImageSourceType is the image source type
	ImageSourceType string
	// Port is the port
	Port int32
	// Env is the environment variables
	Env map[string]string
}

// StartCommandOutput contains the start command
type StartCommandOutput struct {
	// Command is the start command
	Command []string
}

// WaitForNodeToExistInput contains the inputs to waitForNodeToExist
type WaitForNodeToExistInput struct {
	Clientset     KubernetesClient
	Namespace     string
	RetryCount    int
	RetryInterval time.Duration
	NodeName      string
}

type WaitForPodBySelectorRunningInput struct {
	// AllowCompletion is whether to allow the command to complete
	AllowCompletion bool

	// Clientset is the kubernetes clientset
	Clientset KubernetesClient

	// Namespace is the namespace to search in
	Namespace string

	// LabelSelector is the label selector to search for
	LabelSelector string

	// PodName is the pod name to search for
	PodName string

	// Timeout is the timeout in seconds to wait for the pod to be ready
	Timeout float64

	// Waiter is the waiter function
	Waiter func(ctx context.Context, clientset KubernetesClient, podName, namespace string) wait.ConditionWithContextFunc
}

type WaitForPodBySelectorCompletedInput struct {
	// Clientset is the kubernetes clientset
	Clientset KubernetesClient

	// Namespace is the namespace to search in
	Namespace string

	// LabelSelector is the label selector to search for
	LabelSelector string

	// PodName is the pod name to search for
	PodName string

	// Timeout is the timeout in seconds to wait for the pod to reach a terminal phase
	Timeout float64
}

type WaitForPodToExistInput struct {
	Clientset     KubernetesClient
	Namespace     string
	RetryCount    int
	PodName       string
	LabelSelector string
}

// applyKedaClusterTriggerAuthentications applies keda cluster trigger authentications chart to the cluster
func applyKedaClusterTriggerAuthentications(ctx context.Context, triggerType string, metadata map[string]string) error {
	chartDir, err := os.MkdirTemp("", "keda-cluster-trigger-authentications-chart-")
	if err != nil {
		return fmt.Errorf("Error creating keda-cluster-trigger-authentications chart directory: %w", err)
	}
	defer os.RemoveAll(chartDir)

	// create the chart.yaml
	chart := &Chart{
		ApiVersion: "v2",
		AppVersion: "1.0.0",
		Icon:       "https://dokku.com/assets/dokku-logo.svg",
		Name:       fmt.Sprintf("keda-cluster-trigger-authentications-%s", triggerType),
		Version:    "0.0.1",
	}

	err = writeYaml(WriteYamlInput{
		Object: chart,
		Path:   filepath.Join(chartDir, "Chart.yaml"),
	})
	if err != nil {
		return fmt.Errorf("Error writing keda-cluster-trigger-authentications chart: %w", err)
	}

	if err := validateTriggerAuthType(triggerType); err != nil {
		return err
	}
	for key := range metadata {
		if err := validateTriggerAuthMetadataKey(key); err != nil {
			return err
		}
	}

	// create the values.yaml
	values := ClusterKedaValues{
		Secrets: map[string]string{},
		Type:    triggerType,
	}

	for key, value := range metadata {
		values.Secrets[key] = base64.StdEncoding.EncodeToString([]byte(value))
	}

	if err := os.MkdirAll(filepath.Join(chartDir, "templates"), os.FileMode(0755)); err != nil {
		return fmt.Errorf("Error creating keda-cluster-trigger-authentications chart templates directory: %w", err)
	}

	err = writeYaml(WriteYamlInput{
		Object: values,
		Path:   filepath.Join(chartDir, "values.yaml"),
	})
	if err != nil {
		return fmt.Errorf("Error writing chart: %w", err)
	}

	templateFiles := []string{"keda-cluster-trigger-authentication", "keda-cluster-secret"}
	for _, template := range templateFiles {
		b, err := templates.ReadFile(fmt.Sprintf("templates/chart/%s.yaml", template))
		if err != nil {
			return fmt.Errorf("Error reading %s template: %w", template, err)
		}

		filename := filepath.Join(chartDir, "templates", fmt.Sprintf("%s.yaml", template))
		err = os.WriteFile(filename, b, os.FileMode(0644))
		if err != nil {
			return fmt.Errorf("Error writing %s template: %w", template, err)
		}

		if os.Getenv("DOKKU_TRACE") == "1" {
			common.CatFile(filename)
		}
	}

	b, err := templates.ReadFile("templates/chart/_helpers.tpl")
	if err != nil {
		return fmt.Errorf("Error reading _helpers template: %w", err)
	}

	helpersFile := filepath.Join(chartDir, "templates", "_helpers.tpl")
	err = os.WriteFile(helpersFile, b, os.FileMode(0644))
	if err != nil {
		return fmt.Errorf("Error writing _helpers template: %w", err)
	}

	if os.Getenv("DOKKU_TRACE") == "1" {
		common.CatFile(helpersFile)
	}

	// install the chart
	helmAgent, err := NewHelmAgent("keda", DeployLogPrinter)
	if err != nil {
		return fmt.Errorf("Error creating helm agent: %w", err)
	}

	chartPath, err := filepath.Abs(chartDir)
	if err != nil {
		return fmt.Errorf("Error getting chart path: %w", err)
	}

	timeoutDuration, err := time.ParseDuration("300s")
	if err != nil {
		return fmt.Errorf("Error parsing deploy timeout duration: %w", err)
	}

	err = helmAgent.InstallOrUpgradeChart(ctx, ChartInput{
		ChartPath:         chartPath,
		Namespace:         "keda",
		ReleaseName:       fmt.Sprintf("keda-cluster-trigger-authentications-%s", triggerType),
		RollbackOnFailure: true,
		Timeout:           timeoutDuration,
		Wait:              true,
	})
	if err != nil {
		return fmt.Errorf("Error installing keda-cluster-trigger-authentications-%s chart: %w", triggerType, err)
	}

	common.LogInfo1Quiet(fmt.Sprintf("Applied keda-cluster-trigger-authentications-%s chart", triggerType))

	return nil
}

func applyClusterIssuers(ctx context.Context) error {
	chartDir, err := os.MkdirTemp("", "cluster-issuer-chart-")
	if err != nil {
		return fmt.Errorf("Error creating cluster-issuer chart directory: %w", err)
	}
	defer os.RemoveAll(chartDir)

	// create the chart.yaml
	chart := &Chart{
		ApiVersion: "v2",
		AppVersion: "1.0.0",
		Icon:       "https://dokku.com/assets/dokku-logo.svg",
		Name:       "cluster-issuers",
		Version:    "0.0.1",
	}

	err = writeYaml(WriteYamlInput{
		Object: chart,
		Path:   filepath.Join(chartDir, "Chart.yaml"),
	})
	if err != nil {
		return fmt.Errorf("Error writing cluster-issuer chart: %w", err)
	}

	// create the values.yaml
	letsencryptEmailStag := getGlobalLetsencryptEmailStag()
	letsencryptEmailProd := getGlobalLetsencryptEmailProd()
	for _, email := range []string{letsencryptEmailStag, letsencryptEmailProd} {
		if err := validateLetsencryptEmail(email); err != nil {
			return err
		}
	}
	if err := validateIngressClass(getComputedIngressClass()); err != nil {
		return err
	}

	clusterIssuerValues := ClusterIssuerValues{
		ClusterIssuers: map[string]ClusterIssuer{
			"letsencrypt-stag": {
				Email:        letsencryptEmailStag,
				Enabled:      letsencryptEmailStag != "",
				Gateway:      isGatewayClass(getComputedIngressClass()),
				IngressClass: getComputedIngressClass(),
				Name:         "letsencrypt-stag",
				Server:       LetsencryptServerStag,
			},
			"letsencrypt-prod": {
				Email:        letsencryptEmailProd,
				Enabled:      letsencryptEmailProd != "",
				Gateway:      isGatewayClass(getComputedIngressClass()),
				IngressClass: getComputedIngressClass(),
				Name:         "letsencrypt-prod",
				Server:       LetsencryptServerProd,
			},
		},
	}

	if err := os.MkdirAll(filepath.Join(chartDir, "templates"), os.FileMode(0755)); err != nil {
		return fmt.Errorf("Error creating cluster-issuer chart templates directory: %w", err)
	}

	err = writeYaml(WriteYamlInput{
		Object: clusterIssuerValues,
		Path:   filepath.Join(chartDir, "values.yaml"),
	})
	if err != nil {
		return fmt.Errorf("Error writing chart: %w", err)
	}

	// create the templates/cluster-issuer.yaml
	b, err := templates.ReadFile("templates/chart/cluster-issuer.yaml")
	if err != nil {
		return fmt.Errorf("Error reading cluster-issuer template: %w", err)
	}

	filename := filepath.Join(chartDir, "templates", "cluster-issuer.yaml")
	err = os.WriteFile(filename, b, os.FileMode(0644))
	if err != nil {
		return fmt.Errorf("Error writing cluster-issuer template: %w", err)
	}

	if os.Getenv("DOKKU_TRACE") == "1" {
		common.CatFile(filename)
	}

	// install the chart
	helmAgent, err := NewHelmAgent(ClusterIssuersNamespace, DevNullPrinter)
	if err != nil {
		return fmt.Errorf("Error creating helm agent: %w", err)
	}

	chartPath, err := filepath.Abs(chartDir)
	if err != nil {
		return fmt.Errorf("Error getting chart path: %w", err)
	}

	timeoutDuration, err := time.ParseDuration("300s")
	if err != nil {
		return fmt.Errorf("Error parsing deploy timeout duration: %w", err)
	}

	err = helmAgent.InstallOrUpgradeChart(ctx, ChartInput{
		ChartPath:         chartPath,
		Namespace:         ClusterIssuersNamespace,
		ReleaseName:       ClusterIssuersReleaseName,
		RollbackOnFailure: true,
		Timeout:           timeoutDuration,
		Wait:              true,
	})
	if err != nil {
		return fmt.Errorf("Error installing cluster-issuer chart: %w", err)
	}

	return nil
}

func createKubernetesNamespace(ctx context.Context, namespaceName string) error {
	clientset, err := NewKubernetesClient()
	if err != nil {
		return err
	}

	namespace := corev1.Namespace{
		ObjectMeta: metav1.ObjectMeta{
			Name: namespaceName,
			Annotations: map[string]string{
				"dokku.com/managed": "true",
			},
			Labels: map[string]string{
				"dokku.com/managed": "true",
			},
		},
	}
	_, err = clientset.CreateNamespace(ctx, CreateNamespaceInput{
		Name: namespace,
	})
	if err != nil {
		return err
	}

	return nil
}

// attachExitError surfaces the exit code of the remote command from a
// kubernetes exec stream as an ExitCodeError, so that attached sessions
// (dokku run in interactive mode, dokku enter) exit with the command's own
// status rather than a generic failure, matching docker-local scheduler
// behavior. Other errors pass through unchanged.
func attachExitError(err error) error {
	if err == nil {
		return nil
	}

	var coded utilexec.CodeExitError
	if errors.As(err, &coded) && coded.Code > 0 {
		return &ExitCodeError{Code: coded.Code, Message: coded.Error()}
	}

	return err
}

func enterPod(ctx context.Context, input EnterPodInput) error {
	labelSelector := []string{}
	for k, v := range input.SelectedPod.Labels {
		labelSelector = append(labelSelector, fmt.Sprintf("%s=%s", k, v))
	}

	if input.WaitTimeout == 0 {
		input.WaitTimeout = 10
	}

	err := waitForPodBySelectorRunning(ctx, WaitForPodBySelectorRunningInput{
		AllowCompletion: input.AllowCompletion,
		Clientset:       input.Clientset,
		Namespace:       input.SelectedPod.Namespace,
		LabelSelector:   strings.Join(labelSelector, ","),
		PodName:         input.SelectedPod.Name,
		Timeout:         input.WaitTimeout,
		Waiter:          isPodReady,
	})
	if err != nil {
		return fmt.Errorf("Error waiting for pod to be ready: %w", err)
	}

	defaultContainerName, hasDefaultContainer := input.SelectedPod.Annotations["kubectl.kubernetes.io/default-container"]
	if input.SelectedContainerName == "" && hasDefaultContainer {
		input.SelectedContainerName = defaultContainerName
	}
	if input.SelectedContainerName == "" {
		return fmt.Errorf("No container specified and no default container found")
	}

	return attachExitError(input.Clientset.ExecCommand(ctx, ExecCommandInput{
		Command:       input.Command,
		ContainerName: input.SelectedContainerName,
		Entrypoint:    input.Entrypoint,
		Name:          input.SelectedPod.Name,
		Namespace:     input.SelectedPod.Namespace,
	}))
}

// procfileCommandFetcher returns the command for a process type in an app's
// Procfile. It is a variable so that tests can run without plugn.
var procfileCommandFetcher = fetchProcfileCommand

// fetchProcfileCommand fetches the command for a process type via the
// procfile-get-command trigger. A process type that is missing from the
// Procfile returns an empty command and no error.
func fetchProcfileCommand(appName string, processType string, port string) (string, error) {
	results, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "procfile-get-command",
		Args:    []string{appName, processType, port},
	})
	if err != nil {
		return "", fmt.Errorf("Unable to look up the %s command in the Procfile: %w", processType, err)
	}

	return results.StdoutContents(), nil
}

// resolveRunCommand returns the command for a run invocation. No arguments
// runs the app shell, and a single argument that names a Procfile process
// type runs that process type's command.
func resolveRunCommand(appName string, args []string, shell string) ([]string, error) {
	if len(args) == 0 {
		return []string{shell}, nil
	}

	if len(args) != 1 {
		return args, nil
	}

	procfileCommand, err := procfileCommandFetcher(appName, args[0], "5000")
	if err != nil {
		return nil, err
	}

	if procfileCommand == "" {
		return args, nil
	}

	common.LogInfo1Quiet(fmt.Sprintf("Found '%s' in Procfile, running that command", args[0]))
	words, err := shellquote.Split(procfileCommand)
	if err != nil {
		return nil, fmt.Errorf("Error parsing Procfile command: %w", err)
	}

	return words, nil
}

func extractStartCommand(input StartCommandInput) (string, error) {
	command := ""
	if input.ImageSourceType == "herokuish" {
		return "/start " + input.ProcessType, nil
	}

	if startCmd := common.PropertyGet("ps", input.AppName, "start-cmd"); startCmd != "" {
		command = startCmd
	}

	if input.ImageSourceType == "dockerfile" {
		if dockerfileStartCmd := common.PropertyGet("ps", input.AppName, "dockerfile-start-cmd"); dockerfileStartCmd != "" {
			command = dockerfileStartCmd
		}
	}

	if command == "" {
		procfileCommand, err := procfileCommandFetcher(input.AppName, input.ProcessType, fmt.Sprint(input.Port))
		if err != nil {
			return "", err
		}
		command = procfileCommand
	}

	return command, nil
}

// getAnnotations retrieves annotations for a given app, merged from the given
// scopes with the last one winning
func getAnnotations(appName string, scopes []string) (ProcessAnnotations, error) {
	annotations := ProcessAnnotations{}
	certificateAnnotations, err := mergedAnnotation(appName, scopes, "certificate")
	if err != nil {
		return annotations, err
	}
	annotations.CertificateAnnotations = certificateAnnotations

	cronJobAnnotations, err := mergedAnnotation(appName, scopes, "cronjob")
	if err != nil {
		return annotations, err
	}
	annotations.CronJobAnnotations = cronJobAnnotations

	deploymentAnnotations, err := mergedAnnotation(appName, scopes, "deployment")
	if err != nil {
		return annotations, err
	}
	annotations.DeploymentAnnotations = deploymentAnnotations

	ingressAnnotations, err := getIngressAnnotations(appName, scopes)
	if err != nil {
		return annotations, err
	}
	annotations.IngressAnnotations = ingressAnnotations

	jobAnnotations, err := mergedAnnotation(appName, scopes, "job")
	if err != nil {
		return annotations, err
	}
	annotations.JobAnnotations = jobAnnotations

	kedaScalingObjectAnnotations, err := mergedAnnotation(appName, scopes, "keda_scaled_object")
	if err != nil {
		return annotations, err
	}
	annotations.KedaScalingObjectAnnotations = kedaScalingObjectAnnotations

	kedaSecretAnnotations, err := mergedAnnotation(appName, scopes, "keda_secret")
	if err != nil {
		return annotations, err
	}
	annotations.KedaSecretAnnotations = kedaSecretAnnotations

	kedaTriggerAuthenticationAnnotations, err := mergedAnnotation(appName, scopes, "keda_trigger_authentication")
	if err != nil {
		return annotations, err
	}
	annotations.KedaTriggerAuthenticationAnnotations = kedaTriggerAuthenticationAnnotations

	podAnnotations, err := mergedAnnotation(appName, scopes, "pod")
	if err != nil {
		return annotations, err
	}
	annotations.PodAnnotations = podAnnotations

	secretAnnotations, err := mergedAnnotation(appName, scopes, "secret")
	if err != nil {
		return annotations, err
	}
	annotations.SecretAnnotations = secretAnnotations

	serviceAnnotations, err := mergedAnnotation(appName, scopes, "service")
	if err != nil {
		return annotations, err
	}
	annotations.ServiceAnnotations = serviceAnnotations

	serviceAccountAnnotations, err := mergedAnnotation(appName, scopes, "serviceaccount")
	if err != nil {
		return annotations, err
	}
	annotations.ServiceAccountAnnotations = serviceAccountAnnotations

	traefikIngressRouteAnnotations, err := mergedAnnotation(appName, scopes, "traefik_ingressroute")
	if err != nil {
		return annotations, err
	}
	annotations.TraefikIngressRouteAnnotations = traefikIngressRouteAnnotations

	httpRouteAnnotations, err := mergedAnnotation(appName, scopes, "httproute")
	if err != nil {
		return annotations, err
	}
	annotations.HTTPRouteAnnotations = httpRouteAnnotations

	listenerSetAnnotations, err := mergedAnnotation(appName, scopes, "listenerset")
	if err != nil {
		return annotations, err
	}
	annotations.ListenerSetAnnotations = listenerSetAnnotations

	traefikMiddlewareAnnotations, err := mergedAnnotation(appName, scopes, "traefik_middleware")
	if err != nil {
		return annotations, err
	}
	annotations.TraefikMiddlewareAnnotations = traefikMiddlewareAnnotations

	return annotations, nil
}

// GetAutoscalingInput contains all the information needed to get autoscaling config
type GetAutoscalingInput struct {
	// AppName is the name of the app
	AppName string

	// ProcessType is the process type
	ProcessType string

	// Replicas is the number of replicas
	Replicas int

	// KedaValues is the keda values
	KedaValues GlobalKedaValues
}

// getAutoscaling retrieves autoscaling config for a given app and process type
func getAutoscaling(input GetAutoscalingInput) (ProcessAutoscaling, error) {
	config, ok, err := appjson.GetAutoscalingConfig(input.AppName, input.ProcessType, input.Replicas)
	if err != nil {
		common.LogWarn(fmt.Sprintf("Error getting autoscaling config for %s: %v", input.AppName, err))
		return ProcessAutoscaling{}, err
	}

	if !ok {
		return ProcessAutoscaling{}, nil
	}

	replacements := map[string]string{
		"APP_NAME":        input.AppName,
		"PROCESS_TYPE":    input.ProcessType,
		"DEPLOYMENT_NAME": fmt.Sprintf("%s-%s", input.AppName, input.ProcessType),
	}

	validHttpScaleMethods := map[string]bool{
		"request_rate": true,
		"concurrency":  true,
	}

	hasHttpTrigger := false
	httpTrigger := ProcessAutoscalingTrigger{}
	triggers := []ProcessAutoscalingTrigger{}
	for idx, trigger := range config.Triggers {
		if trigger.Type == "" {
			return ProcessAutoscaling{}, fmt.Errorf("Autoscaling trigger type is required for trigger: index %d", idx)
		}
		metadata := map[string]string{}
		for key, value := range trigger.Metadata {
			tmpl, err := template.New("").Delims("[[", "]]").Parse(value)
			if err != nil {
				return ProcessAutoscaling{}, fmt.Errorf("Error parsing autoscaling trigger metadata: %w", err)
			}

			var output bytes.Buffer
			if err := tmpl.Execute(&output, replacements); err != nil {
				return ProcessAutoscaling{}, fmt.Errorf("Error executing autoscaling trigger metadata template: %w", err)
			}
			metadata[key] = output.String()
		}

		if trigger.Name == "" {
			trigger.Name = fmt.Sprintf("trigger-%s-%d", trigger.Type, idx+1)
		}

		autoscalingTrigger := ProcessAutoscalingTrigger{
			Name:     trigger.Name,
			Type:     trigger.Type,
			Metadata: metadata,
		}

		if auth, ok := input.KedaValues.Authentications[trigger.Type]; ok {
			autoscalingTrigger.AuthenticationRef = &ProcessAutoscalingTriggerAuthenticationRef{
				Name: auth.Name,
				Kind: string(auth.Kind),
			}
		} else if auth, ok := input.KedaValues.GlobalAuthentications[trigger.Type]; ok {
			autoscalingTrigger.AuthenticationRef = &ProcessAutoscalingTriggerAuthenticationRef{
				Name: auth.Name,
				Kind: string(auth.Kind),
			}
		}

		if autoscalingTrigger.Type == "http" {
			if hasHttpTrigger {
				return ProcessAutoscaling{}, errors.New("Only one http trigger is allowed")
			}

			hasHttpTrigger = true
			httpTrigger = autoscalingTrigger

			if _, ok := metadata["scale_by"]; !ok {
				httpTrigger.Metadata["scale_by"] = "request_rate"
			}

			if !validHttpScaleMethods[metadata["scale_by"]] {
				return ProcessAutoscaling{}, fmt.Errorf("Invalid http scale method: %s", metadata["scale_by"])
			}

			if _, ok := metadata["scaledown_period_seconds"]; !ok {
				httpTrigger.Metadata["scaledown_period_seconds"] = "300"
			}

			if _, ok := metadata["request_rate_granularity_seconds"]; !ok {
				httpTrigger.Metadata["request_rate_granularity_seconds"] = "1"
			}

			if _, ok := metadata["request_rate_target_value"]; !ok {
				httpTrigger.Metadata["request_rate_target_value"] = "100"
			}

			if _, ok := metadata["request_rate_window_seconds"]; !ok {
				httpTrigger.Metadata["request_rate_window_seconds"] = "60"
			}

			if _, ok := metadata["concurrency_target_value"]; !ok {
				httpTrigger.Metadata["concurrency_target_value"] = "100"
			}

			if err := validateHttpTriggerMetadata(httpTrigger.Metadata); err != nil {
				return ProcessAutoscaling{}, err
			}

			triggers = append(triggers, ProcessAutoscalingTrigger{
				Name: trigger.Name,
				Type: "external-push",
				Metadata: map[string]string{
					"httpScaledObject": fmt.Sprintf("%s-%s", input.AppName, input.ProcessType),
					"scalerAddress":    "keda-add-ons-http-external-scaler.keda:9090",
				},
			})
			continue
		}

		triggers = append(triggers, normalizeKedaTrigger(autoscalingTrigger))
	}

	minReplicas := ptr.Deref(config.MinQuantity, 0)
	autoscaling := ProcessAutoscaling{
		CooldownPeriodSeconds:  ptr.Deref(config.CooldownPeriodSeconds, 300),
		Enabled:                len(triggers) > 0 || hasHttpTrigger,
		HPAName:                kedaHPAName(input.AppName, input.ProcessType),
		MaxReplicas:            clampMaxReplicas(minReplicas, ptr.Deref(config.MaxQuantity, 0)),
		MinReplicas:            minReplicas,
		PollingIntervalSeconds: ptr.Deref(config.PollingIntervalSeconds, 30),
		HttpTrigger:            httpTrigger,
		Triggers:               triggers,
		Type:                   "keda",
	}

	return autoscaling, nil
}

// kedaResourceMetricTriggers are the keda trigger types that take a metricType
var kedaResourceMetricTriggers = map[string]bool{
	"cpu":    true,
	"memory": true,
}

// normalizeKedaTrigger moves the metric type of cpu and memory triggers from
// metadata.type to metricType. keda 2.18 and later no longer read
// metadata.type, and every supported keda version accepts metricType.
func normalizeKedaTrigger(trigger ProcessAutoscalingTrigger) ProcessAutoscalingTrigger {
	if !kedaResourceMetricTriggers[trigger.Type] {
		return trigger
	}

	metricType, ok := trigger.Metadata["type"]
	if !ok {
		return trigger
	}

	metadata := map[string]string{}
	for key, value := range trigger.Metadata {
		if key != "type" {
			metadata[key] = value
		}
	}
	trigger.Metadata = metadata
	if trigger.MetricType == "" {
		trigger.MetricType = metricType
	}
	return trigger
}

// kedaDefaultMaxReplicas is the maximum replica count keda uses when a
// ScaledObject omits it
const kedaDefaultMaxReplicas = 100

// clampMaxReplicas raises a positive maximum replica count to at least the
// minimum, as keda 2.20 and later reject a ScaledObject whose maximum is below
// its minimum. A maximum of zero is omitted from the ScaledObject so that keda
// uses its default of 100, unless the minimum is above that default, in which
// case the minimum is used.
func clampMaxReplicas(minReplicas int, maxReplicas int) int {
	if maxReplicas <= 0 {
		if minReplicas > kedaDefaultMaxReplicas {
			return minReplicas
		}
		return 0
	}
	if maxReplicas < minReplicas {
		return minReplicas
	}
	return maxReplicas
}

const (
	// kedaHPAPrefix is the prefix keda adds to a ScaledObject's name to name its HorizontalPodAutoscaler
	kedaHPAPrefix = "keda-hpa-"

	// kubernetesNameMaxLength is the longest name a Kubernetes label value or DNS label may have
	kubernetesNameMaxLength = 63
)

// kedaHPAName returns a name for the HorizontalPodAutoscaler keda creates for
// a process, or an empty string when keda's default name fits within the
// Kubernetes name length limit. Long names are truncated and suffixed with a
// hash of the full name so that they stay unique.
func kedaHPAName(appName string, processType string) string {
	name := fmt.Sprintf("%s-%s", appName, processType)
	if len(kedaHPAPrefix)+len(name) <= kubernetesNameMaxLength {
		return ""
	}

	sum := sha256.Sum256([]byte(name))
	suffix := hex.EncodeToString(sum[:])[:8]
	truncated := strings.TrimRight(name[:kubernetesNameMaxLength-len(kedaHPAPrefix)-len(suffix)-1], "-")
	return fmt.Sprintf("%s%s-%s", kedaHPAPrefix, truncated, suffix)
}

// getKedaValues retrieves keda values for a given app and process type
func getKedaValues(ctx context.Context, clientset KubernetesClient, appName string) (GlobalKedaValues, error) {
	properties, err := common.PropertyGetAllByPrefix("scheduler-k3s", appName, TriggerAuthPropertyPrefix)
	if err != nil {
		return GlobalKedaValues{}, fmt.Errorf("Error getting trigger-auth properties: %w", err)
	}

	auths := map[string]KedaAuthentication{}
	for key, value := range properties {
		parts := strings.SplitN(strings.TrimPrefix(key, TriggerAuthPropertyPrefix), ".", 2)
		if len(parts) != 2 {
			return GlobalKedaValues{}, fmt.Errorf("Invalid trigger-auth property format: %s", key)
		}

		authType := parts[0]
		secretKey := parts[1]
		if len(secretKey) == 0 {
			return GlobalKedaValues{}, fmt.Errorf("Invalid trigger-auth property format: %s", key)
		}

		if _, ok := auths[authType]; !ok {
			auths[authType] = KedaAuthentication{
				Name:    fmt.Sprintf("%s-%s", appName, authType),
				Type:    authType,
				Kind:    KedaAuthenticationKind_TriggerAuthentication,
				Secrets: make(map[string]string),
			}
		}

		auths[authType].Secrets[secretKey] = base64.StdEncoding.EncodeToString([]byte(value))
	}

	items, err := clientset.ListClusterTriggerAuthentications(ctx, ListClusterTriggerAuthenticationsInput{})
	if err != nil {
		if !k8serrors.IsNotFound(err) {
			return GlobalKedaValues{}, fmt.Errorf("Error listing cluster trigger authentications: %w", err)
		}

		common.LogWarn(fmt.Sprintf("Error listing cluster trigger authentications: %v", err))
		common.LogWarn("Continuing with no cluster trigger authentications")
		common.LogWarn("This may be due to the keda helm chart not being installed")
		items = []kedav1alpha1.ClusterTriggerAuthentication{}
	}

	globalAuths := map[string]KedaAuthentication{}
	for _, item := range items {
		globalAuths[item.Name] = KedaAuthentication{
			Name: item.Name,
			Kind: KedaAuthenticationKind_ClusterTriggerAuthentication,
			Type: item.Name,
		}
	}

	return GlobalKedaValues{
		Authentications:       auths,
		GlobalAuthentications: globalAuths,
	}, nil
}

// getGlobalAnnotations retrieves global annotations for a given app
func getGlobalAnnotations(appName string) (ProcessAnnotations, error) {
	return getAnnotations(appName, []string{GlobalProcessType})
}

// getAnnotation retrieves an annotation for a given app, process type, and resource type
func getAnnotation(appName string, processType string, resourceType string) (map[string]string, error) {
	return common.PropertyMapGet("scheduler-k3s", appName, fmt.Sprintf("%s.%s", processType, resourceType))
}

// mergedAnnotation retrieves the annotations of a resource type for a given app,
// merged from the given scopes with the last one winning
func mergedAnnotation(appName string, scopes []string, resourceType string) (map[string]string, error) {
	return common.MergeScopes(scopes, func(scope string) (map[string]string, error) {
		return getAnnotation(appName, scope, resourceType)
	})
}

func getDeployTimeout(appName string) string {
	return common.PropertyGet("scheduler-k3s", appName, "deploy-timeout")
}

func getGlobalDeployTimeout() string {
	return common.PropertyGet("scheduler-k3s", "--global", "deploy-timeout")
}

func getComputedDeployTimeout(appName string) string {
	deployTimeout := getDeployTimeout(appName)
	if deployTimeout == "" {
		deployTimeout = getGlobalDeployTimeout()
	}
	if deployTimeout == "" {
		deployTimeout = "300s"
	}

	return deployTimeout
}

// getHelmChart returns the helm chart managed by dokku with the given release name
func getHelmChart(chartName string) (HelmChart, error) {
	knownCharts := []string{}
	for _, chart := range HelmCharts {
		if chart.ReleaseName == chartName {
			return chart, nil
		}
		knownCharts = append(knownCharts, chart.ReleaseName)
	}

	sort.Strings(knownCharts)
	return HelmChart{}, fmt.Errorf("Invalid chart name %q, valid charts: %s", chartName, strings.Join(knownCharts, ", "))
}

func getImagePullSecrets(appName string) string {
	return common.PropertyGet("scheduler-k3s", appName, "image-pull-secrets")
}

func getGlobalImagePullSecrets() string {
	return common.PropertyGet("scheduler-k3s", "--global", "image-pull-secrets")
}

func getComputedImagePullSecrets(appName string) string {
	imagePullSecrets := getImagePullSecrets(appName)
	if imagePullSecrets == "" {
		imagePullSecrets = getGlobalImagePullSecrets()
	}

	return imagePullSecrets
}

// pruneStaleImagePullSecretsFromDeployments rewrites the imagePullSecrets list on existing app
// Deployments to contain only the names in keepNames. This removes references that helm has
// lost track of due to strategic-merge accumulation on PodSpec.ImagePullSecrets, which is the
// root cause of stale-secret pod hard crashes after rollbacks. The patch is a no-op when the
// live list already matches.
func pruneStaleImagePullSecretsFromDeployments(ctx context.Context, clientset KubernetesClient, namespace string, appName string, keepNames []string) error {
	deployments, err := clientset.ListDeployments(ctx, ListDeploymentsInput{
		Namespace:     namespace,
		LabelSelector: fmt.Sprintf("app.kubernetes.io/part-of=%s", appName),
	})
	if err != nil {
		return fmt.Errorf("error listing deployments: %w", err)
	}

	keepSet := map[string]struct{}{}
	for _, name := range keepNames {
		if name != "" {
			keepSet[name] = struct{}{}
		}
	}

	for _, deployment := range deployments {
		live := deployment.Spec.Template.Spec.ImagePullSecrets
		if needsImagePullSecretsPrune(live, keepSet) {
			common.LogVerboseQuiet(fmt.Sprintf("Pruning stale imagePullSecrets entries from deployment %s", deployment.Name))
			err := clientset.SetDeploymentImagePullSecrets(ctx, SetDeploymentImagePullSecretsInput{
				Name:             deployment.Name,
				Namespace:        namespace,
				ImagePullSecrets: keepNames,
			})
			if err != nil {
				return fmt.Errorf("error pruning deployment %s: %w", deployment.Name, err)
			}
		}
	}

	return nil
}

// needsImagePullSecretsPrune reports whether the live imagePullSecrets list differs from the
// desired keep-set (either contains entries not in the keep-set or is missing entries in it).
func needsImagePullSecretsPrune(live []corev1.LocalObjectReference, keepSet map[string]struct{}) bool {
	if len(live) != len(keepSet) {
		return true
	}

	seen := map[string]struct{}{}
	for _, ref := range live {
		if _, ok := keepSet[ref.Name]; !ok {
			return true
		}
		seen[ref.Name] = struct{}{}
	}

	return len(seen) != len(keepSet)
}

func getGlobalIngressClass() string {
	return common.PropertyGet("scheduler-k3s", "--global", "ingress-class")
}

func getComputedIngressClass() string {
	ingressClass := getGlobalIngressClass()
	if ingressClass == "" {
		ingressClass = DefaultIngressClass
	}

	return ingressClass
}

// ingressNginxProperty maps an nginx property onto the ingress-nginx annotation or
// snippet line it is rendered as
type ingressNginxProperty struct {
	annotation      string
	getter          func(appName string) string
	modifier        func(value string) string
	locationSnippet func(value string) string
	serverSnippet   func(value string) string
}

// ingressNginxProperties returns the nginx properties that are rendered into ingress annotations
func ingressNginxProperties() map[string]ingressNginxProperty {
	numericOnlyRegex := regexp.MustCompile("[^0-9]")

	return map[string]ingressNginxProperty{
		"access-log-path": {
			getter: nginxvhosts.ComputedAccessLogPath,
			serverSnippet: func(value string) string {
				if value == "" {
					return ""
				}
				return fmt.Sprintf("access_log %s;", value)
			},
		},
		"bind-address-ipv4": {
			getter: nginxvhosts.ComputedBindAddressIPv4,
		},
		"bind-address-ipv6": {
			getter: nginxvhosts.ComputedBindAddressIPv6,
		},
		"client-body-timeout": {
			getter: nginxvhosts.ComputedClientBodyTimeout,
			serverSnippet: func(value string) string {
				if value == "" {
					return ""
				}
				return fmt.Sprintf("client_body_timeout %s;", value)
			},
		},
		"client-header-timeout": {
			getter: nginxvhosts.ComputedClientHeaderTimeout,
			serverSnippet: func(value string) string {
				if value == "" {
					return ""
				}
				return fmt.Sprintf("client_header_timeout %s;", value)
			},
		},
		"client-max-body-size": {
			annotation: "nginx.ingress.kubernetes.io/proxy-body-size",
			getter:     nginxvhosts.ComputedClientMaxBodySize,
		},
		"disable-custom-config": {
			getter: nginxvhosts.ComputedDisableCustomConfig,
		},
		"error-log-path": {
			getter: nginxvhosts.ComputedErrorLogPath,
			serverSnippet: func(value string) string {
				if value == "" {
					return ""
				}
				return fmt.Sprintf("error_log %s;", value)
			},
		},
		// todo: handle hsts properly
		"hsts-include-subdomains": {
			getter: nginxvhosts.ComputedHSTSIncludeSubdomains,
		},
		"hsts-max-age": {
			getter: nginxvhosts.ComputedHSTSMaxAge,
		},
		"hsts-preload": {
			getter: nginxvhosts.ComputedHSTSPreload,
		},
		"hsts": {
			getter: nginxvhosts.ComputedHSTS,
		},
		"keepalive-timeout": {
			getter: nginxvhosts.ComputedKeepaliveTimeout,
			serverSnippet: func(value string) string {
				if value == "" {
					return ""
				}
				return fmt.Sprintf("keepalive_timeout %s;", value)
			},
		},
		"lingering-timeout": {
			getter: nginxvhosts.ComputedLingeringTimeout,
			serverSnippet: func(value string) string {
				if value == "" {
					return ""
				}
				return fmt.Sprintf("lingering_timeout %s;", value)
			},
		},
		"nginx-conf-sigil-path": {
			getter: nginxvhosts.ComputedNginxConfSigilPath,
		},
		"proxy-buffer-size": {
			annotation: "nginx.ingress.kubernetes.io/proxy-buffer-size",
			getter:     nginxvhosts.ComputedProxyBufferSize,
		},
		"proxy-buffering": {
			annotation: "nginx.ingress.kubernetes.io/proxy-buffering",
			getter:     nginxvhosts.ComputedProxyBuffering,
		},
		"proxy-buffers-number": {
			annotation: "nginx.ingress.kubernetes.io/proxy-buffers-number",
			getter:     nginxvhosts.ComputedProxyBuffers,
			modifier: func(value string) string {
				parts := strings.Split(value, " ")
				if len(parts) != 2 {
					return "8"
				}
				return parts[0]
			},
		},
		"proxy-buffers-size": {
			annotation: "nginx.ingress.kubernetes.io/proxy-buffers-size",
			getter:     nginxvhosts.ComputedProxyBuffers,
			modifier: func(value string) string {
				parts := strings.Split(value, " ")
				if len(parts) != 2 {
					return "4k"
				}
				return parts[1]
			},
		},
		"proxy-busy-buffers-size": {
			getter: nginxvhosts.ComputedProxyBusyBuffersSize,
			locationSnippet: func(value string) string {
				if value == "" {
					return ""
				}
				return fmt.Sprintf("proxy_busy_buffers_size %s;", value)
			},
		},
		"proxy-http-version": {
			annotation: "nginx.ingress.kubernetes.io/proxy-http-version",
			getter:     nginxvhosts.ComputedProxyHttpVersion,
		},
		"proxy-connect-timeout": {
			annotation: "nginx.ingress.kubernetes.io/proxy-connect-timeout",
			getter:     nginxvhosts.ComputedProxyConnectTimeout,
			modifier: func(value string) string {
				return numericOnlyRegex.ReplaceAllString(value, "")
			},
		},
		"proxy-read-timeout": {
			annotation: "nginx.ingress.kubernetes.io/proxy-read-timeout",
			getter:     nginxvhosts.ComputedProxyReadTimeout,
			modifier: func(value string) string {
				return numericOnlyRegex.ReplaceAllString(value, "")
			},
		},
		"proxy-send-timeout": {
			annotation: "nginx.ingress.kubernetes.io/proxy-send-timeout",
			getter:     nginxvhosts.ComputedProxySendTimeout,
			modifier: func(value string) string {
				return numericOnlyRegex.ReplaceAllString(value, "")
			},
		},
		"send-timeout": {
			getter: nginxvhosts.ComputedSendTimeout,
			serverSnippet: func(value string) string {
				if value == "" {
					return ""
				}
				return fmt.Sprintf("send_timeout %s;", value)
			},
		},
		"underscore-in-headers": {
			getter: nginxvhosts.ComputedUnderscoreInHeaders,
			serverSnippet: func(value string) string {
				if value == "" {
					return ""
				}
				return fmt.Sprintf("underscores_in_headers %s;", value)
			},
		},
		"x-forwarded-ssl": {
			getter: nginxvhosts.ComputedXForwardedSSL,
			locationSnippet: func(value string) string {
				if value == "" {
					return ""
				}
				return fmt.Sprintf("proxy_set_header X-Forwarded-SSL %s;", value)
			},
		},
	}
}

// validateIngressNginxProperties checks the computed nginx property values that are
// rendered into an app's ingress annotations
func validateIngressNginxProperties(appName string) error {
	properties := ingressNginxProperties()
	keys := make([]string, 0, len(properties))
	for key := range properties {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		propertyName := key
		if strings.HasPrefix(key, "proxy-buffers-") {
			propertyName = "proxy-buffers"
		}

		if err := nginxvhosts.ValidatePropertyValue(propertyName, properties[key].getter(appName)); err != nil {
			return fmt.Errorf("Stored nginx property %s: %w", propertyName, err)
		}
	}

	return nil
}

// getIngressAnnotations returns the annotations generated from nginx properties for
// an app's ingress resources, merged with the custom ingress-scoped annotations
func getIngressAnnotations(appName string, scopes []string) (map[string]string, error) {
	locationLines := []string{}
	serverLines := []string{}

	properties := ingressNginxProperties()
	annotations := map[string]string{}
	keys := make([]string, 0, len(properties))
	for key := range properties {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	for _, key := range keys {
		newKey := properties[key]
		value := newKey.getter(appName)
		if newKey.modifier != nil {
			value = newKey.modifier(value)
		}

		if newKey.locationSnippet != nil {
			locationLines = append(locationLines, newKey.locationSnippet(value))
		} else if newKey.serverSnippet != nil {
			serverLines = append(serverLines, newKey.serverSnippet(value))
		} else if newKey.annotation != "" {
			annotations[newKey.annotation] = value
		}
	}

	var locationSnippet string
	for _, line := range locationLines {
		if line != "" {
			locationSnippet += line + "\n"
		}
	}
	var serverSnippet string
	for _, line := range serverLines {
		if line != "" {
			serverSnippet += line + "\n"
		}
	}

	if locationSnippet != "" {
		annotations["nginx.ingress.kubernetes.io/configuration-snippet"] = locationSnippet
	}
	if serverSnippet != "" {
		annotations["nginx.ingress.kubernetes.io/server-snippet"] = serverSnippet
	}

	customAnnotations, err := mergedAnnotation(appName, scopes, "ingress")
	if err != nil {
		return map[string]string{}, err
	}

	for key, value := range customAnnotations {
		if _, ok := annotations[key]; ok {
			common.LogWarn(fmt.Sprintf("Nginx-based annotation %s will be overwritten by custom annotation", key))
		}

		annotations[key] = value
	}

	return annotations, nil
}

// getLabels retrieves labels for a given app, merged from the given scopes with
// the last one winning
func getLabels(appName string, scopes []string) (ProcessLabels, error) {
	labels := ProcessLabels{}
	certificateLabels, err := mergedLabel(appName, scopes, "certificate")
	if err != nil {
		return labels, err
	}
	labels.CertificateLabels = certificateLabels

	cronJobLabels, err := mergedLabel(appName, scopes, "cronjob")
	if err != nil {
		return labels, err
	}
	labels.CronJobLabels = cronJobLabels

	deploymentLabels, err := mergedLabel(appName, scopes, "deployment")
	if err != nil {
		return labels, err
	}
	labels.DeploymentLabels = deploymentLabels

	ingressLabels, err := mergedLabel(appName, scopes, "ingress")
	if err != nil {
		return labels, err
	}
	labels.IngressLabels = ingressLabels

	jobLabels, err := mergedLabel(appName, scopes, "job")
	if err != nil {
		return labels, err
	}
	labels.JobLabels = jobLabels

	podLabels, err := mergedLabel(appName, scopes, "pod")
	if err != nil {
		return labels, err
	}
	labels.PodLabels = podLabels

	secretLabels, err := mergedLabel(appName, scopes, "secret")
	if err != nil {
		return labels, err
	}
	labels.SecretLabels = secretLabels

	serviceLabels, err := mergedLabel(appName, scopes, "service")
	if err != nil {
		return labels, err
	}
	labels.ServiceLabels = serviceLabels

	serviceAccountLabels, err := mergedLabel(appName, scopes, "serviceaccount")
	if err != nil {
		return labels, err
	}
	labels.ServiceAccountLabels = serviceAccountLabels

	traefikIngressRouteLabels, err := mergedLabel(appName, scopes, "traefik_ingressroute")
	if err != nil {
		return labels, err
	}
	labels.TraefikIngressRouteLabels = traefikIngressRouteLabels

	httpRouteLabels, err := mergedLabel(appName, scopes, "httproute")
	if err != nil {
		return labels, err
	}
	labels.HTTPRouteLabels = httpRouteLabels

	listenerSetLabels, err := mergedLabel(appName, scopes, "listenerset")
	if err != nil {
		return labels, err
	}
	labels.ListenerSetLabels = listenerSetLabels

	traefikMiddlewareLabels, err := mergedLabel(appName, scopes, "traefik_middleware")
	if err != nil {
		return labels, err
	}
	labels.TraefikMiddlewareLabels = traefikMiddlewareLabels

	return labels, nil
}

// getGlobalLabel retrieves global labels for a given app
func getGlobalLabel(appName string) (ProcessLabels, error) {
	return getLabels(appName, []string{GlobalProcessType})
}

// getLabel retrieves a label for a given app, process type, and resource type
func getLabel(appName string, processType string, resourceType string) (map[string]string, error) {
	return common.PropertyMapGet("scheduler-k3s", appName, fmt.Sprintf("labels.%s.%s", processType, resourceType))
}

// mergedLabel retrieves the labels of a resource type for a given app, merged
// from the given scopes with the last one winning
func mergedLabel(appName string, scopes []string, resourceType string) (map[string]string, error) {
	return common.MergeScopes(scopes, func(scope string) (map[string]string, error) {
		return getLabel(appName, scope, resourceType)
	})
}

func getCertIssuerName(appName string) string {
	return common.PropertyGet("scheduler-k3s", appName, "cert-issuer-name")
}

func getGlobalCertIssuerName() string {
	return common.PropertyGet("scheduler-k3s", "--global", "cert-issuer-name")
}

func getComputedCertIssuerName(appName string) string {
	certIssuerName := getCertIssuerName(appName)
	if certIssuerName == "" {
		certIssuerName = getGlobalCertIssuerName()
	}

	return certIssuerName
}

func getCertIssuerKind(appName string) string {
	return common.PropertyGet("scheduler-k3s", appName, "cert-issuer-kind")
}

func getGlobalCertIssuerKind() string {
	return common.PropertyGet("scheduler-k3s", "--global", "cert-issuer-kind")
}

func getComputedCertIssuerKind(appName string) string {
	certIssuerKind := getCertIssuerKind(appName)
	if certIssuerKind == "" {
		certIssuerKind = getGlobalCertIssuerKind()
	}
	if certIssuerKind == "" {
		certIssuerKind = CertIssuerKindClusterIssuer
	}

	return certIssuerKind
}

// normalizeCertIssuerKind validates a cert-issuer-kind value case-insensitively and
// returns it in the casing cert-manager expects, as the value is interpolated
// directly into the rendered Certificate manifest. An empty value is left as-is so
// the property can still be unset.
func normalizeCertIssuerKind(value string) (string, error) {
	switch strings.ToLower(value) {
	case "":
		return "", nil
	case strings.ToLower(CertIssuerKindIssuer):
		return CertIssuerKindIssuer, nil
	case strings.ToLower(CertIssuerKindClusterIssuer):
		return CertIssuerKindClusterIssuer, nil
	}

	return "", fmt.Errorf("Invalid cert-issuer-kind: %s, valid values are %s and %s", value, CertIssuerKindIssuer, CertIssuerKindClusterIssuer)
}

// validateCertIssuerName ensures a cert-issuer-name refers to a legal Kubernetes
// object name. An empty value unsets the property and the reserved disabled value
// opts an app out of a globally configured issuer, so neither is name-checked.
func validateCertIssuerName(value string) error {
	if value == "" || value == CertIssuerNameDisabled {
		return nil
	}

	if errs := validation.IsDNS1123Subdomain(value); len(errs) > 0 {
		return fmt.Errorf("Invalid cert-issuer-name: %s, %s", value, strings.Join(errs, ", "))
	}

	return nil
}

// validateLetsencryptServer ensures a letsencrypt-server value is one the deploy can
// act on, so a typo fails when it is set rather than breaking every subsequent deploy.
func validateLetsencryptServer(value string) error {
	switch value {
	case "", "prod", "production", "stag", "staging", LetsencryptServerDisabled:
		return nil
	}

	return fmt.Errorf("Invalid letsencrypt-server: %s, valid values are prod, production, stag, staging, and %s", value, LetsencryptServerDisabled)
}

func getLetsencryptServer(appName string) string {
	return common.PropertyGet("scheduler-k3s", appName, "letsencrypt-server")
}

func getGlobalLetsencryptServer() string {
	return common.PropertyGet("scheduler-k3s", "--global", "letsencrypt-server")
}

func getComputedLetsencryptServer(appName string) string {
	letsencryptServer := getLetsencryptServer(appName)
	if letsencryptServer == "" {
		letsencryptServer = getGlobalLetsencryptServer()
	}
	if letsencryptServer == "" {
		letsencryptServer = "prod"
	}

	return letsencryptServer
}

func getLetsencryptEmailProd(appName string) string {
	return common.PropertyGet("scheduler-k3s", appName, "letsencrypt-email-prod")
}

func getGlobalLetsencryptEmailProd() string {
	return common.PropertyGet("scheduler-k3s", "--global", "letsencrypt-email-prod")
}

func getComputedLetsencryptEmailProd(appName string) string {
	letsencryptEmail := getLetsencryptEmailProd(appName)
	if letsencryptEmail == "" {
		letsencryptEmail = getGlobalLetsencryptEmailProd()
	}

	return letsencryptEmail
}

func getLetsencryptEmailStag(appName string) string {
	return common.PropertyGet("scheduler-k3s", appName, "letsencrypt-email-stag")
}

func getGlobalLetsencryptEmailStag() string {
	return common.PropertyGet("scheduler-k3s", "--global", "letsencrypt-email-stag")
}

func getComputedLetsencryptEmailStag(appName string) string {
	letsencryptEmail := getLetsencryptEmailStag(appName)
	if letsencryptEmail == "" {
		letsencryptEmail = getGlobalLetsencryptEmailStag()
	}

	return letsencryptEmail
}

// resolveLetsencryptIssuer determines the issuer kind and name an app's Certificate should
// reference for the selected letsencrypt server. When the app sets its own email for that
// server, a namespaced Issuer is rendered into the app's chart using the app's email;
// otherwise the app references the shared global ClusterIssuer.
func resolveLetsencryptIssuer(appName string, clusterIssuerName string, appEmail string, computedEmail string, server string) (string, string, AppIssuer) {
	if appEmail == "" {
		return "ClusterIssuer", clusterIssuerName, AppIssuer{}
	}

	issuerName := fmt.Sprintf("%s-%s", appName, clusterIssuerName)
	return CertIssuerKindIssuer, issuerName, AppIssuer{
		Email:        computedEmail,
		Enabled:      true,
		Gateway:      isGatewayClass(getComputedIngressClass()),
		IngressClass: getComputedIngressClass(),
		Name:         issuerName,
		Server:       server,
	}
}

// AppTLSConfig is the resolved certificate configuration for an app's web process.
type AppTLSConfig struct {
	// Enabled is whether the app serves https and has a certificate source
	Enabled bool

	// Issuer is a namespaced cert-manager Issuer for Dokku to render into the app's
	// own chart. It is zero-valued whenever Dokku manages no issuer for the app.
	Issuer AppIssuer

	// IssuerKind is the cert-manager kind the app's Certificate references
	IssuerKind string

	// IssuerName is the cert-manager issuer name the app's Certificate references
	IssuerName string

	// UseImportedCert is whether the app serves a certificate imported via the certs plugin
	UseImportedCert bool

	// UsesCustomIssuer is whether IssuerName refers to an issuer the operator manages
	// rather than one Dokku creates
	UsesCustomIssuer bool
}

// ResolveAppTLSConfigInput contains the inputs to resolveAppTLSConfig
type ResolveAppTLSConfigInput struct {
	// AppName is the app being resolved
	AppName string

	// ImportedCertExists is whether a certificate imported via the certs plugin is
	// available for the app
	ImportedCertExists bool
}

// resolveAppTLSConfig determines which certificate source an app's web process uses.
// An imported certificate wins outright, then the letsencrypt-server kill switch,
// then a manually managed issuer named by cert-issuer-name, and finally the built-in
// letsencrypt flow. It reads only properties so it can be exercised without a cluster.
func resolveAppTLSConfig(input ResolveAppTLSConfigInput) (AppTLSConfig, error) {
	appName := input.AppName
	if input.ImportedCertExists {
		return AppTLSConfig{
			Enabled:         true,
			UseImportedCert: true,
		}, nil
	}

	server := getComputedLetsencryptServer(appName)
	if server == LetsencryptServerDisabled {
		return AppTLSConfig{}, nil
	}

	certIssuerName := getComputedCertIssuerName(appName)
	if certIssuerName != "" && certIssuerName != CertIssuerNameDisabled {
		certIssuerKind, err := normalizeCertIssuerKind(getComputedCertIssuerKind(appName))
		if err != nil {
			return AppTLSConfig{}, err
		}

		return AppTLSConfig{
			Enabled:          true,
			IssuerKind:       certIssuerKind,
			IssuerName:       certIssuerName,
			UsesCustomIssuer: true,
		}, nil
	}

	switch server {
	case "prod", "production":
		computedEmail := getComputedLetsencryptEmailProd(appName)
		issuerKind, issuerName, appIssuer := resolveLetsencryptIssuer(appName, "letsencrypt-prod", getLetsencryptEmailProd(appName), computedEmail, LetsencryptServerProd)
		return AppTLSConfig{
			Enabled:    computedEmail != "",
			Issuer:     appIssuer,
			IssuerKind: issuerKind,
			IssuerName: issuerName,
		}, nil
	case "stag", "staging":
		computedEmail := getComputedLetsencryptEmailStag(appName)
		issuerKind, issuerName, appIssuer := resolveLetsencryptIssuer(appName, "letsencrypt-stag", getLetsencryptEmailStag(appName), computedEmail, LetsencryptServerStag)
		return AppTLSConfig{
			Enabled:    computedEmail != "",
			Issuer:     appIssuer,
			IssuerKind: issuerKind,
			IssuerName: issuerName,
		}, nil
	}

	return AppTLSConfig{}, fmt.Errorf("Invalid letsencrypt server config: %s", server)
}

// warnMissingCertIssuer warns when an app references a manually managed cert-manager
// issuer that is not present in the cluster. Without it a deploy succeeds while
// cert-manager sits on IssuerNotFound and the ingress serves its default certificate.
// Every failure is swallowed: this is advisory only and must never interrupt a deploy.
func warnMissingCertIssuer(ctx context.Context, appName string) {
	tlsConfig, err := resolveAppTLSConfig(ResolveAppTLSConfigInput{
		AppName:            appName,
		ImportedCertExists: HasImportedTLSCert(appName),
	})
	if err != nil {
		common.LogDebug(fmt.Sprintf("Skipping cert issuer check for %s: %v", appName, err))
		return
	}

	if !tlsConfig.UsesCustomIssuer {
		return
	}

	if err := isKubernetesAvailable(); err != nil {
		common.LogDebug(fmt.Sprintf("Skipping cert issuer check for %s: %v", appName, err))
		return
	}

	clientset, err := NewKubernetesClient()
	if err != nil {
		common.LogDebug(fmt.Sprintf("Skipping cert issuer check for %s: %v", appName, err))
		return
	}

	namespace := getComputedNamespace(appName)
	exists, err := clientset.CertIssuerExists(ctx, CertIssuerExistsInput{
		Kind:      tlsConfig.IssuerKind,
		Name:      tlsConfig.IssuerName,
		Namespace: namespace,
	})
	if err != nil {
		common.LogDebug(fmt.Sprintf("Skipping cert issuer check for %s: %v", appName, err))
		return
	}

	if exists {
		return
	}

	if tlsConfig.IssuerKind == CertIssuerKindIssuer {
		common.LogWarn(fmt.Sprintf("Issuer %s not found in namespace %s, certificates will not be issued for %s", tlsConfig.IssuerName, namespace, appName))
		return
	}

	common.LogWarn(fmt.Sprintf("ClusterIssuer %s not found, certificates will not be issued for %s", tlsConfig.IssuerName, appName))
}

// domainSlug renders a domain as a Kubernetes object name suffix. A leading wildcard
// label is spelled out rather than stripped, so that a wildcard domain and its parent
// do not collapse onto the same generated name.
func domainSlug(domain string) string {
	if strings.HasPrefix(domain, "*.") {
		return fmt.Sprintf("wildcard-%s", slug.Make(strings.TrimPrefix(domain, "*.")))
	}

	return slug.Make(domain)
}

// nodeLabels returns the labels to apply to a node joining the cluster, including
// the node profile label when the node was added with a named profile. The returned
// map is always a fresh copy so callers cannot mutate ServerLabels or WorkerLabels.
func nodeLabels(role string, profileName string) map[string]string {
	source := ServerLabels
	if role == "worker" {
		source = WorkerLabels
	}

	labels := make(map[string]string, len(source)+1)
	for key, value := range source {
		labels[key] = value
	}

	if profileName != "" {
		labels[NodeProfileLabel] = profileName
	}

	return labels
}

// InitializeInstallerArgsInput contains the inputs to initializeInstallerArgs
type InitializeInstallerArgsInput struct {
	// IngressClass is the ingress class the cluster is initialized with
	IngressClass string
	// K3sVersion is the k3s version to install
	K3sVersion string
	// KubeletArgs is a list of key=value kubelet arguments for the server node
	KubeletArgs []string
	// NodeName is the generated name of the server node
	NodeName string
	// TaintScheduling is whether to taint the node against app workloads
	TaintScheduling bool
}

// initializeInstallerArgs builds the argument list handed to the k3s installer
// when creating the initial server node
func initializeInstallerArgs(input InitializeInstallerArgsInput) []string {
	args := []string{
		// initialize the cluster
		"--cluster-init",
	}
	args = append(args, sharedInstallerArgs(input.NodeName)...)
	args = append(args, serverInstallerArgs("0640", input.K3sVersion)...)
	return append(args, nodeInstallerArgs(input.TaintScheduling, input.KubeletArgs)...)
}

// JoinInstallerArgsInput contains the inputs to joinInstallerArgs
type JoinInstallerArgsInput struct {
	// K3sVersion is the k3s version to install
	K3sVersion string
	// KubeletArgs is a list of key=value kubelet arguments for the joining node
	KubeletArgs []string
	// NodeName is the generated name of the joining node
	NodeName string
	// Role is the role of the joining node, either server or worker
	Role string
	// ServerIP is the ip address of the server the node joins through
	ServerIP string
	// TaintScheduling is whether to taint the node against app workloads
	TaintScheduling bool
}

// joinInstallerArgs builds the argument list handed to the k3s installer
// when joining a node to an existing cluster
func joinInstallerArgs(input JoinInstallerArgsInput) []string {
	args := sharedInstallerArgs(input.NodeName)
	args = append(args,
		// server to connect to as the main
		"--server", fmt.Sprintf("https://%s:6443", input.ServerIP),
	)

	if input.Role == "server" {
		args = append([]string{"server"}, args...)
		args = append(args, serverInstallerArgs("0600", input.K3sVersion)...)
	} else {
		args = append(args,
			// disable etcd on workers
			"--disable-etcd",
			// disable apiserver on workers
			"--disable-apiserver",
			// disable controller-manager on workers
			"--disable-controller-manager",
			// disable scheduler on workers
			"--disable-scheduler",
			// bind proxy metrics to all interfaces
			"--kube-proxy-arg", "metrics-bind-address=0.0.0.0",
		)
	}

	return append(args, nodeInstallerArgs(input.TaintScheduling, input.KubeletArgs)...)
}

// clusterAddInstallerArgs returns the arguments cluster:add runs the k3s
// installer with over ssh. The ssh command is run by the remote shell as one
// string, so each argument is quoted for it, as a kubelet argument such as
// eviction-hard=memory.available<200Mi would otherwise be read as a
// redirect.
func clusterAddInstallerArgs(input JoinInstallerArgsInput) []string {
	return shellQuoteArgs(joinInstallerArgs(input))
}

// shellQuote quotes a value for a POSIX shell, wrapping it in single quotes.
// Each single quote it contains closes the quoting, is written escaped with a
// backslash, and reopens the quoting.
func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// shellQuoteArgs quotes each argument for a POSIX shell with shellQuote
func shellQuoteArgs(args []string) []string {
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, shellQuote(arg))
	}
	return quoted
}

// sharedInstallerArgs returns the installer arguments used by every node,
// whether it initializes the cluster or joins it. The installer writes its
// arguments to the k3s service file, so the token is passed to it as K3S_TOKEN
// in the environment instead, which the installer keeps in a file of its own.
func sharedInstallerArgs(nodeName string) []string {
	return []string{
		// disable local-storage
		"--disable", "local-storage",
		// disable traefik so it can be installed separately
		"--disable", "traefik",
		// use wireguard for flannel
		"--flannel-backend=wireguard-native",
		// specify the node name
		"--node-name", nodeName,
	}
}

// helmControllerInstallerArgs returns the installer arguments that let the jobs
// k3s installs its own charts with run on nodes tainted with --taint-scheduling.
// The Gateway API CRDs are the only such chart dokku keeps enabled, so versions
// that do not bundle them, some of which lack the flag, get no argument, and
// neither does a version that cannot be parsed, as k3s does not start with a
// flag it does not know. The trailing dash makes k3s put these tolerations
// before any the operator sets in the k3s config, which then win.
func helmControllerInstallerArgs(k3sVersion string) []string {
	bundled, err := kubeVersionSatisfied(gatewayKubeVersion, k3sVersion)
	if err != nil || !bundled {
		return []string{}
	}
	return []string{"--helm-controller-arg", `job-tolerations-=[{"key":"CriticalAddonsOnly","operator":"Exists"}]`}
}

// serverInstallerArgs returns the installer arguments used by every server
// node. They do not depend on whether the node is tainted, as any server may
// be the one running the helm controller for the cluster.
// The kubeconfig of a server gives full access to the cluster. Only the dokku
// user of the Dokku server reads it, through the group of the file, so the mode
// is 0640 there and 0600 on servers that join later.
func serverInstallerArgs(kubeconfigMode string, k3sVersion string) []string {
	args := []string{
		// expose etcd metrics
		"--etcd-expose-metrics",
		// bind controller-manager to all interfaces
		"--kube-controller-manager-arg", "bind-address=0.0.0.0",
		// bind proxy metrics to all interfaces
		"--kube-proxy-arg", "metrics-bind-address=0.0.0.0",
		// bind scheduler to all interfaces
		"--kube-scheduler-arg", "bind-address=0.0.0.0",
		// gc terminated pods
		"--kube-controller-manager-arg", "terminated-pod-gc-threshold=10",
		// limit access to the kubeconfig
		"--write-kubeconfig-mode", kubeconfigMode,
	}
	return append(args, helmControllerInstallerArgs(k3sVersion)...)
}

// nodeInstallerArgs returns the per-node taint and kubelet installer arguments
func nodeInstallerArgs(taintScheduling bool, kubeletArgs []string) []string {
	args := []string{}
	if taintScheduling {
		args = append(args, "--node-taint", "CriticalAddonsOnly=true:NoSchedule")
	}

	for _, kubeletArg := range kubeletArgs {
		args = append(args, "--kubelet-arg", kubeletArg)
	}

	return args
}

// k3sInstallerEnv builds the environment handed to the k3s installer so that
// it installs the requested k3s release instead of the latest stable channel
// and starts k3s with the cluster join token
func k3sInstallerEnv(version string, token string) map[string]string {
	return map[string]string{
		"K3S_TOKEN":           token,
		"INSTALL_K3S_VERSION": version,
	}
}

func getKustomizeDirectory(appName string) string {
	directory := filepath.Join(common.MustGetEnv("DOKKU_LIB_ROOT"), "data", "scheduler-k3s", appName)
	return filepath.Join(directory, "kustomization")
}

func getKustomizeRootPath(appName string) string {
	return common.PropertyGet("scheduler-k3s", appName, "kustomize-root-path")
}

func getGlobalKustomizeRootPath() string {
	return common.PropertyGet("scheduler-k3s", "--global", "kustomize-root-path")
}

func getComputedKustomizeRootPath(appName string) string {
	kustomizeRootPath := getKustomizeRootPath(appName)
	if kustomizeRootPath == "" {
		kustomizeRootPath = getGlobalKustomizeRootPath()
	}
	if kustomizeRootPath == "" {
		kustomizeRootPath = "config/kustomize"
	}

	return kustomizeRootPath
}

func getGlobalNodeSysctlsImage() string {
	return common.PropertyGet("scheduler-k3s", "--global", "node-sysctls-image")
}

func getComputedNodeSysctlsImage() string {
	image := getGlobalNodeSysctlsImage()
	if image == "" {
		image = DefaultNodeSysctlsImage
	}

	return image
}

func getGlobalNodeSysctlsPauseImage() string {
	return common.PropertyGet("scheduler-k3s", "--global", "node-sysctls-pause-image")
}

func getComputedNodeSysctlsPauseImage() string {
	image := getGlobalNodeSysctlsPauseImage()
	if image == "" {
		image = DefaultNodeSysctlsPauseImage
	}

	return image
}

func getNamespace(appName string) string {
	return common.PropertyGet("scheduler-k3s", appName, "namespace")
}

func getGlobalNamespace() string {
	return common.PropertyGet("scheduler-k3s", "--global", "namespace")
}

func getComputedNamespace(appName string) string {
	namespace := getNamespace(appName)
	if namespace == "" {
		namespace = getGlobalNamespace()
	}
	if namespace == "" {
		namespace = "default"
	}

	return namespace
}

func getGlobalNetworkInterface() string {
	return common.PropertyGet("scheduler-k3s", "--global", "network-interface")
}

func getComputedNetworkInterface() string {
	networkInterface := getGlobalNetworkInterface()
	if networkInterface == "" {
		networkInterface = "eth0"
	}

	return networkInterface
}

func getRollbackOnFailure(appName string) string {
	return common.PropertyGet("scheduler-k3s", appName, "rollback-on-failure")
}

func getGlobalRollbackOnFailure() string {
	return common.PropertyGet("scheduler-k3s", "--global", "rollback-on-failure")
}

func getComputedRollbackOnFailure(appName string) string {
	rollbackOnFailure := getRollbackOnFailure(appName)
	if rollbackOnFailure == "" {
		rollbackOnFailure = getGlobalRollbackOnFailure()
	}
	if rollbackOnFailure == "" {
		rollbackOnFailure = "false"
	}

	return rollbackOnFailure
}

func getShmSize(appName string) string {
	return common.PropertyGet("scheduler-k3s", appName, "shm-size")
}

func getGlobalShmSize() string {
	return common.PropertyGet("scheduler-k3s", "--global", "shm-size")
}

func getComputedShmSize(appName string) string {
	shmSize := getShmSize(appName)
	if shmSize == "" {
		shmSize = getGlobalShmSize()
	}

	return shmSize
}

func getGlobalGlobalToken() string {
	return common.PropertyGet("scheduler-k3s", "--global", "token")
}

func getDeployedAppImageTag(appName string) (string, error) {
	appValues, err := helmValuesForApp(appName)
	if err != nil {
		return "", err
	}

	if appValues.Global.Image.Name == "" {
		return "", fmt.Errorf("image name not found in helm release")
	}

	return appValues.Global.Image.Name, nil
}

func helmValuesForApp(appName string) (AppValues, error) {
	namespace := getComputedNamespace(appName)
	helmAgent, err := NewHelmAgent(namespace, DevNullPrinter)
	if err != nil {
		return AppValues{}, fmt.Errorf("error creating helm agent: %w", err)
	}

	exists, err := helmAgent.ChartExists(appName)
	if err != nil {
		return AppValues{}, fmt.Errorf("error checking if chart exists: %w", err)
	}
	if !exists {
		return AppValues{}, fmt.Errorf("app %s is not deployed", appName)
	}

	values, err := helmAgent.GetValues(appName)
	if err != nil {
		return AppValues{}, fmt.Errorf("error getting helm values: %w", err)
	}

	b, err := yaml.Marshal(values)
	if err != nil {
		return AppValues{}, fmt.Errorf("error marshaling helm values: %w", err)
	}

	var appValues AppValues
	if err := yaml.Unmarshal(b, &appValues); err != nil {
		return AppValues{}, fmt.Errorf("error unmarshaling helm values: %w", err)
	}

	return appValues, nil
}

func isAppDeployed(appName string) bool {
	namespace := getComputedNamespace(appName)
	helmAgent, err := NewHelmAgent(namespace, DevNullPrinter)
	if err != nil {
		return false
	}

	exists, err := helmAgent.ChartExists(appName)
	if err != nil {
		return false
	}

	return exists
}

func getProcessHealtchecks(healthchecks []appjson.Healthcheck, primaryPort int32) ProcessHealthchecks {
	if len(healthchecks) == 0 {
		return ProcessHealthchecks{}
	}

	livenessChecks := []ProcessHealthcheck{}
	readinessChecks := []ProcessHealthcheck{}
	startupChecks := []ProcessHealthcheck{}
	uptimeSeconds := []int32{}
	for _, healthcheck := range healthchecks {
		probe := ProcessHealthcheck{
			InitialDelaySeconds: healthcheck.InitialDelay,
			PeriodSeconds:       healthcheck.Wait,
			TimeoutSeconds:      healthcheck.Timeout,
			FailureThreshold:    healthcheck.Attempts,
			SuccessThreshold:    int32(1),
		}
		if len(healthcheck.Command) > 0 {
			probe.Exec = &ExecHealthcheck{
				Command: healthcheck.Command,
			}
		} else if healthcheck.Listening {
			probe.TCPSocket = &TCPHealthcheck{
				Port: primaryPort,
			}
			for _, header := range healthcheck.HTTPHeaders {
				if header.Name == "Host" {
					probe.TCPSocket.Host = header.Value
				}
			}
		} else if healthcheck.Path != "" {
			probe.HTTPGet = &HTTPHealthcheck{
				Path:        healthcheck.Path,
				Port:        primaryPort,
				HTTPHeaders: []HTTPHeader{},
			}

			if healthcheck.Scheme != "" {
				probe.HTTPGet.Scheme = URIScheme(strings.ToUpper(healthcheck.Scheme))
			}

			for _, header := range healthcheck.HTTPHeaders {
				probe.HTTPGet.HTTPHeaders = append(probe.HTTPGet.HTTPHeaders, HTTPHeader{
					Name:  header.Name,
					Value: header.Value,
				})
			}
		} else if healthcheck.Uptime > 0 {
			uptimeSeconds = append(uptimeSeconds, healthcheck.Uptime)
		}

		if healthcheck.Type == appjson.HealthcheckType_Liveness {
			livenessChecks = append(livenessChecks, probe)
		} else if healthcheck.Type == appjson.HealthcheckType_Readiness {
			readinessChecks = append(readinessChecks, probe)
		} else if healthcheck.Type == appjson.HealthcheckType_Startup {
			startupChecks = append(startupChecks, probe)
		}
	}
	if len(livenessChecks) > 1 {
		common.LogWarn("Multiple liveness checks are not supported, only the first one will be used")
	}
	if len(readinessChecks) > 1 {
		common.LogWarn("Multiple readiness checks are not supported, only the first one will be used")
	}
	if len(startupChecks) > 1 {
		common.LogWarn("Multiple startup checks are not supported, only the first one will be used")
	}
	if len(uptimeSeconds) > 1 {
		common.LogWarn("Multiple uptime checks are not supported, only the first one will be used")
	}

	processHealthchecks := ProcessHealthchecks{}
	if len(livenessChecks) > 0 {
		processHealthchecks.Liveness = livenessChecks[0]
	}
	if len(readinessChecks) > 0 {
		processHealthchecks.Readiness = readinessChecks[0]
	}
	if len(startupChecks) > 0 {
		processHealthchecks.Startup = startupChecks[0]
	}
	if len(uptimeSeconds) > 0 {
		processHealthchecks.MinReadySeconds = uptimeSeconds[0]
	}

	return processHealthchecks
}

// getProcessResources retrieves the resource limits and requests for a given app
// and process type, or for a single cron task when its cron ID is given
func getProcessResources(appName string, processType string, cronID string) (ProcessResourcesMap, error) {
	processResources := ProcessResourcesMap{
		Limits: ProcessResources{},
		Requests: ProcessResources{
			CPU:    "100m",
			Memory: "128Mi",
		},
	}

	emptyValues := map[string]bool{
		"":  true,
		"0": true,
	}

	result, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "resource-get-property",
		Args:    []string{appName, processType, "limit", "cpu", cronID},
	})
	if err == nil && !emptyValues[result.StdoutContents()] {
		quantity, err := resource.ParseQuantity(result.StdoutContents())
		if err != nil {
			return ProcessResourcesMap{}, fmt.Errorf("Error parsing cpu limit: %w", err)
		}
		if quantity.MilliValue() != 0 {
			processResources.Limits.CPU = quantity.String()
		} else {
			processResources.Limits.CPU = ""
		}
	}
	response, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "resource-get-property",
		Args:    []string{appName, processType, "limit", "nvidia-gpu", cronID},
	})
	nvidiaGpuLimit := response.StdoutContents()
	if err == nil && nvidiaGpuLimit != "" && nvidiaGpuLimit != "0" {
		_, err := resource.ParseQuantity(nvidiaGpuLimit)
		if err != nil {
			return ProcessResourcesMap{}, fmt.Errorf("Error parsing nvidia-gpu limit: %w", err)
		}
		processResources.Limits.NvidiaGPU = nvidiaGpuLimit
	}
	result, err = common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "resource-get-property",
		Args:    []string{appName, processType, "limit", "memory", cronID},
	})
	if err == nil && !emptyValues[result.StdoutContents()] {
		quantity, err := parseMemoryQuantity(result.StdoutContents())
		if err != nil {
			return ProcessResourcesMap{}, fmt.Errorf("Error parsing memory limit: %w", err)
		}
		if quantity != "0" {
			processResources.Limits.Memory = quantity
		} else {
			processResources.Limits.Memory = ""
		}
	}

	result, err = common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "resource-get-property",
		Args:    []string{appName, processType, "reserve", "cpu", cronID},
	})
	if err == nil && !emptyValues[result.StdoutContents()] {
		quantity, err := resource.ParseQuantity(result.StdoutContents())
		if err != nil {
			return ProcessResourcesMap{}, fmt.Errorf("Error parsing cpu request: %w", err)
		}
		if quantity.MilliValue() != 0 {
			processResources.Requests.CPU = quantity.String()
		} else {
			processResources.Requests.CPU = ""
		}
	}
	result, err = common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "resource-get-property",
		Args:    []string{appName, processType, "reserve", "memory", cronID},
	})
	if err == nil && !emptyValues[result.StdoutContents()] {
		quantity, err := parseMemoryQuantity(result.StdoutContents())
		if err != nil {
			return ProcessResourcesMap{}, fmt.Errorf("Error parsing memory request: %w", err)
		}
		if quantity != "0" {
			processResources.Requests.Memory = quantity
		} else {
			processResources.Requests.Memory = ""
		}
	}

	return processResources, nil
}

func getServerIP() (string, error) {
	serverIP := ""
	networkInterface := getComputedNetworkInterface()
	ifaces, err := net.Interfaces()
	if err != nil {
		return "", fmt.Errorf("Unable to get network interfaces: %w", err)
	}

	for _, iface := range ifaces {
		if iface.Name == networkInterface {
			addr, err := iface.Addrs()
			if err != nil {
				return "", fmt.Errorf("Unable to get network addresses for interface %s: %w", networkInterface, err)
			}
			for _, a := range addr {
				if ipnet, ok := a.(*net.IPNet); ok {
					if ipnet.IP.To4() != nil {
						serverIP = ipnet.IP.String()
					}
				}
			}
		}
	}

	if len(serverIP) == 0 {
		return "", fmt.Errorf("Unable to determine server ip address from network-interface %s", networkInterface)
	}
	return serverIP, nil
}

func getStartCommand(input StartCommandInput) (StartCommandOutput, error) {
	command, err := extractStartCommand(input)
	if err != nil {
		return StartCommandOutput{}, err
	}

	fields, err := shell.Fields(command, func(name string) string {
		if name == "PORT" {
			return fmt.Sprint(input.Port)
		}

		return input.Env[name]
	})
	if err != nil {
		return StartCommandOutput{}, err
	}

	return StartCommandOutput{
		Command: fields,
	}, nil
}

// namespacedSysctlPrefixes are the sysctl prefixes the kernel maintains per-namespace
var namespacedSysctlPrefixes = []string{
	"net.",
	"kernel.shm",
	"kernel.msg",
	"fs.mqueue.",
}

// isNamespacedSysctl reports whether a sysctl is maintained per-namespace by the
// kernel and can therefore be set on a pod spec. Sysctls outside these subtrees
// hold a single value shared by the entire machine, and kubelet rejects them.
func isNamespacedSysctl(name string) bool {
	if name == "kernel.sem" {
		return true
	}

	for _, prefix := range namespacedSysctlPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}

	return false
}

// parseSysctls converts docker-option key=value pairs into sysctls sorted by name,
// rejecting any sysctl that cannot take effect within a pod's namespaces. The last
// value is used for a sysctl that is given more than once.
func parseSysctls(values []string) ([]Sysctl, error) {
	sysctlValues := map[string]string{}
	for _, value := range values {
		name, sysctlValue, found := strings.Cut(value, "=")
		if !found || name == "" {
			return nil, fmt.Errorf("Invalid --sysctl value, expected name=value: %s", value)
		}

		if !isNamespacedSysctl(name) {
			return nil, fmt.Errorf("Sysctl %s is not namespaced and cannot be set on a pod, apply it to the nodes with 'dokku scheduler-k3s:node-sysctls:set %s <value>' instead", name, name)
		}

		sysctlValues[name] = sysctlValue
	}

	sysctls := make([]Sysctl, 0, len(sysctlValues))
	for name, value := range sysctlValues {
		sysctls = append(sysctls, Sysctl{Name: name, Value: value})
	}

	sort.Slice(sysctls, func(i int, j int) bool {
		return sysctls[i].Name < sysctls[j].Name
	})

	return sysctls, nil
}

// securityContextOptions are the docker options that are translated into a
// kubernetes security context
var securityContextOptions = []string{
	"--cap-add",
	"--cap-drop",
	"--privileged",
	"--sysctl",
}

// getSecurityContext returns the security context for the docker options of an
// app in the specified phase. Options scoped to the process type are added to
// the app-wide ones. When both scopes set --privileged or the same sysctl, the
// value scoped to the process type is used.
func getSecurityContext(appName string, processType string, phase string) (SecurityContext, error) {
	scopes := []string{dockeroptions.DefaultProcessType}
	if processType != "" && processType != dockeroptions.DefaultProcessType {
		scopes = append(scopes, processType)
	}

	securityContext := SecurityContext{}
	sysctlOptions := []string{}
	for _, scope := range scopes {
		options, err := dockeroptions.GetSpecifiedDockerOptionsForProcessPhase(appName, scope, phase, securityContextOptions)
		if err != nil {
			return SecurityContext{}, fmt.Errorf("Error getting %s options: %w", phase, err)
		}

		if values, ok := options["--privileged"]; ok {
			securityContext.Privileged = isPrivileged(values)
		}
		securityContext.Capabilities.Add = appendCapabilities(securityContext.Capabilities.Add, options["--cap-add"])
		securityContext.Capabilities.Drop = appendCapabilities(securityContext.Capabilities.Drop, options["--cap-drop"])
		sysctlOptions = append(sysctlOptions, options["--sysctl"]...)
	}

	if len(sysctlOptions) > 0 {
		sysctls, err := parseSysctls(sysctlOptions)
		if err != nil {
			return SecurityContext{}, err
		}
		securityContext.Sysctls = sysctls
	}

	return securityContext, nil
}

// processSecurityContext returns the security context for a deployed process
// type, or nil when no security options are scoped to it and it uses the
// app-wide one
func processSecurityContext(appName string, processType string) (*SecurityContext, error) {
	options, err := dockeroptions.GetSpecifiedDockerOptionsForProcessPhase(appName, processType, "deploy", securityContextOptions)
	if err != nil {
		return nil, fmt.Errorf("Error getting deploy options: %w", err)
	}

	if len(options) == 0 {
		return nil, nil
	}

	securityContext, err := getSecurityContext(appName, processType, "deploy")
	if err != nil {
		return nil, err
	}

	return &securityContext, nil
}

// cronSecurityContext returns the security context for the scheduled cron tasks
// of an app, which use the app-wide run options as `dokku run` does. It is never
// nil, so that it is used over the context of the deployed processes even when
// no run options are set.
func cronSecurityContext(appName string) (*SecurityContext, error) {
	securityContext, err := getSecurityContext(appName, dockeroptions.DefaultProcessType, "run")
	if err != nil {
		return nil, err
	}

	return &securityContext, nil
}

// isPrivileged reports whether the values given to --privileged enable it. The
// last value is used, and the option enables it when given without a value.
func isPrivileged(values []string) bool {
	if len(values) == 0 {
		return true
	}

	privileged, err := strconv.ParseBool(values[len(values)-1])
	return err != nil || privileged
}

// appendCapabilities adds uppercased capabilities to a list, skipping the ones
// it already holds
func appendCapabilities(capabilities []string, values []string) []string {
	for _, value := range values {
		capability := strings.ToUpper(value)
		if !slices.Contains(capabilities, capability) {
			capabilities = append(capabilities, capability)
		}
	}

	return capabilities
}

func getProcessSpecificKustomizeRootPath(appName string) string {
	if !hasKustomizeDirectory(appName) {
		return ""
	}

	directory := getKustomizeDirectory(appName)
	processSpecificDirectory := fmt.Sprintf("%s.%s", directory, os.Getenv("DOKKU_PID"))
	if common.DirectoryExists(processSpecificDirectory) {
		return processSpecificDirectory
	}

	return directory
}

func hasKustomizeDirectory(appName string) bool {
	directory := getKustomizeDirectory(appName)

	if common.FileExists(fmt.Sprintf("%s.%s.missing", directory, os.Getenv("DOKKU_PID"))) {
		return false
	}

	if common.DirectoryExists(fmt.Sprintf("%s.%s", directory, os.Getenv("DOKKU_PID"))) {
		return true
	}

	return common.DirectoryExists(directory)
}

// ChartInstallDecisionInput is the input for the chartInstallDecision function
type ChartInstallDecisionInput struct {
	// AllowDowngrade is whether a forced chart whose deployed version is newer
	// than the target is moved down to the target
	AllowDowngrade bool

	// Chart is the chart being evaluated
	Chart HelmChart

	// Disabled is whether the chart is disabled for the cluster
	Disabled bool

	// ExternalCluster is whether the cluster is not a dokku-managed k3s
	// cluster, which changes how errors say Kubernetes is upgraded
	ExternalCluster bool

	// ForceChartNames is the list of release names to install regardless of state
	ForceChartNames []string

	// ForceInstall is whether every chart should be installed regardless of state
	ForceInstall bool

	// IngressClass is the ingress class configured for the cluster
	IngressClass string

	// InstalledKubeVersion is the kubeVersion the deployed chart version
	// declares, read only when a forced chart is deployed at a version newer
	// than the target
	InstalledKubeVersion string

	// InstalledKubeVersionSatisfied is whether the cluster satisfies
	// InstalledKubeVersion
	InstalledKubeVersionSatisfied bool

	// InstalledRevision is the deployed helm release of the chart, empty when
	// the release has no deployed revision
	InstalledRevision Release

	// LatestFailed is whether the newest revision of the release failed
	LatestFailed bool

	// Target is the chart version selected for the cluster's Kubernetes version
	Target ChartTarget

	// ValuesChanged is whether the values that depend on the ingress class
	// differ from those the deployed release was installed with
	ValuesChanged bool
}

// ChartInstallDecision reports whether a chart should be installed and why
type ChartInstallDecision struct {
	// Err is set when the chart must be installed but cannot be
	Err error

	// Install is whether the chart should be installed
	Install bool

	// Reason describes why the chart is being installed or skipped
	Reason string

	// Version overrides the target version to install, when set
	Version string

	// Warning is whether the reason should be surfaced as a warning
	Warning bool
}

// kubernetesUpgradeHint tells the operator how to upgrade Kubernetes: with
// scheduler-k3s:upgrade on a dokku-managed k3s cluster, and with the
// cluster's own tooling otherwise
func kubernetesUpgradeHint(externalCluster bool) string {
	if externalCluster {
		return "Upgrade Kubernetes on every node"
	}
	return "Run 'dokku scheduler-k3s:upgrade' to upgrade k3s on every node"
}

// chartInstallDecision reports whether a chart should be installed, and why.
// A chart is installed at the newest version that supports the cluster's
// Kubernetes version, and a deployed release is never downgraded unless the
// chart is forced with AllowDowngrade. A forced chart deployed at a newer
// version is reinstalled at that version when it supports the cluster. A
// release whose newest revision failed is reinstalled even at the target. A
// deployed release whose chart version is unknown is an error, even when the
// chart is forced, as the upgrade hooks it needs cannot be chosen.
func chartInstallDecision(input ChartInstallDecisionInput) ChartInstallDecision {
	if input.Disabled {
		return ChartInstallDecision{Install: false, Reason: "Skipping chart: disabled"}
	}

	if !chartSelectedByIngressClass(input.Chart, input.IngressClass) {
		return ChartInstallDecision{Install: false, Reason: "Skipping chart due to ingress-class mismatch"}
	}

	installed := input.InstalledRevision.Name != ""
	if installed && input.InstalledRevision.Version == "" {
		return ChartInstallDecision{
			Install: false,
			Err:     unknownInstalledVersionError(input.Chart, input.InstalledRevision),
		}
	}

	forced := input.ForceInstall || slices.Contains(input.ForceChartNames, input.Chart.ReleaseName)
	if !input.Target.Compatible() {
		if installed && !forced {
			return ChartInstallDecision{
				Install: false,
				Reason:  fmt.Sprintf("Skipping chart: no version is compatible with Kubernetes %s, leaving installed %s", input.Target.ClusterVersion, input.InstalledRevision.Version),
				Warning: true,
			}
		}

		return ChartInstallDecision{
			Install: false,
			Err:     fmt.Errorf("Chart %s requires Kubernetes %s, but the cluster runs %s. %s before installing it", input.Chart.ReleaseName, input.Target.LowestKubeVersion, input.Target.ClusterVersion, kubernetesUpgradeHint(input.ExternalCluster)),
		}
	}

	if forced && installed {
		if comparison, err := compareChartVersions(input.InstalledRevision.Version, input.Target.Version); err == nil && comparison > 0 {
			if input.AllowDowngrade {
				return ChartInstallDecision{
					Install: true,
					Reason:  fmt.Sprintf("Force downgrading chart from %s to %s", input.InstalledRevision.Version, input.Target.Version),
				}
			}

			if input.InstalledKubeVersionSatisfied {
				return ChartInstallDecision{
					Install: true,
					Reason:  fmt.Sprintf("Force reinstalling chart at installed version %s, which is newer than target %s", input.InstalledRevision.Version, input.Target.Version),
					Version: input.InstalledRevision.Version,
				}
			}

			return ChartInstallDecision{
				Install: false,
				Err:     fmt.Errorf("Chart %s is installed at %s, which requires Kubernetes %s, but the cluster runs %s. %s, or pass --allow-downgrade to install %s", input.Chart.ReleaseName, input.InstalledRevision.Version, input.InstalledKubeVersion, input.Target.ClusterVersion, kubernetesUpgradeHint(input.ExternalCluster), input.Target.Version),
			}
		}
	}

	if input.ForceInstall {
		return ChartInstallDecision{Install: true, Reason: fmt.Sprintf("Force installing chart at %s", input.Target.Version)}
	}

	if forced {
		return ChartInstallDecision{Install: true, Reason: fmt.Sprintf("Force installing chart at %s due to flag", input.Target.Version)}
	}

	if !installed {
		return ChartInstallDecision{Install: true, Reason: fmt.Sprintf("Installing missing chart at %s", input.Target.Version)}
	}

	comparison, err := compareChartVersions(input.InstalledRevision.Version, input.Target.Version)
	if err != nil {
		return ChartInstallDecision{
			Install: true,
			Reason:  fmt.Sprintf("Installing chart due to unrecognized installed version %s", input.InstalledRevision.Version),
		}
	}

	if comparison > 0 && input.ValuesChanged {
		return ChartInstallDecision{
			Install: true,
			Reason:  fmt.Sprintf("Reinstalling chart at installed version %s, as the ingress-class changes its values", input.InstalledRevision.Version),
			Version: input.InstalledRevision.Version,
		}
	}

	if comparison > 0 {
		return ChartInstallDecision{
			Install: false,
			Reason:  fmt.Sprintf("Skipping chart: installed version %s is newer than target %s", input.InstalledRevision.Version, input.Target.Version),
		}
	}

	if comparison < 0 {
		return ChartInstallDecision{
			Install: true,
			Reason:  fmt.Sprintf("Installing chart due to version mismatch: %s != %s", input.InstalledRevision.Version, input.Target.Version),
		}
	}

	if input.ValuesChanged {
		return ChartInstallDecision{
			Install: true,
			Reason:  fmt.Sprintf("Reinstalling chart at %s, as the ingress-class changes its values", input.Target.Version),
		}
	}

	if input.LatestFailed {
		return ChartInstallDecision{
			Install: true,
			Reason:  fmt.Sprintf("Reinstalling chart at %s after a failed helm operation", input.Target.Version),
		}
	}

	return ChartInstallDecision{Install: false, Reason: "Skipping chart: already installed"}
}

// unknownInstalledVersionError explains that a chart's deployed release has
// no known chart version, as helm's stored chart metadata for it is missing,
// and how to recover. Forcing the chart does not help, as the upgrade hooks
// the release needs depend on the version it is upgraded from.
func unknownInstalledVersionError(chart HelmChart, revision Release) error {
	namespace := revision.Namespace
	if namespace == "" {
		namespace = chart.Namespace
	}

	return fmt.Errorf("Chart %s is deployed as release %s in namespace %s, but its installed chart version is unknown as helm's stored chart metadata for the release is missing, so the upgrade hooks it needs cannot be chosen. Passing --force or --charts does not get past this. Roll the release back to a revision whose chart version is known with 'helm -n %s history %s' and 'helm -n %s rollback %s <revision>', or, if no revision has one, uninstall it with 'helm -n %s uninstall %s', which removes its resources, and try again", chart.ReleaseName, revision.Name, namespace, namespace, revision.Name, namespace, revision.Name, namespace, revision.Name)
}

// InstallHelmChartsInput is the input for the installHelmCharts function
type InstallHelmChartsInput struct {
	// AllowDowngrade is whether a forced chart whose deployed version is newer
	// than the target is moved down to the target
	AllowDowngrade bool

	// ChartCache caches the charts planning loads and installs, when set
	ChartCache *chartCache

	// DeferUnavailable is whether a chart that is not installed and has no
	// version supporting the cluster is deferred rather than an error
	DeferUnavailable bool

	// ForceChartNames is the list of release names to install regardless of state
	ForceChartNames []string

	// ForceInstall is whether every chart should be installed regardless of state
	ForceInstall bool

	// IngressClass is the ingress class configured for the cluster
	IngressClass string

	// LogDecisions is whether the decision for every chart is logged, rather
	// than only skipped charts that warrant a warning
	LogDecisions bool
}

// chartCacheKey identifies a chart version in a chartCache
type chartCacheKey struct {
	// ChartPath is the name of the chart within its repository
	ChartPath string

	// RepoURL is the chart repository
	RepoURL string

	// Version is the chart version without a leading v
	Version string
}

// chartCache holds the charts a run has loaded, so that charts loaded during
// validation are installed later without downloading them again
type chartCache struct {
	// charts are the loaded charts
	charts map[chartCacheKey]*helmchart.Chart

	// frozen is whether a load that misses the cache is warned about
	frozen bool

	// mu guards charts and frozen
	mu sync.Mutex

	// warn receives the warning given for a miss after Freeze
	warn func(message string)
}

// newChartCache returns an empty chart cache
func newChartCache() *chartCache {
	return &chartCache{
		charts: map[chartCacheKey]*helmchart.Chart{},
		warn:   common.LogWarn,
	}
}

// Freeze makes every later cache miss log a warning that the live chart plan
// differs from the preflight
func (c *chartCache) Freeze() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.frozen = true
}

// Load returns the cached chart at a version, calling load and storing its
// result on a miss
func (c *chartCache) Load(chart HelmChart, version string, load func(chart HelmChart, version string) (*helmchart.Chart, error)) (*helmchart.Chart, error) {
	key := chartCacheKey{ChartPath: chart.ChartPath, RepoURL: chart.RepoURL, Version: strings.TrimPrefix(version, "v")}
	c.mu.Lock()
	cached, ok := c.charts[key]
	frozen := c.frozen
	c.mu.Unlock()
	if ok {
		return cached, nil
	}

	if frozen && c.warn != nil {
		c.warn(fmt.Sprintf("Downloading %s@%s, as the live chart plan differs from the preflight", chart.ReleaseName, version))
	}

	loaded, err := load(chart, version)
	if err != nil {
		return nil, err
	}

	c.mu.Lock()
	c.charts[key] = loaded
	c.mu.Unlock()
	return loaded, nil
}

// Has reports whether a chart version is cached
func (c *chartCache) Has(chart HelmChart, version string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.charts[chartCacheKey{ChartPath: chart.ChartPath, RepoURL: chart.RepoURL, Version: strings.TrimPrefix(version, "v")}]
	return ok
}

// chartPlanSources are the cluster-backed lookups chart planning uses
type chartPlanSources struct {
	// Enabled returns whether a chart is enabled, given its deployed revision
	Enabled func(chart HelmChart, deployedRevision Release) (ChartEnabledState, error)

	// LoadChart downloads a chart at a version without installing it
	LoadChart func(chart HelmChart, version string) (*helmchart.Chart, error)

	// PendingHooks returns the pending post-upgrade hooks of a release
	PendingHooks func(releaseName string) ([]string, error)

	// ReleaseState returns the deployed and newest revisions of a chart's release
	ReleaseState func(chart HelmChart) (ReleaseState, error)
}

// remoteChartLoader returns a function that downloads a chart at a version
func remoteChartLoader(ctx context.Context) func(chart HelmChart, version string) (*helmchart.Chart, error) {
	return func(chart HelmChart, version string) (*helmchart.Chart, error) {
		return loadRemoteChart(ctx, ChartInput{
			ChartPath: chart.ChartPath,
			RepoURL:   chart.RepoURL,
			Version:   version,
		})
	}
}

// cachedChartLoader returns a function that loads charts through cache with
// load, or load itself when cache is nil
func cachedChartLoader(cache *chartCache, load func(chart HelmChart, version string) (*helmchart.Chart, error)) func(chart HelmChart, version string) (*helmchart.Chart, error) {
	if cache == nil {
		return load
	}
	return func(chart HelmChart, version string) (*helmchart.Chart, error) {
		return cache.Load(chart, version, load)
	}
}

// runChartCache returns the chart cache a chart install run loads charts
// through: cache when it is set, and otherwise a fresh cache that is not
// frozen, so that the charts planning loads are installed without
// downloading them again after the run has started changing the cluster
func runChartCache(cache *chartCache) *chartCache {
	if cache != nil {
		return cache
	}
	return newChartCache()
}

// newChartPlanSources builds the lookups chart planning uses, sharing one helm
// agent per namespace, and loading charts through cache when it is set
func newChartPlanSources(ctx context.Context, cache *chartCache) chartPlanSources {
	helmAgents := map[string]*HelmAgent{}
	helmAgentFor := func(namespace string) (*HelmAgent, error) {
		if helmAgent, ok := helmAgents[namespace]; ok {
			return helmAgent, nil
		}

		helmAgent, err := NewHelmAgent(namespace, DeployLogPrinter)
		if err != nil {
			return nil, fmt.Errorf("Error creating helm agent: %w", err)
		}
		helmAgents[namespace] = helmAgent
		return helmAgent, nil
	}

	return chartPlanSources{
		Enabled:      chartEnabled,
		LoadChart:    cachedChartLoader(cache, remoteChartLoader(ctx)),
		PendingHooks: readChartPendingHooks,
		ReleaseState: func(chart HelmChart) (ReleaseState, error) {
			helmAgent, err := helmAgentFor(chart.Namespace)
			if err != nil {
				return ReleaseState{}, err
			}
			return helmAgent.ReleaseState(chart.ReleaseName)
		},
	}
}

// installHelmCharts installs every chart that preflight decides to install.
// Preflight runs against the whole chart list before the cluster is changed,
// so a chart that cannot be installed stops the run before any chart moves.
// Post-upgrade hooks left pending by an earlier run are replayed after
// preflight passes and before any chart is installed, and the hook preflights
// of a chart with such a hook run right after the replay. The ingress chart that
// ingress-class does not select is uninstalled once the selected one is
// deployed, even when the selected chart is already at its target.
func installHelmCharts(ctx context.Context, clientset KubernetesClient, input InstallHelmChartsInput) error {
	clusterVersion, err := clientset.GetLowestNodeVersion(ctx, GetLowestNodeVersionInput{})
	if err != nil {
		return fmt.Errorf("Unable to get the cluster's Kubernetes version: %w", err)
	}

	sources := newChartPlanSources(ctx, runChartCache(input.ChartCache))
	err = checkIngressPreflight(ctx, clientset, checkIngressPreflightInput{ClusterVersion: clusterVersion, IngressClass: input.IngressClass, RerunCommand: "dokku scheduler-k3s:ensure-charts"}, sources)
	if err != nil {
		return fmt.Errorf("Chart preflight failed:\n%w", err)
	}

	planInput := PlanChartInstallsInput{
		AllowDowngrade:   input.AllowDowngrade,
		Charts:           HelmCharts,
		Clientset:        clientset,
		ClusterVersion:   clusterVersion,
		DeferUnavailable: input.DeferUnavailable,
		Enabled:          sources.Enabled,
		ExternalCluster:  !isK3sKubernetes(),
		ForceChartNames:  input.ForceChartNames,
		ForceInstall:     input.ForceInstall,
		IngressClass:     input.IngressClass,
		LoadChart:        sources.LoadChart,
		PendingHooks:     sources.PendingHooks,
		ReleaseState:     sources.ReleaseState,
		Values: func(chart HelmChart) (map[string]interface{}, error) {
			return chartValues(chart, input.IngressClass)
		},
		Log: func(chart HelmChart, decision ChartInstallDecision) {
			if decision.Err != nil {
				return
			}

			message := fmt.Sprintf("%s: %s", chart.ReleaseName, decision.Reason)
			if decision.Warning {
				common.LogWarn(message)
			} else if input.LogDecisions {
				common.LogVerbose(message)
			}
		},
	}
	plans, err := planChartInstalls(ctx, planInput)
	if err != nil {
		return fmt.Errorf("Chart preflight failed:\n%w", err)
	}

	replacement, err := unplannedIngressReplacement(planInput, plans)
	if err != nil {
		return fmt.Errorf("Chart preflight failed:\n%w", err)
	}

	err = replayPendingChartHooks(ctx, clientset, replayPendingChartHooksInput{
		Charts:            HelmCharts,
		Enabled:           sources.Enabled,
		ForceChartNames:   input.ForceChartNames,
		ForceInstall:      input.ForceInstall,
		Hooks:             ChartHooks,
		IngressClass:      input.IngressClass,
		ReadPendingHooks:  sources.PendingHooks,
		ReleaseState:      sources.ReleaseState,
		WritePendingHooks: writeChartPendingHooks,
	})
	if err != nil {
		return err
	}

	if err := runDeferredChartPreflights(ctx, clientset, plans); err != nil {
		return fmt.Errorf("Chart preflight failed:\n%w", err)
	}

	operations := newGatewayOperations(clientset)
	ingressChanged := traefikGatewayChanged(plans)
	if replacement != nil {
		for _, replaced := range replacement.Replaced {
			if err := uninstallReplacedIngressChart(ctx, clientset, operations, replaced, replacement.Selected); err != nil {
				return err
			}
			ingressChanged = true
		}
	}

	for _, plan := range plans {
		for _, replaced := range plan.ReplacesCharts {
			if err := uninstallReplacedIngressChart(ctx, clientset, operations, replaced, plan.Chart); err != nil {
				return err
			}
			ingressChanged = true
		}

		if err := installHelmChart(ctx, clientset, plan, sources.LoadChart); err != nil {
			return err
		}
	}

	if err := reconcileGateway(ctx, operations, input.IngressClass); err != nil {
		return err
	}
	if ingressChanged {
		common.LogWarn(fmt.Sprintf("Apps must be redeployed to pick up the %s ingress class", input.IngressClass))
	}
	return nil
}

// checkIngressPreflightInput is the input for checkIngressPreflight
type checkIngressPreflightInput struct {
	// ClusterVersion is the lowest Kubernetes version running in the cluster
	ClusterVersion string

	// IngressClass is the ingress class configured for the cluster
	IngressClass string

	// RerunCommand is the command to run again once the Gateway API CRDs are
	// installed
	RerunCommand string
}

// checkIngressPreflight checks that the cluster can serve the ingress class,
// waiting for the Gateway API CRDs it needs while k3s installs them, and that
// the releases dokku installs alongside the charts are not pending
func checkIngressPreflight(ctx context.Context, clientset KubernetesClient, input checkIngressPreflightInput, sources chartPlanSources) error {
	err := checkGatewayRequirements(GatewayRequirementsInput{
		Charts:         HelmCharts,
		ClusterVersion: input.ClusterVersion,
		Enabled: func(chart HelmChart) (bool, error) {
			state, err := sources.ReleaseState(chart)
			if err != nil {
				return false, fmt.Errorf("Unable to get release state for %s: %w", chart.ReleaseName, err)
			}
			enabledState, err := sources.Enabled(chart, state.Deployed)
			return enabledState.Enabled, err
		},
		ExternalCluster: !isK3sKubernetes(),
		IngressClass:    input.IngressClass,
		ServedKinds: func() (map[string]bool, error) {
			if !isK3sKubernetes() {
				return servedGatewayKinds(clientset)
			}
			wait := newGatewayWaitInput(ctx, clientset, input.IngressClass)
			wait.RerunCommand = input.RerunCommand
			return servedOrInstallingKinds(ctx, wait)
		},
	})
	return errors.Join(err, checkIngressReleases(input.IngressClass, helmReleaseState))
}

const (
	// loadBalancersGoneInterval is how often an uninstalled ingress chart's
	// LoadBalancer Services are checked for
	loadBalancersGoneInterval = 2 * time.Second

	// loadBalancersGoneTimeout is how long an uninstalled ingress chart's
	// LoadBalancer Services may take to go
	loadBalancersGoneTimeout = 5 * time.Minute
)

// uninstallReplacedIngressChart uninstalls the ingress chart that ingress-class
// no longer selects along with its Gateway, clears its pending post-upgrade
// hooks, and waits until its LoadBalancer Services are gone, so that the
// selected ingress chart can bind the same ports
func uninstallReplacedIngressChart(ctx context.Context, clientset KubernetesClient, operations GatewayOperations, replaced HelmChart, selected HelmChart) error {
	common.LogInfo1(fmt.Sprintf("Uninstalling chart %s, as ingress-class selects %s", replaced.ReleaseName, selected.ReleaseName))
	if err := removeReplacedGateway(ctx, operations, replaced); err != nil {
		return err
	}

	helmAgent, err := NewHelmAgent(replaced.Namespace, DeployLogPrinter)
	if err != nil {
		return fmt.Errorf("Error creating helm agent: %w", err)
	}

	if err := helmAgent.UninstallChart(replaced.ReleaseName); err != nil {
		return fmt.Errorf("Error uninstalling chart %s: %w", replaced.ReleaseName, err)
	}

	if err := writeChartPendingHooks(replaced.ReleaseName, nil); err != nil {
		return err
	}

	if err := waitForLoadBalancersGone(ctx, clientset, replaced.Namespace, loadBalancersGoneInterval, loadBalancersGoneTimeout); err != nil {
		return fmt.Errorf("Error waiting for chart %s to be removed: %w", replaced.ReleaseName, err)
	}
	return nil
}

// waitForLoadBalancersGone polls until no Service of type LoadBalancer is left
// in namespace, or the timeout passes
func waitForLoadBalancersGone(ctx context.Context, clientset KubernetesClient, namespace string, interval time.Duration, timeout time.Duration) error {
	remaining := []string{}
	err := wait.PollUntilContextTimeout(ctx, interval, timeout, true, func(ctx context.Context) (bool, error) {
		services, err := clientset.ListServices(ctx, ListServicesInput{Namespace: namespace})
		if err != nil {
			return false, err
		}

		remaining = []string{}
		for _, service := range services {
			if service.Spec.Type == corev1.ServiceTypeLoadBalancer {
				remaining = append(remaining, service.Name)
			}
		}
		return len(remaining) == 0, nil
	})
	if err != nil {
		return fmt.Errorf("LoadBalancer Services in namespace %s were not removed, remaining %s: %w", namespace, strings.Join(remaining, ", "), err)
	}
	return nil
}

// replayPendingChartHooksInput is the input for replayPendingChartHooks
type replayPendingChartHooksInput struct {
	// Charts are the charts whose pending hooks are considered, in order
	Charts []HelmChart

	// Enabled returns whether a chart is enabled, given its deployed revision
	Enabled func(chart HelmChart, deployedRevision Release) (ChartEnabledState, error)

	// ForceChartNames are the release names named with --charts, whose
	// pending hooks are dropped
	ForceChartNames []string

	// ForceInstall is whether every chart is forced, which drops the pending
	// hooks of charts that are disabled or not selected by ingress-class
	ForceInstall bool

	// Hooks are the registered chart hooks, keyed by release name
	Hooks map[string][]ChartHook

	// IngressClass is the ingress class configured for the cluster
	IngressClass string

	// ReadPendingHooks returns the pending post-upgrade hooks of a release
	ReadPendingHooks func(releaseName string) ([]string, error)

	// ReleaseState returns the deployed and newest revisions of a chart's release
	ReleaseState func(chart HelmChart) (ReleaseState, error)

	// WritePendingHooks stores the pending post-upgrade hooks of a release
	WritePendingHooks func(releaseName string, entries []string) error
}

// replayPendingChartHooks runs the post-upgrade hooks an earlier run recorded
// but did not finish, once the deployed revision has reached each hook's
// version. A replay failure stops the run and keeps the entry for the next
// run, while an entry without a registered hook or deployed revision is
// dropped with a warning, even for a chart whose hooks would otherwise be
// held. The hooks of a chart that is disabled or not
// selected by ingress-class are kept without running, and the hooks of a
// chart named with --charts are dropped, as decided by
// pendingHookReleaseAction.
func replayPendingChartHooks(ctx context.Context, clientset KubernetesClient, input replayPendingChartHooksInput) error {
	for _, chart := range input.Charts {
		entries, err := input.ReadPendingHooks(chart.ReleaseName)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			continue
		}

		state, err := input.ReleaseState(chart)
		if err != nil {
			return fmt.Errorf("Unable to get release state for %s: %w", chart.ReleaseName, err)
		}

		if state.Deployed.Name == "" {
			common.LogWarn(fmt.Sprintf("Dropping pending post-upgrade hooks %s@%s: the release has no deployed revision", chart.ReleaseName, strings.Join(entries, ", ")))
			if err := input.WritePendingHooks(chart.ReleaseName, nil); err != nil {
				return err
			}
			continue
		}

		enabledState, err := input.Enabled(chart, state.Deployed)
		if err != nil {
			return err
		}

		named := slices.Contains(input.ForceChartNames, chart.ReleaseName)
		action, reason := pendingHookReleaseAction(named, input.ForceInstall, enabledState.Enabled, chartSelectedByIngressClass(chart, input.IngressClass))
		switch action {
		case PendingHookDrop:
			common.LogWarn(fmt.Sprintf("Dropping pending post-upgrade hooks %s@%s: %s", chart.ReleaseName, strings.Join(entries, ", "), reason))
			if err := input.WritePendingHooks(chart.ReleaseName, nil); err != nil {
				return err
			}
			continue
		case PendingHookHold:
			common.LogWarn(fmt.Sprintf("Keeping pending post-upgrade hooks %s@%s without running them, as %s. Pass '--charts %s' to scheduler-k3s:ensure-charts to drop them", chart.ReleaseName, strings.Join(entries, ", "), reason, chart.ReleaseName))
			continue
		}

		decisions := pendingHookActions(
			map[string][]string{chart.ReleaseName: entries},
			input.Hooks,
			map[string]Release{chart.ReleaseName: state.Deployed},
		)

		results := map[string]error{}
		var replayErr error
		for _, decision := range decisions {
			if replayErr != nil {
				break
			}

			switch decision.Action {
			case PendingHookDrop:
				common.LogWarn(fmt.Sprintf("Dropping pending post-upgrade hook %s@%s: %s", chart.ReleaseName, decision.Version, decision.Reason))
				results[decision.Version] = nil
			case PendingHookReplay:
				common.LogVerbose(fmt.Sprintf("Running pending post-upgrade hook %s@%s", chart.ReleaseName, decision.Version))
				err := decision.Hook.PostUpgrade(ctx, clientset, chart, state.Deployed)
				results[decision.Version] = err
				if err != nil {
					replayErr = fmt.Errorf("Error running post-upgrade hook for %s@%s: %w", chart.ReleaseName, decision.Version, err)
				}
			}
		}

		if err := input.WritePendingHooks(chart.ReleaseName, updatePendingHooks(entries, results)); err != nil {
			return err
		}
		if replayErr != nil {
			return replayErr
		}
	}
	return nil
}

// readChartPendingHooks returns the pending post-upgrade hooks of a release
func readChartPendingHooks(releaseName string) ([]string, error) {
	entries, err := common.PropertyListGet("scheduler-k3s", "--global", chartPendingHooksProperty(releaseName))
	if err != nil {
		return nil, fmt.Errorf("Unable to read pending hooks for %s: %w", releaseName, err)
	}
	return entries, nil
}

// runDeferredChartPreflights runs the hook preflights that planning left for
// after the pending post-upgrade hooks are replayed, returning every failure
// together
func runDeferredChartPreflights(ctx context.Context, clientset KubernetesClient, plans []ChartInstallPlan) error {
	errs := []error{}
	for _, plan := range plans {
		if !plan.PreflightAfterReplay {
			continue
		}
		for _, hook := range plan.Hooks {
			if hook.Preflight == nil {
				continue
			}
			if err := hook.Preflight(ctx, clientset, plan.Chart, plan.InstalledRevision); err != nil {
				errs = append(errs, fmt.Errorf("Preflight check for %s@%s failed: %w", plan.Chart.ReleaseName, hook.TargetVersion, err))
			}
		}
	}
	return errors.Join(errs...)
}

// writeChartPendingHooks stores the pending post-upgrade hooks of a release,
// removing the property when none are left
func writeChartPendingHooks(releaseName string, entries []string) error {
	property := chartPendingHooksProperty(releaseName)
	if len(entries) == 0 {
		if err := common.PropertyDelete("scheduler-k3s", "--global", property); err != nil {
			return fmt.Errorf("Unable to clear pending hooks for %s: %w", releaseName, err)
		}
		return nil
	}

	if err := common.PropertyListWrite("scheduler-k3s", "--global", property, entries); err != nil {
		return fmt.Errorf("Unable to record pending hooks for %s: %w", releaseName, err)
	}
	return nil
}

// recordChartPendingHooks adds the target versions of a step's post-upgrade
// hooks to the release's pending hooks before the step's helm upgrade
func recordChartPendingHooks(releaseName string, hooks []ChartHook) error {
	if len(hooks) == 0 {
		return nil
	}

	entries, err := common.PropertyListGet("scheduler-k3s", "--global", chartPendingHooksProperty(releaseName))
	if err != nil {
		return fmt.Errorf("Unable to read pending hooks for %s: %w", releaseName, err)
	}

	versions := []string{}
	for _, hook := range hooks {
		versions = append(versions, hook.TargetVersion)
	}
	return writeChartPendingHooks(releaseName, addPendingHooks(entries, versions))
}

// clearChartPendingHook removes a post-upgrade hook that succeeded from the
// release's pending hooks
func clearChartPendingHook(releaseName string, version string) error {
	entries, err := common.PropertyListGet("scheduler-k3s", "--global", chartPendingHooksProperty(releaseName))
	if err != nil {
		return fmt.Errorf("Unable to read pending hooks for %s: %w", releaseName, err)
	}
	return writeChartPendingHooks(releaseName, updatePendingHooks(entries, map[string]error{version: nil}))
}

// chartValues returns the helm values for a chart before any step transform:
// its values file, its gateway overlay when ingressClass uses the Gateway API,
// the configured vector sinks and its chart-overrides
func chartValues(chart HelmChart, ingressClass string) (map[string]interface{}, error) {
	contents, err := templates.ReadFile(fmt.Sprintf("templates/helm-config/%s.yaml", chart.ReleaseName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("Error reading values file %s: %w", chart.ReleaseName, err)
	}

	values := map[string]interface{}{}
	if len(contents) > 0 {
		err = yaml.Unmarshal(contents, &values)
		if err != nil {
			return nil, fmt.Errorf("Error unmarshalling values file: %w", err)
		}
	}

	if isGatewayClass(ingressClass) {
		overlay, err := chartGatewayOverlay(chart)
		if err != nil {
			return nil, err
		}
		values = chartutil.CoalesceTables(overlay, values)
	}

	if chart.ReleaseName == "vector" && chart.Namespace == "vector" {
		values, err = updateVectorValues(values)
		if err != nil {
			return nil, fmt.Errorf("Error updating vector values: %w", err)
		}
	}

	chartProperties, err := common.PropertyMapGet("scheduler-k3s", "--global", "chart-overrides."+chart.ReleaseName)
	if err != nil {
		return nil, fmt.Errorf("Error getting chart properties: %w", err)
	}
	if err := applyChartOverrides(values, chartProperties); err != nil {
		return nil, err
	}

	return values, nil
}

// maxOverrideIndex is the largest list index a chart override key may use,
// matching the limit helm's --set parser enforces
const maxOverrideIndex = 65536

// overridePathElement is one element of a parsed chart override key: a map
// key, or a list index when IsIndex is set
type overridePathElement struct {
	// Index is the list index, when IsIndex is set
	Index int

	// IsIndex is whether the element is a list index
	IsIndex bool

	// Key is the map key, when IsIndex is not set
	Key string
}

// parseOverrideKey splits a chart override key into its path. Keys use helm's
// --set key grammar: segments are separated by a dot, a backslash escapes the
// next character (so a literal dot is written as \.), and a segment may end
// in one or more [N] list indexes.
func parseOverrideKey(key string) ([]overridePathElement, error) {
	path := []overridePathElement{}
	runes := []rune(key)
	segment := []rune{}
	hasSegment := false
	afterIndex := false

	finishSegment := func() error {
		if !hasSegment {
			return fmt.Errorf("Invalid chart override key %q: empty key segment", key)
		}
		path = append(path, overridePathElement{Key: string(segment)})
		segment = []rune{}
		hasSegment = false
		return nil
	}

	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case r == '\\':
			if afterIndex {
				return nil, fmt.Errorf("Invalid chart override key %q: expected '.' or '[' after a list index", key)
			}
			if i+1 >= len(runes) {
				return nil, fmt.Errorf("Invalid chart override key %q: trailing escape", key)
			}
			i++
			segment = append(segment, runes[i])
			hasSegment = true
		case r == '.':
			if afterIndex {
				afterIndex = false
				if i+1 >= len(runes) {
					return nil, fmt.Errorf("Invalid chart override key %q: empty key segment", key)
				}
				continue
			}
			if err := finishSegment(); err != nil {
				return nil, err
			}
			if i+1 >= len(runes) {
				return nil, fmt.Errorf("Invalid chart override key %q: empty key segment", key)
			}
		case r == '[':
			if !afterIndex {
				if err := finishSegment(); err != nil {
					return nil, err
				}
			}
			end := i + 1
			for end < len(runes) && runes[end] != ']' {
				end++
			}
			if end >= len(runes) {
				return nil, fmt.Errorf("Invalid chart override key %q: unterminated list index", key)
			}
			index, err := strconv.Atoi(string(runes[i+1 : end]))
			if err != nil || index < 0 {
				return nil, fmt.Errorf("Invalid chart override key %q: invalid list index %q", key, string(runes[i+1:end]))
			}
			if index > maxOverrideIndex {
				return nil, fmt.Errorf("Invalid chart override key %q: list index %d is larger than %d", key, index, maxOverrideIndex)
			}
			path = append(path, overridePathElement{Index: index, IsIndex: true})
			afterIndex = true
			i = end
		default:
			if afterIndex {
				return nil, fmt.Errorf("Invalid chart override key %q: expected '.' or '[' after a list index", key)
			}
			segment = append(segment, r)
			hasSegment = true
		}
	}

	if !afterIndex {
		if err := finishSegment(); err != nil {
			return nil, err
		}
	}

	return path, nil
}

// typedOverrideValue types a chart override value. A value that is entirely
// one double-quoted string is unquoted and kept a string. Otherwise the value
// is typed as helm's --set parser types a single value: true, false and null
// in any case, 0, and base-10 integers that do not start with 0 become typed
// values, and anything else is kept verbatim as a string.
func typedOverrideValue(value string) interface{} {
	if len(value) >= 2 && strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`) {
		if unquoted, err := strconv.Unquote(value); err == nil {
			return unquoted
		}
	}

	if strings.EqualFold(value, "true") {
		return true
	}
	if strings.EqualFold(value, "false") {
		return false
	}
	if strings.EqualFold(value, "null") {
		return nil
	}
	if value == "0" {
		return int64(0)
	}
	if len(value) != 0 && value[0] != '0' {
		if parsed, err := strconv.ParseInt(value, 10, 64); err == nil {
			return parsed
		}
	}

	return value
}

// setOverridePath sets value at path within current, creating maps and
// growing lists as needed, and returns the updated container
func setOverridePath(current interface{}, path []overridePathElement, value interface{}) interface{} {
	if len(path) == 0 {
		return value
	}

	element := path[0]
	if element.IsIndex {
		list, ok := current.([]interface{})
		if !ok {
			list = []interface{}{}
		}
		for len(list) <= element.Index {
			list = append(list, nil)
		}
		list[element.Index] = setOverridePath(list[element.Index], path[1:], value)
		return list
	}

	values, ok := current.(map[string]interface{})
	if !ok {
		values = map[string]interface{}{}
	}
	values[element.Key] = setOverridePath(values[element.Key], path[1:], value)
	return values
}

// setOverride sets a single chart override in values. The key follows helm's
// --set key grammar (see parseOverrideKey), while the value is never parsed
// as --set syntax: it is typed by typedOverrideValue, so commas, braces,
// backslashes and multi-line values are kept verbatim.
func setOverride(values map[string]interface{}, key string, value string) error {
	path, err := parseOverrideKey(key)
	if err != nil {
		return err
	}
	if path[0].IsIndex {
		return fmt.Errorf("Invalid chart override key %q: the key must start with a name", key)
	}

	setOverridePath(values, path, typedOverrideValue(value))
	return nil
}

// overridePathsOverlap reports whether one override path is equal to, or a
// parent of, the other
func overridePathsOverlap(a []overridePathElement, b []overridePathElement) bool {
	shortest := min(len(a), len(b))
	for i := 0; i < shortest; i++ {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// overridePathsShapesDiffer reports whether two override paths share a prefix
// and then disagree on whether the next element is a map key or a list
// index, so that one sets a map where the other sets a list
func overridePathsShapesDiffer(a []overridePathElement, b []overridePathElement) bool {
	shortest := min(len(a), len(b))
	for i := 0; i < shortest; i++ {
		if a[i] == b[i] {
			continue
		}
		return a[i].IsIndex != b[i].IsIndex
	}
	return false
}

// applyChartOverrides sets every chart override in values, in sorted key
// order so the result does not depend on map ordering. Two keys where one is
// the other's parent conflict, as the later one would silently replace or
// extend the earlier one, as do two keys where one sets a map and the other a
// list at the same path. Conflicts are reported as an error naming both keys.
func applyChartOverrides(values map[string]interface{}, overrides map[string]string) error {
	keys := make([]string, 0, len(overrides))
	for key := range overrides {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	applied := map[string][]overridePathElement{}
	appliedKeys := []string{}
	for _, key := range keys {
		path, err := parseOverrideKey(key)
		if err != nil {
			return err
		}

		for _, previous := range appliedKeys {
			if overridePathsOverlap(applied[previous], path) {
				return fmt.Errorf("Chart overrides %q and %q conflict, as one sets a parent of the other", previous, key)
			}
			if overridePathsShapesDiffer(applied[previous], path) {
				return fmt.Errorf("Chart overrides %q and %q conflict, as one sets a map and the other a list at the same path", previous, key)
			}
		}

		if err := setOverride(values, key, overrides[key]); err != nil {
			return err
		}
		applied[key] = path
		appliedKeys = append(appliedKeys, key)
	}
	return nil
}

// chartTargetCapped reports whether a chart's target is below its pinned
// version, as it is when the cluster's Kubernetes version does not support the
// pinned version. A forced reinstall at a newer deployed version is not capped.
func chartTargetCapped(chart HelmChart, target ChartTarget) bool {
	if target.Version == chart.Version {
		return false
	}

	comparison, err := compareChartVersions(target.Version, chart.Version)
	if err != nil {
		return false
	}
	return comparison < 0
}

// installHelmChart installs or upgrades a single chart to its planned target,
// stepping through each upgrade hook on the way. When loadChart is set, each
// step's chart is loaded with it rather than located by helm.
func installHelmChart(ctx context.Context, clientset KubernetesClient, plan ChartInstallPlan, loadChart func(chart HelmChart, version string) (*helmchart.Chart, error)) error {
	chart := plan.Chart
	target := plan.Target
	common.LogInfo1(fmt.Sprintf("Installing chart %s@%s", chart.ReleaseName, target.Version))
	if chartTargetCapped(chart, target) {
		common.LogWarn(fmt.Sprintf("Capping %s at %s, as %s@%s requires Kubernetes %s and the cluster runs %s. %s to install it", chart.ReleaseName, target.Version, chart.ReleaseName, chart.Version, chart.KubeVersion, target.ClusterVersion, kubernetesUpgradeHint(!isK3sKubernetes())))
	}

	if chart.CreateNamespace {
		namespace := corev1.Namespace{
			ObjectMeta: metav1.ObjectMeta{
				Name: chart.Namespace,
				Annotations: map[string]string{
					"dokku.com/managed": "true",
				},
				Labels: map[string]string{
					"dokku.com/managed": "true",
				},
			},
		}
		_, err := clientset.CreateNamespace(ctx, CreateNamespaceInput{
			Name: namespace,
		})
		if err != nil {
			return fmt.Errorf("Error creating namespace %s: %w", chart.Namespace, err)
		}
	}

	values, err := chartValues(chart, plan.IngressClass)
	if err != nil {
		return err
	}

	helmAgent, err := NewHelmAgent(chart.Namespace, DeployLogPrinter)
	if err != nil {
		return fmt.Errorf("Error creating helm agent: %w", err)
	}

	timeout := chart.Timeout
	if timeout == "" {
		timeout = defaultChartTimeout
	}
	timeoutDuration, err := time.ParseDuration(timeout)
	if err != nil {
		return fmt.Errorf("Error parsing timeout for chart %s: %w", chart.ReleaseName, err)
	}

	for _, step := range chartUpgradeSteps(plan) {
		for _, hook := range step.PreUpgrade {
			common.LogVerbose(fmt.Sprintf("Running pre-upgrade hook %s@%s", chart.ReleaseName, hook.TargetVersion))
			if err := hook.PreUpgrade(ctx, clientset, chart, plan.InstalledRevision); err != nil {
				return fmt.Errorf("Error running pre-upgrade hook for %s@%s: %w", chart.ReleaseName, hook.TargetVersion, err)
			}
		}

		var loaded *helmchart.Chart
		if loadChart != nil {
			loaded, err = loadChart(chart, step.Version)
			if err != nil {
				return fmt.Errorf("Error loading chart %s@%s: %w", chart.ReleaseName, step.Version, err)
			}
		}

		if step.ApplyCRDs {
			if err := applyChartCRDs(ctx, clientset, chart, step.Version, loaded); err != nil {
				return err
			}
			if err := helmAgent.ResetDiscovery(); err != nil {
				return fmt.Errorf("Error resetting the discovery cache for %s: %w", chart.ReleaseName, err)
			}
		}

		stepValues, err := chartStepValues(chart, values, step)
		if err != nil {
			return fmt.Errorf("Error preparing values for %s@%s: %w", chart.ReleaseName, step.Version, err)
		}

		if isIntermediateStep(step.Version, target.Version) {
			common.LogVerbose(fmt.Sprintf("Upgrading %s to intermediate version %s", chart.ReleaseName, step.Version))
		}

		if err := recordChartPendingHooks(chart.ReleaseName, step.PostUpgrade); err != nil {
			return err
		}

		err = helmAgent.InstallOrUpgradeChart(ctx, ChartInput{
			Chart:       loaded,
			ChartPath:   chart.ChartPath,
			Namespace:   chart.Namespace,
			ReleaseName: chart.ReleaseName,
			RepoURL:     chart.RepoURL,
			Values:      stepValues,
			Version:     step.Version,
			Timeout:     timeoutDuration,
			Wait:        true,
		})
		if err != nil {
			return fmt.Errorf("Error installing chart %s at version %s: %w", chart.ChartPath, step.Version, err)
		}

		for _, hook := range step.PostUpgrade {
			common.LogVerbose(fmt.Sprintf("Running post-upgrade hook %s@%s", chart.ReleaseName, hook.TargetVersion))
			if err := hook.PostUpgrade(ctx, clientset, chart, plan.InstalledRevision); err != nil {
				return fmt.Errorf("Error running post-upgrade hook for %s@%s: %w", chart.ReleaseName, hook.TargetVersion, err)
			}
			if err := clearChartPendingHook(chart.ReleaseName, hook.TargetVersion); err != nil {
				return err
			}
		}
	}

	return nil
}

// applyChartCRDs server-side applies the CRDs a chart ships at a version, as
// helm never updates the CRDs of an installed release. The chart is
// downloaded unless an already loaded chart is given. It returns once the
// cluster serves the CRDs, as helm only waits for CRDs it creates itself.
func applyChartCRDs(ctx context.Context, clientset KubernetesClient, chart HelmChart, version string, loaded *helmchart.Chart) error {
	common.LogVerbose(fmt.Sprintf("Applying CRDs for %s@%s", chart.ReleaseName, version))
	if loaded == nil {
		var err error
		loaded, err = loadRemoteChart(ctx, ChartInput{
			ChartPath: chart.ChartPath,
			RepoURL:   chart.RepoURL,
			Version:   version,
		})
		if err != nil {
			return fmt.Errorf("Error loading chart %s@%s: %w", chart.ReleaseName, version, err)
		}
	}

	files := [][]byte{}
	for _, crd := range loaded.CRDObjects() {
		files = append(files, crd.File.Data)
	}

	crds, err := parseCRDDocuments(files)
	if err != nil {
		return fmt.Errorf("Error parsing CRDs for %s@%s: %w", chart.ReleaseName, version, err)
	}
	crds = filterCRDGroups(crds, chart.CRDGroups)

	if err := clientset.ApplyCRDs(ctx, ApplyCRDsInput{CRDs: crds, FieldManager: "dokku"}); err != nil {
		return fmt.Errorf("Error applying CRDs for %s@%s: %w", chart.ReleaseName, version, err)
	}
	if len(crds) == 0 {
		return nil
	}
	if err := waitForServedCRDs(ctx, clientset.Client.Discovery(), crds, time.Second, time.Minute); err != nil {
		return fmt.Errorf("Error waiting for the CRDs of %s@%s: %w", chart.ReleaseName, version, err)
	}
	return nil
}

const (
	// kubernetesLogsTransform is the base transform enriching every container log event
	kubernetesLogsTransform = "kubernetes_container_logs"

	// kubernetesRouterTransform splits container logs into cron and non-cron branches
	kubernetesRouterTransform = "kubernetes_router"

	// kubernetesCronRemapTransform flattens cron metadata onto the event
	kubernetesCronRemapTransform = "kubernetes_cron_remap"

	// kubernetesDefaultSink is the console sink shipped in the base values file
	kubernetesDefaultSink = "default_global_sink"

	// kubernetesGlobalSink receives non-cron logs when a vector-sink is configured
	kubernetesGlobalSink = "kubernetes_global_sink"

	// kubernetesCronSink receives cron task logs when a vector-cron-sink is configured
	kubernetesCronSink = "kubernetes_cron_sink"
)

// kubernetesCronRouteTransforms returns the route and remap pair that splits
// container logs into cron and non-cron branches.
//
// Cron pods are labelled app.kubernetes.io/name=cron. The raw cron id exceeds
// the Kubernetes label length cap, so it lives in an annotation and is
// flattened onto the event here - vector drops any event whose sink template
// references a missing field.
func kubernetesCronRouteTransforms() map[string]interface{} {
	return map[string]interface{}{
		kubernetesRouterTransform: map[string]interface{}{
			"type":              "route",
			"inputs":            []string{kubernetesLogsTransform},
			"reroute_unmatched": true,
			"route": map[string]interface{}{
				logs.CronRouteName: map[string]interface{}{
					"type":   "vrl",
					"source": `.kubernetes.pod_labels."app.kubernetes.io/name" == "cron"`,
				},
			},
		},
		kubernetesCronRemapTransform: map[string]interface{}{
			"type":   "remap",
			"inputs": []string{kubernetesRouterTransform + "." + logs.CronRouteName},
			"source": ".dokku_app = to_string(.kubernetes.pod_labels.\"app.kubernetes.io/part-of\") ?? \"\"\n" +
				".dokku_cron_id = to_string(.kubernetes.pod_annotations.\"dokku.com/cron-id\") ?? \"\"",
		},
	}
}

// updateVectorValues layers the configured log sinks onto the vector chart
// values. Sinks and transforms from the base values file are preserved unless
// they are explicitly superseded, so unrelated components such as the
// prometheus exporter keep working.
func updateVectorValues(values map[string]interface{}) (map[string]interface{}, error) {
	sinkValue := common.PropertyGet("logs", "--global", "vector-sink")
	cronSinkValue := common.PropertyGet("logs", "--global", "vector-cron-sink")

	sink, sinkValue := parseGlobalVectorSink("vector-sink", sinkValue, []string{kubernetesLogsTransform})
	cronSink, cronSinkValue := parseGlobalVectorSink("vector-cron-sink", cronSinkValue, []string{kubernetesCronRemapTransform})
	if sinkValue == "" && cronSinkValue == "" {
		return values, nil
	}

	customConfig, ok := values["customConfig"].(map[string]interface{})
	if !ok {
		return values, errors.New("Missing or invalid customConfig in vector chart values")
	}

	sinks, ok := customConfig["sinks"].(map[string]interface{})
	if !ok {
		sinks = map[string]interface{}{}
	}

	// a configured sink supersedes the console sink from the base values;
	// without one, the console sink remains the destination for non-cron logs
	nonCronSinkID := kubernetesDefaultSink
	if sinkValue != "" {
		nonCronSinkID = kubernetesGlobalSink
		delete(sinks, kubernetesDefaultSink)

		// stored as a plain map so that later lookups, and the yaml encoder,
		// see the same shape as the sinks parsed from the base values file
		sinks[kubernetesGlobalSink] = map[string]interface{}(sink)
	}

	if cronSinkValue != "" {
		transforms, ok := customConfig["transforms"].(map[string]interface{})
		if !ok {
			transforms = map[string]interface{}{}
		}
		for id, transform := range kubernetesCronRouteTransforms() {
			transforms[id] = transform
		}
		customConfig["transforms"] = transforms

		sinks[kubernetesCronSink] = map[string]interface{}(cronSink)

		// cron logs are routed away from the non-cron sink so that each event
		// lands in exactly one destination
		nonCronSink, ok := sinks[nonCronSinkID].(map[string]interface{})
		if !ok {
			return values, fmt.Errorf("Missing or invalid %s sink in vector chart values", nonCronSinkID)
		}
		nonCronSink["inputs"] = []string{kubernetesRouterTransform + "._unmatched"}
		sinks[nonCronSinkID] = nonCronSink
	}

	customConfig["sinks"] = sinks
	values["customConfig"] = customConfig

	return values, nil
}

// parseGlobalVectorSink parses a global sink value for the vector chart. A
// value that no longer parses is skipped with a value-free warning, and an
// empty value is returned in its place.
func parseGlobalVectorSink(key string, value string, inputs []string) (logs.VectorSink, string) {
	if value == "" {
		return nil, ""
	}

	sink, err := logs.SinkValueToConfig(logs.SinkValueToConfigInput{
		SinkValue: value,
		Inputs:    inputs,
	})
	if err != nil {
		common.LogWarn(fmt.Sprintf("Skipping %s for --global, the stored value could not be parsed; set it again with logs:set", key))
		return nil, ""
	}

	return sink, value
}

func installHelperCommands(ctx context.Context) error {
	urls := map[string]string{
		"kubectx": "https://github.com/ahmetb/kubectx/releases/latest/download/kubectx",
		"kubens":  "https://github.com/ahmetb/kubectx/releases/latest/download/kubens",
	}

	for binaryName, url := range urls {
		err := downloadToFile(ctx, DownloadToFileInput{
			Description: binaryName,
			URL:         url,
			Filename:    filepath.Join("/usr/local/bin", binaryName),
			GroupName:   "root",
			Mode:        os.FileMode(0755),
			Username:    "root",
		})
		if err != nil {
			return err
		}
	}

	return installHelm(ctx)
}

func installHelm(ctx context.Context) error {
	f, err := os.CreateTemp("", "sample")
	if err != nil {
		return fmt.Errorf("Unable to create temporary file for helm installer: %w", err)
	}
	defer os.Remove(f.Name())

	if err := f.Close(); err != nil {
		return fmt.Errorf("Unable to close helm installer file: %w", err)
	}

	err = downloadToFile(ctx, DownloadToFileInput{
		Description: "helm installer",
		URL:         "https://raw.githubusercontent.com/helm/helm/main/scripts/get-helm-3",
		Filename:    f.Name(),
		Mode:        os.FileMode(0755),
	})
	if err != nil {
		return err
	}

	common.LogInfo2Quiet("Running helm installer")
	err = retryExecCommand(ctx, "run helm installer", common.ExecCommandInput{
		Command:     f.Name(),
		StreamStdio: true,
	})
	if err != nil {
		return fmt.Errorf("Unable to call helm installer command: %w", err)
	}

	return nil
}

// isKubernetesAvailable returns an error if kubernetes api is not available
func isKubernetesAvailable() error {
	client, err := NewKubernetesClient()
	if err != nil {
		return fmt.Errorf("Error creating kubernetes client: %w", err)
	}

	if err := client.Ping(); err != nil {
		return fmt.Errorf("Error pinging kubernetes: %w", err)
	}

	return nil
}

// isK3sInstalled returns an error if k3s is not installed
func isK3sInstalled() error {
	if !common.FileExists("/usr/local/bin/k3s") {
		return fmt.Errorf("k3s binary is not available")
	}

	if !common.FileExists(getComputedKubeconfigPath()) {
		return fmt.Errorf("k3s kubeconfig is not available")
	}

	return nil
}

// isK3sKubernetes returns true if the current kubernetes cluster is configured to be k3s
func isK3sKubernetes() bool {
	return getComputedKubeconfigPath() == KubeConfigPath
}

func isPodReady(ctx context.Context, clientset KubernetesClient, podName, namespace string) wait.ConditionWithContextFunc {
	return func(ctx context.Context) (bool, error) {
		pod, err := clientset.GetPod(ctx, GetPodInput{
			Name:      podName,
			Namespace: namespace,
		})
		if err != nil {
			return false, err
		}

		switch pod.Status.Phase {
		case v1.PodRunning:
			return true, nil
		case v1.PodFailed, v1.PodSucceeded:
			return false, conditions.ErrPodCompleted
		}
		return false, nil
	}
}

// waitForPodBySelectorCompleted polls the first pod matching the input
// selector until it reaches a terminal phase (PodSucceeded / PodFailed) or
// the timeout elapses. Used after a Follow=true StreamLogs returns, to
// handle the kubelet -> apiserver phase propagation delay for short-lived
// run pods.
func waitForPodBySelectorCompleted(ctx context.Context, input WaitForPodBySelectorCompletedInput) (v1.Pod, error) {
	pods, err := waitForPodToExist(ctx, WaitForPodToExistInput{
		Clientset:     input.Clientset,
		LabelSelector: input.LabelSelector,
		Namespace:     input.Namespace,
		PodName:       input.PodName,
		RetryCount:    3,
	})
	if err != nil {
		return v1.Pod{}, fmt.Errorf("Error waiting for pod to exist: %w", err)
	}

	if len(pods) == 0 {
		return v1.Pod{}, fmt.Errorf("no pods in %s with selector %s", input.Namespace, input.LabelSelector)
	}

	podName := pods[0].Name
	if input.PodName != "" {
		podName = input.PodName
	}

	timeout := time.Duration(input.Timeout * float64(time.Second))
	var pod v1.Pod
	err = wait.PollUntilContextTimeout(ctx, time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		p, err := input.Clientset.GetPod(ctx, GetPodInput{
			Name:      podName,
			Namespace: input.Namespace,
		})
		if err != nil {
			return false, err
		}
		pod = p
		switch p.Status.Phase {
		case v1.PodSucceeded, v1.PodFailed:
			return true, nil
		}
		return false, nil
	})
	return pod, err
}

// kubernetesNodeToNode converts a kubernetes node to a Node
func kubernetesNodeToNode(node v1.Node) Node {
	roles := []string{}
	if len(node.Labels["kubernetes.io/role"]) > 0 {
		roles = append(roles, node.Labels["kubernetes.io/role"])
	} else {
		for k, v := range node.Labels {
			if strings.HasPrefix(k, "node-role.kubernetes.io/") && v != "" {
				roles = append(roles, strings.TrimPrefix(k, "node-role.kubernetes.io/"))
			}
		}
	}

	sort.Strings(roles)

	ready := false
	for _, condition := range node.Status.Conditions {
		if condition.Type == "Ready" {
			ready = condition.Status == "True"
			break
		}
	}

	remoteHost := ""
	if val, ok := node.Annotations["dokku.com/remote-host"]; ok {
		remoteHost = val
	}

	return Node{
		Name:        node.Name,
		Roles:       roles,
		Ready:       ready,
		RemoteHost:  remoteHost,
		Version:     node.Status.NodeInfo.KubeletVersion,
		Labels:      node.Labels,
		Annotations: node.Annotations,
	}
}

// resolveAllowUnknownHosts decides whether ssh connections to a node may skip host key
// checking. The flag wins, then the annotation cluster:add records on the node. Nodes
// added before the annotation existed keep skipping host key checking, as their removal
// always did and cluster:add may have overridden their node profile's setting.
func resolveAllowUnknownHosts(flag bool, node Node) bool {
	if flag {
		return true
	}

	if value, ok := node.Annotations[InsecureAllowUnknownHostsAnnotation]; ok {
		if parsed, err := strconv.ParseBool(value); err == nil {
			return parsed
		}
	}

	return true
}

// cronIDLabelValue returns the sha1 hex digest of the supplied cron ID,
// used as the dokku.com/cron-hash label/annotation value on cron resources.
// The raw cron ID exceeds Kubernetes' 63-byte label cap for non-trivial
// commands, so we hash it to a fixed 40-character string and keep the
// original in the dokku.com/cron-id annotation for display.
func cronIDLabelValue(cronID string) string {
	sum := sha1.Sum([]byte(cronID))
	return hex.EncodeToString(sum[:])
}

// cronPodSelector returns the label selector matching an app's pods for a cron task
func cronPodSelector(appName string, cronHash string) string {
	return fmt.Sprintf("app.kubernetes.io/part-of=%s,dokku.com/cron-hash=%s", appName, cronHash)
}

// activePods returns the pods that are pending or running
func activePods(pods []corev1.Pod) []corev1.Pod {
	active := []corev1.Pod{}
	for _, pod := range pods {
		if pod.Status.Phase == corev1.PodPending || pod.Status.Phase == corev1.PodRunning {
			active = append(active, pod)
		}
	}

	return active
}

// parseMemoryQuantity parses a docker-compatible memory value into a binary memory quantity
func parseMemoryQuantity(input string) (string, error) {
	bytes, err := common.ParseMemoryBytes(input)
	if err != nil {
		return "", err
	}

	return resource.NewQuantity(bytes, resource.BinarySI).String(), nil
}

func uninstallHelperCommands(ctx context.Context) error {
	errs, _ := errgroup.WithContext(ctx)
	errs.Go(func() error {
		return os.RemoveAll("/usr/local/bin/kubectx")
	})
	errs.Go(func() error {
		return os.RemoveAll("/usr/local/bin/kubens")
	})
	return errs.Wait()
}

func waitForPodBySelectorRunning(ctx context.Context, input WaitForPodBySelectorRunningInput) error {
	pods, err := waitForPodToExist(ctx, WaitForPodToExistInput{
		Clientset:     input.Clientset,
		LabelSelector: input.LabelSelector,
		Namespace:     input.Namespace,
		PodName:       input.PodName,
		RetryCount:    3,
	})
	if err != nil {
		return fmt.Errorf("Error waiting for pod to exist: %w", err)
	}

	if len(pods) == 0 {
		return fmt.Errorf("no pods in %s with selector %s", input.Namespace, input.LabelSelector)
	}

	timeout := time.Duration(input.Timeout * float64(time.Second))
	for _, pod := range pods {
		if input.PodName != "" && pod.Name != input.PodName {
			break
		}

		if err := wait.PollUntilContextTimeout(ctx, time.Second, timeout, false, input.Waiter(ctx, input.Clientset, pod.Name, pod.Namespace)); err != nil {
			print("\n")
			if input.AllowCompletion && errors.Is(err, conditions.ErrPodCompleted) {
				return nil
			}
			return fmt.Errorf("Error waiting for pod %s to be running: %w", pod.Name, err)
		}
		fmt.Printf(".")
	}
	print("\n")
	return nil
}

// waitForNodeToExist polls the node list until the named node appears, the retry count is
// exhausted or the context is done. Each retry waits input.RetryInterval (one second when
// unset), and the last list error is returned when no matching node was ever found.
func waitForNodeToExist(ctx context.Context, input WaitForNodeToExistInput) ([]v1.Node, error) {
	interval := input.RetryInterval
	if interval == 0 {
		interval = 1 * time.Second
	}

	var matchingNodes []v1.Node
	var listErr error
	for i := 0; i < input.RetryCount; i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return matchingNodes, ctx.Err()
			case <-time.After(interval):
			}
		}

		nodes, err := input.Clientset.ListNodes(ctx, ListNodesInput{})
		if err != nil {
			listErr = err
			continue
		}
		listErr = nil

		if input.NodeName == "" {
			return nodes, nil
		}

		for _, node := range nodes {
			if node.Name == input.NodeName {
				matchingNodes = append(matchingNodes, node)
				break
			}
		}
		if len(matchingNodes) > 0 {
			return matchingNodes, nil
		}
	}

	if listErr != nil {
		return matchingNodes, fmt.Errorf("Error listing nodes: %w", listErr)
	}
	return matchingNodes, nil
}

func waitForPodToExist(ctx context.Context, input WaitForPodToExistInput) ([]v1.Pod, error) {
	var pods []v1.Pod
	var err error
	for i := 0; i < input.RetryCount; i++ {
		pods, err = input.Clientset.ListPods(ctx, ListPodsInput{
			Namespace:     input.Namespace,
			LabelSelector: input.LabelSelector,
		})
		if err != nil {
			time.Sleep(1 * time.Second)
		}

		if len(pods) == 0 {
			time.Sleep(1 * time.Second)
			continue
		}

		if input.PodName == "" {
			break
		}

		for _, pod := range pods {
			if pod.Name == input.PodName {
				break
			}
		}
		time.Sleep(1 * time.Second)
	}
	if err != nil {
		return pods, fmt.Errorf("Error listing pods: %w", err)
	}
	return pods, nil
}
