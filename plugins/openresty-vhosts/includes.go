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
	validator "github.com/dokku/nginx-config-validator/validator"
)

// checkTimeout is the longest a check of one include file may take
var checkTimeout = 60 * time.Second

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

// fragmentCapturesAdvice is the part of a validator message that names a policy setting dokku never sets, since include files share an http block with other apps
const fragmentCapturesAdvice = "; set allow.fragment_captures only when every such config is trusted"

// CheckIncludeFile checks an app-supplied openresty include file, placed in the given block, against the dokku-openresty-include preset
func CheckIncludeFile(path string, block string, allowScripting bool, allowVariablePaths bool) error {
	if !includeBlocks[block] {
		return fmt.Errorf("unknown include block %q", block)
	}

	entry, err := filepath.Abs(path)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()

	report, err := validator.Check(ctx, validator.Input{
		FS:       os.DirFS("/"),
		Entry:    entry,
		Context:  block,
		ConfRoot: filepath.Dir(entry),
	}, presets.DokkuOpenRestyInclude{
		AllowScripting:     allowScripting,
		AllowVariablePaths: allowVariablePaths,
	}.Policy())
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
		message := strings.ReplaceAll(finding.Message, fragmentCapturesAdvice, "")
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
