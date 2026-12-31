package main

import (
	"fmt"
	"os"

	openresty_vhosts "github.com/dokku/dokku/plugins/openresty-vhosts"
	flag "github.com/spf13/pflag"
)

// main checks each include file given as an argument, reading regex captures from the context files too
func main() {
	allowScripting := flag.Bool("allow-scripting", false, "--allow-scripting: allow directives that run Lua or njs code")
	allowVariablePaths := flag.Bool("allow-variable-paths", false, "--allow-variable-paths: allow variables and regex captures in uri targets")
	contextPaths := flag.StringArray("context", []string{}, "--context: another include file that shares the location of the checked files, read for its regex captures")
	flag.Parse()

	for _, path := range flag.Args() {
		if err := openresty_vhosts.CheckIncludeFile(path, *allowScripting, *allowVariablePaths, *contextPaths...); err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
	}
}
