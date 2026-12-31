package common

import (
	"testing"

	. "github.com/onsi/gomega"
)

func TestIsHostReservedEnvKey(t *testing.T) {
	RegisterTestingT(t)

	reserved := []string{
		"PATH", "HOME", "ENV", "IFS", "PS4", "SHELLOPTS", "BASHOPTS", "CDPATH", "GLOBIGNORE", "SHELL",
		"BASH_ENV", "BASH_FUNC_x%%", "LD_PRELOAD", "LD_LIBRARY_PATH", "DOCKER_BIN", "DOCKER_HOST",
		"DOCKER_CONFIG", "DOKKU_ROOT", "DOKKU_GLOBAL_RUN_ARGS", "GIT_SSH_COMMAND", "PLUGIN_AVAILABLE_PATH",
		"SIGIL_DELIMS", "BUILDKIT_HOST", "BUILDX_GIT_INFO", "BUILDX_GIT_LABELS", "BUILDX_BUILDER",
		"PACK_HOME", "PACK_VOLUME_KEY", "PACK_HOMEPAGE", "CNB_REGISTRY_AUTH", "CNB_BUILD_CONFIG_DIR",
		"XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "AWS_CONFIG_FILE", "AWS_SHARED_CREDENTIALS_FILE", "AWS_PROFILE",
		"AWS_DEFAULT_PROFILE", "AWS_WEB_IDENTITY_TOKEN_FILE", "AWS_CA_BUNDLE", "AWS_CONTAINER_CREDENTIALS_FULL_URI",
		"AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE", "AWS_EC2_METADATA_SERVICE_ENDPOINT", "AWS_ENDPOINT_URL",
		"AWS_ENDPOINT_URL_STS", "AWS_ECR_CACHE_DIR", "AWS_ECR_DISABLE_CACHE", "CLOUDSDK_PYTHON", "AZURE_CLIENT_SECRET", "GOOGLE_APPLICATION_CREDENTIALS",
		"GOOGLE_EXTERNAL_ACCOUNT_ALLOW_EXECUTABLES", "EXPERIMENTAL_BUILDKIT_SOURCE_POLICY", "TMPDIR", "HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "NO_PROXY", "no_proxy",
		"ALL_PROXY", "all_proxy", "SSL_CERT_FILE", "SSL_CERT_DIR",
	}
	for _, key := range reserved {
		Expect(IsHostReservedEnvKey(key)).To(BeTrue(), key)
	}

	allowed := []string{
		"DATABASE_URL", "NODE_ENV", "IMAGE", "SSH_USER", "NAME", "GITHUB_TOKEN", "DOCKERFILE_PATH",
		"MY_PATH", "path", "PROXY", "BUILDPACK_URL", "DOKKU", "LD", "BUILDX",
		"TMP", "tmpdir", "PACK", "PACKAGE_NAME", "CNB", "XDG", "WEBPACK_PUBLIC_PATH", "pack_home", "AWS_ACCESS_KEY_ID",
		"AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_REGION", "AWS_DEFAULT_REGION", "AWS_ENDPOINT", "AWS_CONTAINER",
		"AZURE", "GOOGLE_CLOUD_PROJECT", "aws_config_file", "AWS_ECR", "CLOUDSDK_CONFIG",
	}
	for _, key := range allowed {
		Expect(IsHostReservedEnvKey(key)).To(BeFalse(), key)
	}
}

func TestFilterHostReservedEnv(t *testing.T) {
	RegisterTestingT(t)

	env := map[string]string{
		"BASH_ENV":     "$(id)",
		"DATABASE_URL": "postgres://",
		"DOCKER_BIN":   "sh",
		"PATH":         "/app/bin",
	}
	Expect(FilterHostReservedEnv(env)).To(Equal(map[string]string{"DATABASE_URL": "postgres://"}))
	Expect(env).To(HaveLen(4))
}

func TestIsValidAppUser(t *testing.T) {
	RegisterTestingT(t)

	for _, value := range []string{"herokuishuser", "postgres", "_apt", "www-data", "app_1", "1000", "0"} {
		Expect(IsValidAppUser(value)).To(BeTrue(), value)
	}

	for _, value := range []string{"", "x --privileged", "Root", "1user", "user\"", "a/b", "user name", "-user", "abcdefghijklmnopqrstuvwxyz0123456", "12345678901"} {
		Expect(IsValidAppUser(value)).To(BeFalse(), value)
	}
}
