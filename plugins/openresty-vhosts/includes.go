package openrestyvhosts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/nginx-config-validator/policy"
	"github.com/dokku/nginx-config-validator/presets"
	"github.com/dokku/nginx-config-validator/rules"
	validator "github.com/dokku/nginx-config-validator/validator"
)

// checkTimeout is the longest a check of one include file may take
var checkTimeout = 60 * time.Second

// checkMaxBytes is the most an include file may hold, which keeps the memory a check uses low
var checkMaxBytes int64 = 1 << 20

// checkLimits returns the validator's limits with dokku's smaller byte limit
func checkLimits() validator.Limits {
	limits := validator.DefaultLimits
	limits.MaxBytes = checkMaxBytes
	return limits
}

// includeBlocks are the blocks an include file can be placed in
var includeBlocks = map[string]bool{
	"server":   true,
	"location": true,
}

// policySettings maps the validator's policy settings to the openresty properties that set them
var policySettings = map[string]string{
	"allow.scripting":      "the allow-scripting openresty property",
	"allow.variable_paths": "the allow-variable-paths openresty property",
}

// fragmentCapturesAdvice is the part of a validator message that names the policy setting the global allow-regex-captures property sets
const fragmentCapturesAdvice = "; set allow.fragment_captures only when every such config is trusted"

// fragmentCapturesHint replaces fragmentCapturesAdvice in messages shown to dokku users
const fragmentCapturesHint = "; set the global allow-regex-captures openresty property only when every app's include files are trusted"

// IncludeCheck is what CheckIncludeFileWith checks an include file against
type IncludeCheck struct {
	// Path is the include file
	Path string

	// Block is the block the include file is placed in, server or location
	Block string

	// Preset is the built-in dokku-openresty-include preset, used when PolicyFile is empty
	Preset presets.DokkuOpenRestyInclude

	// PolicyFile is a policy file that replaces the built-in preset. The per-app fields of Preset are still filled into it
	PolicyFile string

	// MappedPorts are the host ports of the app's port mappings, added to the ports a policy file lists when Preset
	// allows any port
	MappedPorts []int
}

// CheckIncludeFile checks an app-supplied openresty include file, placed in the given block, against the dokku-openresty-include preset.
// allowRegexCaptures keeps safe regex captures usable in uri targets, for installs where every app's include files are trusted.
func CheckIncludeFile(path string, block string, allowScripting bool, allowVariablePaths bool, allowRegexCaptures bool) error {
	return CheckIncludeFileWith(IncludeCheck{
		Path:  path,
		Block: block,
		Preset: presets.DokkuOpenRestyInclude{
			AllowScripting:        allowScripting,
			AllowVariablePaths:    allowVariablePaths,
			AllowFragmentCaptures: allowRegexCaptures,
		},
	})
}

// AppIncludeInput is the state of an app and of every app that an include file check is filled in from
type AppIncludeInput struct {
	// ServerNames are the server names dokku renders for the app
	ServerNames []string

	// SharedPorts are the ports every app uses for TLS and plain HTTP/2
	SharedPorts common.NginxSharedPorts

	// BindAddressIPv4 and BindAddressIPv6 are the app's computed bind-address-ipv4 and bind-address-ipv6 properties
	BindAddressIPv4 string
	BindAddressIPv6 string

	// Apps are the port mappings, process types and proxy routes of every app, including this one
	Apps []OpenRestyApp

	// PolicyFile is the policy file of the global validator-policy property, or empty
	PolicyFile string

	// AllowLoopback is the global allow-loopback property, which lets include files listen on the loopback addresses
	AllowLoopback bool

	// AllowUnmappedPorts is the global allow-unmapped-ports property, which lets include files listen on ports outside
	// the app's port mappings
	AllowUnmappedPorts bool
}

// AppIncludeCheck returns the check of an app's include file, with the preset filled in from the app's state and the state
// every app shares, and the policy file of the global validator-policy property when it is set
func AppIncludeCheck(appName string, path string, block string, allowScripting bool, allowVariablePaths bool, allowRegexCaptures bool) (IncludeCheck, error) {
	input := AppIncludeInput{
		PolicyFile:         GlobalValidatorPolicy(),
		BindAddressIPv4:    computedProperty(appName, "bind-address-ipv4", ""),
		BindAddressIPv6:    computedProperty(appName, "bind-address-ipv6", "::"),
		AllowLoopback:      common.PropertyGetDefault("openresty", "--global", "allow-loopback", "true") == "true",
		AllowUnmappedPorts: common.PropertyGetDefault("openresty", "--global", "allow-unmapped-ports", "true") == "true",
	}
	var err error
	if input.ServerNames, err = common.NginxAppServerNames(appName); err != nil {
		return IncludeCheck{}, err
	}
	if input.SharedPorts, err = common.NginxAllSharedPorts(); err != nil {
		return IncludeCheck{}, err
	}
	if input.Apps, err = openRestyApps(appName); err != nil {
		return IncludeCheck{}, err
	}
	return BuildAppIncludeCheck(appName, path, block, allowScripting, allowVariablePaths, allowRegexCaptures, input)
}

// BuildAppIncludeCheck returns the check of an app's include file from the state of the app and of every app. Unless
// AllowUnmappedPorts is set, it fails for an app without port maps, whose include files could otherwise listen on any
// port
func BuildAppIncludeCheck(appName string, path string, block string, allowScripting bool, allowVariablePaths bool, allowRegexCaptures bool, input AppIncludeInput) (IncludeCheck, error) {
	portMaps := []common.NginxPortMap{}
	for _, app := range input.Apps {
		if app.Name == appName {
			portMaps = app.PortMaps
		}
	}
	listen, err := common.NginxListenScopeFor(input.BindAddressIPv4, input.BindAddressIPv6, portMaps, input.AllowLoopback, input.AllowUnmappedPorts)
	if err != nil {
		return IncludeCheck{}, err
	}

	check := IncludeCheck{
		Path:        path,
		Block:       block,
		PolicyFile:  input.PolicyFile,
		MappedPorts: listen.MappedPorts,
		Preset: presets.DokkuOpenRestyInclude{
			AllowScripting:        allowScripting,
			AllowVariablePaths:    allowVariablePaths,
			AllowFragmentCaptures: allowRegexCaptures,
			VariablePrefix:        common.NginxVariablePrefix(appName),
			Sockets: presets.Sockets{
				RestrictServerNames: true,
				ServerNames:         input.ServerNames,
				RestrictListen:      true,
				ListenAddresses:     listen.Addresses,
				ListenPorts:         listen.Ports,
				TLSPorts:            input.SharedPorts.TLSPorts,
				H2CPorts:            input.SharedPorts.H2CPorts,
			},
		},
	}
	check.Preset.ReservedPrefixes, check.Preset.ReservedAllowed = OpenRestyReservedNames(appName, input.Apps)
	return check, nil
}

// AppIncludeState returns what AppIncludeCheck fills in from the app's state and the state every app shares, as JSON, so
// that the checks of several include files of one deploy read that state once
func AppIncludeState(appName string) (string, error) {
	check, err := AppIncludeCheck(appName, "", "server", false, false, false)
	if err != nil {
		return "", err
	}
	return IncludeStateFor(check)
}

// IncludeStateFor returns the JSON form of a check that IncludeCheckFromState reads
func IncludeStateFor(check IncludeCheck) (string, error) {
	data, err := json.Marshal(check)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// IncludeCheckFromState returns the check of an include file from the JSON AppIncludeState returned, with the given
// allow settings
func IncludeCheckFromState(state string, path string, block string, allowScripting bool, allowVariablePaths bool, allowRegexCaptures bool) (IncludeCheck, error) {
	check := IncludeCheck{}
	if err := json.Unmarshal([]byte(state), &check); err != nil {
		return check, fmt.Errorf("unable to read the include check state: %w", err)
	}
	check.Path = path
	check.Block = block
	check.Preset.AllowScripting = allowScripting
	check.Preset.AllowVariablePaths = allowVariablePaths
	check.Preset.AllowFragmentCaptures = allowRegexCaptures
	return check, nil
}

// GlobalValidatorPolicy returns the policy file that replaces the built-in dokku-openresty-include preset, or an empty string
func GlobalValidatorPolicy() string {
	return common.PropertyGet("openresty", "--global", "validator-policy")
}

// LoadValidatorPolicy reads a policy file for the validator-policy property
func LoadValidatorPolicy(path string) (*policy.Policy, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("unable to read the validator-policy file: %w", err)
	}
	defer file.Close()

	p, err := validator.LoadPolicy(file)
	if err != nil {
		return nil, fmt.Errorf("unable to load the validator-policy file %s: %w", path, err)
	}
	return p, nil
}

// computedProperty returns an openresty property of an app, falling back to the global value and then to a default
func computedProperty(appName string, property string, defaultValue string) string {
	if value := common.PropertyGet("openresty", appName, property); value != "" {
		return value
	}
	return common.PropertyGetDefault("openresty", "--global", property, defaultValue)
}

// CheckIncludeFileWith checks an include file against the built-in preset or a policy file
func CheckIncludeFileWith(check IncludeCheck) error {
	if !includeBlocks[check.Block] {
		return fmt.Errorf("unknown include block %q", check.Block)
	}

	entry, err := filepath.Abs(check.Path)
	if err != nil {
		return err
	}

	p := check.Preset.Policy()
	builtIn := check.PolicyFile == ""
	if !builtIn {
		if p, err = LoadValidatorPolicy(check.PolicyFile); err != nil {
			return err
		}
		mergeAppFields(p, check.Preset.Policy(), check.MappedPorts)
	}

	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()

	report, err := validator.CheckWith(ctx, validator.Input{
		FS:       validator.RootFS("/"),
		Entry:    entry,
		Context:  check.Block,
		ConfRoot: filepath.Dir(entry),
	}, p, rules.Catalog(), checkLimits())
	if err != nil {
		return fmt.Errorf("unable to check %s: %w", check.Path, err)
	}

	if report.Allowed {
		return nil
	}

	lines := []string{}
	for _, finding := range report.Findings {
		if finding.Action != "refuse" {
			continue
		}
		message := finding.Message
		if builtIn {
			message = common.NginxPresetMessageReplacer("openresty").Replace(message)
			message = strings.ReplaceAll(message, fragmentCapturesAdvice, fragmentCapturesHint)
			for setting, property := range policySettings {
				message = strings.ReplaceAll(message, setting, property)
			}
		}
		lines = append(lines, fmt.Sprintf("%s:%d: %s (%s)", finding.File, finding.Line, message, finding.DocsURL))
	}
	if len(lines) == 0 {
		return errors.New("the include file is not allowed")
	}

	return errors.New(strings.Join(lines, "\n"))
}
