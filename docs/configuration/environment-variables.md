# Environment Variables

Typically an application will require some configuration to run properly. Dokku supports application configuration via environment variables. Environment variables may contain private data, such as passwords or API keys, so it is not recommended to store them in your application's repository.

The `config` plugin provides the following commands to manage your variables:

```
config:show (<app>|--global)                                                                      Pretty-print an app or global environment
config:bundle (<app>|--global) [--merged]                                                         Bundle environment into tarfile
config:clear (<app>|--global)                                                                     Clears environment variables
config:export (<app>|--global) [--format <format>]                                                Export a global or app environment
config:get (<app>|--global) KEY                                                                   Display a global or app-specific config value
config:import [--no-restart] [--replace] (<app>|--global) [FILE|-]                                Import environment from file
config:keys (<app>|--global) [--merged]                                                           Show keys set in environment
config:set [--encoded] [--no-restart] [--replace] (<app>|--global) KEY1=VALUE1 [KEY2=VALUE2 ...]  Set one or more config vars
config:unset [--no-restart] (<app>|--global) KEY1 [KEY2 ...]                                      Unset one or more config vars
```

> For security reasons - and as per [docker recommendations](https://github.com/docker/docker/issues/13490) - Dockerfile-based deploys have variables available _only_ during runtime, as noted in [this issue](https://github.com/dokku/dokku/issues/1860). Consider using [build arguments](/docs/deployment/builders/dockerfiles.md#build-time-configuration-variables) to expose variables during build-time for Dockerfile apps.

Environment variables are available both at run time and during the application build/compilation step for buildpack-based deploys.

For buildpack deploys, Dokku will create a  `/app/.env` file that can be used for legacy buildpacks. Note that this is _not_ updated when `config:set` or `config:unset` is called, and is only written during a `deploy` or `ps:rebuild`. Developers are encouraged to instead read from the application environment directly, as the proper values will be available then.

> [!NOTE]
> Global environment variables are sourced first, followed by the [environment variable groups](/docs/configuration/environment-variable-groups.md) the app belongs to, followed by app-specific environment variables. This means that app-specific variables will take precedence over group variables, which in turn take precedence over global variables. Configuring global environment variables should be considered potentially dangerous as configuration applies to all applications.

You can set multiple environment variables at once:

```shell
dokku config:set node-js-app APP_ENV=prod COMPILE_ASSETS=1
```

Whitespace and special characters get tricky. If you are using dokku locally you don't need to do any special escaping. If you are using dokku over ssh you will need to backslash-escape spaces:

```shell
dokku config:set node-js-app KEY="VAL\ WITH\ SPACES"
```

Dokku can also read base64 encoded values. That's the easiest way to set a value with newlines or spaces. To set a value with newlines you need to base64 encode it first and pass the `--encoded` flag:

```shell
dokku config:set --encoded node-js-app KEY="$(base64 -w 0 ~/.ssh/id_rsa)"
```

Decoded values are stored byte-for-byte exactly as they were encoded. Be aware that `echo "value" | base64` appends a trailing `\n` before encoding because `echo` always adds a newline, and that newline becomes part of the stored value. This is rarely what you want for short inline values - use `printf '%s'` or `echo -n` instead:

```shell
dokku config:set --encoded node-js-app KEY="$(printf '%s' "myvalue" | base64 -w 0)"
dokku config:set --encoded node-js-app KEY="$(echo -n "myvalue" | base64 -w 0)"
```

For multi-line values from a file (such as an SSH private key), `cat` and `base64 -w 0` preserve the file contents exactly:

```shell
dokku config:set --encoded node-js-app KEY="$(cat ~/.ssh/id_rsa | base64 -w 0)"
```

If the environment cannot be written to disk, `config:set`, `config:unset` and `config:clear` report the failure and exit non-zero without restarting the application. The previous environment is left intact, so the command can be retried once the underlying problem - a full disk or the wrong permissions on `$DOKKU_LIB_ROOT/config/<app>` being the usual causes - has been dealt with.

When setting or unsetting environment variables, you may wish to avoid an application restart. This is useful when developing plugins or when setting multiple environment variables in a scripted manner. To do so, use the `--no-restart` flag:

```shell
dokku config:set --no-restart node-js-app APP_ENV=prod
```

If you wish to have the variables output in an `eval`-compatible form, you can use the `config:export` command

```shell
dokku config:export node-js-app
# outputs variables in the form:
#
#   export APP_ENV='prod'
#   export COMPILE_ASSETS='1'

# source in all the node-js-app app environment variables
eval $(dokku config:export node-js-app)
```

You can control the format of the exported variables with the `--format` flag. `--format=shell` will output the variables in a single-line for usage in command-line utilities:

```shell
dokku config:export --format shell node-js-app

# outputs variables in the form:
#
#   APP_ENV='prod' COMPILE_ASSETS='1'
```

## Importing environment variables

Environment variables can be imported with the `config:import` command. Imported variables are merged into the existing environment. The input can be in `envfile` (default) or `json` format, and `-` reads it from stdin:

```shell
dokku config:import node-js-app - < node-js-app.env
dokku config:import --format json node-js-app - < node-js-app.json
```

A file path is read on the Dokku server. File paths can be used by `root` on the server, for example `dokku config:import node-js-app /root/node-js-app.env`. Other users, including users running commands over ssh, can only use file paths within the app's directory (`/home/dokku/node-js-app` by default), and `config:import --global` only accepts file paths from `root`. In all other cases, pass the contents on stdin with `-`. The imported file is never modified, and lines that cannot be parsed or have invalid keys are skipped.

## Replacing all environment variables

> [!IMPORTANT]
> New as of 0.39.0

To make an environment exactly match a given set of variables in a single change, pass the `--replace` flag to `config:set` or `config:import`. Any variable that is not given is unset, and the app is restarted once:

```shell
dokku config:set --replace node-js-app APP_ENV=prod COMPILE_ASSETS=1
dokku config:import --replace node-js-app ./node-js-app.env
```

If the environment already matches the given variables, nothing is written and the app is not restarted, so the same command can be run repeatedly.

Some variables in an app's environment are managed by Dokku itself, such as the variable holding the deployed git revision (`GIT_REV` by default, see `git:set <app> rev-env-var`). These are kept when they are not given, and are overwritten when they are. The global environment has no managed variables, so `config:set --global --replace` replaces it exactly.

To remove every variable from an environment, use `config:clear` instead.

## Setting Environment Variables via app.json

Environment variables can also be declared in an `app.json` file in your repository root. This is useful for setting default values, generating secrets, or requiring certain variables to be set before deployment.

```json
{
  "env": {
    "SIMPLE_VAR": "default_value",
    "SECRET_KEY": {
      "description": "A secret key for signing tokens",
      "generator": "secret"
    },
    "DATABASE_URL": {
      "description": "PostgreSQL connection string",
      "required": true
    }
  }
}
```

Environment variables from `app.json` are processed during the first deploy, before the predeploy script runs. Variables can be configured as:

- **Simple string values**: Set as defaults if not already configured
- **Generated secrets**: Use `"generator": "secret"` to auto-generate a 64-character hex string
- **Required variables**: Use `"required": true` to prompt for or require a value
- **Synced variables**: Use `"sync": true` to update the value on every deploy

For full details on the `env` schema and behavior, see the [app.json documentation](/docs/appendices/file-formats/app-json.md#env).

## Special Config Variables

The following config variables have special meanings and can be set in a variety of ways. Unless specified via global app config, the values may not be passed into applications. Usage of these values within applications should be considered unsafe, as they are an internal configuration values that may be moved to the internal properties system in the future.

> [!WARNING]
> This list is not exhaustive, and may vary from version to version.

| Name                           | Default                         | How to modify                                                                                                                                    | Description                                                                                                |
| ------------------------------ | ------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------ | ---------------------------------------------------------------------------------------------------------- |
| `DOKKU_ROOT`                   | `~dokku`                        | `/etc/environment`                                                                                                                               | The root directory where dokku will store application repositories, as well as certain configuration files. |
| `DOKKU_IMAGE`                  | `gliderlabs/herokuish`          | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | The default image to use when building herokuish containers. Deprecated in favor of using `buildpacks:set-property` |
| `DOKKU_LIB_ROOT`               | `/var/lib/dokku`                | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | The directory where plugins, certain data, and general configuration is stored. |
| `PLUGIN_PATH`                  | `$DOKKU_LIB_ROOT/plugins"`      | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | The top-level directory where plugins are stored. |
| `PLUGIN_AVAILABLE_PATH`        | `$PLUGIN_PATH/available"`       | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | The directory that holds all available plugins, including core. |
| `PLUGIN_ENABLED_PATH`          | `$PLUGIN_PATH/enabled"`         | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | The directory that holds all enabled plugins, including core. |
| `PLUGIN_CORE_PATH`             | `$DOKKU_LIB_ROOT/core-plugins"` | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | The directory that stores all core plugins. |
| `PLUGIN_CORE_AVAILABLE_PATH`   | `$PLUGIN_CORE_PATH/available"`  | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | The directory that stores all available core plugins. |
| `PLUGIN_CORE_ENABLED_PATH`     | `$PLUGIN_CORE_PATH/enabled"`    | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | The directory that stores all enabled core plugins. |
| `DOKKU_LOGS_DIR`               | `/var/log/dokku`                | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | Where dokku logs should be written to. |
| `DOKKU_LOGS_HOST_DIR`          | `$DOKKU_LOGS_DIR`               | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | A path on the host that will be mounted into the vector logging container. |
| `DOKKU_EVENTS_LOGFILE`         | `$DOKKU_LOGS_DIR/events.log`    | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | Where the events log file is written to. |
| `DOKKU_APP_NAME`               | none                            | `--app APP` flag                                                                                                                                 | Name of application to work on. Respected by core plugins. |
| `DOKKU_APPS_FORCE_DELETE`      | none                            | `--force` flag                                                                                                                                   | Whether to force delete an application. Also used by other plugins for destructive actions. |
| `DOKKU_DISABLE_TTY`            | none                            | `dokku run --no-tty` <br /> environment                                                                                                          | Forces `dokku run` to treat the session as non-interactive. |
| `DOKKU_FORCE_TTY`              | none                            | `dokku run --force-tty` <br /> environment                                                                                                       | Forces `dokku run` to treat the session as interactive. |
| `DOKKU_PRESERVE_ENV`           | none                            | `/etc/default/dokku` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*` <br /> environment                                                       | Comma-separated list of extra environment variable names to carry across the privilege drop to the `dokku` user. See [Forwarding environment variables](#forwarding-environment-variables). |
| `DOKKU_CHECKS_URL`             | `https://dokku.com/docs/deployment/zero-downtime-deploys/` | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                | Url displayed during deployment when no CHECKS file exists. |
| `DOKKU_QUIET_OUTPUT`           | none                            | `--quiet` flag                                                                                                                                   | Silences certain header output for `dokku` commands. |
| `DOKKU_RM_CONTAINER`           | none                            | `dokku run` <br /> `dokku run:detached`                                                                                                          | Set by `dokku run` to remove one-off containers when they exit. Ignored when set with `dokku config:set`. |
| `DOKKU_TRACE`                  | none                            | `dokku trace:on`   <br /> `dokku trace:off` <br /> `--trace` flag                                                                                | Turn on very verbose debugging. |
| `DOKKU_SYSTEM_GROUP`           | `dokku`                         | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | System group to chown files as. |
| `DOKKU_SYSTEM_USER`            | `dokku`                         | `/etc/environment` <br /> `~dokku/.dokkurc` <br /> `~dokku/.dokkurc/*`                                                                           | System user to chown files as. |

## Names reserved for host processes

App and global config is the environment of an app's containers. Dokku never loads it into its own shell, and never places the following names in the environment of a process it runs on the host, such as `docker`, `pack`, `nixpacks`, `railpack` or `sigil`:

- `PATH`, `HOME`, `ENV`, `IFS`, `PS4`, `SHELLOPTS`, `BASHOPTS`, `CDPATH`, `GLOBIGNORE`, `SHELL` and `TMPDIR`
- `HTTP_PROXY`, `HTTPS_PROXY`, `NO_PROXY` and `ALL_PROXY`, in upper and lower case, and `SSL_CERT_FILE` and `SSL_CERT_DIR`
- `AWS_CONFIG_FILE`, `AWS_SHARED_CREDENTIALS_FILE`, `AWS_PROFILE`, `AWS_DEFAULT_PROFILE`, `AWS_WEB_IDENTITY_TOKEN_FILE`, `AWS_CA_BUNDLE`, `GOOGLE_APPLICATION_CREDENTIALS`, `GOOGLE_EXTERNAL_ACCOUNT_ALLOW_EXECUTABLES`, `CLOUDSDK_PYTHON` and `EXPERIMENTAL_BUILDKIT_SOURCE_POLICY`, and any name starting with `AWS_CONTAINER_`, `AWS_ECR_`, `AWS_ENDPOINT_URL`, `AWS_EC2_METADATA_SERVICE_ENDPOINT` or `AZURE_`. Other `AWS_` names, such as `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and `AWS_REGION`, are not reserved.
- any name starting with `BASH_`, `BUILDKIT_`, `BUILDX_`, `CNB_`, `DOCKER_`, `DOKKU_`, `GIT_`, `LD_`, `PACK_`, `PLUGIN_`, `SIGIL_` or `XDG_`

These names can still be set with `config:set`, and are still passed to the app's containers, with their value given inline to `docker container create`. A value for one of these names that spans several lines is skipped with a warning, as it cannot be passed inline.

Because they never reach the host environment:

- Build options that take their value from the app config, such as a value-less `--build-arg KEY` for the `dockerfile` builder or `--env KEY` for the `nixpacks`, `railpack` and `pack` builders, cannot use these names. Give the value inline instead, as in `--build-arg KEY=VALUE`.
- These names are not available to `nginx.conf.sigil` or `CHECKS` templates.
- Setting one of them with `config:set` does not change how Dokku itself runs. Settings for Dokku and the tools it runs, such as `DOCKER_BUILDKIT`, `BUILDKIT_PROGRESS`, `DOKKU_CNB_BUILDER`, `DOKKU_IMAGE`, `PACK_VOLUME_KEY` or a proxy for `pack` and the other builders to use on the host, belong in `/etc/default/dokku` or `~dokku/.dokkurc`, set with `export` so that the tools Dokku runs receive them, as in `export HTTP_PROXY=http://proxy.example.com:3128`. The exception is `BUILDX_GIT_INFO` and `BUILDX_GIT_LABELS`: Dokku sets both to `false` for every command after reading `/etc/default/dokku` and `~dokku/.dokkurc`, so they cannot be turned on. See [source control information in images](/docs/deployment/builders/builder-management.md#source-control-information-in-images).

A value-less option such as `--build-arg KEY`, `--env KEY` or `-e KEY` takes its value from the environment of the tool Dokku runs. That environment holds the app's config and every variable exported in `/etc/default/dokku` or the dokkurc files, so anyone who can add docker options to an app can read those exported values in a build or container.

Plugin triggers do not receive the app config in their environment. A plugin that needs a config value reads it with the `config-get` trigger or `config_get`.

## Forwarding environment variables

When `dokku` is invoked by any user other than `dokku` - `root`, or a member of the `sudo` group - it
re-executes itself as the `dokku` user. Most configuration does not need to survive that step, since
`/etc/default/dokku`, `~dokku/dokkurc` and `~dokku/.dokkurc/*` are read again by the re-executed
process, and `/etc/environment` is applied by PAM.

What cannot be recomputed is state that belongs to the invocation itself, so those variables are
named explicitly and forwarded:

| Variable | Source |
| --- | --- |
| `DOKKU_APP_NAME`, `DOKKU_APPS_FORCE_DELETE`, `DOKKU_QUIET_OUTPUT`, `DOKKU_TRACE` | the `--app`, `--force`, `--quiet` and `--trace` global flags, or the environment |
| `DOKKU_GLOBAL_FLAGS` | the global flags given before the command, replayed by plugins that need them |
| `DOKKU_DISABLE_TTY`, `DOKKU_FORCE_TTY` | the `dokku run` tty flags, or the environment |
| `DOKKU_PRESERVE_ENV` | the list below |
| `SSH_USER`, `SSH_NAME`, `NAME`, `FINGERPRINT`, `SSH_ORIGINAL_COMMAND` | the ssh session the command arrived on |
| `DOCKER_BIN`, `DOKKU_CNB_BUILDER`, `DOKKU_EVENTS_LOGFILE`, `DOKKU_HOST_ROOT`, `DOKKU_IMAGE`, `DOKKU_LIB_PATH`, `DOKKU_LOGS_DIR`, `DOKKU_LOGS_HOST_DIR`, `DOKKU_ROOT`, `DOKKU_SYSTEM_GROUP`, `DOKKU_SYSTEM_USER`, `PLUGIN_PATH`, `PLUGIN_AVAILABLE_PATH`, `PLUGIN_ENABLED_PATH`, `PLUGIN_CORE_PATH`, `PLUGIN_CORE_AVAILABLE_PATH`, `PLUGIN_CORE_ENABLED_PATH` | the environment, so the re-executed process derives the same paths as the caller |
| `DOKKU_INIT_SYSTEM`, `DOKKU_LIB_HOST_ROOT` | the environment, which is where they live while a Docker image is being built |

`DOKKU_PID` is deliberately not forwarded: it is unset before the privilege drop so the re-executed
process gets its own.

To forward anything else - a variable read by a third-party plugin, or a one-off override of a
setting that normally lives in `/etc/default/dokku` - name it in `DOKKU_PRESERVE_ENV`:

```shell
DOKKU_PRESERVE_ENV=DOCKER_BUILDKIT DOCKER_BUILDKIT=0 dokku ps:rebuild node-js-app
```

Set it persistently to forward a variable for every invocation:

```shell
echo "export DOKKU_PRESERVE_ENV=MY_PLUGIN_DEBUG" | sudo tee -a /etc/default/dokku
```

Variables sudo manages for the target user - `HOME`, `PATH`, `SHELL`, `USER`, `LOGNAME`, `MAIL` and
`SUDO_*` - are never forwarded, and naming them in `DOKKU_PRESERVE_ENV` is not supported.

## Properties

### Internal properties

The following property is recorded internally by the config plugin and is not exposed via `config:report`:

| Property | Description | Source |
|---|---|---|
| `env-migrated` | Migration sentinel that records that the per-app or global `ENV` file has been drained out of its pre-0.38.0 location into the config path. The drain happens once: a file found at the old path once this is recorded is never imported, since the config path holds every change made since. Such a file is removed when it agrees with the current config, and otherwise moved aside to `ENV.migrated` with the keys it disagrees on named in a warning. The preserved copy is left for review and should be deleted afterwards, since it holds keys that were unset on purpose | `plugins/config/migrate.go` writes `"true"` once the file has been drained |
