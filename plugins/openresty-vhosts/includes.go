package openrestyvhosts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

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

// CheckIncludeFile checks an app-supplied openresty include file, placed in the given block, against the dokku-openresty-include preset.
// allowRegexCaptures keeps safe regex captures usable in uri targets, for installs where every app's include files are trusted.
func CheckIncludeFile(path string, block string, allowScripting bool, allowVariablePaths bool, allowRegexCaptures bool) error {
	if !includeBlocks[block] {
		return fmt.Errorf("unknown include block %q", block)
	}

	entry, err := filepath.Abs(path)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()

	report, err := validator.CheckWith(ctx, validator.Input{
		FS:       os.DirFS("/"),
		Entry:    entry,
		Context:  block,
		ConfRoot: filepath.Dir(entry),
	}, presets.DokkuOpenRestyInclude{
		AllowScripting:        allowScripting,
		AllowVariablePaths:    allowVariablePaths,
		AllowFragmentCaptures: allowRegexCaptures,
	}.Policy(), rules.Catalog(), checkLimits())
	if err != nil {
		return fmt.Errorf("unable to check %s: %w", path, err)
	}

	if report.Allowed {
		return nil
	}

	lines := []string{}
	for _, finding := range report.Findings {
		if finding.Action != "refuse" {
			continue
		}
		message := strings.ReplaceAll(finding.Message, fragmentCapturesAdvice, fragmentCapturesHint)
		for setting, property := range policySettings {
			message = strings.ReplaceAll(message, setting, property)
		}
		lines = append(lines, fmt.Sprintf("%s:%d: %s (%s)", finding.File, finding.Line, message, finding.DocsURL))
	}
	if len(lines) == 0 {
		return errors.New("the include file is not allowed")
	}

	return errors.New(strings.Join(lines, "\n"))
}
