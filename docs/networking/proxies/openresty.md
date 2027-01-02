# OpenResty Proxy

> [!IMPORTANT]
> New as of 0.31.0

Dokku can provide integration with the [OpenResty](https://openresty.org/) proxy service by utilizing the Docker label-based integration implemented by [openresty-docker-proxy](https://github.com/dokku/openresty-docker-proxy).

```
openresty:report [<app>] [<flag>]            # Displays a openresty report for one or more apps
openresty:logs [--num num] [--tail]          # Display openresty log output
openresty:set <app> <property> (<value>)     # Set or clear an openresty property for an app
openresty:show-config <app>                  # Display openresty compose config
openresty:start                              # Starts the openresty server
openresty:stop                               # Stops the openresty server
```

## Requirements

Using the `openresty` plugin integration requires the `docker-compose-plugin` for Docker. See [this document](https://docs.docker.com/compose/install/) from the Docker documentation for more information on the installation process for the `docker-compose-plugin`.

## Usage

> [!WARNING]
> As using multiple proxy plugins on a single Dokku installation can lead to issues routing requests to apps, doing so should be avoided. As the default proxy implementation is nginx, users are encouraged to stop the nginx service before switching to OpenResty.

The OpenResty plugin has specific rules for routing requests:

- OpenResty integration is exposed via docker labels attached to containers. Changes in labels require either app deploys or rebuilds.
- While OpenResty will respect labels associated with other containers, only `web` containers have OpenResty labels injected by the plugin.
- Only `http:80` and `https:443` port mappings are supported at this time.
- Requests are routed as soon as the container is running, before Dokku's healthchecks have passed. See the [healthchecks](#healthchecks) section for how failed requests to a container that is not yet listening are handled.

### Healthchecks

When an app has a readiness healthcheck defined in its `app.json` file with a `path` property, Dokku automatically generates OpenResty healthcheck labels. These configure OpenResty to periodically check each container and stop routing traffic to containers that fail the check until they pass again.

The following `app.json` healthcheck properties are mapped to OpenResty labels:

| app.json Property | OpenResty Label | Description |
|-------------------|-----------------|-------------|
| `path`            | `openresty.healthcheck-path`      | The HTTP path to check (required) |
| `port`            | `openresty.healthcheck-port`      | The port to check |
| `scheme`          | `openresty.healthcheck-scheme`    | The scheme to use (`http` or `https`) |
| `timeout`         | `openresty.healthcheck-timeout`   | Timeout in seconds (defaults to `5`) |
| `wait`            | `openresty.healthcheck-interval`  | Interval between checks in seconds (defaults to `5`) |
| `attempts`        | `openresty.healthcheck-fall`      | Number of successive failed checks before a container is taken out of rotation (defaults to `3`) |
| `httpHeaders`     | `openresty.healthcheck-header.<name>` | Headers to send with the check. A `Host` header is set via `openresty.healthcheck-host` instead |

If no `Host` header is specified, the first app domain is used, matching the header Dokku sends during deploy checks. Headers with invalid names or values containing quotes, backslashes, or control characters are skipped.

Additionally, the following labels are generated so that a request that fails to connect to a container is retried against another container, and the failing container is immediately taken out of rotation:

| OpenResty Label | Value | Description |
|-----------------|-------|-------------|
| `openresty.upstream-max-fails` | `1` | Number of failed requests before a container is taken out of rotation |
| `openresty.upstream-fail-timeout` | the healthcheck `wait` value, or `5s` | How long a container is taken out of rotation after a failed request |
| `openresty.proxy-next-upstream-timeout` | `5s` | How long a failed request may be retried against other containers |

OpenResty considers a new container healthy until it fails a check or a request to it fails to connect, and healthcheck state is reset whenever the OpenResty configuration is reloaded. Responses with a `2xx` or `3xx` status are considered healthy, and the `content` property is not supported.

The status of all checked upstreams can be viewed from within the OpenResty container:

```shell
docker exec openresty-openresty-1 wget -qO- http://127.0.0.1:8999/upstream-healthcheck-status
```

> [!NOTE]
> Only the first readiness healthcheck with a `path` property is used. Apps without one are routed as soon as the container is running, though requests that fail to connect to a container are still retried against other containers. See the [zero downtime deploys documentation](/docs/deployment/zero-downtime-deploys.md#healthchecks-and-label-based-proxies) for more information.

### Switching to OpenResty

To use the OpenResty plugin, use the `proxy:set` command for the app in question:

```shell
dokku proxy:set node-js-app type openresty
```

This will enable the docker label-based OpenResty integration. All future deploys will inject the correct labels for OpenResty to read and route requests to containers. Due to the docker label-based integration used by OpenResty, a single deploy or rebuild will be required before requests will route successfully.

```shell
dokku ps:rebuild node-js-app
```

Any changes to domains or port mappings will also require either a deploy or rebuild.

### Starting OpenResty container

OpenResty can be started via the `openresty:start` command. This will start a OpenResty container via the `docker compose up` command.

```shell
dokku openresty:start
```

### Stopping the OpenResty container

OpenResty may be stopped via the `openresty:stop` command.

```shell
dokku openresty:stop
```

The OpenResty container will be stopped and removed from the system. If the container is not running, this command will do nothing.

### Showing the OpenResty compose config

For debugging purposes, it may be useful to show the OpenResty compose config. This can be achieved via the `openresty:show-config` command.

```shell
dokku openresty:show-config
```

### Customizing the OpenResty container image

While the default OpenResty image is hardcoded, users may specify an alternative by setting the `image` property with the `--global` flag:

```shell
dokku openresty:set --global image dokku/openresty-docker-proxy:0.5.6
```

### Checking the OpenResty container's logs

It may be necessary to check the OpenResty container's logs to ensure that OpenResty is operating as expected. This can be performed with the `openresty:logs` command.

```shell
dokku openresty:logs
```

This command also supports the following modifiers:

```shell
--num NUM        # the number of lines to display
--tail           # continually stream logs
```

You can use these modifiers as follows:

```shell
dokku openresty:logs --tail --num 10
```

The above command will show logs continually from the openresty container, with an initial history of 10 log lines

### Binding the OpenResty ports to specific addresses

By default, the OpenResty container publishes port `80`, and port `443` when letsencrypt is enabled, on every host address. To publish them on specific host addresses only, set the `publish-addresses` property with the `--global` flag to an IP address or a comma-separated list of IP addresses with no spaces:

```shell
dokku openresty:set --global publish-addresses 127.0.0.1,10.0.0.2
```

This avoids conflicts with other services on the host that listen on the same port on a single address. Linux refuses a wildcard bind such as `0.0.0.0:443` while another process listens on, for example, `127.0.0.2:443`, but publishing on `127.0.0.1:443` or `10.0.0.2:443` succeeds. IPv6 addresses are supported.

Unset the property to publish on every host address again:

```shell
dokku openresty:set --global publish-addresses
```

After modifying, the OpenResty container will need to be restarted.

### Customizing Openresty Settings for an app

#### OpenResty Properties

The OpenResty plugin supports all properties supported by the `nginx:set` command via `openresty:set`. At this time, please consult the nginx documentation for more information on what properties are available. Values are checked against the same formats as `nginx:set`, and a deploy fails if a stored value does not match its format. `access-log-path` and `error-log-path` must be `off`, `/dev/null`, `/dev/stdout`, `/dev/stderr`, or a file in `/var/log/nginx` inside the OpenResty container.

Please note that the oldest running container will be used for OpenResty configuration, and thus newer config may not apply until older app containers are retired during/after a deploy, depending on your zero-downtime settings.

#### Custom OpenResty Templates

At this time, the OpenResty plugin does not allow complete customization of the template used to manage an app's vhost. Apps will use a template provided by the OpenResty container to proxy requests. See the next section for documentation on how to configure portions of the template.

#### Injecting custom snippets into the OpenResty config

The OpenResty plugin allows users to specify templates in their repository for auto-injection into the OpenResty config. Please note that this configuration should be validated prior to deployment or may cause outages in your OpenResty proxy layer.

The following folders within an app repository may have `*.conf` files that will be automatically injected into the OpenResty config.

- `openresty/http-includes/`: Injected in the `server` block serving http(s) requests for the app.
- `openresty/http-location-includes/`: Injected in the `location` block that proxies to the app in the app's respective `server` block.

Custom snippets filenames may only include alphanumeric, underscore, and dot characters. For security reasons, filenames that contain other characters will be ignored.

For apps deployed from an image via `git:from-image` or `git:load-image`, the folders are read from the image's `WORKDIR`. Either folder must not be a symlink in the image, or the deploy will fail.

Snippets may not use directives that load code or modules into the OpenResty master process: `init_by_lua*`, `perl*`, `load_module` and `ssl_engine`. Snippets are also checked against these rules:

- `include`, `root`, `alias`, `autoindex`, the `*_store` directives, the `*_cache_path` and `*_temp_path` directives, and directives that load files when the config is loaded, such as `ssl_certificate`, `ssl_certificate_key` and `js_import`, are not allowed.
- `access_log` and `error_log` may only write to `/var/log/nginx`, or to `off`, `stderr`, `syslog:`, `memory:`, `/dev/null`, `/dev/stdout` and `/dev/stderr`.
- Variables in `rewrite` replacements, and `try_files`, `index`, `error_page` and other uri targets, are not allowed unless the `allow-variable-paths` property is `true`. When allowed, and in log paths, variables may only be `$host`, `$uri`, `$document_uri` and a few variables that hold the root ([unsafe-path-variable](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/unsafe-path-variable.md)).
- Regex captures such as `$1` are not allowed in log paths, nor in uri targets unless the global `allow-regex-captures` property and the app's `allow-variable-paths` property are both `true`, since a `map` in another app's config can set them inside this app's requests ([unsafe-regex-capture](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/unsafe-regex-capture.md)).
- `.` and `..` segments are not allowed in uri targets and other paths, also when written as `%2e` or when a variable next to them is empty, and `server_name` must be a host name or one of nginx's wildcard forms.
- `proxy_pass`, `fastcgi_pass`, `uwsgi_pass`, `scgi_pass`, `grpc_pass`, `memcached_pass`, `server` entries in `upstream` blocks and `resolver` addresses may not use a `unix:` socket. A `*_pass` target with a variable is allowed only when the text before the variable fixes its host.
- Directives that run Lua or njs code in worker processes, such as `content_by_lua_block`, `access_by_lua_file` and `js_content`, are not allowed unless the `allow-scripting` property is `true`.
- `server_name` may only name the app's domains, the source domains of its [domain redirects](#domain-redirects), or the global domain when the app's own domains are disabled ([server-name-not-allowed](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/server-name-not-allowed.md)).
- `listen` may only use the host ports of the app's port mappings while the global `allow-unmapped-ports` property is `false`, may not use `default_server` or parameters that apply to every server on the same address and port, such as `proxy_protocol` and `reuseport`, may only use `ssl` on a port some app uses for `https` or `grpcs` and `http2` on a port some app uses for `https`, `grpcs` or `grpc`, and may only name the wildcard addresses, the addresses in the `bind-address-ipv4` and `bind-address-ipv6` properties, and `127.0.0.1` and `[::1]` while the global `allow-loopback` property is `true` ([listen-socket-option](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/listen-socket-option.md)).
- `proxy_pass`, `grpc_pass` and the other `*_pass` directives may not name the upstreams OpenResty renders for other apps, `<app>-web-<port>` for the web process type and `<app>-<process-type>-<port>` for every other process type in the app's formation or with a proxy route, only the app's own. An upstream name that two apps render is refused for both, such as `a-b-web-5000` for a route of app `a` to a process type named `b-web` and for the web process type of an app named `a-b`, since OpenResty renders both upstreams under the same name ([reserved-name](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/reserved-name.md)).
- Variables that `js_set` and `js_var` define, and named regex groups, are shared by every app, so they may not be built-in variables such as `$http_upgrade`, and must start with the app's variable prefix: `dokku_`, then the app name with each `_` written as `_u`, each `-` as `_h` and each `.` as `_d`, then `__`, such as `dokku_node_hjs_happ__` for `node-js-app` ([shared-variable-definition](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/shared-variable-definition.md)).

A deploy fails if a snippet does not follow these rules, cannot be parsed, or is larger than 1 MiB.

Lua and njs handlers in snippets can be allowed per app or globally with the `allow-scripting` property. Any user that can run `openresty:set` for an app can enable it for that app.

```shell
dokku openresty:set node-js-app allow-scripting true
dokku openresty:set --global allow-scripting true
```

Variables in uri targets can be allowed per app or globally with the `allow-variable-paths` property. Any user that can run `openresty:set` for an app can enable it for that app.

```shell
dokku openresty:set node-js-app allow-variable-paths true
dokku openresty:set --global allow-variable-paths true
```

Installations where every app's snippets are trusted can also allow regex captures such as `$1` in uri targets with the global-only `allow-regex-captures` property.

```shell
dokku openresty:set --global allow-regex-captures true
```

The global-only `allow-loopback` and `allow-unmapped-ports` properties are `true` by default, which lets `listen` in snippets name `127.0.0.1` and `[::1]` and use ports outside the app's port mappings. Other `127.0.0.0/8` addresses and `localhost` are always refused. Set them to `false` to keep one app's snippets from taking requests on another app's ports or on a loopback port a local service uses. They also apply while `validator-policy` is set, as described below.

```shell
dokku openresty:set --global allow-loopback false
dokku openresty:set --global allow-unmapped-ports false
```

> [!IMPORTANT]
> New as of 0.39.0

To stop injecting snippets from an app's repository or image, set the `disable-custom-config` property to `true`. It may be set per app or globally.

```shell
dokku openresty:set node-js-app disable-custom-config true
dokku openresty:set --global disable-custom-config true
```

Snippets are skipped on the next deploy or rebuild.

To check snippets against an [nginx-config-validator policy file](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/README.md#policy) of your own instead of the built-in rules above, set the global-only `validator-policy` property to the absolute path of the file. The file must be readable by the `dokku` user and is loaded when the property is set, so a missing or invalid file is refused. While it is set, the policy replaces the built-in rules and the `allow-scripting`, `allow-variable-paths` and `allow-regex-captures` properties are not used, but Dokku still adds the app's domains, ports, bind addresses, reserved upstream names and variable prefix to it, and still applies `allow-loopback` and `allow-unmapped-ports`, in the same way as for [nginx app configs](/docs/networking/proxies/nginx.md#using-a-custom-validator-policy). Keep the file owned by `root`, not writable by the `dokku` user, and outside of any directory mounted into an app's containers. Unset it to return to the built-in rules.

```shell
dokku openresty:set --global validator-policy /etc/dokku/openresty-policy.yml
dokku openresty:set --global validator-policy
```

### Domain redirects

> [!IMPORTANT]
> New as of 0.39.0

Domain redirects declared via `proxy:redirect:set` are rendered as `openresty.redirect.<n>.*` labels on the app's `web` containers, and redirect sources are removed from the `openresty.domains` label. The sidecar renders a `server {}` block per redirect, including the letsencrypt challenge location when letsencrypt is enabled. When the app uses an imported certificate that does not cover a redirect source, only the `http` redirect is rendered for that source. Run `dokku ps:rebuild <app>` after changing redirects so the containers are recreated with the new labels. See the [proxy management documentation](/docs/networking/proxy-management.md#domain-redirects) for usage.

### Label Management

The OpenResty plugin allows you to add custom container labels to apps. These labels are injected into containers during deployment and can be used to configure OpenResty behavior beyond what the plugin provides by default.

Refer to the upstream [openresty-docker-proxy](https://github.com/dokku/openresty-docker-proxy) documentation for more information on what labels are available.

#### Adding a label

To add a custom container label to an app, use the `openresty:labels:add` command:

```shell
dokku openresty:labels:add node-js-app openresty.directive value
```

This will add the label `openresty.directive=value` to the app's containers. After adding a label, you will need to rebuild or redeploy the app for the label to be applied to running containers.

```shell
dokku ps:rebuild node-js-app
```

Label names must start with `openresty.` and may only contain letters, numbers, `.`, `_`, `@`, `/` and `-`. The `openresty.domains`, `openresty.include-*`, `openresty.route.*` and `openresty.redirect.*` labels are refused, as they are set from the app's domains, routes, redirects and custom snippets. Label values may not contain semicolons, braces, quotes, backslashes or control characters such as newlines. A deploy fails if a stored label does not follow these rules. The error names the label to remove with `openresty:labels:remove`.

Labels whose names start with `caddy`, `traefik.`, `haproxy.` or `openresty.` that are set on the app's image, such as with a Dockerfile `LABEL` instruction or inherited from a base image, are checked against the same rules when the app is released, and the deploy fails if one does not follow them.

#### Removing a label

To remove a custom container label from an app, use the `openresty:labels:remove` command:

```shell
dokku openresty:labels:remove node-js-app openresty.directive
```

This will remove the specified label from the app. After removing a label, you will need to rebuild or redeploy the app for the change to be applied to running containers.

```shell
dokku ps:rebuild node-js-app
```

#### Showing labels

To view all custom container labels for an app, use the `openresty:labels:show` command:

```shell
dokku openresty:labels:show node-js-app
```

To view a specific label value, provide the label name:

```shell
dokku openresty:labels:show node-js-app openresty.directive
```

### SSL Configuration

The OpenResty plugin only supports automatic ssl certificates from it's letsencrypt integration. Managed certificates provided by the `certs` plugin are ignored.

#### Enabling letsencrypt integration

By default, letsencrypt is disabled and https port mappings are ignored. To enable, set the `letsencrypt-email` property with the `--global` flag:

```shell
dokku openresty:set --global letsencrypt-email automated@dokku.sh
```

After enabling, the OpenResty container will need to be restarted and apps will need to be rebuilt. All http requests will then be redirected to https.

#### Customizing the letsencrypt server

The letsencrypt integration is set to the production letsencrypt server by default. To change this, set the `letsencrypt-server` property with the `--global` flag:

```shell
dokku openresty:set --global letsencrypt-server https://acme-staging-v02.api.letsencrypt.org/directory
```

After enabling, the OpenResty container will need to be restarted and apps will need to be rebuilt to retrieve certificates from the new server.

#### Limiting letsencrypt to certain domains

> [!WARNING]
> Changing this value may cause OpenResty to fail to start if the value is not valid. Caution should be exercised when changing this value from the defaults.

In cases where your server's IP may have invalid domains pointing at it, limiting letsencrypt to certain allowed domains may be desirable to reduce spam requests on the Letsencrypt servers. The default is to allow all domains to have certificates retrieved, but this can be limited by specifying the `allowed-letsencrypt-domains-func-base64` global property.

The default internal value for `allowed-letsencrypt-domains-func-base64` is the base64 representation of `return true`, and is meant to be the body of a lua function that return a boolean value.

```shell
value="$(echo 'return true' | base64 -w 0)"
dokku openresty:set --global allowed-letsencrypt-domains-func-base64 $value
```

As this is a global value, once changed, OpenResty should be stopped and started again for the value to take effect:

```shell
dokku openresty:stop
dokku openresty:start
```

A more complex example would be to limit provisioning of certificates to domains in a specific list. The body of the lua function has access to a variable `domain`, and we can use it like so:

```shell
body='allowed_domains = {"domain.com", "extra-domain.com"}

for index, value in ipairs(allowed_domains) do
  if value == domain then
    return true
  end
end

return false
'
value="$(echo "$body" | base64 -w 0)"
dokku openresty:set --global allowed-letsencrypt-domains-func-base64 $value
```

To reset the value to the default, simply specify a blank value prior to restarting OpenResty:

```shell
dokku openresty:set --global allowed-letsencrypt-domains-func-base64
```

## Displaying OpenResty reports for an app

You can get a report about the app's OpenResty config using the `openresty:report` command:

```shell
dokku openresty:report
```

```
=====> node-js-app openresty information
       Openresty image:                   dokku/openresty-docker-proxy:0.5.6
       Openresty letsencrypt email:       automated@dokku.sh
=====> python-app openresty information
       Openresty image:                   dokku/openresty-docker-proxy:0.5.6
       Openresty letsencrypt email:       automated@dokku.sh
=====> ruby-app openresty information
       Openresty image:                   dokku/openresty-docker-proxy:0.5.6
       Openresty letsencrypt email:       automated@dokku.sh
```

You can run the command for a specific app also.

```shell
dokku openresty:report node-js-app
```

```
=====> node-js-app openresty information
       Openresty image:                   dokku/openresty-docker-proxy:0.5.6
       Openresty letsencrypt email:       automated@dokku.sh
```

You can pass flags which will output only the value of the specific information you want. For example:

```shell
dokku openresty:report node-js-app --openresty-computed-letsencrypt-email
```

## Properties

### Settable properties

Ten properties (`allow-loopback`, `allow-regex-captures`, `allow-unmapped-ports`, `image`, `log-level`, `letsencrypt-email`, `letsencrypt-server`, `allowed-letsencrypt-domains-func-base64`, `publish-addresses`, `validator-policy`) are global only. The rest may be set per-app or globally with `--global`; a global value applies to any app that has no per-app value, otherwise the built-in default is used.

Global-only properties expose two report flags: `--openresty-global-<property>` returns the raw stored value (empty when the property has never been set), while `--openresty-computed-<property>` returns the effective value (the global value if set, otherwise the built-in default).

App-or-global properties expose three report flags: `--openresty-<property>` returns the raw per-app value (empty when unset), `--openresty-global-<property>` returns the raw global value (empty when unset), and `--openresty-computed-<property>` returns the effective value, resolving the per-app value first, then the global value, then the built-in default.

| Property | Scope | Default | Report flags | Description |
| --- | --- | --- | --- | --- |
| `access-log-format` | app or global | none | `--openresty-access-log-format`, `--openresty-global-access-log-format`, `--openresty-computed-access-log-format` | Custom nginx `log_format` directive used for the access log |
| `access-log-path` | app or global | _`/var/log/nginx/{app}-access.log`_ | `--openresty-access-log-path`, `--openresty-global-access-log-path`, `--openresty-computed-access-log-path` | Path inside the openresty container where access logs are written |
| `allow-loopback` | global only | `true` | `--openresty-global-allow-loopback`, `--openresty-computed-allow-loopback` | When `true`, snippets may `listen` on `127.0.0.1` and `[::1]` |
| `allow-regex-captures` | global only | `false` | `--openresty-global-allow-regex-captures`, `--openresty-computed-allow-regex-captures` | When `true`, snippets from every app that has `allow-variable-paths` enabled may use regex captures in uri targets |
| `allow-scripting` | app or global | `false` | `--openresty-allow-scripting`, `--openresty-global-allow-scripting`, `--openresty-computed-allow-scripting` | When `true`, snippets from the app may use Lua and njs handlers |
| `allow-unmapped-ports` | global only | `true` | `--openresty-global-allow-unmapped-ports`, `--openresty-computed-allow-unmapped-ports` | When `true`, snippets may `listen` on ports outside the app's port mappings |
| `allow-variable-paths` | app or global | `false` | `--openresty-allow-variable-paths`, `--openresty-global-allow-variable-paths`, `--openresty-computed-allow-variable-paths` | When `true`, snippets from the app may use variables in uri targets |
| `allowed-letsencrypt-domains-func-base64` | global only | _allow-all stub_ | `--openresty-global-allowed-letsencrypt-domains-func-base64`, `--openresty-computed-allowed-letsencrypt-domains-func-base64` | Base64-encoded Lua function deciding which domains may request a letsencrypt certificate |
| `bind-address-ipv4` | app or global | none | `--openresty-bind-address-ipv4`, `--openresty-global-bind-address-ipv4`, `--openresty-computed-bind-address-ipv4` | IPv4 address the openresty server block binds to. Only a single address is supported |
| `bind-address-ipv6` | app or global | `::` | `--openresty-bind-address-ipv6`, `--openresty-global-bind-address-ipv6`, `--openresty-computed-bind-address-ipv6` | IPv6 address the openresty server block binds to. Only a single address is supported |
| `client-body-timeout` | app or global | `60s` | `--openresty-client-body-timeout`, `--openresty-global-client-body-timeout`, `--openresty-computed-client-body-timeout` | Time allowed to read the request body from the client |
| `client-header-timeout` | app or global | `60s` | `--openresty-client-header-timeout`, `--openresty-global-client-header-timeout`, `--openresty-computed-client-header-timeout` | Time allowed to read the request header from the client |
| `client-max-body-size` | app or global | `1m` | `--openresty-client-max-body-size`, `--openresty-global-client-max-body-size`, `--openresty-computed-client-max-body-size` | Maximum allowed request body size |
| `disable-custom-config` | app or global | `false` | `--openresty-disable-custom-config`, `--openresty-global-disable-custom-config`, `--openresty-computed-disable-custom-config` | When `true`, snippets from the app's `openresty/http-includes` and `openresty/http-location-includes` folders are not injected |
| `error-log-path` | app or global | _`/var/log/nginx/{app}-error.log`_ | `--openresty-error-log-path`, `--openresty-global-error-log-path`, `--openresty-computed-error-log-path` | Path inside the openresty container where error logs are written |
| `hsts` | app or global | `true` | `--openresty-hsts`, `--openresty-global-hsts`, `--openresty-computed-hsts` | When `true`, emits a `Strict-Transport-Security` header on HTTPS responses |
| `hsts-include-subdomains` | app or global | `true` | `--openresty-hsts-include-subdomains`, `--openresty-global-hsts-include-subdomains`, `--openresty-computed-hsts-include-subdomains` | Adds the `includeSubDomains` directive to the HSTS header |
| `hsts-max-age` | app or global | `15724800` | `--openresty-hsts-max-age`, `--openresty-global-hsts-max-age`, `--openresty-computed-hsts-max-age` | `max-age` value (seconds) in the HSTS header |
| `hsts-preload` | app or global | `false` | `--openresty-hsts-preload`, `--openresty-global-hsts-preload`, `--openresty-computed-hsts-preload` | Adds the `preload` directive to the HSTS header |
| `image` | global only | _parsed from `plugins/openresty-vhosts/Dockerfile`_ | `--openresty-global-image`, `--openresty-computed-image` | Docker image used to run the openresty container |
| `keepalive-timeout` | app or global | `75s` | `--openresty-keepalive-timeout`, `--openresty-global-keepalive-timeout`, `--openresty-computed-keepalive-timeout` | Time an idle keep-alive connection stays open |
| `letsencrypt-email` | global only | none | `--openresty-global-letsencrypt-email`, `--openresty-computed-letsencrypt-email` | Contact email enabling letsencrypt; empty disables https issuance |
| `letsencrypt-server` | global only | `https://acme-v02.api.letsencrypt.org/directory` | `--openresty-global-letsencrypt-server`, `--openresty-computed-letsencrypt-server` | ACME directory used when requesting certificates |
| `lingering-timeout` | app or global | `5s` | `--openresty-lingering-timeout`, `--openresty-global-lingering-timeout`, `--openresty-computed-lingering-timeout` | Time openresty waits for more client data when closing a connection |
| `log-level` | global only | `ERROR` | `--openresty-global-log-level`, `--openresty-computed-log-level` | Openresty log level |
| `proxy-buffer-size` | app or global | _system pagesize_ | `--openresty-proxy-buffer-size`, `--openresty-global-proxy-buffer-size`, `--openresty-computed-proxy-buffer-size` | Buffer size for reading the first part of the upstream response |
| `proxy-buffering` | app or global | `on` | `--openresty-proxy-buffering`, `--openresty-global-proxy-buffering`, `--openresty-computed-proxy-buffering` | Whether openresty buffers upstream responses (`on` or `off`) |
| `proxy-buffers` | app or global | _`8 {pagesize}`_ | `--openresty-proxy-buffers`, `--openresty-global-proxy-buffers`, `--openresty-computed-proxy-buffers` | Number and size of buffers used for an upstream response |
| `proxy-busy-buffers-size` | app or global | _`2 * pagesize`_ | `--openresty-proxy-busy-buffers-size`, `--openresty-global-proxy-busy-buffers-size`, `--openresty-computed-proxy-busy-buffers-size` | Maximum buffer size that can be busy sending a response to the client |
| `proxy-connect-timeout` | app or global | `60s` | `--openresty-proxy-connect-timeout`, `--openresty-global-proxy-connect-timeout`, `--openresty-computed-proxy-connect-timeout` | Time to establish a connection to the upstream |
| `proxy-read-timeout` | app or global | `60s` | `--openresty-proxy-read-timeout`, `--openresty-global-proxy-read-timeout`, `--openresty-computed-proxy-read-timeout` | Time to read a response from the upstream |
| `proxy-send-timeout` | app or global | `60s` | `--openresty-proxy-send-timeout`, `--openresty-global-proxy-send-timeout`, `--openresty-computed-proxy-send-timeout` | Time to transmit a request to the upstream |
| `publish-addresses` | global only | none | `--openresty-global-publish-addresses`, `--openresty-computed-publish-addresses` | Comma-separated host IP addresses the OpenResty container's ports are published on; empty publishes on every host address |
| `send-timeout` | app or global | `60s` | `--openresty-send-timeout`, `--openresty-global-send-timeout`, `--openresty-computed-send-timeout` | Time between two successive write operations to the client |
| `underscore-in-headers` | app or global | `off` | `--openresty-underscore-in-headers`, `--openresty-global-underscore-in-headers`, `--openresty-computed-underscore-in-headers` | Whether to allow underscores in client request header field names |
| `validator-policy` | global only | none | `--openresty-global-validator-policy`, `--openresty-computed-validator-policy` | Absolute path to an nginx-config-validator policy file that snippets are checked against instead of the built-in rules |
| `x-forwarded-for-value` | app or global | `$remote_addr` | `--openresty-x-forwarded-for-value`, `--openresty-global-x-forwarded-for-value`, `--openresty-computed-x-forwarded-for-value` | Value used for the `X-Forwarded-For` header |
| `x-forwarded-port-value` | app or global | `$server_port` | `--openresty-x-forwarded-port-value`, `--openresty-global-x-forwarded-port-value`, `--openresty-computed-x-forwarded-port-value` | Value used for the `X-Forwarded-Port` header |
| `x-forwarded-proto-value` | app or global | `$scheme` | `--openresty-x-forwarded-proto-value`, `--openresty-global-x-forwarded-proto-value`, `--openresty-computed-x-forwarded-proto-value` | Value used for the `X-Forwarded-Proto` header |
| `x-forwarded-ssl` | app or global | none | `--openresty-x-forwarded-ssl`, `--openresty-global-x-forwarded-ssl`, `--openresty-computed-x-forwarded-ssl` | Value used for the `X-Forwarded-Ssl` header (e.g. `on`/`off`) |
