package main

import (
	"fmt"
	"os"

	openresty_vhosts "github.com/dokku/dokku/plugins/openresty-vhosts"
	flag "github.com/spf13/pflag"
)

// main checks each include file given as an argument
func main() {
	allowScripting := flag.Bool("allow-scripting", false, "--allow-scripting: allow directives that run Lua or njs code")
	flag.Parse()

	for _, path := range flag.Args() {
		if err := openresty_vhosts.CheckIncludeFile(path, *allowScripting); err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
	}
}
