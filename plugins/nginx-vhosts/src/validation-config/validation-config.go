package main

import (
	"fmt"
	"os"

	nginx_vhosts "github.com/dokku/dokku/plugins/nginx-vhosts"
)

// main writes a copy of an nginx config that nginx can test without root
func main() {
	if len(os.Args) != 4 {
		fmt.Fprintln(os.Stderr, "usage: validation-config CONFIG_PATH OUTPUT_PATH WORK_DIR")
		os.Exit(1)
	}

	if err := nginx_vhosts.WriteValidationConfig(os.Args[1], os.Args[2], os.Args[3]); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		os.Exit(1)
	}
}
