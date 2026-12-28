package ps

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/dokku/plugins/common/shellwords"
	dockeroptions "github.com/dokku/dokku/plugins/docker-options"
)

// appendClearedFormations appends a zero quantity formation for every existing
// process type that was not specified, ensuring cleared process types are both
// persisted and scaled down instead of being silently dropped
func appendClearedFormations(formations FormationSlice, existingFormations FormationSlice) FormationSlice {
	specifiedProcessTypes := map[string]bool{}
	for _, formation := range formations {
		specifiedProcessTypes[formation.ProcessType] = true
	}

	for _, existingFormation := range existingFormations {
		if specifiedProcessTypes[existingFormation.ProcessType] {
			continue
		}

		specifiedProcessTypes[existingFormation.ProcessType] = true
		formations = append(formations, &Formation{
			ProcessType: existingFormation.ProcessType,
			Quantity:    0,
		})
	}

	return formations
}

func canScaleApp(appName string) bool {
	canScale := common.PropertyGetDefault("ps", appName, "can-scale", "true")
	return common.ToBool(canScale)
}

// defaultProcessTuples returns the process tuples an app is created with, scaling
// the web process to one when it is valid for the app and nothing otherwise
func defaultProcessTuples(appName string) ([]string, error) {
	if !hasProcfile(appName) {
		return []string{"web=1"}, nil
	}

	validProcessTypes, err := processesInProcfile(getProcessSpecificProcfilePath(appName))
	if err != nil {
		return []string{}, err
	}

	if !validProcessTypes["web"] {
		return []string{}, nil
	}

	return []string{"web=1"}, nil
}

// deployableFormations returns the formations that schedulers can act on, leaving
// out any process type persisted by an older dokku version that is no longer valid
func deployableFormations(formations FormationSlice) FormationSlice {
	deployable := FormationSlice{}
	for _, formation := range formations {
		if err := common.ValidateProcessType(formation.ProcessType); err != nil {
			if formation.Quantity != 0 {
				common.LogWarn(fmt.Sprintf("Skipping process type: %s", err.Error()))
			}
			continue
		}

		deployable = append(deployable, formation)
	}

	return deployable
}

// envfileExporter returns the merged app environment in envfile format. It is
// a variable so that tests can run without plugn.
var envfileExporter = exportEnvfile

// exportEnvfile fetches the merged app environment via the config-export trigger
func exportEnvfile(appName string) ([]byte, error) {
	result, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "config-export",
		Args:    []string{appName, "false", "true", "envfile"},
	})
	if err != nil {
		return nil, fmt.Errorf("Unable to export config for %s: %w", appName, err)
	}

	return result.StdoutBytes(), nil
}

// getProcfileCommand returns the command for a process type in the specified
// Procfile. A process type that is not defined in the Procfile returns an empty
// command and no error, while a failure to read the Procfile or to compute the
// command returns an error.
func getProcfileCommand(appName string, procfilePath string, processType string, port int) (string, error) {
	if !common.FileExists(procfilePath) {
		return "", errors.New("No procfile found")
	}

	processes, err := processesInProcfile(procfilePath)
	if err != nil {
		return "", err
	}

	if processType == "" || !processes[processType] {
		return "", nil
	}

	envfile, err := envfileExporter(appName)
	if err != nil {
		return "", err
	}

	// write the envfile to a temporary file
	tempFile, err := os.CreateTemp("", "envfile-*.env")
	if err != nil {
		return "", fmt.Errorf("Unable to create temporary envfile: %w", err)
	}
	defer os.Remove(tempFile.Name())
	if _, err := tempFile.Write(envfile); err != nil {
		return "", fmt.Errorf("Unable to write temporary envfile: %w", err)
	}
	if err := tempFile.Close(); err != nil {
		return "", err
	}

	result, err := common.CallExecCommand(common.ExecCommandInput{
		Command: "procfile-util",
		Args:    []string{"show", "--procfile", procfilePath, "--process-type", processType, "--default-port", strconv.Itoa(port), "--env-file", tempFile.Name()},
	})
	if err != nil {
		return "", fmt.Errorf("Error running procfile-util: %s", err)
	}
	if result.ExitCode != 0 {
		return "", fmt.Errorf("Error running procfile-util: %s", result.StderrContents())
	}

	return result.StdoutContents(), nil
}

func getProcfilePath(appName string) string {
	directory := common.GetAppDataDirectory("ps", appName)
	return filepath.Join(directory, "Procfile")
}

func getProcessSpecificProcfilePath(appName string) string {
	existingProcfile := getProcfilePath(appName)
	processSpecificProcfile := fmt.Sprintf("%s.%s", existingProcfile, os.Getenv("DOKKU_PID"))
	if common.FileExists(processSpecificProcfile) {
		return processSpecificProcfile
	}

	return existingProcfile
}

// restartPolicyOption is a stored --restart docker option
type restartPolicyOption struct {
	// option is the docker option as stored
	option string

	// policy is the unquoted value of the option
	policy string
}

// getRestartPolicyOptions returns the app-wide --restart docker options of an
// app for the deploy phase, in stored order
func getRestartPolicyOptions(appName string) ([]restartPolicyOption, error) {
	options, err := dockeroptions.GetDockerOptionsForPhase(appName, "deploy")
	if err != nil {
		return nil, err
	}

	restartOptions := []restartPolicyOption{}
	for _, option := range options {
		unquoted := option
		if words, err := shellwords.Split(option); err == nil {
			unquoted = strings.Join(words, " ")
		}

		for _, prefix := range []string{"--restart=", "--restart "} {
			if policy, ok := strings.CutPrefix(unquoted, prefix); ok {
				restartOptions = append(restartOptions, restartPolicyOption{option: option, policy: policy})
				break
			}
		}
	}

	return restartOptions, nil
}

// migrateRestartPolicy moves the app-wide --restart docker options of an app to
// the restart-policy property. The last valid policy is used, as docker does.
// It is not written when it matches the default, or when the app already has a
// restart policy.
func migrateRestartPolicy(appName string) error {
	options, err := getRestartPolicyOptions(appName)
	if err != nil {
		return err
	}

	policy := ""
	for _, option := range options {
		if !isValidRestartPolicy(option.policy) {
			common.LogWarn(fmt.Sprintf("Skipping migration of invalid restart policy %q for %s", option.policy, appName))
			continue
		}
		policy = option.policy
	}

	existing := reportRestartPolicy(appName)
	if existing != "" && policy != "" && existing != policy {
		common.LogWarn(fmt.Sprintf("Dropping the --restart docker option of %s, as its restart-policy is set to %s", appName, existing))
	} else if existing == "" && policy != "" && policy != DefaultProperties["restart-policy"] {
		if err := common.PropertyWrite("ps", appName, "restart-policy", policy); err != nil {
			return err
		}
	}

	for _, option := range options {
		if err := dockeroptions.RemoveDockerOptionFromPhases(appName, []string{"deploy"}, option.option); err != nil {
			return err
		}
	}

	return nil
}

func getProcessCount(appName string) (int, error) {
	scheduler := common.GetAppScheduler(appName)
	results, _ := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "scheduler-app-status",
		Args:    []string{scheduler, appName},
	})
	count := strings.Split(results.StdoutContents(), " ")[0]
	return strconv.Atoi(count)
}

func getRunningState(appName string) string {
	scheduler := common.GetAppScheduler(appName)
	results, _ := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger: "scheduler-app-status",
		Args:    []string{scheduler, appName},
	})
	return strings.Split(results.StdoutContents(), " ")[1]
}

func hasProcfile(appName string) bool {
	procfilePath := getProcfilePath(appName)
	if common.FileExists(fmt.Sprintf("%s.%s.missing", procfilePath, os.Getenv("DOKKU_PID"))) {
		return false
	}

	if common.FileExists(fmt.Sprintf("%s.%s", procfilePath, os.Getenv("DOKKU_PID"))) {
		return true
	}

	return common.FileExists(procfilePath)
}

func isValidRestartPolicy(policy string) bool {
	if policy == "" {
		return false
	}

	validRestartPolicies := map[string]bool{
		"no":             true,
		"always":         true,
		"unless-stopped": true,
		"on-failure":     true,
	}

	if _, ok := validRestartPolicies[policy]; ok {
		return true
	}

	retries, ok := strings.CutPrefix(policy, "on-failure:")
	if !ok {
		return false
	}

	return isPositiveInteger(retries)
}

// isPositiveInteger reports whether a value is a base-10 integer greater than zero
func isPositiveInteger(value string) bool {
	if !isNonNegativeInteger(value) {
		return false
	}

	return strings.TrimLeft(value, "0") != ""
}

// isNonNegativeInteger reports whether a value consists only of ascii digits
func isNonNegativeInteger(value string) bool {
	if value == "" || len(value) > 9 {
		return false
	}

	for _, r := range value {
		if r < '0' || r > '9' {
			return false
		}
	}

	return true
}

// isValidStopTimeout reports whether a stop-timeout-seconds value is a whole number of seconds
func isValidStopTimeout(value string) bool {
	return isNonNegativeInteger(value)
}

// validatePropertyValue checks a ps property value that is passed to docker
func validatePropertyValue(property string, value string) error {
	switch property {
	case "restart-policy":
		if !isValidRestartPolicy(value) {
			return fmt.Errorf("Invalid restart-policy specified: %q must be one of no, always, unless-stopped, on-failure or on-failure:<positive integer>", value)
		}
	case "stop-timeout-seconds":
		if !isValidStopTimeout(value) {
			return fmt.Errorf("Invalid stop-timeout-seconds %q: must be an integer number of seconds", value)
		}
	}

	return nil
}

func parseProcessTuples(processTuples []string) (FormationSlice, error) {
	formations := FormationSlice{}

	foundFormations := map[string]bool{}
	for _, processTuple := range processTuples {
		s := strings.SplitN(processTuple, "=", 2)
		if len(s) == 1 {
			return formations, fmt.Errorf("Missing count for process type %s", processTuple)
		}

		processType := strings.TrimSpace(s[0])
		quantity, err := strconv.Atoi(strings.TrimSpace(s[1]))
		if err != nil {
			return formations, fmt.Errorf("Invalid count for process type %s", processType)
		}

		if foundFormations[processType] {
			continue
		}

		foundFormations[processType] = true
		formations = append(formations, &Formation{
			ProcessType: processType,
			Quantity:    quantity,
		})
	}

	return formations, nil
}

func processesInProcfile(procfilePath string) (map[string]bool, error) {
	processes := map[string]bool{}

	result, err := common.CallExecCommand(common.ExecCommandInput{
		Command: "procfile-util",
		Args:    []string{"list", "--procfile", procfilePath},
	})
	if err != nil {
		return processes, fmt.Errorf("Error listing processes: %s", err)
	}
	if result.ExitCode != 0 {
		return processes, fmt.Errorf("Error listing processes: %s", result.StderrContents())
	}

	for _, s := range strings.Split(result.StdoutContents(), "\n") {
		processes[s] = true
	}

	return processes, nil
}

func getFormations(appName string) (FormationSlice, error) {
	formations := FormationSlice{}
	processTuples, err := common.PropertyListGet("ps", appName, "scale")
	if err != nil {
		return formations, err
	}

	oldProcessTuples, err := common.PropertyListGet("ps", appName, "scale.old")
	if err != nil {
		return formations, err
	}

	formations, err = parseProcessTuples(processTuples)
	if err != nil {
		return formations, err
	}

	oldFormations, err := parseProcessTuples(oldProcessTuples)
	if err != nil {
		return formations, err
	}

	foundProcessTypes := map[string]bool{}
	for _, formation := range formations {
		foundProcessTypes[formation.ProcessType] = true
	}

	for _, formation := range oldFormations {
		if foundProcessTypes[formation.ProcessType] {
			continue
		}

		foundProcessTypes[formation.ProcessType] = true
		formations = append(formations, formation)
	}

	sort.Sort(formations)
	return formations, nil
}

func restorePrep() error {
	_, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
		Trigger:     "proxy-clear-config",
		Args:        []string{"--all"},
		StreamStdio: true,
	})
	if err != nil {
		return fmt.Errorf("Error clearing proxy config: %s", err)
	}

	return nil
}

func scaleReport(appName string, format string) error {
	formations, err := getFormations(appName)
	if err != nil {
		return err
	}

	if format == "json" {
		out, err := json.Marshal(formations)
		if err != nil {
			return err
		}

		common.Log(string(out))
		return nil
	}

	common.LogInfo1Quiet(fmt.Sprintf("Scaling for %s", appName))

	content := []string{}
	if os.Getenv("DOKKU_QUIET_OUTPUT") == "" {
		content = append(content, "proctype=qty", "--------=---")
	}

	for _, formation := range formations {
		content = append(content, fmt.Sprintf("%s=%d", formation.ProcessType, formation.Quantity))
	}

	for _, line := range content {
		s := strings.Split(line, "=")
		common.Log(fmt.Sprintf("%s %s", common.RightPad(fmt.Sprintf("%s:", s[0]), 5, " "), s[1]))
	}

	return nil
}

// scaleSetInput is the input for the scaleSet function
type scaleSetInput struct {
	// appName is the name of the app to scale
	appName string

	// skipDeploy is a flag to skip the deploy phase
	skipDeploy bool

	// clearExisting is a flag to clear the existing scale
	clearExisting bool

	// processTuples is a list of process tuples to scale
	processTuples []string

	// deployOnlyChanged is a flag to deploy only the changed formations
	deployOnlyChanged bool
}

func scaleSet(input scaleSetInput) error {
	existingFormations, err := getFormations(input.appName)
	if err != nil {
		return err
	}

	formations, err := parseProcessTuples(input.processTuples)
	if err != nil {
		return err
	}

	if err := validateFormations(formations); err != nil {
		return err
	}

	if input.clearExisting {
		formations = appendClearedFormations(formations, existingFormations)
	}

	if err := updateScale(input.appName, input.clearExisting, formations); err != nil {
		return err
	}

	if input.skipDeploy {
		return nil
	}

	if !common.IsDeployed(input.appName) {
		return nil
	}

	imageTag, err := common.GetRunningImageTag(input.appName, "")
	if err != nil {
		return err
	}

	changedFormations := FormationSlice{}
	if input.deployOnlyChanged {
		for _, formation := range formations {
			isChanged := true
			for _, existingFormation := range existingFormations {
				if existingFormation.ProcessType == formation.ProcessType {
					if existingFormation.Quantity == formation.Quantity {
						isChanged = false
						break
					}
				}
			}

			if isChanged {
				changedFormations = append(changedFormations, formation)
			}
		}
	} else {
		changedFormations = formations
	}

	for _, formation := range deployableFormations(changedFormations) {
		_, err := common.CallPlugnTrigger(common.PlugnTriggerInput{
			Trigger:     "deploy",
			Args:        []string{input.appName, imageTag, formation.ProcessType},
			StreamStdio: true,
		})
		if err != nil {
			return err
		}
	}

	return nil
}

// updateScale merges formationUpdates into the stored formation, holding the
// app's ps property lock from the read of the stored formation to the write of
// the merged one so concurrent scale changes cannot drop each other.
func updateScale(appName string, clearExisting bool, formationUpdates FormationSlice) error {
	return common.PropertyLock("ps", appName, func(p *common.LockedProperties) error {
		return updateScaleWithLock(p, appName, clearExisting, formationUpdates)
	})
}

// updateScaleWithLock merges formationUpdates into the stored formation. The
// caller must hold the app's ps property lock.
func updateScaleWithLock(p *common.LockedProperties, appName string, clearExisting bool, formationUpdates FormationSlice) error {
	formations := FormationSlice{}
	if !clearExisting {
		processTuples, err := common.PropertyListGet("ps", appName, "scale")
		if err != nil {
			return err
		}

		formations, err = parseProcessTuples(processTuples)
		if err != nil {
			return err
		}
	}

	validProcessTypes := make(map[string]bool)
	if hasProcfile(appName) {
		var err error
		validProcessTypes, err = processesInProcfile(getProcessSpecificProcfilePath(appName))
		if err != nil {
			return err
		}
	}

	foundProcessTypes := map[string]bool{}
	updatedFormation := FormationSlice{}
	for _, formation := range formationUpdates {
		if hasProcfile(appName) && !validProcessTypes[formation.ProcessType] && formation.Quantity != 0 {
			return fmt.Errorf("%s is not a valid process name to scale up", formation.ProcessType)
		}

		foundProcessTypes[formation.ProcessType] = true
		updatedFormation = append(updatedFormation, &Formation{
			ProcessType: formation.ProcessType,
			Quantity:    formation.Quantity,
		})
	}

	for _, formation := range formations {
		if foundProcessTypes[formation.ProcessType] {
			continue
		}

		foundProcessTypes[formation.ProcessType] = true
		updatedFormation = append(updatedFormation, &Formation{
			ProcessType: formation.ProcessType,
			Quantity:    formation.Quantity,
		})
	}

	for processType := range validProcessTypes {
		if foundProcessTypes[processType] {
			continue
		}

		updatedFormation = append(updatedFormation, &Formation{
			ProcessType: processType,
			Quantity:    0,
		})
	}

	values := []string{}
	oldValues := []string{}
	for _, formation := range updatedFormation {
		if !validProcessTypes[formation.ProcessType] && formation.Quantity == 0 {
			oldValues = append(oldValues, fmt.Sprintf("%s=%d", formation.ProcessType, formation.Quantity))
			continue
		}

		values = append(values, fmt.Sprintf("%s=%d", formation.ProcessType, formation.Quantity))
	}

	if err := p.ListWrite("scale.old", oldValues); err != nil {
		return err
	}

	return p.ListWrite("scale", values)
}

// validateFormations returns an error when a user specified formation cannot be scaled to.
// Formations read back from the scale property are deliberately not validated so that a value
// persisted by an older dokku version remains visible and repairable via ps:scale.
func validateFormations(formations FormationSlice) error {
	for _, formation := range formations {
		if formation.ProcessType == "" {
			return fmt.Errorf("Missing process type for count %d", formation.Quantity)
		}

		if err := common.ValidateProcessType(formation.ProcessType); err != nil {
			return err
		}

		if formation.Quantity < 0 {
			return fmt.Errorf("Invalid count for process type %s: value must be zero or greater", formation.ProcessType)
		}
	}

	return nil
}
