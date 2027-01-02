# nginx.conf.sigil

The `nginx.conf.sigil` file is used to configure the nginx server for an application. The [default template](https://github.com/dokku/dokku/blob/master/plugins/nginx-vhosts/templates/nginx.conf.sigil) is in the nginx-vhosts plugin. Dokku uses a tool named [sigil](https://github.com/gliderlabs/sigil) to generate the nginx configuration based on the template provided.

## Validation

A custom `nginx.conf.sigil` is pre-validated at the start of every deploy, immediately after it is extracted from the source tree and before the build phase runs. Pre-validation renders the template via sigil with the same parameters used at deploy time, wraps the rendered config in a minimal `events`/`http` scaffold, and runs `nginx -t` against the result. The deploy is aborted if either the sigil render or the `nginx -t` check fails, so build work is not wasted on a syntactically invalid template. When no app listeners exist yet (typical for first deploys), pre-validation injects placeholders so the rendered config parses cleanly under `nginx -t`:

- `DOKKU_APP_WEB_LISTENERS` is set to `127.0.0.1:5000` so the legacy `upstream` block has a static server entry.
- `DOKKU_APP_WEB_LISTENER_HOST` is set to `127.0.0.1` so the resolver-based upstream `server` line renders to a syntactically valid value.

Pre-validation is skipped when the proxy type is not `nginx` or when `disable-custom-config` is set to `true` for the app.

Dokku runs `nginx -t` as the `dokku` user, without `sudo`, in a throwaway container with a read-only filesystem. The container sees the wrapper config, the app's directory under `/home/dokku/<app>` (which holds its `nginx.conf.d` includes and certificates), and the host's `/etc/hosts`, `/etc/ssl` and `/etc/letsencrypt`, all read-only. It keeps the pid file and those of the nginx log, cache and temp directories that exist on the host in memory, so the test creates no log files and changes the owner of no directory on the host. Files the config loads from anywhere else are not visible to the check and make it fail, and files it loads must be readable by the `dokku` user, so a private key that only root can read fails the check. The path rules below still decide which log, cache and temp paths an app template may use when the config is loaded by the real nginx.

By default the container runs the host's own nginx, from the host's `/usr` and nginx config directory mounted read-only, in an image of the host's Ubuntu or Debian release (for example `ubuntu:24.04`, read from `/etc/os-release`), which is pulled the first time a check runs. When Dokku itself runs in the `dokku/dokku` image, the check runs in the `dokku/dokku` image of the same version, with the nginx and nginx config that image ships, and the host's `/etc/hosts`, `/etc/ssl` and `/etc/letsencrypt` are not mounted. On other distributions, and on builds whose version is not a release, Dokku cannot pick an image, and the check fails until one is set. To use another image, set the global `validation-image` property. Nothing from the host's `/usr` is mounted into it, and it must provide `nginx` on its `PATH` along with any modules the app config uses:

```shell
dokku nginx:set --global validation-image nginx:1.27
```

If the image cannot be pulled or cannot run `nginx`, the deploy fails with `Unable to run the nginx -t check`, and `nginx:validate-config --clean` leaves the app's nginx config in place. Unset the property to return to the default:

```shell
dokku nginx:set --global validation-image
```

### Paths in app templates

Before `nginx -t` runs, and again each time the app's nginx config is built, Dokku checks the rendered config of an app-supplied `nginx.conf.sigil` with [nginx-config-validator](https://github.com/dokku/nginx-config-validator), using its `dokku-app` preset. The rendered config and the files it includes may hold at most 1 MiB in total. If the rendered config cannot be parsed or breaks a rule, Dokku prints each problem with its file, line and a link to the rule's documentation, followed by the rendered config, and the deploy fails with `Custom nginx.conf.sigil failed validation`. The config is checked as a part of nginx's `http` block, which it shares with every other app. The global `validator-policy` property replaces the preset with a policy file of your own, as described in [Using a custom validator policy](/docs/networking/proxies/nginx.md#using-a-custom-validator-policy).

The preset uses these directories:

- `include` may only include files from the nginx config directory (`/etc/nginx`, or `/usr/local/openresty/nginx/conf` when OpenResty is in use) and the app's `nginx.conf.d` directory (`/home/dokku/<app>/nginx.conf.d`), after following symlinks ([include-path](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/include-path.md)). Included files are checked with the same rules.
- `access_log` and `error_log` may write to the nginx log directory (`/var/log/nginx`, or `/var/log/openresty`), or to `off`, `stderr`, `syslog:`, `memory:`, `/dev/null`, `/dev/stdout` and `/dev/stderr` ([log-path](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/log-path.md)).
- The `*_cache_path` and `*_temp_path` directories must be inside `/var/cache/nginx` or `/var/lib/nginx` (and `/var/cache/openresty` or `/var/lib/openresty` when OpenResty is in use) ([cache-path](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/cache-path.md)).
- `root`, `alias`, the `*_store` directives and other paths nginx opens while serving requests, such as `if (-f ...)` tests and the `SCRIPT_FILENAME` of `fastcgi_param`, may only use the shared error page directory (`/var/lib/dokku/data/nginx-vhosts/dokku-errors`), the app's nginx data directory (`/var/lib/dokku/data/nginx-vhosts/app-<app>`) and the host directories of the app's own [storage mounts](/docs/advanced-usage/persistent-storage.md), after following symlinks ([serve-path](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/serve-path.md), [alias-prefix-slash-mismatch](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/alias-prefix-slash-mismatch.md)).
- Files loaded by directives such as `ssl_certificate`, `auth_basic_user_file` and `js_import` must be readable by the `dokku` user, and may not use variables ([read-path](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/read-path.md)).

The preset also refuses:

- `load_module`, `ssl_engine`, `env`, the `perl` directives and the `init_by_lua` directives ([startup-code-directive](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/startup-code-directive.md)).
- Directives that run Lua or njs code in worker processes, such as `content_by_lua_block`, `access_by_lua_file` and `js_content`, unless the `allow-scripting` property is `true` ([scripting-directive](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/scripting-directive.md)). See [Allowing scripting](/docs/networking/proxies/nginx.md#allowing-scripting).
- Variables in file paths, `rewrite` replacements and `try_files`, `index`, `error_page` and other uri targets, unless the `allow-variable-paths` property is `true` ([variable-in-path](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/variable-in-path.md)). See [Allowing variable paths](/docs/networking/proxies/nginx.md#allowing-variable-paths). Even then, only `$host`, `$uri`, `$document_uri` and a few variables that hold the root may be used ([unsafe-path-variable](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/unsafe-path-variable.md)).
- Regex captures such as `$1` in file paths and uri targets, since a `map` in another app's config can set them inside this app's requests, unless the global `allow-regex-captures` property is `true` and the app also has `allow-variable-paths` enabled. See [Allowing regex captures](/docs/networking/proxies/nginx.md#allowing-regex-captures) ([unsafe-regex-capture](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/unsafe-regex-capture.md)). Use `$uri`, or a `location` per path, instead.
- `.` and `..` segments in file paths and uris, also when written as `%2e` or when a variable next to them is empty ([dot-segment-in-path](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/dot-segment-in-path.md)). Redirects to an `http://`, `https://` or `$scheme://` url are not checked.
- A `server_name` that is not a host name or one of nginx's wildcard forms ([server-name-form](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/server-name-form.md)).
- `unix:` sockets in `proxy_pass` and the other `*_pass` directives, in `upstream` servers and in `resolver` addresses. A `*_pass` target with a variable is allowed only when the text before the variable fixes its host. To re-resolve an upstream's host name, use an `upstream` block as shown in [DNS-based upstream](#dns-based-upstream-resolver-path) instead ([unix-socket-upstream](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/unix-socket-upstream.md)). Addresses on the host's loopback interface are still allowed.
- A server-level `root`, or one in a regex or named location, that names a serve directory itself rather than a directory inside one, since requests whose uri does not start with `/` can reach its parent. Set `root` inside a `location` that starts with `/` instead ([serve-path](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/serve-path.md)).
- Directives at the top level of the config that `server` and `location` blocks inherit, such as `deny`, `auth_basic`, `add_header` and `resolver`, and directives nginx-config-validator does not know, since every other app's servers would inherit them. `server`, `upstream`, `include` and directives that are only allowed in the `http` block, such as `map`, `limit_req_zone` and `log_format`, are still allowed at the top level. Move other directives into the app's `server` blocks ([inherited-http-directive](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/inherited-http-directive.md)).

### Names, addresses and ports shared with other apps

Every app's config shares nginx's `http` block, and nginx decides which server takes a connection from the `listen` and `server_name` directives of every app. The preset fills in each app's domains, ports and names, and refuses:

- A `server_name` that is not one of the app's domains, the source domain of one of its [domain redirects](/docs/networking/proxies/nginx.md#domain-redirects), or the global domain when the app's own domains are disabled, since nginx gives a name two servers share to the one it loaded first ([server-name-not-allowed](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/server-name-not-allowed.md)). Add any other name to the app with `dokku domains:add` first.
- `default_server`, and `listen` parameters that apply to every server on the same address and port, such as `proxy_protocol`, `backlog=`, `reuseport` and `ipv6only=` ([listen-socket-option](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/listen-socket-option.md)).
- A `listen` port that is not a host port of one of the app's [port mappings](/docs/networking/port-management.md), since a server on another app's port takes requests for names that app does not serve, once the global [`allow-unmapped-ports`](/docs/networking/proxies/nginx.md#allowing-loopback-listeners-and-unmapped-ports) property is `false`. The check then fails for an app without port mappings. The property is `true` by default, which allows any port.
- `ssl` on a port that no app uses for `https` or `grpcs`, and `http2` on a port that no app uses for `https`, `grpcs` or `grpc`, since both apply to every server on the port.
- A `listen` address other than the wildcard addresses, the addresses in the `bind-address-ipv4` and `bind-address-ipv6` properties, and `127.0.0.1` and `[::1]` while the global [`allow-loopback`](/docs/networking/proxies/nginx.md#allowing-loopback-listeners-and-unmapped-ports) property is `true`, which it is by default, since a server on a specific address takes every connection to it from the servers on the wildcard address. Host names such as `localhost` are always refused.
- An `upstream` or shared memory `zone` named with the `dokku_` prefix, which Dokku keeps for its own names, unless it is one of the upstream names Dokku renders for the app: `dokku_<app>_<port>` for each container port and `dokku_<app>_<process-type>_<port>` for each proxy route ([reserved-name](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/reserved-name.md)).
- A variable defined for the whole `http` block, by `map`, `geo`, `split_clients`, `js_set` and the like or by a named regex group, that is a built-in variable such as `$http_upgrade`, or that does not start with the app's variable prefix: `dokku_`, then the app name with each `_` written as `_u`, each `-` as `_h` and each `.` as `_d`, then `__`. For an app named `node-js-app` the prefix is `dokku_node_hjs_happ__`, so `map $http_upgrade $dokku_node_hjs_happ__connection_upgrade { ... }` is allowed ([shared-variable-definition](https://github.com/dokku/nginx-config-validator/blob/v0.2.0/docs/rules/shared-variable-definition.md)).

The default template, which renders only the app's own names, ports and upstreams, follows these rules. An app's config is only checked when it is built, so changing the domains, ports or bind addresses of one app does not check the configs of other apps again until they are next built. Apps with older names containing `_` can render the same upstream name, as `dokku_<app>_<port>` for an app named `a_worker` and `dokku_<app>_<process-type>_<port>` for a proxy route to the `worker` process type of an app named `a` are both `dokku_a_worker_5000`, and each of them may then use that name.

The default template and templates supplied by a plugin through the [`nginx-app-template-source`](/docs/development/plugin-triggers.md#nginx-app-template-source) trigger are not checked. A config that was built before these checks existed is checked the next time it is built, for example during a deploy or a `dokku proxy:build-config` run.

### Custom nginx modules

Pre-validation runs `nginx -t` against a minimal wrapper config that does _not_ include the top-level `load_module` directives from the global `/etc/nginx/nginx.conf`. A `nginx.conf.sigil` that uses a directive provided by a dynamically loaded module - such as `image_filter`, provided by the [ngx_http_image_filter_module](https://nginx.org/en/docs/http/ngx_http_image_filter_module.html) - therefore fails pre-validation with an `unknown directive` error, even though `nginx -t` succeeds against the real server config where the module is loaded.

The `load_module` directive cannot be added to the app's `nginx.conf.sigil` to work around this, as that file is included inside the `http { }` block while `load_module` is only valid in nginx's top-level main context.

To make pre-validation aware of a module, override the wrapper template used for validation. The [`nginx-app-template-source`](/docs/development/plugin-triggers.md#nginx-app-template-source) trigger returns the path to the `sigil` template used to generate a given nginx configuration file, and its `validate-config` template type controls the pre-validation wrapper. Create a [custom plugin](/docs/development/plugin-creation.md) that implements the trigger and returns a `validate.conf.sigil` that adds the required `load_module` line at the top of the wrapper.

The trigger file (named `nginx-app-template-source` and marked executable):

```shell
#!/usr/bin/env bash

set -eo pipefail
[[ $DOKKU_TRACE ]] && set -x

APP="$1"
TEMPLATE_TYPE="$2"
if [[ "$TEMPLATE_TYPE" == "validate-config" ]]; then
  echo "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/validate.conf.sigil"
fi
```

The custom `validate.conf.sigil`, which is the [default wrapper](https://github.com/dokku/dokku/blob/master/plugins/nginx-vhosts/templates/validate.conf.sigil) with the required `load_module` line added at the top. Use the same `load_module` line that the host's global `/etc/nginx/nginx.conf` uses:

```
load_module modules/ngx_http_image_filter_module.so;
{{ if $.NGINX_USER }}user {{ $.NGINX_USER }};{{ end }}
events { worker_connections 768; }
http {
  access_log off;
  error_log /dev/null;
  include {{ $.NGINX_CONF }};
}
```

The `user` line is optional. The check runs nginx as the `dokku` user, so nginx only prints a warning about it.

The same override also governs the standalone `dokku nginx:validate-config` command, which renders the `validate-config` template as well.

## Available functions

In addition to the [functions built into Go templates](https://pkg.go.dev/text/template#hdr-Functions), a custom `nginx.conf.sigil` can use the following `sigil` functions: `append`, `base64dec`, `base64enc`, `capitalize`, `default`, `dir`, `dirs`, `drop`, `exists`, `file`, `files`, `include`, `indent`, `jmespath`, `join`, `joinkv`, `json`, `lower`, `match`, `pointer`, `render`, `replace`, `seq`, `split`, `splitkv`, `stdin`, `substr`, `text`, `tojson`, `toyaml`, `trim`, `uniq`, `upper`, `var`, `yaml`.

Using any other function fails the deploy.

## Including files

Functions that read or list files, such as `include`, `file` and `json`, use the files in a folder next to the template. The folder has the same name as the template with `.d` at the end, so the folder for `nginx.conf.sigil` is `nginx.conf.sigil.d`. For example, the following line in `nginx.conf.sigil` includes the file `nginx.conf.sigil.d/upstream.conf`:

```
{{ include "upstream.conf" }}
```

Paths are relative to the folder. Absolute paths, paths outside of the folder and symlinks are not supported, and the folder itself may not be a symlink.

## Bind addresses

The `NGINX_BIND_ADDRESS_IP4` and `NGINX_BIND_ADDRESS_IP6` variables hold the computed `bind-address-ipv4` and `bind-address-ipv6` nginx properties. Each is a single address or a comma-separated list of addresses. `NGINX_BIND_ADDRESS_IP4` is empty when unset, and `NGINX_BIND_ADDRESS_IP6` defaults to `::`. A template must render one `listen` directive per address for a list to work. The default template uses this pattern:

```
{{ range $bind_ip6 := $.NGINX_BIND_ADDRESS_IP6 | split "," }}
listen      [{{ $bind_ip6 }}]:{{ $listen_port }};{{ end }}
{{ range $bind_ip4 := $.NGINX_BIND_ADDRESS_IP4 | split "," }}
listen      {{ if $bind_ip4 }}{{ $bind_ip4 }}:{{ end }}{{ $listen_port }};{{ end }}
```

An empty `NGINX_BIND_ADDRESS_IP4` splits into a single empty entry, which renders `listen 80;` and binds every IPv4 address.

## HTTP/2

nginx 1.25.1 deprecated the `http2` parameter on the `listen` directive in favor of a standalone `http2 on;` directive. Custom `nginx.conf.sigil` templates that hardcode `listen ... ssl http2;` will produce `nginx: [warn] the "listen ... http2" directive is deprecated` warnings when run against nginx 1.25.1 or newer.

Dokku exposes the `HTTP2_DIRECTIVE_SUPPORTED` template variable, set to `"true"` when the host nginx is 1.25.1 or newer, so a single template can render the correct syntax against either version. The default template uses this pattern:

```
{{ if eq $.HTTP2_DIRECTIVE_SUPPORTED "true" }}
{{ range $bind_ip6 := $.NGINX_BIND_ADDRESS_IP6 | split "," }}
listen      [{{ $bind_ip6 }}]:{{ $listen_port }} ssl;{{ end }}
{{ range $bind_ip4 := $.NGINX_BIND_ADDRESS_IP4 | split "," }}
listen      {{ if $bind_ip4 }}{{ $bind_ip4 }}:{{ end }}{{ $listen_port }} ssl;{{ end }}
http2 on;
{{ else }}
{{ range $bind_ip6 := $.NGINX_BIND_ADDRESS_IP6 | split "," }}
listen      [{{ $bind_ip6 }}]:{{ $listen_port }} ssl http2;{{ end }}
{{ range $bind_ip4 := $.NGINX_BIND_ADDRESS_IP4 | split "," }}
listen      {{ if $bind_ip4 }}{{ $bind_ip4 }}:{{ end }}{{ $listen_port }} ssl http2;{{ end }}
{{ end }}
```

Dokku logs a deprecation warning during deploys when a custom template still uses the `listen ... http2` form, so the offending template can be located via the deploy output.

## Upstream Rendering: IP-based vs DNS-based

> [!IMPORTANT]
> New as of 0.39.0

The bundled `nginx.conf.sigil` supports two rendering paths for the upstream, and both sets of sigil variables are populated on every render. Vendored templates can use either path independently of the global `dns-resolver` setting.

### IP-based upstream (legacy path)

The classic form uses `DOKKU_APP_<PROC>_LISTENERS`: a space-separated `<ip>:<port>` list, one entry per scaled instance of the process type. The IPs come from `/home/dokku/<APP>/IP.<proc>.<index>` and the ports from `/home/dokku/<APP>/PORT.<proc>.<index>`. A typical use is an `upstream` block with one `server <ip>:<port>;` per instance:

```nginx
upstream {{ $.APP }}-{{ $upstream_port }} {
{{ range $listeners := $.DOKKU_APP_WEB_LISTENERS | split " " }}
{{ $listener_list := $listeners | split ":" }}
{{ $listener_ip := index $listener_list 0 }}
  server {{ $listener_ip }}:{{ $upstream_port }};{{ end }}
}
```

This path renders the IP that Dokku saw when the config was last built. After a host reboot, an `apt upgrade docker` without live-restore, or a single container restart, those IPs can become stale until `dokku proxy:build-config` runs again. The DNS-based path below addresses that staleness.

### DNS-based upstream (resolver path)

The new variables (`DOKKU_APP_<PROC>_LISTENER_HOST` + `NGINX_DNS_RESOLVER` + `NGINX_DNS_RESOLVER_TIMEOUT` + `NGINX_DNS_ZONE`) describe a single hostname per process type of the form `<app>.<proctype>.<network>.<dns-zone>` (for example, `myapp.web.bridge.docker`), where `<network>` is the app's computed `initial-network` or `bridge` when it is unset. An app whose `initial-network` is `host` gets `127.0.0.1`. The hostname is served by [coredns-docker](https://github.com/dokku/coredns-docker) (>= `0.9.0`), which watches Docker events and collapses every running instance of the process type onto one multi-A record set. nginx re-resolves the name while it runs - which gives runtime IP refresh on container restarts and round-robin across scaled instances. The `resolve` parameter and the `resolver` directive inside `upstream` need nginx 1.27.3 or newer. `NGINX_UPSTREAM_RESOLVE_SUPPORTED` is `true` when the host's nginx is 1.27.3 or newer, and `false` otherwise.

On nginx 1.27.3 or newer, the bundled template emits this upstream block, and its `proxy_pass` and `grpc_pass` lines use the upstream's name:

```nginx
upstream dokku_{{ $.APP }}_{{ $upstream_port }} {
{{ if $.NGINX_DNS_RESOLVER }}
  zone dokku_{{ $.APP }}_{{ $upstream_port }} {{ $.NGINX_UPSTREAM_ZONE_SIZE }};
  resolver {{ $.NGINX_DNS_RESOLVER }} valid=10s ipv6=off;
  resolver_timeout {{ $.NGINX_DNS_RESOLVER_TIMEOUT }};
  server {{ $.DOKKU_APP_WEB_LISTENER_HOST }}:{{ $upstream_port }} resolve;
{{ else }}
{{ range $listeners := $.DOKKU_APP_WEB_LISTENERS | split " " }}
{{ $listener_list := $listeners | split ":" }}
{{ $listener_ip := index $listener_list 0 }}
  server {{ $listener_ip }}:{{ $upstream_port }};{{ end }}
{{ end }}
}
```

On older nginx, the bundled template renders no upstream block for the web process, and sets the resolver in the `location` instead. A variable in the port makes nginx look the host name up while it runs:

```nginx
{{ if and $.NGINX_DNS_RESOLVER (ne $.NGINX_UPSTREAM_RESOLVE_SUPPORTED "true") }}
    resolver {{ $.NGINX_DNS_RESOLVER }} valid=10s ipv6=off;
    resolver_timeout {{ $.NGINX_DNS_RESOLVER_TIMEOUT }};
    set $dokku_upstream_port {{ $upstream_port }};
    proxy_pass http://{{ $.DOKKU_APP_WEB_LISTENER_HOST }}:$dokku_upstream_port;
{{ else }}
    proxy_pass  http://dokku_{{ $.APP }}_{{ $upstream_port }};
{{ end }}
```

The gRPC server block uses `grpc_pass grpc://` the same way. Every app uses the same `$dokku_upstream_port` name, which keeps nginx's variable hash small. It is outside every app's variable prefix, so no app's config may define it for the whole http block with `map`, `geo` or the like.

nginx does not resolve the host name in either form when it loads the config. It looks the name up while it runs, at the `valid` interval. With the `resolve` parameter, nginx keeps the last addresses it found while the resolver cannot be reached. In the `location` form, nginx returns a 502 once the cached lookup expires while the resolver cannot be reached, and `proxy-keepalive` has no effect on the web process, since it has no upstream block. Proxy routes keep IP-based upstream blocks, and `proxy-keepalive`, in both forms. Rewrites, internal redirects and gRPC work the same way in both forms. `NGINX_UPSTREAM_ZONE_SIZE` is the shared memory size for the upstream's `zone`: 16 memory pages of the host, which is `64k` with 4k pages. The bundled template names its upstreams `dokku_<app>_<port>`. Upstream and shared memory zone names with the `dokku_` prefix are reserved for Dokku, and an app's own template may only use the upstream names Dokku renders for that app, as described in [Names, addresses and ports shared with other apps](#names-addresses-and-ports-shared-with-other-apps), so this snippet may be copied as is. App templates may not put a variable in the host part of a `proxy_pass` or `grpc_pass` target, such as `set $dokku_upstream "..."; proxy_pass http://$dokku_upstream;`, since nginx accepts a unix socket there. A variable in the port, as in the snippet above, is allowed.

`NGINX_DNS_RESOLVER` is empty by default, `NGINX_DNS_RESOLVER_TIMEOUT` defaults to `5s`, and `NGINX_DNS_ZONE` defaults to `docker`; all three are configurable via `dokku nginx:set --global dns-resolver ...`, `dokku nginx:set --global dns-resolver-timeout ...`, and `dokku nginx:set --global dns-zone ...`. The bundled template only renders the resolver branch when `NGINX_DNS_RESOLVER` is set, for example to `127.0.0.1:1053`. Unsetting `dns-resolver` switches the bundled template back to the IP-based upstream. `dns-resolver-timeout` is how long nginx waits for each lookup.

### Choosing between the two

The IP-based path is the default for the bundled template, and the DNS-based path is used once `dns-resolver` is set. Vendored templates that have not been updated continue to use `DOKKU_APP_<PROC>_LISTENERS` and are unaffected by the `dns-resolver` setting. The `DOKKU_APP_<PROC>_LISTENER_HOST` and `NGINX_DNS_ZONE` variables are populated regardless of whether `dns-resolver` is set, so a vendored template can adopt the resolver path on its own schedule by switching its rendering snippet, even if other apps on the host are still using IP-based upstreams.

## Domain redirects

> [!IMPORTANT]
> New as of 0.39.0

Domain redirects declared via `proxy:redirect:set` are exposed to templates as the `PROXY_REDIRECTS` variable: a space-separated list of `source|destination|code|tls` entries, where `tls` is `true` when the app's certificate covers the source. Redirect sources are always removed from `NOSSL_SERVER_NAME` and `SSL_SERVER_NAME`, so a vendored template that does not render `PROXY_REDIRECTS` stops serving those domains entirely. To keep redirects working, render a `server {}` block per redirect inside the port mapping loop, as the bundled template does:

```nginx
{{ range $redirect := $.PROXY_REDIRECTS | split " " }}
{{ if $redirect }}
{{ $rd := $redirect | split "|" }}
{{ if or (not $is_ssl) (eq (index $rd 3) "true") }}
server {
  {{ range $bind_ip6 := $.NGINX_BIND_ADDRESS_IP6 | split "," }}
  listen      [{{ $bind_ip6 }}]:{{ $listen_port }}{{ if $is_ssl }} ssl{{ end }};{{ end }}
  {{ range $bind_ip4 := $.NGINX_BIND_ADDRESS_IP4 | split "," }}
  listen      {{ if $bind_ip4 }}{{ $bind_ip4 }}:{{ end }}{{ $listen_port }}{{ if $is_ssl }} ssl{{ end }};{{ end }}
  server_name {{ index $rd 0 }};
  {{ if $is_ssl }}
  ssl_certificate     {{ $.APP_SSL_PATH }}/server.crt;
  ssl_certificate_key {{ $.APP_SSL_PATH }}/server.key;
  {{ end }}
  include {{ $.DOKKU_ROOT }}/{{ $.APP }}/nginx.conf.d/*.conf;
  location / {
    return {{ index $rd 2 }} $scheme://{{ index $rd 1 }}$request_uri;
  }
}
{{ end }}
{{ end }}
{{ end }}
```
