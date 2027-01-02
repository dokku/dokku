package main

import (
	"fmt"
	"os"

	nginx_vhosts "github.com/dokku/dokku/plugins/nginx-vhosts"
	flag "github.com/spf13/pflag"
)

func main() {

	args := flag.NewFlagSet("ps:inspect", flag.ExitOnError)
	appName := args.String("app", "", "app: the app to inspect")
	global := args.Bool("global", false, "global: inspect global property")
	computed := args.Bool("computed", false, "computed: inspect computed property")
	validate := args.Bool("validate", false, "validate: check a property value")
	validateStored := args.Bool("validate-stored", false, "validate-stored: check a stored property value when a config is built")
	err := args.Parse(os.Args[1:])
	if err != nil {
		os.Exit(1)
	}

	if *validate || *validateStored {
		check := nginx_vhosts.ValidatePropertyValue
		if *validateStored {
			check = nginx_vhosts.ValidateStoredPropertyValue
		}
		if err := check(args.Arg(0), args.Arg(1)); err != nil {
			fmt.Fprintln(os.Stderr, err.Error())
			os.Exit(1)
		}
		return
	}

	property := args.Arg(0)
	var value string
	if *computed {
		value = computedValue(*appName, property)
	} else if *global {
		value = globalValue(*appName, property)
	} else {
		value = appValue(*appName, property)
	}

	fmt.Print(value)
}

func appValue(appName string, property string) string {
	var value string
	switch property {
	case "access-log-format":
		value = nginx_vhosts.AppAccessLogFormat(appName)
	case "access-log-path":
		value = nginx_vhosts.AppAccessLogPath(appName)
	case "allow-loopback":
		value = nginx_vhosts.AppAllowLoopback(appName)
	case "allow-unmapped-ports":
		value = nginx_vhosts.AppAllowUnmappedPorts(appName)
	case "allow-regex-captures":
		value = nginx_vhosts.AppAllowRegexCaptures(appName)
	case "allow-scripting":
		value = nginx_vhosts.AppAllowScripting(appName)
	case "allow-variable-paths":
		value = nginx_vhosts.AppAllowVariablePaths(appName)
	case "bind-address-ipv4":
		value = nginx_vhosts.AppBindAddressIPv4(appName)
	case "bind-address-ipv6":
		value = nginx_vhosts.AppBindAddressIPv6(appName)
	case "client-max-body-size":
		value = nginx_vhosts.AppClientMaxBodySize(appName)
	case "client-body-timeout":
		value = nginx_vhosts.AppClientBodyTimeout(appName)
	case "client-header-timeout":
		value = nginx_vhosts.AppClientHeaderTimeout(appName)
	case "disable-custom-config":
		value = nginx_vhosts.AppDisableCustomConfig(appName)
	case "dns-resolver":
		value = nginx_vhosts.AppDnsResolver(appName)
	case "dns-resolver-timeout":
		value = nginx_vhosts.AppDnsResolverTimeout(appName)
	case "dns-zone":
		value = nginx_vhosts.AppDnsZone(appName)
	case "error-log-path":
		value = nginx_vhosts.AppErrorLogPath(appName)
	case "hsts-include-subdomains":
		value = nginx_vhosts.AppHSTSIncludeSubdomains(appName)
	case "hsts-max-age":
		value = nginx_vhosts.AppHSTSMaxAge(appName)
	case "hsts-preload":
		value = nginx_vhosts.AppHSTSPreload(appName)
	case "hsts":
		value = nginx_vhosts.AppHSTS(appName)
	case "http2":
		value = nginx_vhosts.AppHTTP2(appName)
	case "http3":
		value = nginx_vhosts.AppHTTP3(appName)
	case "keepalive-timeout":
		value = nginx_vhosts.AppKeepaliveTimeout(appName)
	case "lingering-timeout":
		value = nginx_vhosts.AppLingeringTimeout(appName)
	case "nginx-conf-sigil-path":
		value = nginx_vhosts.AppNginxConfSigilPath(appName)
	case "nginx-service-command":
		value = nginx_vhosts.AppNginxServiceCommand(appName)
	case "validation-image":
		value = nginx_vhosts.AppValidationImage(appName)
	case "validator-policy":
		value = nginx_vhosts.AppValidatorPolicy(appName)
	case "proxy-buffer-size":
		value = nginx_vhosts.AppProxyBufferSize(appName)
	case "proxy-buffering":
		value = nginx_vhosts.AppProxyBuffering(appName)
	case "proxy-buffers":
		value = nginx_vhosts.AppProxyBuffers(appName)
	case "proxy-busy-buffers-size":
		value = nginx_vhosts.AppProxyBusyBuffersSize(appName)
	case "proxy-http-version":
		value = nginx_vhosts.AppProxyHttpVersion(appName)
	case "proxy-connect-timeout":
		value = nginx_vhosts.AppProxyConnectTimeout(appName)
	case "proxy-read-timeout":
		value = nginx_vhosts.AppProxyReadTimeout(appName)
	case "proxy-send-timeout":
		value = nginx_vhosts.AppProxySendTimeout(appName)
	case "proxy-keepalive":
		value = nginx_vhosts.AppProxyKeepalive(appName)
	case "send-timeout":
		value = nginx_vhosts.AppSendTimeout(appName)
	case "underscore-in-headers":
		value = nginx_vhosts.AppUnderscoreInHeaders(appName)
	case "x-forwarded-for-value":
		value = nginx_vhosts.AppXForwardedForValue(appName)
	case "x-forwarded-port-value":
		value = nginx_vhosts.AppXForwardedPortValue(appName)
	case "x-forwarded-proto-value":
		value = nginx_vhosts.AppXForwardedProtoValue(appName)
	case "x-forwarded-ssl":
		value = nginx_vhosts.AppXForwardedSSL(appName)
	}

	return value
}

func computedValue(appName string, property string) string {
	var value string
	switch property {
	case "access-log-format":
		value = nginx_vhosts.ComputedAccessLogFormat(appName)
	case "access-log-path":
		value = nginx_vhosts.ComputedAccessLogPath(appName)
	case "allow-loopback":
		value = nginx_vhosts.ComputedAllowLoopback(appName)
	case "allow-unmapped-ports":
		value = nginx_vhosts.ComputedAllowUnmappedPorts(appName)
	case "allow-regex-captures":
		value = nginx_vhosts.ComputedAllowRegexCaptures(appName)
	case "allow-scripting":
		value = nginx_vhosts.ComputedAllowScripting(appName)
	case "allow-variable-paths":
		value = nginx_vhosts.ComputedAllowVariablePaths(appName)
	case "bind-address-ipv4":
		value = nginx_vhosts.ComputedBindAddressIPv4(appName)
	case "bind-address-ipv6":
		value = nginx_vhosts.ComputedBindAddressIPv6(appName)
	case "client-body-timeout":
		value = nginx_vhosts.ComputedClientBodyTimeout(appName)
	case "client-header-timeout":
		value = nginx_vhosts.ComputedClientHeaderTimeout(appName)
	case "client-max-body-size":
		value = nginx_vhosts.ComputedClientMaxBodySize(appName)
	case "disable-custom-config":
		value = nginx_vhosts.ComputedDisableCustomConfig(appName)
	case "dns-resolver":
		value = nginx_vhosts.ComputedDnsResolver(appName)
	case "dns-resolver-timeout":
		value = nginx_vhosts.ComputedDnsResolverTimeout(appName)
	case "dns-zone":
		value = nginx_vhosts.ComputedDnsZone(appName)
	case "error-log-path":
		value = nginx_vhosts.ComputedErrorLogPath(appName)
	case "hsts-include-subdomains":
		value = nginx_vhosts.ComputedHSTSIncludeSubdomains(appName)
	case "hsts-max-age":
		value = nginx_vhosts.ComputedHSTSMaxAge(appName)
	case "hsts-preload":
		value = nginx_vhosts.ComputedHSTSPreload(appName)
	case "hsts":
		value = nginx_vhosts.ComputedHSTS(appName)
	case "http2":
		value = nginx_vhosts.ComputedHTTP2(appName)
	case "http3":
		value = nginx_vhosts.ComputedHTTP3(appName)
	case "keepalive-timeout":
		value = nginx_vhosts.ComputedKeepaliveTimeout(appName)
	case "lingering-timeout":
		value = nginx_vhosts.ComputedLingeringTimeout(appName)
	case "nginx-conf-sigil-path":
		value = nginx_vhosts.ComputedNginxConfSigilPath(appName)
	case "nginx-service-command":
		value = nginx_vhosts.ComputedNginxServiceCommand(appName)
	case "validation-image":
		value = nginx_vhosts.ComputedValidationImage(appName)
	case "validator-policy":
		value = nginx_vhosts.ComputedValidatorPolicy(appName)
	case "proxy-buffer-size":
		value = nginx_vhosts.ComputedProxyBufferSize(appName)
	case "proxy-buffering":
		value = nginx_vhosts.ComputedProxyBuffering(appName)
	case "proxy-buffers":
		value = nginx_vhosts.ComputedProxyBuffers(appName)
	case "proxy-busy-buffers-size":
		value = nginx_vhosts.ComputedProxyBusyBuffersSize(appName)
	case "proxy-http-version":
		value = nginx_vhosts.ComputedProxyHttpVersion(appName)
	case "proxy-connect-timeout":
		value = nginx_vhosts.ComputedProxyConnectTimeout(appName)
	case "proxy-read-timeout":
		value = nginx_vhosts.ComputedProxyReadTimeout(appName)
	case "proxy-send-timeout":
		value = nginx_vhosts.ComputedProxySendTimeout(appName)
	case "proxy-keepalive":
		value = nginx_vhosts.ComputedProxyKeepalive(appName)
	case "send-timeout":
		value = nginx_vhosts.ComputedSendTimeout(appName)
	case "underscore-in-headers":
		value = nginx_vhosts.ComputedUnderscoreInHeaders(appName)
	case "x-forwarded-for-value":
		value = nginx_vhosts.ComputedXForwardedForValue(appName)
	case "x-forwarded-port-value":
		value = nginx_vhosts.ComputedXForwardedPortValue(appName)
	case "x-forwarded-proto-value":
		value = nginx_vhosts.ComputedXForwardedProtoValue(appName)
	case "x-forwarded-ssl":
		value = nginx_vhosts.ComputedXForwardedSSL(appName)
	}

	return value
}

func globalValue(appName string, property string) string {
	var value string
	switch property {
	case "access-log-format":
		value = nginx_vhosts.GlobalAccessLogFormat()
	case "access-log-path":
		value = nginx_vhosts.GlobalAccessLogPath()
	case "allow-loopback":
		value = nginx_vhosts.GlobalAllowLoopback()
	case "allow-unmapped-ports":
		value = nginx_vhosts.GlobalAllowUnmappedPorts()
	case "allow-regex-captures":
		value = nginx_vhosts.GlobalAllowRegexCaptures()
	case "allow-scripting":
		value = nginx_vhosts.GlobalAllowScripting()
	case "allow-variable-paths":
		value = nginx_vhosts.GlobalAllowVariablePaths()
	case "bind-address-ipv4":
		value = nginx_vhosts.GlobalBindAddressIPv4()
	case "bind-address-ipv6":
		value = nginx_vhosts.GlobalBindAddressIPv6()
	case "client-body-timeout":
		value = nginx_vhosts.GlobalClientBodyTimeout()
	case "client-header-timeout":
		value = nginx_vhosts.GlobalClientHeaderTimeout()
	case "client-max-body-size":
		value = nginx_vhosts.GlobalClientMaxBodySize()
	case "disable-custom-config":
		value = nginx_vhosts.GlobalDisableCustomConfig()
	case "dns-resolver":
		value = nginx_vhosts.GlobalDnsResolver()
	case "dns-resolver-timeout":
		value = nginx_vhosts.GlobalDnsResolverTimeout()
	case "dns-zone":
		value = nginx_vhosts.GlobalDnsZone()
	case "error-log-path":
		value = nginx_vhosts.GlobalErrorLogPath()
	case "hsts-include-subdomains":
		value = nginx_vhosts.GlobalHSTSIncludeSubdomains()
	case "hsts-max-age":
		value = nginx_vhosts.GlobalHSTSMaxAge()
	case "hsts-preload":
		value = nginx_vhosts.GlobalHSTSPreload()
	case "hsts":
		value = nginx_vhosts.GlobalHSTS()
	case "http2":
		value = nginx_vhosts.GlobalHTTP2()
	case "http3":
		value = nginx_vhosts.GlobalHTTP3()
	case "keepalive-timeout":
		value = nginx_vhosts.GlobalKeepaliveTimeout()
	case "lingering-timeout":
		value = nginx_vhosts.GlobalLingeringTimeout()
	case "nginx-conf-sigil-path":
		value = nginx_vhosts.GlobalNginxConfSigilPath()
	case "nginx-service-command":
		value = nginx_vhosts.GlobalNginxServiceCommand()
	case "validation-image":
		value = nginx_vhosts.GlobalValidationImage()
	case "validator-policy":
		value = nginx_vhosts.GlobalValidatorPolicy()
	case "proxy-buffer-size":
		value = nginx_vhosts.GlobalProxyBufferSize()
	case "proxy-buffering":
		value = nginx_vhosts.GlobalProxyBuffering()
	case "proxy-buffers":
		value = nginx_vhosts.GlobalProxyBuffers()
	case "proxy-busy-buffers-size":
		value = nginx_vhosts.GlobalProxyBusyBuffersSize()
	case "proxy-http-version":
		value = nginx_vhosts.GlobalProxyHttpVersion()
	case "proxy-connect-timeout":
		value = nginx_vhosts.GlobalProxyConnectTimeout()
	case "proxy-read-timeout":
		value = nginx_vhosts.GlobalProxyReadTimeout()
	case "proxy-send-timeout":
		value = nginx_vhosts.GlobalProxySendTimeout()
	case "proxy-keepalive":
		value = nginx_vhosts.GlobalProxyKeepalive()
	case "send-timeout":
		value = nginx_vhosts.GlobalSendTimeout()
	case "underscore-in-headers":
		value = nginx_vhosts.GlobalUnderscoreInHeaders()
	case "x-forwarded-for-value":
		value = nginx_vhosts.GlobalXForwardedForValue()
	case "x-forwarded-port-value":
		value = nginx_vhosts.GlobalXForwardedPortValue()
	case "x-forwarded-proto-value":
		value = nginx_vhosts.GlobalXForwardedProtoValue()
	case "x-forwarded-ssl":
		value = nginx_vhosts.GlobalXForwardedSSL()
	}

	return value
}
