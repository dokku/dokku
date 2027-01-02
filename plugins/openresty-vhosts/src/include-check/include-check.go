package main

import (
	"fmt"
	"os"

	openresty_vhosts "github.com/dokku/dokku/plugins/openresty-vhosts"
	flag "github.com/spf13/pflag"
)

// main checks each include file given as an argument, placed in the given block
func main() {
	appName := flag.String("app", "", "--app: the app the include files belong to, whose domains, ports and bind addresses are checked")
	allowScripting := flag.Bool("allow-scripting", false, "--allow-scripting: allow directives that run Lua or njs code")
	allowVariablePaths := flag.Bool("allow-variable-paths", false, "--allow-variable-paths: allow variables and regex captures in uri targets")
	allowRegexCaptures := flag.Bool("allow-regex-captures", false, "--allow-regex-captures: allow regex captures in uri targets, for installs where every app's include files are trusted")
	block := flag.String("block", "server", "--block: the block the include files are placed in, server or location")
	validatePolicy := flag.String("validate-policy", "", "--validate-policy: only check that the given file is a valid validator policy")
	printState := flag.Bool("print-state", false, "--print-state: print the app's state the checks use, to pass to later checks in the OPENRESTY_INCLUDE_CHECK_STATE environment variable")
	flag.Parse()

	if *printState {
		state, err := openresty_vhosts.AppIncludeState(*appName)
		if err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
		fmt.Println(state)
		return
	}
	state := os.Getenv("OPENRESTY_INCLUDE_CHECK_STATE")

	if *validatePolicy != "" {
		if _, err := openresty_vhosts.LoadValidatorPolicy(*validatePolicy); err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
		return
	}

	for _, path := range flag.Args() {
		var err error
		if *appName == "" {
			err = openresty_vhosts.CheckIncludeFile(path, *block, *allowScripting, *allowVariablePaths, *allowRegexCaptures)
		} else {
			var check openresty_vhosts.IncludeCheck
			if state != "" {
				check, err = openresty_vhosts.IncludeCheckFromState(state, path, *block, *allowScripting, *allowVariablePaths, *allowRegexCaptures)
			} else {
				check, err = openresty_vhosts.AppIncludeCheck(*appName, path, *block, *allowScripting, *allowVariablePaths, *allowRegexCaptures)
			}
			if err == nil {
				err = openresty_vhosts.CheckIncludeFileWith(check)
			}
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
	}
}
