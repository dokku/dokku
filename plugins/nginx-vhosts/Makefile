TRIGGERS = triggers/backup-app-export triggers/backup-app-import triggers/backup-global-export triggers/backup-global-import triggers/report
BUILD = app-config-check validation-config pagesize nginx-property report-subcommand triggers
PLUGIN_NAME = nginx-vhosts

clean-report-subcommand:
	rm -rf report-subcommand

report-subcommand: clean-report-subcommand src/subcommands/subcommands.go
	GOARCH=$(GOARCH) go build -mod=readonly -ldflags="-s -w" $(GO_ARGS) -o report-subcommand src/subcommands/subcommands.go
	ln -sf ../report-subcommand subcommands/report

clean-app-config-check:
	rm -rf app-config-check

app-config-check: clean-app-config-check **/**/app-config-check.go
	GOARCH=$(GOARCH) go build -ldflags="-s -w" $(GO_ARGS) -o app-config-check src/app-config-check/app-config-check.go

clean-validation-config:
	rm -rf validation-config

validation-config: clean-validation-config **/**/validation-config.go
	GOARCH=$(GOARCH) go build -ldflags="-s -w" $(GO_ARGS) -o validation-config src/validation-config/validation-config.go

clean-pagesize:
	rm -rf pagesize

pagesize: clean-pagesize **/**/pagesize.go
	GOARCH=$(GOARCH) go build -ldflags="-s -w" $(GO_ARGS) -o pagesize src/pagesize/pagesize.go

clean-nginx-property:
	rm -rf nginx-property

nginx-property: clean-nginx-property **/**/nginx-property.go
	GOARCH=$(GOARCH) go build -ldflags="-s -w" $(GO_ARGS) -o nginx-property src/nginx-property/nginx-property.go

include ../../common.mk
