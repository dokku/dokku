package nginxvhosts

import (
	"os"
)

func getLogRoot() string {
	logRoot := "/var/log/nginx"
	if isOpenRestyInstalled() {
		logRoot = "/var/log/openresty"
	}
	return logRoot
}

// getConfRoot returns the directory holding the main nginx config
func getConfRoot() string {
	confRoot := "/etc/nginx"
	if isOpenRestyInstalled() {
		confRoot = "/usr/local/openresty/nginx/conf"
	}
	return confRoot
}

func isOpenRestyInstalled() bool {
	fi, err := os.Stat("/usr/bin/openresty")
	if err != nil {
		return false
	}

	if fi.IsDir() {
		return false
	}

	return true
}
