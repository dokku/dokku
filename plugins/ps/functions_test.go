package ps

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// assertFormations fails the test when the specified formations do not match
// the expected process type and quantity pairs, in order
func assertFormations(t *testing.T, formations FormationSlice, expected []Formation) {
	t.Helper()

	if len(formations) != len(expected) {
		t.Fatalf("expected %d formations, got %d", len(expected), len(formations))
	}

	for i, formation := range formations {
		if formation.ProcessType != expected[i].ProcessType || formation.Quantity != expected[i].Quantity {
			t.Fatalf("expected %s=%d at index %d, got %s=%d", expected[i].ProcessType, expected[i].Quantity, i, formation.ProcessType, formation.Quantity)
		}
	}
}

func TestAppendClearedFormations(t *testing.T) {
	testCases := []struct {
		name          string
		processTuples []string
		existingTuple []string
		expected      []Formation
	}{
		{
			name:          "no existing formations",
			processTuples: []string{"web=1"},
			existingTuple: []string{},
			expected:      []Formation{{ProcessType: "web", Quantity: 1}},
		},
		{
			name:          "zeroes out unspecified process types",
			processTuples: []string{"web=1"},
			existingTuple: []string{"web=2", "worker=3"},
			expected:      []Formation{{ProcessType: "web", Quantity: 1}, {ProcessType: "worker", Quantity: 0}},
		},
		{
			name:          "does not overwrite specified process types",
			processTuples: []string{"web=1", "worker=2"},
			existingTuple: []string{"web=4", "worker=5"},
			expected:      []Formation{{ProcessType: "web", Quantity: 1}, {ProcessType: "worker", Quantity: 2}},
		},
		{
			name:          "zeroes out every process type when none are specified",
			processTuples: []string{},
			existingTuple: []string{"web=2", "worker=3"},
			expected:      []Formation{{ProcessType: "web", Quantity: 0}, {ProcessType: "worker", Quantity: 0}},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			formations, err := parseProcessTuples(testCase.processTuples)
			if err != nil {
				t.Fatalf("unexpected error parsing process tuples: %v", err)
			}

			existingFormations, err := parseProcessTuples(testCase.existingTuple)
			if err != nil {
				t.Fatalf("unexpected error parsing existing process tuples: %v", err)
			}

			assertFormations(t, appendClearedFormations(formations, existingFormations), testCase.expected)
		})
	}
}

func TestDeployableFormations(t *testing.T) {
	formations, err := parseProcessTuples([]string{"web=1", "worker.one=1", "worker.two=0", "worker=0"})
	if err != nil {
		t.Fatalf("unexpected error parsing process tuples: %v", err)
	}

	assertFormations(t, deployableFormations(formations), []Formation{
		{ProcessType: "web", Quantity: 1},
		{ProcessType: "worker", Quantity: 0},
	})
}

func TestDefaultProcessTuplesWithoutProcfile(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ps-test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	t.Setenv("DOKKU_LIB_ROOT", tmpDir)
	t.Setenv("DOKKU_PID", "")

	processTuples, err := defaultProcessTuples("test-app")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(processTuples) != 1 || processTuples[0] != "web=1" {
		t.Fatalf("expected [web=1], got %v", processTuples)
	}
}

func TestParseProcessTuples(t *testing.T) {
	testCases := []struct {
		name          string
		processTuples []string
		expected      []Formation
		expectedError string
	}{
		{
			name:          "no process tuples",
			processTuples: []string{},
			expected:      []Formation{},
		},
		{
			name:          "single process type",
			processTuples: []string{"web=1"},
			expected:      []Formation{{ProcessType: "web", Quantity: 1}},
		},
		{
			name:          "multiple process types",
			processTuples: []string{"web=1", "worker=2"},
			expected:      []Formation{{ProcessType: "web", Quantity: 1}, {ProcessType: "worker", Quantity: 2}},
		},
		{
			name:          "trims surrounding whitespace",
			processTuples: []string{" web = 2 "},
			expected:      []Formation{{ProcessType: "web", Quantity: 2}},
		},
		{
			name:          "first specified quantity wins",
			processTuples: []string{"web=1", "web=3"},
			expected:      []Formation{{ProcessType: "web", Quantity: 1}},
		},
		{
			// persisted formations are parsed without validation so that a negative
			// quantity written by an older dokku version remains readable
			name:          "negative quantities are parsed",
			processTuples: []string{"web=-1"},
			expected:      []Formation{{ProcessType: "web", Quantity: -1}},
		},
		{
			name:          "missing count",
			processTuples: []string{"web"},
			expectedError: "Missing count for process type web",
		},
		{
			name:          "non-numeric count",
			processTuples: []string{"web=one"},
			expectedError: "Invalid count for process type web",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			formations, err := parseProcessTuples(testCase.processTuples)
			if testCase.expectedError != "" {
				if err == nil {
					t.Fatalf("expected error %q, got none", testCase.expectedError)
				}

				if err.Error() != testCase.expectedError {
					t.Fatalf("expected error %q, got %q", testCase.expectedError, err.Error())
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error parsing process tuples: %v", err)
			}

			assertFormations(t, formations, testCase.expected)
		})
	}
}

func TestValidateFormations(t *testing.T) {
	testCases := []struct {
		name          string
		processTuples []string
		expectedError string
	}{
		{
			name:          "zero is a valid quantity",
			processTuples: []string{"web=0"},
		},
		{
			name:          "positive quantities are valid",
			processTuples: []string{"web=1", "worker=10"},
		},
		{
			name:          "negative quantity",
			processTuples: []string{"web=-1"},
			expectedError: "Invalid count for process type web: value must be zero or greater",
		},
		{
			name:          "names the offending process type",
			processTuples: []string{"web=1", "worker=-2"},
			expectedError: "Invalid count for process type worker: value must be zero or greater",
		},
		{
			name:          "missing process type",
			processTuples: []string{"=1"},
			expectedError: "Missing process type for count 1",
		},
		{
			name:          "dashes, underscores, and uppercase letters are valid",
			processTuples: []string{"urgent-worker=1", "Urgent_Worker=1"},
		},
		{
			name:          "unsupported characters",
			processTuples: []string{"web=1", "worker.one=1"},
			expectedError: "Invalid process type \"worker.one\": must be at most 63 characters and contain only letters, numbers, dashes, and underscores",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			formations, err := parseProcessTuples(testCase.processTuples)
			if err != nil {
				t.Fatalf("unexpected error parsing process tuples: %v", err)
			}

			err = validateFormations(formations)
			if testCase.expectedError == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				return
			}

			if err == nil {
				t.Fatalf("expected error %q, got none", testCase.expectedError)
			}

			if err.Error() != testCase.expectedError {
				t.Fatalf("expected error %q, got %q", testCase.expectedError, err.Error())
			}
		})
	}
}

func TestScaleSetRejectsNegativeQuantity(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "ps-test")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	t.Setenv("DOKKU_LIB_ROOT", tmpDir)
	t.Setenv("DOKKU_PID", "")

	err = scaleSet(scaleSetInput{
		appName:       "test-app",
		skipDeploy:    true,
		processTuples: []string{"web=-1"},
	})
	if err == nil {
		t.Fatal("expected an error scaling to a negative quantity, got none")
	}

	if err.Error() != "Invalid count for process type web: value must be zero or greater" {
		t.Fatalf("unexpected error: %v", err)
	}
}

// writeTestProcfile writes a Procfile with the specified contents to a
// temporary directory, skipping the test when procfile-util is not installed
func writeTestProcfile(t *testing.T, contents string) string {
	t.Helper()

	if _, err := exec.LookPath("procfile-util"); err != nil {
		t.Skip("procfile-util is not installed")
	}

	procfilePath := filepath.Join(t.TempDir(), "Procfile")
	if err := os.WriteFile(procfilePath, []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}

	return procfilePath
}

// stubEnvfileExporter replaces the config-export call for the duration of a test
func stubEnvfileExporter(t *testing.T, envfile string, err error) {
	t.Helper()

	original := envfileExporter
	envfileExporter = func(appName string) ([]byte, error) {
		return []byte(envfile), err
	}
	t.Cleanup(func() {
		envfileExporter = original
	})
}

func TestGetProcfileCommand(t *testing.T) {
	testCases := []struct {
		name            string
		procfile        string
		processType     string
		envfile         string
		envfileErr      error
		expectedCommand string
		expectedError   string
	}{
		{
			name:            "listed process type",
			procfile:        "web: python3 web.py --port $PORT\nworker: python3 worker.py\n",
			processType:     "web",
			expectedCommand: "python3 web.py --port 5001",
		},
		{
			name:            "listed process type expands config",
			procfile:        "worker: python3 worker.py $QUEUE\n",
			processType:     "worker",
			envfile:         "QUEUE=\"default\"\n",
			expectedCommand: "python3 worker.py default",
		},
		{
			name:            "absent process type",
			procfile:        "worker: python3 worker.py\n",
			processType:     "web",
			expectedCommand: "",
		},
		{
			name:            "empty process type",
			procfile:        "worker: python3 worker.py\n",
			processType:     "",
			expectedCommand: "",
		},
		{
			name:            "absent process type does not export config",
			procfile:        "worker: python3 worker.py\n",
			processType:     "web",
			envfileErr:      errors.New("config-export failed"),
			expectedCommand: "",
		},
		{
			name:          "listed process type with failing config export",
			procfile:      "web: python3 web.py\n",
			processType:   "web",
			envfileErr:    errors.New("config-export failed"),
			expectedError: "config-export failed",
		},
		{
			name:          "invalid procfile",
			procfile:      "not a procfile\n",
			processType:   "web",
			expectedError: "Error listing processes",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			procfilePath := writeTestProcfile(t, testCase.procfile)
			stubEnvfileExporter(t, testCase.envfile, testCase.envfileErr)

			command, err := getProcfileCommand("test-app", procfilePath, testCase.processType, 5001)
			if testCase.expectedError != "" {
				if err == nil {
					t.Fatalf("expected an error containing %q, got none", testCase.expectedError)
				}
				if !strings.Contains(err.Error(), testCase.expectedError) {
					t.Fatalf("expected an error containing %q, got %q", testCase.expectedError, err.Error())
				}
				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if command != testCase.expectedCommand {
				t.Fatalf("expected command %q, got %q", testCase.expectedCommand, command)
			}
		})
	}
}

func TestValidatePropertyValue(t *testing.T) {
	valid := map[string][]string{
		"restart-policy":       {"no", "always", "unless-stopped", "on-failure", "on-failure:1", "on-failure:10"},
		"stop-timeout-seconds": {"0", "5", "30", "600"},
	}
	invalid := map[string][]string{
		"restart-policy":       {"", "sometimes", "on-failure:", "on-failure:0", "on-failure:-1", "on-failure:1 --privileged", "on-failure:x", "always --privileged"},
		"stop-timeout-seconds": {"", "-1", "1.5", "5 other.web.1", "5 --signal=KILL", "ten", "9999999999"},
	}

	for property, values := range valid {
		for _, value := range values {
			if err := validatePropertyValue(property, value); err != nil {
				t.Fatalf("expected %s=%q to be accepted: %v", property, value, err)
			}
		}
	}

	for property, values := range invalid {
		for _, value := range values {
			if err := validatePropertyValue(property, value); err == nil {
				t.Fatalf("expected %s=%q to be refused", property, value)
			}
		}
	}

	if err := validatePropertyValue("procfile-path", "a b"); err != nil {
		t.Fatalf("expected other properties to be left to their own checks: %v", err)
	}
}
