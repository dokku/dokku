TRIGGERS = triggers/backup-app-export triggers/backup-app-import triggers/backup-global-export triggers/backup-global-import triggers/report
BUILD = include-check report-subcommand triggers
PLUGIN_NAME = openresty-vhosts

clean-report-subcommand:
	rm -rf report-subcommand

report-subcommand: clean-report-subcommand src/subcommands/subcommands.go
	GOARCH=$(GOARCH) go build -mod=readonly -ldflags="-s -w" $(GO_ARGS) -o report-subcommand src/subcommands/subcommands.go
	ln -sf ../report-subcommand subcommands/report

clean-include-check:
	rm -rf include-check

include-check: clean-include-check **/**/include-check.go
	GOARCH=$(GOARCH) go build -ldflags="-s -w" $(GO_ARGS) -o include-check src/include-check/include-check.go

include ../../common.mk
