package main

import (
	"fmt"
	"os"

	"github.com/dokku/dokku/plugins/common"
	"github.com/dokku/dokku/plugins/common/shellwords"
	flag "github.com/spf13/pflag"
)

func main() {
	quiet := flag.Bool("quiet", false, "--quiet: set DOKKU_QUIET_OUTPUT=1")
	global := flag.Bool("global", false, "--global: Whether global or app-specific")
	logRoot := flag.String("log-root", "", "--log-root: directory log path values must be inside")
	flag.Parse()
	cmd := flag.Arg(0)

	if *quiet {
		os.Setenv("DOKKU_QUIET_OUTPUT", "1")
	}

	var err error
	switch cmd {
	case "compose-up":
		projectName := flag.Arg(1)
		composeFile := flag.Arg(2)
		err = common.ComposeUp(common.ComposeUpInput{
			ProjectName: projectName,
			ComposeFile: composeFile,
		})
	case "compose-down":
		projectName := flag.Arg(1)
		composeFile := flag.Arg(2)
		err = common.ComposeDown(common.ComposeDownInput{
			ProjectName: projectName,
			ComposeFile: composeFile,
		})
	case "copy-from-image":
		appName := flag.Arg(1)
		image := flag.Arg(2)
		source := flag.Arg(3)
		destination := flag.Arg(4)
		err = common.CopyFromImage(appName, image, source, destination)
	case "copy-tree-from-image":
		appName := flag.Arg(1)
		image := flag.Arg(2)
		source := flag.Arg(3)
		destination := flag.Arg(4)
		err = common.CopyTreeFromImage(appName, image, source, destination)
	case "image-archive-retag":
		appName := flag.Arg(1)
		image := flag.Arg(2)
		if err = common.VerifyAppName(appName); err != nil {
			break
		}
		var result common.ImageArchiveRetagResult
		result, err = common.ImageArchiveRetag(common.ImageArchiveRetagInput{
			AppName:        appName,
			RequestedImage: image,
			Archive:        os.Stdin,
		})
		if err == nil {
			fmt.Println(result.Tag)
		}
	case "docker-cleanup":
		appName := flag.Arg(1)
		force := common.ToBool(flag.Arg(2))
		if *global {
			appName = "--global"
		}
		err = common.DockerCleanup(appName, force)
	case "is-deployed":
		appName := flag.Arg(1)
		if !common.IsDeployed(appName) {
			err = fmt.Errorf("App %v not deployed", appName)
		}
	case "image-is-cnb-based":
		image := flag.Arg(1)
		if common.IsImageCnbBased(image) {
			fmt.Print("true")
		} else {
			fmt.Print("false")
		}
	case "image-is-herokuish-based":
		image := flag.Arg(1)
		appName := flag.Arg(2)
		if common.IsImageHerokuishBased(image, appName) {
			fmt.Print("true")
		} else {
			fmt.Print("false")
		}
	case "external-symlinks":
		var links []string
		links, err = common.ExternalSymlinks(flag.Arg(1))
		for _, link := range links {
			fmt.Printf("%q\n", link)
		}
	case "resolve-source-path":
		var path string
		path, err = common.ResolveSourcePath(flag.Arg(1), flag.Arg(2))
		if err == nil {
			fmt.Println(path)
		}
	case "resolve-import-path":
		var path string
		path, err = common.ResolveImportPath(flag.Arg(1), flag.Arg(2))
		if err == nil {
			fmt.Println(path)
		}
	case "scheduler-detect":
		appName := flag.Arg(1)
		if *global {
			appName = "--global"
		}
		fmt.Print(common.GetAppScheduler(appName))
	case "plugn-trigger-exists":
		triggerName := flag.Arg(1)
		if common.PlugnTriggerExists(triggerName) {
			fmt.Print("true")
		} else {
			fmt.Print("false")
		}
	case "is-valid-app-name":
		appName := flag.Arg(1)
		err = common.IsValidAppName(appName)
	case "is-valid-app-name-old":
		appName := flag.Arg(1)
		err = common.IsValidAppNameOld(appName)
	case "split-command":
		var fields []string
		fields, err = shellwords.Split(flag.Arg(1))
		if err != nil {
			err = fmt.Errorf("Unable to parse command %q: %w", flag.Arg(1), err)
			break
		}
		for _, field := range fields {
			fmt.Printf("%s\x00", field)
		}
	case "validate-source-path":
		err = common.ValidateSourcePath(common.ValidateSourcePathInput{
			Property: flag.Arg(1),
			Value:    flag.Arg(2),
		})
	case "validate-nginx-property":
		err = common.ValidateNginxPropertyValue(flag.Arg(1), flag.Arg(2))
		if err == nil && *logRoot != "" && (flag.Arg(1) == "access-log-path" || flag.Arg(1) == "error-log-path") {
			err = common.ValidateNginxLogPath(flag.Arg(1), flag.Arg(2), *logRoot)
		}
	case "validate-stored-nginx-property":
		err = common.ValidateStoredNginxPropertyValue(flag.Arg(1), flag.Arg(2))
		if err == nil && *logRoot != "" && flag.Arg(2) != "" && (flag.Arg(1) == "access-log-path" || flag.Arg(1) == "error-log-path") {
			err = common.ValidateNginxLogPath(flag.Arg(1), flag.Arg(2), *logRoot)
		}
	case "validate-ip-list":
		err = common.ValidateIPList(flag.Arg(1))
	case "verify-app-name":
		appName := flag.Arg(1)
		err = common.VerifyAppName(appName)
	default:
		err = fmt.Errorf("Invalid common command call: %v", cmd)
	}

	if err != nil {
		common.LogFailWithErrorQuiet(err)
	}
}
