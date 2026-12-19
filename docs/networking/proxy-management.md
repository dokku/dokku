# Proxy Management

> [!IMPORTANT]
> New as of 0.5.0, Enhanced in 0.6.0

```
proxy:build-config [--parallel count] [--all|<app>] # (Re)builds config for given app
proxy:clear-config [--all|<app>] # Clears config for given app
proxy:disable [--parallel count] [--all|<app>]      # Disable proxy for app
proxy:enable [--parallel count] [--all|<app>]       # Enable proxy for app
proxy:redirect:clear <app>                          # Removes every domain redirect for an app
proxy:redirect:remove <app> <source>                # Removes a domain redirect from an app
proxy:redirect:report [<app>] [--format json]       # Displays the domain redirects for an app
proxy:redirect:set <app> <source> <destination> [--code code] # Adds or updates a redirect from a source domain to a destination domain
proxy:report [<app>] [<flag>]                       # Displays a proxy report for one or more apps
proxy:route:clear <app>                             # Removes every path-based route for an app
proxy:route:remove <app> <path>                     # Removes a path-based route from an app
proxy:route:report [<app>] [--format json]          # Displays the path-based routes for an app
proxy:route:set <app> <process> <path> [--port port] [--strip-prefix] # Adds or updates a path-based route to a non-web process
proxy:set [<app>|--global] <key> (<value>)          # Set or clear a proxy property for an app
```

In Dokku 0.5.0, port proxying was decoupled from the `nginx-vhosts` plugin into the proxy plugin. Dokku 0.6.0 introduced the ability to map host ports to specific container ports. This allows other proxy software - such as HAProxy or Caddy - to be used in place of nginx.

## Usage

### Changing the proxy

The default proxy shipped with Dokku is `nginx`. It can be changed via the `proxy:set` command.

```shell
dokku proxy:set node-js-app type caddy
```

```
=====> Setting type to caddy
```

The proxy may also be set on a global basis. This is usually preferred as running multiple proxy implementations may cause port collision issues.

```shell
dokku proxy:set --global type caddy
```

```
=====> Setting type to caddy
```

Changing the proxy does not stop or start any given proxy implementation. Please see the documentation for your proxy implementation for details on how to perform a change.

### Disabling and enabling the proxy

The proxy can be disabled on a per-app basis via the `proxy:disable` command. While disabled, no proxy configuration will be generated for the app and incoming requests will not be routed through the configured proxy.

```shell
dokku proxy:disable node-js-app
```

```
-----> Disabling proxy for app
```

The proxy can be re-enabled with the `proxy:enable` command:

```shell
dokku proxy:enable node-js-app
```

```
-----> Enabling proxy for app
```

### Setting proxy ports

When an app's domains are disabled (see [domains documentation](/docs/configuration/domains.md)), Dokku still exposes the app on a high port so that internal services can reach it at a stable port across deploys. The non-SSL and SSL ports used for this can be configured via the `proxy:set` command:

```shell
dokku proxy:set node-js-app proxy-port 5000
dokku proxy:set node-js-app proxy-ssl-port 5443
```

Either property may also be set globally. Per-app values take precedence over the global value.

```shell
dokku proxy:set --global proxy-port 5000
dokku proxy:set --global proxy-ssl-port 5443
```

The default value for either property may be restored by passing an empty value:

```shell
dokku proxy:set node-js-app proxy-port
```

### Regenerating proxy config

In certain cases, your app proxy configs may drift from the correct config for your app. You may regenerate the config at any point via the `proxy:build-config` command. This command will trigger a rebuild for the configured proxy implementation (default: nginx) for a given app. The command may fail if there are no current web listeners for your app.

```shell
dokku proxy:build-config node-js-app
```

All apps may have their proxy config rebuilt by using the `--all` flag.

```shell
dokku proxy:build-config --all
```

By default, rebuilding proxy configs for all apps happens serially. The parallelism may be controlled by the `--parallel` flag.

```shell
dokku proxy:build-config --all --parallel 2
```

Finally, the number of parallel workers may be automatically set to the number of CPUs available by setting the `--parallel` flag to `-1`

```shell
dokku proxy:build-config --all --parallel -1
```

### Clearing the generated proxy config

> [!IMPORTANT]
> New as of 0.27.0

Generated proxy configurations can also be cleared using the `proxy:clear-config` command.

```shell
dokku proxy:clear-config node-js-app
```

All apps may have their proxy config cleared by using the `--all` flag.

```shell
dokku proxy:clear-config --all
```

Clearing a proxy configuration has different effects depending on the proxy plugin in use. Consul the documentation for your proxy implementation for further details.

### Displaying proxy reports for an app

> [!IMPORTANT]
> New as of 0.8.1

You can get a report about the app's proxy status using the `proxy:report` command:

```shell
dokku proxy:report
```

```
=====> node-js-app proxy information
       Proxy computed type: nginx
       Proxy enabled:       true
       Proxy global type:
       Proxy type:
=====> python-sample proxy information
       Proxy computed type: nginx
       Proxy enabled:       true
       Proxy global type:
       Proxy type:
=====> ruby-sample proxy information
       Proxy computed type: nginx
       Proxy enabled:       true
       Proxy global type:
       Proxy type:
```

The `type` and `global-type` keys hold the raw per-app and global value respectively, and are empty when nothing has been set. The `computed-type` key holds the effective value used at deploy time, falling back to the global value (where one has been set) and then to the built-in default of `nginx`.

You can run the command for a specific app also.

```shell
dokku proxy:report node-js-app
```

```
=====> node-js-app proxy information
       Proxy computed type: nginx
       Proxy enabled:       true
       Proxy global type:
       Proxy type:
```

You can pass flags which will output only the value of the specific information you want. For example:

```shell
dokku proxy:report node-js-app --proxy-computed-type
```

#### Proxy Port Scheme

See the [port scheme documentation](/docs/networking/port-management.md#port-scheme) for more information on the port mapping scheme used by dokku.

### Proxy port mapping

See the [port management documentation](/docs/networking/port-management.md) for more information on how port mappings are managed for an application.

### Path-based routing to non-web processes

> [!IMPORTANT]
> New as of 0.39.0

By default, every HTTP/HTTPS request is routed to the `web` process declared in the app's `Procfile`. Use `proxy:route:*` to route specific path prefixes to a different process within the same app - for example, sending `/api/v0/*` to an `api` process or `/ws` to a `websocket` process. The `web` process always handles every other path as an implicit catch-all.

> [!NOTE]
> Path-based routing is rendered by the `nginx`, `traefik`, `caddy`, `openresty`, and `k3s` proxy backends. The `haproxy` backend accepts and stores route declarations but the routes are inert (no labels are emitted) because the `byjg/easy-haproxy` sidecar image only supports host-based routing. Routes stored ahead of a backend switch will activate automatically once the proxy is changed to a rendering backend.

#### Adding a route

```shell
# Route /api/v0/* to the api process on container port 5000
dokku proxy:route:set node-js-app api /api/v0
```

The `--port` flag overrides the default upstream port of `5000`:

```shell
dokku proxy:route:set node-js-app api /api/v0 --port 5001
```

The `--strip-prefix` flag strips the matched prefix before forwarding the request upstream. Use this when the process is written assuming it is mounted at root (`/users/42` instead of `/api/v0/users/42`):

```shell
dokku proxy:route:set node-js-app api /api/v0 --port 5001 --strip-prefix
```

`proxy:route:set` uses set semantics: the resulting route is fully described by its arguments. Omitting `--port` resets the port to `5000`; omitting `--strip-prefix` resets the flag to off. This makes the command safely re-runnable from declarative config tools such as [dokku/docket](https://github.com/dokku/docket).

The `web` process cannot be a route target since it serves the implicit `/` catch-all.

A route path must start with `/` and must not end with `/`. Each segment of the path must be non-empty and may only contain letters, digits, `-`, `.`, `_`, `~` and `%`, so percent-encoding is used for any other character. A stored route that does not follow these rules is refused when the proxy configuration is built, and can be removed with `proxy:route:remove`.

#### Removing a route

```shell
dokku proxy:route:remove node-js-app /api/v0
```

Removing a path that is not registered is a successful no-op.

#### Clearing all routes

```shell
dokku proxy:route:clear node-js-app
```

#### Listing routes

```shell
dokku proxy:route:report node-js-app
```

```
=====> node-js-app proxy routes information
       Route /api/v0/admin -> api:5001
       Route /api/v0 -> api:5001
       Route /ws -> websocket:8080
       Route /internal -> tools:5000 (strip)
```

The report supports JSON output for scripting:

```shell
dokku proxy:route:report node-js-app --format json
```

#### Matching semantics

Routes are matched longest-prefix-first. When two prefixes overlap, the longer one wins:

```shell
dokku proxy:route:set node-js-app api /api/v0
dokku proxy:route:set node-js-app api /api/v0/admin
```

- `GET /api/v0/admin/users` -> matches `/api/v0/admin`
- `GET /api/v0/anything-else` -> matches `/api/v0`
- `GET /home` -> falls through to the `web` catch-all

#### Caveats per backend

- **nginx**: route changes take effect immediately on the next `proxy-build-config` reload (which `proxy:route:*` invokes automatically).
- **traefik**, **caddy**, and **openresty**: routes are applied via Docker labels on the target containers. Containers must be recreated for new or removed labels to take effect. The command prints a notice instructing you to run `dokku ps:rebuild <app>` to recreate containers.
- **k3s**: route changes take effect on the next deploy when the chart is re-rendered. The Gateway API ingress classes do not accept every route path. See the [k3s scheduler documentation](/docs/deployment/schedulers/k3s.md#switching-the-ingress-class).
- **haproxy**: routes are stored but inert under this backend. They activate automatically if you switch to a rendering backend (`nginx`, `traefik`, `caddy`, `openresty`, or `k3s`).
- **WebSocket** traffic is forwarded transparently on `nginx`, `traefik`, `caddy`, and `k3s` backends - no additional configuration is required.
- A route to a process that is scaled to `0` will resolve to no upstream until the process is scaled up (`dokku ps:scale <app> <process>=1`). `proxy:route:set` warns when this is the case.

### Domain redirects

> [!IMPORTANT]
> New as of 0.39.0

Use `proxy:redirect:*` to redirect every request for one domain to another domain, for example sending `www.example.com` to `example.com`. The request path and query string are kept, so `http://www.example.com/docs?page=2` redirects to `http://example.com/docs?page=2`.

> [!NOTE]
> Domain redirects are rendered by the `nginx`, `caddy`, `traefik`, `haproxy`, `openresty`, and `k3s` proxy backends. Redirects stored under any other proxy type are kept and render once the app switches to one of these backends.

#### Adding a redirect

```shell
dokku proxy:redirect:set node-js-app www.example.com example.com
```

The `--code` flag sets the http status code used for the redirect, and must be one of `301` (default), `302`, `303`, `307`, or `308`:

```shell
dokku proxy:redirect:set node-js-app old.example.com example.com --code 302
```

`proxy:redirect:set` uses set semantics: the resulting redirect is fully described by its arguments, and omitting `--code` resets the code to `301`. Both the source and the destination must be plain hostnames; wildcards, the `_` catch-all, schemes, ports, and paths are rejected. The redirect uses the same scheme as the incoming request when the backend supports it, and always targets the default port for that scheme.

#### Redirects and app domains

A redirect source does not need to be one of the app's domains. When it is - for example, because `www.example.com` was added with `domains:add` so that a certificate covers it - the source is removed from the hostnames the app is served on, and only the redirect answers requests for it. The domain stays in the app's domain list, so `domains:report` still shows it and the [letsencrypt plugin](https://github.com/dokku/dokku-letsencrypt) still requests a certificate for it.

```shell
dokku domains:add node-js-app example.com www.example.com
dokku proxy:redirect:set node-js-app www.example.com example.com
dokku letsencrypt:enable node-js-app
```

Under the `nginx` backend, the redirect server blocks include the app's `nginx.conf.d` files, so the letsencrypt http-01 challenge keeps working for the source domain, and an https redirect is only rendered when the app's certificate covers the source.

#### Removing a redirect

```shell
dokku proxy:redirect:remove node-js-app www.example.com
```

Removing a source that is not registered is a successful no-op.

#### Clearing all redirects

```shell
dokku proxy:redirect:clear node-js-app
```

#### Listing redirects

```shell
dokku proxy:redirect:report node-js-app
```

```
=====> node-js-app proxy redirects information
       Redirect old.example.com -> example.com (302)
       Redirect www.example.com -> example.com (301)
```

The report supports JSON output for scripting:

```shell
dokku proxy:redirect:report node-js-app --format json
```

#### Redirect caveats per backend

- **nginx**: redirect changes take effect immediately, as `proxy:redirect:*` rebuilds the nginx config. Apps with a custom `nginx.conf.sigil` must render the `PROXY_REDIRECTS` variable themselves; see the [nginx documentation](/docs/networking/proxies/nginx.md#domain-redirects).
- **caddy**, **traefik**, **haproxy**, and **openresty**: redirects are applied via Docker labels on the `web` containers. Containers must be recreated for the change to take effect, and the command prints a notice instructing you to run `dokku ps:rebuild <app>`.
- **traefik**: redirects are either permanent or temporary. `301` and `308` render as a permanent redirect, and every other code renders as a temporary redirect, which traefik answers with a `302` for `GET` requests.
- **haproxy**: the `byjg/easy-haproxy` sidecar always answers redirects with a `301`, so `--code` is ignored and the command prints a warning when it is set to anything else. Redirect sources stay in the app's host list so the sidecar still issues certificates for them.
- **k3s**: redirect changes take effect on the next deploy when the chart is re-rendered. See the [k3s scheduler documentation](/docs/deployment/schedulers/k3s.md#domain-redirects).

### Container network interface binding

> Changed as of 0.11.0

From Dokku versions `0.5.0` until `0.11.0`, enabling or disabling an application's proxy would **also** control whether or not the application was bound to all interfaces - e.g. `0.0.0.0`. As of `0.11.0`, this is now controlled by the network plugin. Please see the [network documentation](/docs/networking/network.md#container-network-interface-binding) for more information.

## Implementing a Proxy

Custom plugins names _must_ have the suffix `-vhosts` or scheduler overriding via `proxy:set` may not function as expected.

At this time, the following dokku commands are used to interact with a complete proxy implementation.

- `domains:add`: Adds a given domain to an app.
    - triggers: `post-domains-update`
- `domains:clear`: Clears out an app's associated domains.
    - triggers: `post-domains-update`
- `domains:disable`: Disables domains for an app.
    - triggers: `pre-disable-vhost`
- `domains:enable`: Enables domains for an app.
    - triggers: `pre-enable-vhost`
- `domains:remove`: Removes a domain from an app.
    - triggers: `post-domains-update`
- `domains:reset`: Reset app domains to global-configured domains.
    - triggers: `post-domains-update`
- `domains:set`: Sets all domains for a given app.
    - triggers: `post-domains-update`
- `proxy:build-config`: Builds - or rebuilds - external proxy configuration.
    - triggers: `proxy-build-config`
- `proxy:clear-config`: Clears out external proxy configuration.
    - triggers: `proxy-clear-config`
- `proxy:disable`: Disables the proxy configuration for an app.
    - triggers: `proxy-disable`
- `proxy:enable`: Enables the proxy configuration for an app.
    - triggers: `proxy-enable`
- `ports:add`: Adds one or more port mappings to an app
    - triggers: `post-proxy-ports-update`
- `ports:clear`: Clears out all port mappings for an app.
    - triggers: `post-proxy-ports-update`
- `ports:remove`: Removes one or more port mappings from an app.
    - triggers: `post-proxy-ports-update`
- `ports:set`: Sets all port mappings for an app.
    - triggers: `post-proxy-ports-update`

Proxy implementations may decide to omit some functionality here, or use plugin triggers to supplement config with information from other plugins.

Individual proxy implementations _may_ trigger app rebuilds, depending on how proxy metadata is exposed for the proxy implementation.

Finally, proxy implementations _may_ install extra software needed for the proxy itself in whatever manner deemed fit. Proxy software can run on the host itself or within a running Docker container with either exposed ports or host networking.

## Properties

### Settable properties

> [!NOTE]
> The `Report flags` column lists the CLI argument names accepted by `proxy:report`. The JSON keys emitted by `proxy:report --format json` are the same names with the leading `--proxy-` stripped (e.g. `type`, `global-type`, `computed-type`). Legacy keys with the `proxy-` prefix (e.g. `proxy-type`) are also emitted during the 0.38.x deprecation window and will be removed in a future major release.

| Property | Scope | Default | Report flags | Description |
| --- | --- | --- | --- | --- |
| `disabled` | app only | `false` | `--proxy-disabled`, `--proxy-computed-disabled` (also exposed inverted as `--proxy-enabled`) | When `true`, disables proxy integration for this app (`proxy:enable`/`proxy:disable` write this) |
| `proxy-port` | app + global | none | `--proxy-proxy-port`, `--proxy-global-proxy-port`, `--proxy-computed-proxy-port` | Override port used for the HTTP listener in the generated proxy config |
| `proxy-ssl-port` | app + global | none | `--proxy-proxy-ssl-port`, `--proxy-global-proxy-ssl-port`, `--proxy-computed-proxy-ssl-port` | Override port used for the HTTPS listener in the generated proxy config |
| `type` | app + global | `nginx` | `--proxy-type`, `--proxy-global-type`, `--proxy-computed-type` | Proxy implementation handling traffic for the app (`nginx`, `caddy`, `haproxy`, `traefik`, `openresty`, or a custom plugin) |

### Read-only flags

The following flags surface in `proxy:report` but are not managed by `proxy:set`:

| Flag | Description |
|---|---|
| `--proxy-enabled` | `true` when the app's `disabled` property is not `true` |
