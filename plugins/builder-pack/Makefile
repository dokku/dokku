TRIGGERS = triggers/builder-pack-validate-buildpacks triggers/backup-app-export triggers/backup-app-import triggers/backup-global-export triggers/backup-global-import triggers/report
BUILD = report-subcommand triggers
PLUGIN_NAME = builder-pack

clean-report-subcommand:
	rm -rf report-subcommand

report-subcommand: clean-report-subcommand src/subcommands/subcommands.go
	GOARCH=$(GOARCH) go build -mod=readonly -ldflags="-s -w" $(GO_ARGS) -o report-subcommand src/subcommands/subcommands.go
	ln -sf ../report-subcommand subcommands/report

include ../../common.mk
