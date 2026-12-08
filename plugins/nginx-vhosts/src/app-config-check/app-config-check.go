package main

import (
	"fmt"
	"os"

	nginx_vhosts "github.com/dokku/dokku/plugins/nginx-vhosts"
)

// main checks that a rendered app nginx config only uses allowed paths
func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: app-config-check APP CONFIG_PATH")
		os.Exit(1)
	}

	if err := nginx_vhosts.CheckAppConfig(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}
