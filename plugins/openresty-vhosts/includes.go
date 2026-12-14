package openrestyvhosts

import (
	"errors"
	"fmt"

	"github.com/dokku/dokku/plugins/common"
	crossplane "github.com/nginxinc/nginx-go-crossplane"
)

// CheckIncludeFile parses an app-supplied openresty include file and returns an error if it cannot be parsed or uses a directive that is not allowed
func CheckIncludeFile(path string) error {
	payload, err := crossplane.Parse(path, &crossplane.ParseOptions{
		SingleFile:                true,
		StopParsingOnError:        true,
		SkipDirectiveContextCheck: true,
		SkipDirectiveArgsCheck:    true,
		ParseComments:             false,
		LexOptions: crossplane.LexOptions{
			Lexers: []crossplane.RegisterLexer{(&crossplane.Lua{}).RegisterLexer()},
		},
	})
	if err != nil {
		return fmt.Errorf("unable to parse %s: %w", path, err)
	}

	if payload.Status != "ok" || len(payload.Errors) > 0 {
		var errs []error
		for _, perr := range payload.Errors {
			errs = append(errs, perr.Error)
		}
		return fmt.Errorf("unable to parse %s: %w", path, errors.Join(errs...))
	}

	for _, config := range payload.Config {
		if err := checkIncludeDirectives(path, config.Parsed); err != nil {
			return err
		}
	}

	return nil
}

// checkIncludeDirectives checks a list of directives and their blocks
func checkIncludeDirectives(path string, directives crossplane.Directives) error {
	for _, directive := range directives {
		if common.IsDisallowedNginxDirective(directive.Directive) {
			return fmt.Errorf("%s:%d: directive %q is not allowed in include files", path, directive.Line, directive.Directive)
		}

		if err := checkIncludeDirectives(path, directive.Block); err != nil {
			return err
		}
	}

	return nil
}
