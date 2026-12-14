package main

import (
	"fmt"
	"os"

	openresty_vhosts "github.com/dokku/dokku/plugins/openresty-vhosts"
)

// main checks each include file given as an argument
func main() {
	for _, path := range os.Args[1:] {
		if err := openresty_vhosts.CheckIncludeFile(path); err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
	}
}
