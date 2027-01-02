# Nginx Proxy

Dokku uses nginx as its server for routing requests to specific applications. By default, access and error logs are written for each app to `/var/log/nginx/${APP}-access.log` and `/var/log/nginx/${APP}-error.log` respectively

```
nginx:access-logs <app> [-t]             # Show the nginx access logs for an application (-t follows)
nginx:error-logs <app> [-t]              # Show the nginx error logs for an application (-t follows)
nginx:reload                             # Reloads the nginx server config
nginx:report [<app>] [<flag>|--format json] # Displays a nginx report for one or more apps
nginx:set <app> <property> (<value>)     # Set or clear an nginx property for an app
nginx:show-config <app>                  # Display app nginx config
nginx:start                              # Starts the nginx server
nginx:stop                               # Stops the nginx server
nginx:validate-config [<app>] [--clean]  # Validates and optionally cleans up invalid nginx configurations
```

## Usage

> [!WARNING]
> As using multiple proxy plugins on a single Dokku installation can lead to issues routing requests to apps, doing so should be avoided.

### Request Proxying

By default, the `web` process is the only process proxied by the nginx proxy implementation. Proxying to other process types may be handled by a custom `nginx.conf.sigil` file, as generally described [below](/docs/networking/proxies/nginx.md#customizing-the-nginx-configuration)

Nginx will proxy the requests in a [round-robin balancing fashion](http://nginx.org/en/docs/http/ngx_http_upstream_module.html#upstream) to the different deployed (scaled) containers running the `web` proctype. This way, the host's resources can be fully leveraged for single-threaded applications (e.g. `dokku ps:scale node-js-app web=4` on a 4-core machine).

> [!NOTE]
> Due to how the plugin is implemented, if an app successfully starts up `web` containers but fails to deploy some other containers, nginx may eventually stop routing requests. Users should revert their code in these cases, or manually trigger `dokku proxy:build-config $APP` in order to ensure requests route to the new web containers.

### Upstream Resolution via coredns-docker

> [!IMPORTANT]
> New as of 0.39.0

Dokku can resolve nginx upstreams through [coredns-docker](https://github.com/dokku/coredns-docker), a CoreDNS plugin that watches the Docker daemon and serves fresh `A` records keyed off container labels. When enabled, each app's `upstream` block names the app's host instead of its container IPs, and nginx re-resolves that name through coredns-docker's local socket (`127.0.0.1:1053`) while it runs. This is how nginx avoids serving the wrong vhost after a host reboot, after `apt upgrade docker`, or after a single container restarts mid-runtime: the on-disk nginx config no longer pins a stale IP. This behavior is opt-in, and nginx uses IP-based `upstream` blocks by default.

`coredns-docker` (>= `0.9.0`) is installed automatically as a transitive `Depends:` of the `dokku` Debian package, so `apt install dokku` and `apt upgrade dokku` pull it in without operator action. The shipped `/etc/coredns/Corefile` already binds `127.0.0.1:1053`, serves the `docker.` zone, and synthesizes `<app>.<process-type>.<network>.docker` and `<app>.<network>.docker` `A` records from Dokku's existing `com.dokku.app-name` and `com.dokku.process-type` container labels, one per Docker network the container is attached to. Each name resolves to the container's IP on that network. Multiple containers for the same process type collapse onto one multi-A record set, so scaled apps load-balance across instances via DNS without any per-container configuration. The bundled Docker image of Dokku ships coredns-docker preinstalled and runs it under runit on the same port.

No `systemd-resolved` or `/etc/resolv.conf` change is required - nginx talks to `coredns-docker` directly via the `resolver` directive in each app's `nginx.conf`.

On nginx 1.27.3 or newer, the bundled template uses the `resolve` parameter of `upstream` servers. nginx keeps the last addresses it found while coredns-docker cannot be reached, and `proxy-keepalive` applies to the app's web upstreams. The nginx packages in Ubuntu 22.04 and 24.04, Debian 12 and the Docker image of Dokku are older. On those, the bundled template drops the web `upstream` blocks and sets the `resolver` in each `location` instead, with a `$dokku_upstream_port` variable in the port of the `proxy_pass` or `grpc_pass` target so nginx looks the host name up while it runs. nginx then returns a 502 once its cached lookup expires while coredns-docker cannot be reached, and `proxy-keepalive` has no effect on the web process, though it still applies to proxy routes. Rewrites, internal redirects and gRPC work the same way on both. The nginx version is read from the host's nginx, so an image set with `validation-image` must use the same nginx version as the host.

To enable resolver-based upstreams:

```shell
dokku nginx:set --global dns-resolver 127.0.0.1:1053
dokku proxy:build-config --all
```

To revert to the IP-based upstream block, unset the property and rebuild the config:

```shell
dokku nginx:set --global dns-resolver
dokku proxy:build-config --all
```

The behavior is controlled by three nginx properties, each settable per app or globally:

- `dns-resolver` (default: none) - the resolver address nginx talks to, such as `127.0.0.1:1053`. It takes one or more IP addresses, each with an optional port and with IPv6 addresses in brackets. Host names and resolver options are not accepted, since the template sets the options itself. Resolver-based upstreams are only rendered when this is set.
- `dns-resolver-timeout` (default: `5s`) - how long nginx waits for each DNS lookup.
- `dns-zone` (default: `docker`) - the suffix appended to `<app>.<process-type>.<network>` when constructing the upstream hostname. It must be a DNS name.

The upstream hostname uses the app's computed `initial-network`, or `bridge` when it is unset, which is the same network the IP-based upstream uses. For example, an app named `node-js-app` resolves through `node-js-app.web.bridge.docker` by default, and through `node-js-app.web.my-network.docker` after `dokku network:set node-js-app initial-network my-network`. Networks attached with `attach-post-create` or `attach-post-deploy` are not used for the upstream. An app whose `initial-network` is `host` uses `127.0.0.1`.

nginx looks the name up again every 10 seconds. When coredns-docker cannot be reached, nginx keeps using the addresses it found last, and when the name no longer resolves, for example because every container of the process is stopped, nginx returns 502 until it resolves again.

> [!NOTE]
> Upstreams for [proxy routes](/docs/networking/proxy-management.md#path-based-routing-to-non-web-processes) to other process types remain IP-based.

See [the `nginx.conf.sigil` reference](/docs/appendices/file-formats/nginx-conf-sigil.md) for the sigil variables that drive the resolver-based render, and how vendored templates can adopt or skip it.

### Nginx Configuration for Undeployed Apps

> [!IMPORTANT]
> New as of 0.38.0

When an app is created but not yet deployed, has no `web` process type, or has no running web processes, Dokku generates a minimal nginx configuration that returns `502 Bad Gateway` responses. This ensures that:

- The app's domain resolves and returns a non-200 status code, allowing monitoring tools to detect the issue.
- SSL certificate provisioning tools such as letsencrypt can function, as an nginx server is listening on the domain.
- The `nginx.conf.d/` include directory is available for plugin customization.

The 502 error page includes auto-retry JavaScript that will automatically reload the page when the application becomes available.

Once the app is deployed with running `web` processes, the placeholder configuration is automatically replaced with the full proxy configuration.

### Starting nginx

> [!IMPORTANT]
> New as of 0.28.0

The nginx server can be started via `nginx:start`.

```shell
dokku nginx:start
```

### Stopping nginx

> [!IMPORTANT]
> New as of 0.28.0

The nginx server can be stopped via `nginx:stop`.

```shell
dokku nginx:stop
```

### Reloading nginx

> [!IMPORTANT]
> New as of 0.38.0

The nginx server can be reloaded via `nginx:reload`. This validates the current nginx configuration and, if valid, signals nginx to reload without restarting the running process. This is the preferred command after editing files in `/etc/nginx/conf.d/` directly.

```shell
dokku nginx:reload
```

If the configuration is invalid, the command exits non-zero and prints the validation error without reloading.

### Checking access logs

> [!NOTE]
> Changing this value globally or on a per-app basis will require rebuilding the nginx config via the `proxy:build-config` command.

You may check nginx access logs via the `nginx:access-logs` command. This reads the app's computed `access-log-path`, which defaults to `/var/log/nginx/$APP-access.log`. The command fails if that path is not a file in the nginx log directory, naming the property to change.

```shell
dokku nginx:access-logs node-js-app
```

You may also follow the logs by specifying the `-t` flag.

```shell
dokku nginx:access-logs node-js-app -t
```

### Checking error logs

You may check nginx error logs via the `nginx:error-logs` command. This reads the app's computed `error-log-path`, which defaults to `/var/log/nginx/$APP-error.log`. The command fails if that path is not a file in the nginx log directory, naming the property to change.

```shell
dokku nginx:error-logs node-js-app
```

You may also follow the logs by specifying the `-t` flag.

```shell
dokku nginx:error-logs node-js-app -t
```

### Showing the nginx config

For debugging purposes, it may be useful to show the nginx config. This can be achieved via the `nginx:show-config` command.

```shell
dokku nginx:show-config node-js-app
```

### Validating nginx configs

App-supplied `nginx.conf.sigil` files are pre-validated automatically at the start of every deploy, immediately after the template is extracted from the source tree and before the build phase runs. The template is rendered with sigil, the files and directories it uses are checked against the rules in [Paths in app templates](/docs/appendices/file-formats/nginx-conf-sigil.md#paths-in-app-templates), and the result is run through `nginx -t` against a minimal wrapper config; if validation fails, the deploy is aborted before any build work begins. The same path check runs again each time the app's nginx config is built. To bypass this behavior, set `disable-custom-config` to `true` (see "Disabling custom nginx config" below).

The wrapper config used for validation does not include the top-level `load_module` directives from the global nginx config, so a `nginx.conf.sigil` that relies on a directive from a dynamically loaded module will fail this validation even when `nginx -t` passes against the real server config. See [Custom nginx modules](/docs/appendices/file-formats/nginx-conf-sigil.md#custom-nginx-modules) for how to supply a custom validation wrapper via the `nginx-app-template-source` trigger's `validate-config` template type.

The check runs `nginx -t` in a throwaway container, as the `dokku` user, so validating a template never creates log files or changes the owner of a directory on the host. See [Validation](/docs/appendices/file-formats/nginx-conf-sigil.md#validation) for what the container can see and how to pick its image.

It may also be desired to validate an nginx config outside of the deployment process. To do so, run the `nginx:validate-config` command. With no arguments, this will validate all app nginx configs, one at a time. A minimal wrapper nginx config is generated for each app's nginx config, upon which `nginx -t` will be run as the `dokku` user in a throwaway container, as described in [Validation](/docs/appendices/file-formats/nginx-conf-sigil.md#validation).

```shell
dokku nginx:validate-config
```

As app nginx configs are actually executed within a shared context, it is possible for an individual config to be invalid when being validated standalone but _also_ be valid within the global server context. As such, the exit code for the `nginx:validate-config` command is the exit code of `nginx -t` against the server's real nginx config.

The `nginx:validate-config` command also takes an optional `--clean` flag. If specified, invalid nginx configs will be removed. A config is left in place when the check itself cannot run, for example when the validation image cannot be pulled within ten minutes.

> [!WARNING]
> Invalid app nginx config's will be removed _even if_ the config is valid in the global server context.

```shell
dokku nginx:validate-config --clean
```

The `--clean` flag may also be specified for a given app:

```shell
dokku nginx:validate-config node-js-app --clean
```

### Displaying nginx reports for an app

You can get a report about the app's nginx configuration using the `nginx:report` command:

```shell
dokku nginx:report
```

You can run the command for a specific app also.

```shell
dokku nginx:report node-js-app
```

You can pass flags which will output only the value of the specific information you want. For example:

```shell
dokku nginx:report node-js-app --nginx-bind-address-ipv4
```

The `nginx:report` command also takes a `--format` flag, with the valid options including `stdout` (default) and `json`. The `json` output format can be used for automation purposes:

```shell
dokku nginx:report node-js-app --format json
```

The `--format` flag cannot be combined with an info flag.

### Custom Error Pages

By default, Dokku provides custom error pages for the following three categories of errors:

- 4xx: For all non-404 errors with a 4xx response code.
- 404: For "404 Not Found" errors.
- 5xx: For all 5xx error responses

These are provided as an alternative to the generic Nginx error page, are shared for _all_ applications, and their contents are located on disk at `/var/lib/dokku/data/nginx-vhosts/dokku-errors`. To customize them for a specific app, create a custom `nginx.conf.sigil` as described above and change the paths to point elsewhere.

### Default site

> [!IMPORTANT]
> New as of 0.38.0

On fresh apt installs, Dokku ships a catch-all default site at `/etc/nginx/conf.d/00-default-vhost.conf` that rejects requests whose Host header (or TLS SNI) does not match any deployed app. The catch-all uses [`ssl_reject_handshake on`](https://nginx.org/en/docs/http/ngx_http_ssl_module.html#ssl_reject_handshake) for HTTPS and [`return 444`](https://nginx.org/en/docs/http/ngx_http_rewrite_module.html#return) for HTTP. Both close the connection without sending a response.

The shipped file looks like:

```nginx
server {
    include     /var/lib/dokku/data/nginx-vhosts/default-vhost/listen-http.conf;
    include     /var/lib/dokku/data/nginx-vhosts/default-vhost/listen-https.conf;

    server_name _;
    access_log  off;

    ssl_reject_handshake on;
    return 444;
}
```

Dokku renders the included `listen-http.conf` and `listen-https.conf` files from the global `bind-address-ipv4` and `bind-address-ipv6` properties, with one `listen ... default_server` directive per address. With the properties unset, they contain:

```nginx
listen      [::]:80 default_server;
listen      80 default_server;
```

and the same for port 443 with `ssl`. The files are rewritten when a plugin install runs and whenever an app's nginx config is built, so after changing a global bind address follow the steps in [binding to specific addresses](#binding-to-specific-addresses). Do not edit them by hand.

The `00-` prefix forces nginx to load this file before `/etc/nginx/conf.d/dokku.conf`, so its `default_server` markers establish the default for each port before any per-app server blocks are loaded.

On systems running nginx older than 1.19.4 (e.g., Debian Bullseye, which ships nginx 1.18.0), `ssl_reject_handshake` is not available. The postinst detects this and installs an HTTP-only variant instead:

```nginx
server {
    include     /var/lib/dokku/data/nginx-vhosts/default-vhost/listen-http.conf;

    server_name _;
    access_log  off;

    return 444;
}
```

On these systems, HTTPS requests to unknown hosts are not rejected by the catch-all - nginx falls through to the lexicographically first port-443 server block and presents that block's certificate, the same behavior as before 0.38.0.

#### TLS handshake behavior

The catch-all does not affect TLS handshakes for legitimate apps. nginx selects the matching server block via SNI before completing the handshake; only requests that have no matching app fall through to the catch-all.

| Request | Result |
| --- | --- |
| HTTPS to a configured app's hostname (with matching SNI) and the app has a cert | Handshake completes with the app's cert. Catch-all not consulted. |
| HTTPS to a configured app's hostname when the app has no cert configured | Handshake rejected by the catch-all on nginx 1.19.4+. On older nginx, falls through to the lexicographically first port-443 server block and presents its cert, producing a cert-mismatch error. |
| HTTPS to the server's IP with no SNI, or with an SNI matching no app | Handshake rejected on nginx 1.19.4+. On older nginx, falls through to the first port-443 server block. |
| HTTP to a configured app's hostname | Routed normally to that app. Catch-all not consulted. |
| HTTP to a hostname matching no app | Catch-all `return 444`. |

#### Conflicting upstream nginx default vhost

A fresh nginx install ships its own default vhost that also claims port 80 with `default_server`, which would cause `nginx -t` to fail with `a duplicate default server for 0.0.0.0:80` once the dokku catch-all is in place. To avoid this, the dokku postinst renames any of the following files in place to `${path}.dokku-disabled` instead of deleting them, preserving any local customizations:

- `/etc/nginx/sites-enabled/default`
- `/etc/nginx/sites-available/default`
- `/etc/nginx/conf.d/default.conf`

To recover an original file, inspect the `.dokku-disabled` sibling.

#### Disabling the catch-all on first install

Select "No" at the `dokku/install_default_site` debconf prompt, or pre-seed the answer before installing:

```shell
echo 'dokku dokku/install_default_site boolean false' | debconf-set-selections
```

#### Customizing or removing the catch-all after install

To customize the reject behavior, edit `/etc/nginx/conf.d/00-default-vhost.conf` and reload:

```shell
dokku nginx:reload
```

For example, replace `return 444;` with `return 410;` to respond with an HTTP 410 Gone error page instead of dropping the connection.

To disable the catch-all without uninstalling dokku:

```shell
mv /etc/nginx/conf.d/00-default-vhost.conf{,.disabled}
dokku nginx:reload
```

#### Installing the catch-all on upgraded or non-apt installs

Existing dokku installs upgraded from earlier versions do not get the catch-all installed automatically; the upgrade leaves their nginx configuration untouched. To install it manually, copy the shipped template into place and reload nginx:

```shell
cp /var/lib/dokku/core-plugins/available/nginx-vhosts/templates/default-site.conf /etc/nginx/conf.d/00-default-vhost.conf
dokku nginx:reload
```

Catch-all files installed before 0.39.0 hardcode their `listen` directives and ignore the global bind addresses. Copy the shipped template over them in the same way to have the default site follow the bind addresses.

If the upstream nginx default vhost is also active, disable it first (e.g. `mv /etc/nginx/sites-enabled/default{,.disabled}`) to avoid a duplicate-default-server error.

#### App-name based alternative

As an alternative to the catch-all file, you may push an app to your Dokku host with a name like `00-default`. As long as it lists first in `ls /home/dokku/*/nginx.conf | head`, it will be used as the default nginx vhost.

### Customizing the nginx configuration

> [!IMPORTANT]
> New as of 0.5.0

Dokku uses a templating library by the name of [sigil](https://github.com/gliderlabs/sigil) to generate nginx configuration for each app. This may be overridden by committing the [default configuration template](https://github.com/dokku/dokku/blob/master/plugins/nginx-vhosts/templates/nginx.conf.sigil) to a file named `nginx.conf.sigil`.

The `nginx.conf.sigil` is expected to be found in a specific directory, depending on the deploy approach:

- The `WORKDIR` of the Docker image for deploys resulting from `git:from-image` and `git:load-image` commands.
- The root of the source code tree for all other deploys (git push, `git:from-archive`, `git:sync`).

Sometimes it may be desirable to set a different path for a given app, e.g. when deploying from a monorepo. This can be done via the `nginx-conf-sigil-path` property:

```shell
dokku nginx:set node-js-app nginx-conf-sigil-path .dokku/nginx.conf.sigil
```

The value is the path to the desired file _relative_ to the base search directory, and will never be treated as absolute paths in any context. Absolute values and values that point outside of the repository are rejected. If that file does not exist within the repository, Dokku will continue the build process as if the repository has no `nginx.conf.sigil`.

The default value may be set by passing an empty value for the option:

```shell
dokku nginx:set node-js-app nginx-conf-sigil-path
```

The `nginx-conf-sigil-path` property can also be set globally. The global default is `nginx.conf.sigil`, and the global value is used when no app-specific value is set.

```shell
dokku nginx:set --global nginx-conf-sigil-path nginx.conf.sigil
```

The default value may be set by passing an empty value for the option.

```shell
dokku nginx:set --global nginx-conf-sigil-path
```

See the `nginx.conf.sigil` reference for the [functions](/docs/appendices/file-formats/nginx-conf-sigil.md#available-functions) a template can use, and for how to [include other files](/docs/appendices/file-formats/nginx-conf-sigil.md#including-files).

> The [default template](https://github.com/dokku/dokku/blob/master/plugins/nginx-vhosts/templates/nginx.conf.sigil) may change with new releases of Dokku. Please refer to the appropriate template file version for your Dokku version, and make sure to look out for changes when you upgrade.

#### Disabling custom nginx config

> [!NOTE]
> Changing this value globally or on a per-app basis will require rebuilding the nginx config via the `proxy:build-config` command.

While enabled by default, using a custom nginx config can be disabled via `nginx:set`. This may be useful in cases where you do not want to allow users to override any higher-level customization of app nginx config.

```shell
# enable fetching custom config (default)
dokku nginx:set node-js-app disable-custom-config false

# disable fetching custom config
dokku nginx:set node-js-app disable-custom-config true
```

Unsetting this value is the same as enabling custom nginx config usage.

#### Allowing scripting

> [!NOTE]
> Changing this value globally or on a per-app basis will require rebuilding the nginx config via the `proxy:build-config` command.

An app-supplied `nginx.conf.sigil` may not use directives that run Lua or njs code in nginx worker processes, such as `content_by_lua_block`, `access_by_lua_file` or `js_content`, since that code can read any file the nginx worker user can read. These directives can be allowed per app or globally via the `allow-scripting` property. `init_by_lua*` is never allowed.

```shell
# allow Lua and njs handlers for an app
dokku nginx:set node-js-app allow-scripting true

# allow Lua and njs handlers for all apps
dokku nginx:set --global allow-scripting true

# refuse Lua and njs handlers (default)
dokku nginx:set node-js-app allow-scripting false
```

Any user that can run `nginx:set` for an app can enable this property for it. Installations that limit users to specific commands, for example with a `user-auth` plugin, should not allow `nginx:set` for users that are not trusted with this access.

#### Allowing variable paths

An app-supplied `nginx.conf.sigil` may not use variables in the paths nginx serves files from (`root`, `alias` and the `*_store` directives), in `rewrite` replacements, or in `try_files`, `index`, `error_page` and other uri targets. Static paths, such as those in the default template, are allowed, and redirects to an `http://`, `https://` or `$scheme://` url are not checked. Variables can be allowed per app or globally via the `allow-variable-paths` property. Regex captures such as `$1` stay refused in those paths and targets unless the global `allow-regex-captures` property is also enabled, as described in [Allowing regex captures](#allowing-regex-captures).

```shell
# allow variables in file paths and uri targets for an app
dokku nginx:set node-js-app allow-variable-paths true

# allow them for all apps
dokku nginx:set --global allow-variable-paths true

# refuse them (default)
dokku nginx:set node-js-app allow-variable-paths false
```

When enabled, the variables must still follow the rules in the [nginx.conf.sigil documentation](/docs/appendices/file-formats/nginx-conf-sigil.md#paths-in-app-templates), which keep them from reaching files outside the allowed directories. Those rules are a best effort, so only enable this property for apps whose `nginx.conf.sigil` is trusted. Any user that can run `nginx:set` for an app can enable this property for it.

#### Allowing regex captures

App configs share nginx's `http` block, and a `map` with a regex in one app's config can overwrite the regex captures, such as `$1`, during another app's requests. A check of one app's config cannot see that, so captures are refused in file paths and uri targets by default, even with `allow-variable-paths`. Installations where every app's `nginx.conf.sigil` is trusted, such as a server running a single team's apps, can allow them with the global-only `allow-regex-captures` property.

```shell
# allow regex captures in file paths and uri targets for every app
dokku nginx:set --global allow-regex-captures true

# refuse them (default)
dokku nginx:set --global allow-regex-captures false
```

Captures are still only allowed for apps that also have `allow-variable-paths` enabled, and only when every regex that sets them captures text that can hold no `/` and is never `.` or `..`, such as `([a-z0-9_-]+)`.

#### Allowing loopback listeners and unmapped ports

App templates sometimes add servers for local services, such as `listen 127.0.0.1:18999;`. Two global-only properties, both `true` by default, control what `listen` may use besides the wildcard addresses, the bind addresses and the host ports of the app's port mappings:

- `allow-loopback` lets `listen` name the loopback addresses `127.0.0.1` and `[::1]`. Other `127.0.0.0/8` addresses and `localhost` are still refused.
- `allow-unmapped-ports` lets `listen` use any port, not only the host ports of the app's port mappings. An app without port mappings can then be checked too.

`ssl` and `http2` are still limited to the ports apps use for `https`, `grpcs` and `grpc`, and the `server_name`, `default_server` and other `listen` parameter rules still apply. Turning these properties off keeps one app's config from taking requests on another app's ports or on a loopback port a local service uses.

```shell
# refuse loopback addresses in listen
dokku nginx:set --global allow-loopback false

# refuse ports outside the app's port mappings
dokku nginx:set --global allow-unmapped-ports false

# allow them again (default)
dokku nginx:set --global allow-loopback
dokku nginx:set --global allow-unmapped-ports
```

#### Using a custom validator policy

App-supplied `nginx.conf.sigil` configs are checked with the `dokku-app` preset of [nginx-config-validator](https://github.com/dokku/nginx-config-validator), as described in the [nginx.conf.sigil documentation](/docs/appendices/file-formats/nginx-conf-sigil.md#paths-in-app-templates). To check them against a policy of your own instead, set the global `validator-policy` property to the absolute path of a [policy file](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/README.md#policy). The file must be readable by the `dokku` user, and is loaded when the property is set, so a missing or invalid file is refused.

```shell
# check app configs against a custom policy
dokku nginx:set --global validator-policy /etc/dokku/nginx-policy.yml

# return to the built-in preset (default)
dokku nginx:set --global validator-policy
```

The policy replaces the built-in preset, and the `allow-scripting`, `allow-variable-paths` and `allow-regex-captures` properties are not used while it is set. Dokku still lays each app's own values over the policy: the app's domains and redirect sources are added to `domains.allow`, the app's port-mapping host ports, the https, grpcs and grpc ports of every app and the bind addresses are added to the `listen` section, and the `dokku_` reserved prefix with the app's upstream names and the app's variable prefix are set for the `reserved-name` and `shared-variable-definition` rules. The `listen-socket-option`, `server-name-not-allowed`, `reserved-name` and `shared-variable-definition` rules run with the action the policy file gives them, or are refused when it gives none, so a policy file can turn one of them off with `action: off`. The `allow-loopback` and `allow-unmapped-ports` properties still apply: `allow-loopback` adds `127.0.0.1` and `::1` to `listen.addresses`, and while `allow-unmapped-ports` is `true` the app's port-mapping host ports are only added when the policy file lists `listen.ports` itself, so a file that lists none allows any port. The policy is read each time an app config is checked, so changes to the file apply to the next deploy or `proxy:build-config` run. This property can only be set globally.

The policy file decides what every app's config may do, so keep it owned by `root`, not writable by the `dokku` user, and outside of any directory mounted into an app's containers with `storage:mount`.

#### Available template variables

```
{{ .APP }}                          Application name
{{ .APP_SSL_PATH }}                 Path to SSL certificate and key
{{ .DOKKU_ROOT }}                   Global Dokku root directory (ex: app dir would be `{{ .DOKKU_ROOT }}/{{ .APP }}`)
{{ .HTTP2_ENABLED }}                Set to `true` when http2 should be enabled for https listeners (same as the computed `http2` property)
{{ .HTTP3_ENABLED }}                Set to `true` when http3 should be enabled for https listeners (same as the computed `http3` property)
{{ .HTTP3_SUPPORTED }}              Set to `true` when the installed nginx is 1.25.0 or newer and built with `--with-http_v3_module`
{{ .PROXY_PORT }}                   Non-SSL nginx listener port (same as the `proxy-port` property)
{{ .PROXY_SSL_PORT }}               SSL nginx listener port (same as the `proxy-ssl-port` property)
{{ .NOSSL_SERVER_NAME }}            List of non-SSL VHOSTS, without any redirect source
{{ .PROXY_PORT_MAP }}               List of port mappings (same as the `map` ports property)
{{ .PROXY_REDIRECTS }}              Space-separated list of `source|destination|code|tls` domain redirects (see `proxy:redirect:set`)
{{ .PROXY_UPSTREAM_PORTS }}         List of configured upstream ports (derived from the `map` ports property)
{{ .SSL_INUSE }}                    Boolean set when an app is SSL-enabled
{{ .SSL_SERVER_NAME }}              List of SSL VHOSTS, without any redirect source
```

Finally, each process type has it's network listeners - a list of IP:PORT pairs for the respective app containers - exposed via an `.DOKKU_APP_${PROCESS_TYPE}_LISTENERS` variable - the `PROCESS_TYPE` will be upper-cased with hyphens transformed into underscores. Users can use the new variables to expose non-web processes via the nginx proxy.

> [!NOTE]
> Application environment variables are available for use in custom templates. To do so, use the form of `{{ var "FOO" }}` to access a variable named `FOO`. The [names reserved for host processes](/docs/configuration/environment-variables.md#names-reserved-for-host-processes) are not available.

#### Customizing via configuration files included by the default templates

The default nginx.conf template will include everything from your apps `nginx.conf.d/` subdirectory in the main `server {}` block (see above):

```
include {{ .DOKKU_ROOT }}/{{ .APP }}/nginx.conf.d/*.conf;
```

That means you can put additional configuration in separate files. To increase the client request header timeout, the following can be performed:

```shell
mkdir /home/dokku/node-js-app/nginx.conf.d/
echo 'client_header_timeout 50s;' > /home/dokku/node-js-app/nginx.conf.d/timeout.conf
chown dokku:dokku /home/dokku/node-js-app/nginx.conf.d/upload.conf
service nginx reload
```

The example above uses additional configuration files directly on the Dokku host. Unlike the `nginx.conf.sigil` file, these additional files will not be copied over from your application repo, and thus need to be placed in the `/home/dokku/node-js-app/nginx.conf.d/` directory manually.

For PHP Buildpack users, you will also need to provide a `Procfile` and an accompanying `nginx.conf` file to customize the nginx config _within_ the container. The following are example contents for your `Procfile`

```
web: vendor/bin/heroku-php-nginx -C nginx.conf -i php.ini php/
```

Your `nginx.conf` file - not to be confused with Dokku's `nginx.conf.sigil` - would also need to be configured as shown in this example:

```
client_header_timeout 50s;
location / {
    index index.php;
    try_files $uri $uri/ /index.php$is_args$args;
}
```

Please adjust the `Procfile` and `nginx.conf` file as appropriate.

### Domain redirects

> [!IMPORTANT]
> New as of 0.39.0

Domain redirects declared via `proxy:redirect:set` are rendered as extra `server {}` blocks in the app's nginx config. See the [proxy management documentation](/docs/networking/proxy-management.md#domain-redirects) for usage.

Each redirect gets a `server {}` block per `http` port mapping, and per `https` port mapping when the app's certificate covers the redirect source. The block uses `server_name <source>`, includes the app's `nginx.conf.d/*.conf` files, and answers every request with `return <code> $scheme://<destination>$request_uri;`. Redirect sources are removed from `NOSSL_SERVER_NAME` and `SSL_SERVER_NAME`, so a source that is also an app domain doesn't cause a "conflicting server name" warning.

Apps with a custom `nginx.conf.sigil` still have redirect sources removed from `NOSSL_SERVER_NAME` and `SSL_SERVER_NAME`, but only render the redirect blocks if the template iterates over the `PROXY_REDIRECTS` variable. Each entry is a `source|destination|code|tls` value, where `tls` is `true` when the app's certificate covers the source. See the default template in `plugins/nginx-vhosts/templates/nginx.conf.sigil` for an example.

### Setting Properties for the nginx config

The nginx plugin exposes a variety of properties configurable via the `nginx:set` command. The properties are used to configure the generated `nginx.conf` file from the `nginx.conf.sigil` template. The value precedence is app-specific, then global, and finally the Dokku default.

The nginx:set command takes an app name or the `--global` flag.

```shell
# set a property for the node-js-app
dokku nginx:set node-js-app property-name some-value

# set a property globally
dokku nginx:set --global property-name some-value
```

Additionally, setting an empty value will result in reverting the value back to it's default. For app-specific values, this means that Dokku will revert to the globally specified (or global default) value.

```shell
# default the value back to the global value for node-js-app
dokku nginx:set node-js-app property-name

# use the dokku default as the global value
dokku nginx:set --global property-name
```

Changing these value globally or on a per-app basis will require rebuilding the nginx config via the `proxy:build-config` command.

Values are validated when they are set:

- Timeouts (`*-timeout`) take an nginx time value, such as `60s`, `30` or `1m`.
- `client-max-body-size`, `proxy-buffer-size` and `proxy-busy-buffers-size` take a size, such as `8k` or `1m`, and `proxy-buffers` takes a number and a size, such as `8 8k`.
- `hsts-max-age` and `proxy-keepalive` take an integer.
- `access-log-path` and `error-log-path` take `off`, `/dev/null`, `/dev/stdout`, `/dev/stderr`, or a file in the nginx log directory (`/var/log/nginx`, or `/var/log/openresty` when OpenResty is in use), after following symlinks. `access-log-format` takes the name of a log format.
- `proxy-buffering`, `underscore-in-headers` and `x-forwarded-ssl` take `on` or `off`.
- `allow-loopback`, `allow-regex-captures`, `allow-scripting`, `allow-unmapped-ports`, `allow-variable-paths`, `disable-custom-config`, `hsts`, `hsts-include-subdomains`, `hsts-preload`, `http2` and `http3` take `true` or `false`.
- `proxy-http-version` takes `1.0`, `1.1` or `2`.
- `bind-address-ipv4` and `bind-address-ipv6` take an IPv4 or IPv6 address, or a comma-separated list of them with no spaces, such as `127.0.0.1,10.0.0.2`.
- `nginx-conf-sigil-path` takes a relative path within the app, and `nginx-service-command` takes an absolute path.
- `validation-image` takes a docker image reference, such as `nginx:1.27` or `registry.example.com:5000/team/nginx:1.27`.
- `validator-policy` takes an absolute path to an nginx-config-validator policy file, which must load when it is set.
- `x-forwarded-for-value`, `x-forwarded-port-value` and `x-forwarded-proto-value` may not contain spaces or tabs.
- Any other value may not contain semicolons, braces, quotes, backslashes, `#` or newlines, and may be at most 1024 characters long.

An empty value always unsets the property. When an app uses the `k3s` scheduler, a deploy fails before the build starts if a stored value does not match its format, for example one set before these checks existed. Building an app's nginx config, and `nginx:access-logs` and `nginx:error-logs`, fail if the app's computed `access-log-path` or `error-log-path` is not allowed.

| Property                  | Default                               | Type    | Explanation                                                                         |
| --------------------------|---------------------------------------|---------|-------------------------------------------------------------------------------------|
| access-log-format         | empty string                          | string  | Name of custom log format to use (log format must be specified elsewhere)           |
| access-log-path           | `${NGINX_LOG_ROOT}/${APP}-access.log` | string  | Log path for nginx access logs (set to `off` to disable)                            |
| allow-loopback            | `true`                                | boolean | Allows `listen` to name `127.0.0.1` and `[::1]` in every app-supplied `nginx.conf.sigil`. This property can only be set globally |
| allow-regex-captures      | `false`                               | boolean | Allows regex captures in file paths and uri targets of every app-supplied `nginx.conf.sigil`. This property can only be set globally |
| allow-scripting           | `false`                               | boolean | Allows Lua and njs handlers in an app-supplied `nginx.conf.sigil`                   |
| allow-unmapped-ports      | `true`                                | boolean | Allows `listen` to use ports outside the app's port mappings in every app-supplied `nginx.conf.sigil`. This property can only be set globally |
| allow-variable-paths      | `false`                               | boolean | Allows variables in file paths and uri targets of an app-supplied `nginx.conf.sigil` |
| bind-address-ipv4         | `0.0.0.0`                             | string  | Default IPv4 address, or comma-separated list of addresses, to bind to              |
| bind-address-ipv6         | `[::]`                                | string  | Default IPv6 address, or comma-separated list of addresses, to bind to              |
| client-max-body-size      | `1m`                                  | string  | Size (with units) of client request body (usually modified for file uploads)        |
| client-body-timeout       | `60s`                                 | string  | Timeout (with units) for reading the client request body                            |
| client-header-timeout     | `60s`                                 | string  | Timeout (with units) for reading the client request headers                         |
| error-log-path            | `${NGINX_LOG_ROOT}/${APP}-error.log`  | string  | Log path for nginx error logs (set to `off` to disable)                             |
| hsts                      | `true`                                | boolean | Enables or disables HSTS for your application                                       |
| hsts-include-subdomains   | `true`                                | boolean | Forces the browser to apply the HSTS policy to all app subdomains                   |
| hsts-max-age              | `15724800`                            | integer | Time in seconds to cache HSTS configuration                                         |
| hsts-preload              | `false`                               | boolean | Tells the browser to include the domain in their HSTS preload lists                 |
| http2                     | `true`                                | boolean | Enables or disables http2 for https listeners                                       |
| http3                     | `false`                               | boolean | Enables or disables http3 (QUIC) for https listeners                                |
| keepalive-timeout         | `75s`                                 | string  | Timeout (with units) during which a keep-alive client connection will stay open on the server side |
| lingering-timeout         | `5s`                                  | string  | Timeout (with units) is the maximum waiting time for more client data to arrive     |
| nginx-conf-sigil-path     | `nginx.conf.sigil`                    | string  | Path in the repository to the `nginx.conf.sigil` file                               |
| nginx-service-command     |                                       | string  | Full path to an executable script or binary to invoke instead of the system's init process when interacting with nginx. This property can only be set globally |
| proxy-buffer-size         | `8k` (# is os pagesize)               | string  | Size of the buffer used for reading the first part of proxied server response       |
| proxy-buffering           | `on`                                  | string  | Enables or disables buffering of responses from the proxied server                  |
| proxy-buffers             | `8 8k`                                | string  | Number and size of the buffers used for reading the proxied server response, for a single connection |
| proxy-busy-buffers-size   | `16k`                                 | string  | Limits the total size of buffers that can be busy sending a response to the client while the response is not yet fully read. |
| proxy-http-version     | `1.1`                                 | string  | The HTTP version to use for establishing a connection to your backend server. Ensure that your backend server supports this.           |

| proxy-connect-timeout     | `60s`                                 | string  | Timeout (with units) for establishing a connection to your backend server           |
| proxy-keepalive           | empty (disabled)                      | integer | Number of idle keepalive connections to upstream servers (disabled by default)      |
| proxy-read-timeout        | `60s`                                 | string  | Timeout (with units) for reading response from your backend server                  |
| proxy-send-timeout        | `60s`                                 | string  | Timeout (with units) for transmitting a request to your backend server              |
| send-timeout              | `60s`                                 | string  | Timeout (with units) for transmitting a response to your the client                 |
| underscore-in-headers     | `off`                                 | string  | Enables or disables the use of underscores in client request header fields.         |
| validation-image          |                                       | string  | Image that config checks run `nginx -t` in. The image must provide `nginx` on its `PATH`. This property can only be set globally |
| validator-policy          |                                       | string  | Path to an nginx-config-validator policy file that app-supplied `nginx.conf.sigil` configs are checked against instead of the built-in preset. This property can only be set globally |
| x-forwarded-for-value     | `$remote_addr`                        | string  | Used for specifying the header value to set for the `X-Forwarded-For` header        |
| x-forwarded-port-value    | `$server_port`                        | string  | Used for specifying the header value to set for the `X-Forwarded-Port` header       |
| x-forwarded-proto-value   | `$scheme`                             | string  | Used for specifying the header value to set for the `X-Forwarded-Proto` header      |
| x-forwarded-ssl           | empty string                          | string  | Less commonly used alternative to `X-Forwarded-Proto` (valid values: `on` or `off`) |

#### Binding to specific addresses

> [!NOTE]
> Users with apps that contain a custom `nginx.conf.sigil` file will need to modify the files to respect the new `NGINX_BIND_ADDRESS_IPV4` and `NGINX_BIND_ADDRESS_IPV6` variables.

Properties:

- `bind-address-ipv4`
- `bind-address-ipv6`

This is useful in cases where the proxying should be internal to a network or if there are multiple network interfaces that should respond with different content.

Each property takes a single address or a comma-separated list of addresses. nginx renders one `listen` directive per address:

```shell
dokku nginx:set --global bind-address-ipv4 127.0.0.1,10.0.0.2
dokku proxy:build-config --all
```

A changed value applies to an app the next time its nginx config is built. The global values also control the listen directives of the [default site](#default-site).

nginx cannot move between a wildcard bind and specific addresses on a reload, as the reload fails to bind the new addresses while the old sockets are still open. After setting or unsetting a bind address on a running server, rebuild the configs and then stop and start nginx:

```shell
dokku proxy:build-config --all
dokku nginx:stop
dokku nginx:start
```

Binding to specific addresses avoids conflicts with other services on the host that listen on the same port on a single address. Linux refuses a wildcard bind such as `0.0.0.0:443` while another process listens on, for example, `127.0.0.2:443`, but binding `127.0.0.1:443` or `10.0.0.2:443` succeeds.

A custom `nginx.conf.sigil` that uses `NGINX_BIND_ADDRESS_IP4` or `NGINX_BIND_ADDRESS_IP6` must range over the comma-separated value for a list to work. See the [nginx.conf.sigil reference](/docs/appendices/file-formats/nginx-conf-sigil.md) for the pattern the bundled template uses.

#### HSTS Header

> [!WARNING]
> if you enable the header and a subsequent deploy of your application results in an HTTP deploy (for whatever reason), the way the header works means that a browser will not attempt to request the HTTP version of your site if the HTTPS version fails until the max-age is reached.

Properties:

- `hsts`
- `hsts-include-subdomains`
- `hsts-max-age`
- `hsts-preload`

If SSL certificates are present, HSTS will be automatically enabled.

#### Disabling HTTP/2

> [!NOTE]
> Users with apps that contain a custom `nginx.conf.sigil` file will need to modify the files to respect the new `HTTP2_ENABLED` variable.

Properties:

- `http2`

HTTP/2 is enabled by default for all https listeners. It can be disabled for an app or globally, for example when the installed nginx version cannot be upgraded to address an HTTP/2 vulnerability.

```shell
# disable http2 for the node-js-app
dokku nginx:set node-js-app http2 false

# disable http2 for all apps
dokku nginx:set --global http2 false

# rebuild the nginx config to apply the change
dokku proxy:build-config --all
```

gRPC (`grpc` and `grpcs`) listeners require HTTP/2 and are not affected by this property.

> [!WARNING]
> On nginx versions older than 1.25.1, http2 is enabled per listen address and port rather than per app. If any app listening on the same address and port has http2 enabled, it remains enabled for every app on that listener. On these versions, disable http2 globally instead of per app.

#### Enabling HTTP/3

> [!NOTE]
> Users with apps that contain a custom `nginx.conf.sigil` file will need to modify the files to respect the new `HTTP3_ENABLED` and `HTTP3_SUPPORTED` variables.

Properties:

- `http3`

HTTP/3 is disabled by default. When enabled for an app with an SSL certificate, every https listener also listens for QUIC connections on the same UDP port, and responses include an `Alt-Svc` header advertising HTTP/3 to clients.

```shell
# enable http3 for the node-js-app
dokku nginx:set node-js-app http3 true

# enable http3 for all apps
dokku nginx:set --global http3 true

# rebuild the nginx config to apply the change
dokku proxy:build-config --all
```

HTTP/3 has the following requirements:

- nginx 1.25.0 or newer built with the `--with-http_v3_module` configure flag. The output of `nginx -V` lists the flags nginx was built with. The packages provided by [nginx.org](https://nginx.org/en/linux_packages.html) include this module.
- TLSv1.3, which is enabled by the default nginx config.
- OpenSSL 3.5.1 or newer is recommended. Older OpenSSL versions use a compatibility layer that does not support early data (0-RTT).
- The https port must be open for UDP traffic in any firewall in front of the server, in addition to TCP. When running Dokku via the official docker image, publish the port for UDP as well, e.g. `--publish 443:443/udp`.

If http3 is enabled but the installed nginx does not support it, Dokku displays a warning and builds the nginx config without QUIC listeners. gRPC (`grpc` and `grpcs`) listeners are not affected by this property.

The `Alt-Svc` header advertises the port that nginx listens on. If clients reach nginx through a different port, for example due to port forwarding, HTTP/3 will not be used. The header is added at the server level, so it is not sent for responses from a `location` block that defines its own `add_header` directives.

Nginx only allows the `reuseport` option once for each QUIC address and port, while that option is required to serve QUIC with multiple worker processes. Because of this, Dokku does not set `reuseport` in app configs. Instead, whenever an app config is built or removed, Dokku scans the generated `nginx.conf` and `nginx.conf.d/*.conf` files of every app for QUIC listeners and writes a single stub server with one `reuseport` listener for each address to `/var/lib/dokku/data/nginx-vhosts/http3/listeners.conf`. This stub server also rejects QUIC connections for unknown hostnames. Addresses where an app config already sets `reuseport` are skipped. QUIC listeners in other nginx configuration files, such as files in `/etc/nginx/conf.d`, are not scanned.

> [!WARNING]
> Remove any manually added `listen ... quic` directives from an app's `nginx.conf.d` folder before enabling the `http3` property, as nginx will reject duplicate listen directives in the same server block. Custom `nginx.conf.sigil` files should not set `reuseport` on QUIC listeners. Custom `dokku.conf` templates provided via the `nginx-dokku-template-source` trigger must include `/var/lib/dokku/data/nginx-vhosts/http3/*.conf`.

#### Running behind another proxy — configuring `X-Forwarded-*` headers

> [!WARNING]
> These values should only be modified if there is an intermediate Load balancer or CDN between the user and the Dokku server hosting your application.

Properties:

- `x-forwarded-for-value`
- `x-forwarded-port-value`
- `x-forwarded-proto-value`
- `x-forwarded-ssl`

Dokku's default Nginx configuration passes the de-facto standard HTTP headers [`X-Forwarded-For`](https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/X-Forwarded-For), [`X-Forwarded-Proto`](https://developer.mozilla.org/en-US/docs/Web/HTTP/Headers/X-Forwarded-Proto), and `X-Forwarded-Port` to your application.
These headers indicate the IP address of the original client making the request, the protocol of the original request (HTTP or HTTPS), and the port number of the original request, respectively.

If you have another HTTP proxy sitting in between the end user and your server (for example, a load balancer, or a CDN), then the values of these headers will contain information about (e.g. the IP address of) the closest proxy, and not the end user.

To fix this, assuming that the other proxy also passes `X-Forwarded-*` headers, which in turn contain information about the end user, you can tell Nginx include those values in the `X-Forwarded-*` headers that it sends to your application. You can do this via `nginx:set`, like so:

```shell
dokku nginx:set node-js-app x-forwarded-for-value '$http_x_forwarded_for'
dokku nginx:set node-js-app x-forwarded-port-value '$http_x_forwarded_port'
dokku nginx:set node-js-app x-forwarded-proto-value '$http_x_forwarded_proto'
```

However, note that you should only do this if:

1. Requests to your website always go through a trusted proxy.
2. That proxy is configured to send the aforementioned `X-Forwarded-*` headers.

Otherwise, if it's possible for clients to make HTTP requests directly against your server, bypassing the other proxy, or if the other proxy is not configured to set these headers, then a client can basically pass any arbitrary values for these headers (which your app then presumably reads) and thereby fake an IP address, for example.

There's also the `X-Forwarded-Ssl` header which a less common alternative to `X-Forwarded-Proto` — and because of that, isn't included in Dokku's default Nginx configuration. It can be turned `on` if need be:

```shell
# force-setting value to `on`
dokku nginx:set node-js-app x-forwarded-ssl on
```

#### Changing log path

> [!WARNING]
> The defaults should not be changed without verifying that the paths will be writeable by nginx.

Properties:

- `access-log-path`
- `error-log-path`

These setting can be useful for enabling or disabling logging by setting the values to `off`. Other values must be a file in the nginx log directory (`/var/log/nginx`, or `/var/log/openresty` when OpenResty is in use).

```shell
dokku nginx:set node-js-app access-log-path off
dokku nginx:set node-js-app error-log-path off
```

#### Changing log format

Properties:

- `access-log-format`

Prior to changing the log-format, log formats should be specified at a file such as `/etc/nginx/conf.d/00-log-formats.conf`. This will ensure they are available within your app's nginx context. For instance, the following may be added to the above file. It only needs to be specified once to be used for all apps.

```nginx
# /etc/nginx/conf.d/00-log-formats.conf
# escape=json was added in nginx 1.11.8
log_format json_combined escape=json
  '{'
    '"time_local":"$time_local",'
    '"remote_addr":"$remote_addr",'
    '"remote_user":"$remote_user",'
    '"request":"$request",'
    '"status":"$status",'
    '"body_bytes_sent":"$body_bytes_sent",'
    '"request_time":"$request_time",'
    '"http_referrer":"$http_referer",'
    '"http_user_agent":"$http_user_agent"'
  '}';
```

#### Specifying a read timeout

> [!NOTE]
> All numeric values _must_ have a trailing time value specified (`s` for seconds, `m` for minutes).

Properties:

- `proxy-read-timeout`

#### Specifying a custom client_max_body_size

> [!NOTE]
> All numerical values _must_ have a trailing size unit specified (`k` for kilobytes, `m` for megabytes).

Properties:

- `client-max-body-size`

This property is commonly used to increase the max file upload size.

Changing this value when using the PHP buildpack (or any other buildpack that uses an intermediary server) will require changing the value in the server config shipped with that buildpack. Consult your buildpack documentation for further details.

## Other

### Domains plugin

See the [domain configuration documentation](/docs/configuration/domains.md) for more information on how to configure domains for your app.

### Customizing hostnames

See the [customizing hostnames documentation](/docs/configuration/domains.md#customizing-hostnames) for more information on how to configure domains for your app.

### Disabling VHOSTS

See the [enabling and disabling vhosts documentation](/docs/configuration/domains.md#enabling-and-disabling-vhosts) for more information on how to disable domain usage for your app.

### SSL Configuration

See the [ssl documentation](/docs/configuration/ssl.md) for more information on how to configure SSL certificates for your application.

### Disabling Nginx

See the [proxy documentation](/docs/networking/proxy-management.md) for more information on how to disable nginx as the proxy implementation for your app.

### Managing Proxy Port mappings

See the [ports documentation](/docs/networking/port-management.md) for more information on how to manage ports proxied for your app.

### Regenerating nginx config

See the [proxy documentation](/docs/networking/proxy-management.md#regenerating-proxy-config) for more information on how to rebuild the nginx proxy configuration for your app.

## Properties

### Settable properties

All nginx-vhosts properties are settable at both the app and global scope.

| Property | Scope | Default | Report flags | Description |
| --- | --- | --- | --- | --- |
| `access-log-format` | app + global | none | `--nginx-access-log-format`, `--nginx-global-access-log-format`, `--nginx-computed-access-log-format` | Custom nginx `log_format` directive used for the access log |
| `access-log-path` | app + global | _`{nginx-log-root}/{app}-access.log`_ | `--nginx-access-log-path`, `--nginx-global-access-log-path`, `--nginx-computed-access-log-path` | Path inside the nginx container where access logs are written |
| `allow-loopback` | global only | `true` | `--nginx-allow-loopback`, `--nginx-global-allow-loopback`, `--nginx-computed-allow-loopback` | When `true`, `listen` in every app-supplied `nginx.conf.sigil` may name `127.0.0.1` and `[::1]` |
| `allow-regex-captures` | global only | `false` | `--nginx-allow-regex-captures`, `--nginx-global-allow-regex-captures`, `--nginx-computed-allow-regex-captures` | When `true`, allows regex captures in file paths and uri targets of every app-supplied `nginx.conf.sigil` that also has `allow-variable-paths` enabled |
| `allow-scripting` | app + global | `false` | `--nginx-allow-scripting`, `--nginx-global-allow-scripting`, `--nginx-computed-allow-scripting` | When `true`, allows Lua and njs handlers in an app-supplied `nginx.conf.sigil` |
| `allow-unmapped-ports` | global only | `true` | `--nginx-allow-unmapped-ports`, `--nginx-global-allow-unmapped-ports`, `--nginx-computed-allow-unmapped-ports` | When `true`, `listen` in every app-supplied `nginx.conf.sigil` may use ports outside the app's port mappings |
| `allow-variable-paths` | app + global | `false` | `--nginx-allow-variable-paths`, `--nginx-global-allow-variable-paths`, `--nginx-computed-allow-variable-paths` | When `true`, allows variables in file paths and uri targets of an app-supplied `nginx.conf.sigil` |
| `bind-address-ipv4` | app + global | none | `--nginx-bind-address-ipv4`, `--nginx-global-bind-address-ipv4`, `--nginx-computed-bind-address-ipv4` | IPv4 address, or comma-separated list of addresses, the nginx server block binds to |
| `bind-address-ipv6` | app + global | `::` | `--nginx-bind-address-ipv6`, `--nginx-global-bind-address-ipv6`, `--nginx-computed-bind-address-ipv6` | IPv6 address, or comma-separated list of addresses, the nginx server block binds to |
| `client-body-timeout` | app + global | `60s` | `--nginx-client-body-timeout`, `--nginx-global-client-body-timeout`, `--nginx-computed-client-body-timeout` | Time allowed to read the request body from the client |
| `client-header-timeout` | app + global | `60s` | `--nginx-client-header-timeout`, `--nginx-global-client-header-timeout`, `--nginx-computed-client-header-timeout` | Time allowed to read the request header from the client |
| `client-max-body-size` | app + global | `1m` | `--nginx-client-max-body-size`, `--nginx-global-client-max-body-size`, `--nginx-computed-client-max-body-size` | Maximum allowed request body size |
| `disable-custom-config` | app + global | `false` | `--nginx-disable-custom-config`, `--nginx-global-disable-custom-config`, `--nginx-computed-disable-custom-config` | When `true`, ignores app-supplied `nginx.conf.d/*.conf` snippets |
| `dns-resolver` | app + global | none | `--nginx-dns-resolver`, `--nginx-global-dns-resolver`, `--nginx-computed-dns-resolver` | Resolver address used for DNS-based upstreams. When unset, upstreams are IP-based |
| `dns-resolver-timeout` | app + global | `5s` | `--nginx-dns-resolver-timeout`, `--nginx-global-dns-resolver-timeout`, `--nginx-computed-dns-resolver-timeout` | Time nginx waits for a DNS response from the resolver |
| `dns-zone` | app + global | `docker` | `--nginx-dns-zone`, `--nginx-global-dns-zone`, `--nginx-computed-dns-zone` | Zone appended to `<app>.<process-type>.<network>` for DNS-based upstream hostnames |
| `error-log-path` | app + global | _`{nginx-log-root}/{app}-error.log`_ | `--nginx-error-log-path`, `--nginx-global-error-log-path`, `--nginx-computed-error-log-path` | Path inside the nginx container where error logs are written |
| `hsts` | app + global | `true` | `--nginx-hsts`, `--nginx-global-hsts`, `--nginx-computed-hsts` | When `true`, emits a `Strict-Transport-Security` header on HTTPS responses |
| `hsts-include-subdomains` | app + global | `true` | `--nginx-hsts-include-subdomains`, `--nginx-global-hsts-include-subdomains`, `--nginx-computed-hsts-include-subdomains` | Adds the `includeSubDomains` directive to the HSTS header |
| `hsts-max-age` | app + global | `15724800` | `--nginx-hsts-max-age`, `--nginx-global-hsts-max-age`, `--nginx-computed-hsts-max-age` | `max-age` value (seconds) in the HSTS header |
| `hsts-preload` | app + global | `false` | `--nginx-hsts-preload`, `--nginx-global-hsts-preload`, `--nginx-computed-hsts-preload` | Adds the `preload` directive to the HSTS header |
| `http2` | app + global | `true` | `--nginx-http2`, `--nginx-global-http2`, `--nginx-computed-http2` | When `false`, https listeners only serve HTTP/1.1. gRPC listeners always use HTTP/2 |
| `http3` | app + global | `false` | `--nginx-http3`, `--nginx-global-http3`, `--nginx-computed-http3` | When `true` and supported by nginx, https listeners also accept HTTP/3 over QUIC and advertise it via the `Alt-Svc` header |
| `keepalive-timeout` | app + global | `75s` | `--nginx-keepalive-timeout`, `--nginx-global-keepalive-timeout`, `--nginx-computed-keepalive-timeout` | Time an idle keep-alive connection stays open |
| `lingering-timeout` | app + global | `5s` | `--nginx-lingering-timeout`, `--nginx-global-lingering-timeout`, `--nginx-computed-lingering-timeout` | Time nginx waits for more client data when closing a connection |
| `nginx-conf-sigil-path` | app + global | `nginx.conf.sigil` | `--nginx-nginx-conf-sigil-path`, `--nginx-global-nginx-conf-sigil-path`, `--nginx-computed-nginx-conf-sigil-path` | Path within the app to a custom `nginx.conf.sigil` template |
| `nginx-service-command` | global only | none | `--nginx-nginx-service-command`, `--nginx-global-nginx-service-command`, `--nginx-computed-nginx-service-command` | Override command used by `nginx:start`/`nginx:stop`/`nginx:reload`. App-level values set before this property became global only are ignored |
| `proxy-buffer-size` | app + global | _system pagesize_ | `--nginx-proxy-buffer-size`, `--nginx-global-proxy-buffer-size`, `--nginx-computed-proxy-buffer-size` | Buffer size for reading the first part of the upstream response |
| `proxy-buffering` | app + global | `on` | `--nginx-proxy-buffering`, `--nginx-global-proxy-buffering`, `--nginx-computed-proxy-buffering` | Whether nginx buffers upstream responses (`on` or `off`) |
| `proxy-buffers` | app + global | _`8 {pagesize}`_ | `--nginx-proxy-buffers`, `--nginx-global-proxy-buffers`, `--nginx-computed-proxy-buffers` | Number and size of buffers used for an upstream response |
| `proxy-busy-buffers-size` | app + global | _`2 * pagesize`_ | `--nginx-proxy-busy-buffers-size`, `--nginx-global-proxy-busy-buffers-size`, `--nginx-computed-proxy-busy-buffers-size` | Maximum buffer size that can be busy sending a response to the client |
| `proxy-http-version` | app + global | `1.1` | `--nginx-proxy-http-version`, `--nginx-global-proxy-http-version`, `--nginx-computed-proxy-http-version` | HTTP version to use for a connection to the upstream |
| `proxy-connect-timeout` | app + global | `60s` | `--nginx-proxy-connect-timeout`, `--nginx-global-proxy-connect-timeout`, `--nginx-computed-proxy-connect-timeout` | Time to establish a connection to the upstream |
| `proxy-keepalive` | app + global | none | `--nginx-proxy-keepalive`, `--nginx-global-proxy-keepalive`, `--nginx-computed-proxy-keepalive` | Number of idle keep-alive connections to upstream servers held open per worker |
| `proxy-read-timeout` | app + global | `60s` | `--nginx-proxy-read-timeout`, `--nginx-global-proxy-read-timeout`, `--nginx-computed-proxy-read-timeout` | Time to read a response from the upstream |
| `proxy-send-timeout` | app + global | `60s` | `--nginx-proxy-send-timeout`, `--nginx-global-proxy-send-timeout`, `--nginx-computed-proxy-send-timeout` | Time to transmit a request to the upstream |
| `send-timeout` | app + global | `60s` | `--nginx-send-timeout`, `--nginx-global-send-timeout`, `--nginx-computed-send-timeout` | Time between two successive write operations to the client |
| `underscore-in-headers` | app + global | `off` | `--nginx-underscore-in-headers`, `--nginx-global-underscore-in-headers`, `--nginx-computed-underscore-in-headers` | Whether to allow underscores in client request header field names |
| `validation-image` | global only | none | `--nginx-validation-image`, `--nginx-global-validation-image`, `--nginx-computed-validation-image` | Image that config checks run `nginx -t` in, instead of the default described in [Validating nginx configs](#validating-nginx-configs) |
| `x-forwarded-for-value` | app + global | `$remote_addr` | `--nginx-x-forwarded-for-value`, `--nginx-global-x-forwarded-for-value`, `--nginx-computed-x-forwarded-for-value` | Value used for the `X-Forwarded-For` header |
| `x-forwarded-port-value` | app + global | `$server_port` | `--nginx-x-forwarded-port-value`, `--nginx-global-x-forwarded-port-value`, `--nginx-computed-x-forwarded-port-value` | Value used for the `X-Forwarded-Port` header |
| `x-forwarded-proto-value` | app + global | `$scheme` | `--nginx-x-forwarded-proto-value`, `--nginx-global-x-forwarded-proto-value`, `--nginx-computed-x-forwarded-proto-value` | Value used for the `X-Forwarded-Proto` header |
| `x-forwarded-ssl` | app + global | none | `--nginx-x-forwarded-ssl`, `--nginx-global-x-forwarded-ssl`, `--nginx-computed-x-forwarded-ssl` | Value used for the `X-Forwarded-Ssl` header (e.g. `on`/`off`) |

### Read-only flags

The following flag surfaces in `nginx:report` but is not managed by `nginx:set`:

| Flag | Description |
|---|---|
| `--nginx-last-visited-at` | UNIX timestamp of the last request served by nginx for the app |

### Internal properties

The following properties are recorded internally by the plugin and are not exposed via `nginx:report`:

| Property | Description | Source |
| --- | --- | --- |
| `proxy-status` | `started`/`stopped` state of the nginx system service | `cmd-nginx-start`/`cmd-nginx-stop` |
| `nginx-conf-sigil-migrated` | Migration sentinel set the first time a v1 template is rewritten to the current schema | `plugins/nginx-vhosts/install` writes `"true"` once the install-time migration runs |
