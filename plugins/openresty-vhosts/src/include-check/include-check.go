package main

import (
	"fmt"
	"os"

	openresty_vhosts "github.com/dokku/dokku/plugins/openresty-vhosts"
	flag "github.com/spf13/pflag"
)

// main checks each include file given as an argument, placed in the given block
func main() {
	allowScripting := flag.Bool("allow-scripting", false, "--allow-scripting: allow directives that run Lua or njs code")
	allowVariablePaths := flag.Bool("allow-variable-paths", false, "--allow-variable-paths: allow variables and regex captures in uri targets")
	allowRegexCaptures := flag.Bool("allow-regex-captures", false, "--allow-regex-captures: allow regex captures in uri targets, for installs where every app's include files are trusted")
	block := flag.String("block", "server", "--block: the block the include files are placed in, server or location")
	flag.Parse()

	for _, path := range flag.Args() {
		if err := openresty_vhosts.CheckIncludeFile(path, *block, *allowScripting, *allowVariablePaths, *allowRegexCaptures); err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
	}
}
