# nginx.conf.sigil

The `nginx.conf.sigil` file is used to configure the nginx server for an application. The [default template](https://github.com/dokku/dokku/blob/master/plugins/nginx-vhosts/templates/nginx.conf.sigil) is in the nginx-vhosts plugin. Dokku uses a tool named [sigil](https://github.com/gliderlabs/sigil) to generate the nginx configuration based on the template provided.

## Validation

A custom `nginx.conf.sigil` is pre-validated at the start of every deploy, immediately after it is extracted from the source tree and before the build phase runs. Pre-validation renders the template via sigil with the same parameters used at deploy time, wraps the rendered config in a minimal `events`/`http` scaffold, and runs `nginx -t` against the result. The deploy is aborted if either the sigil render or the `nginx -t` check fails, so build work is not wasted on a syntactically invalid template. When no app listeners exist yet (typical for first deploys), pre-validation injects placeholders so the rendered config parses cleanly under `nginx -t`:

- `DOKKU_APP_WEB_LISTENERS` is set to `127.0.0.1:5000` so the legacy `upstream` block has a static server entry.
- `DOKKU_APP_WEB_LISTENER_HOST` is set to `127.0.0.1` so the resolver-based `proxy_pass` line renders to a syntactically valid value.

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

Before `nginx -t` runs, and again each time the app's nginx config is built, Dokku checks the paths used by the rendered config of an app-supplied `nginx.conf.sigil`. If the rendered config cannot be parsed or uses a path that is not allowed, Dokku prints a message naming the directive and path, followed by the rendered config, and the deploy fails with `Custom nginx.conf.sigil failed validation`. The rules cover files and directories that the nginx master process opens when it loads the config:

- `include` may only include files from the nginx config directory (`/etc/nginx`, or `/usr/local/openresty/nginx/conf` when OpenResty is in use) and the app's `nginx.conf.d` directory (`/home/dokku/<app>/nginx.conf.d`), after following symlinks. The files must be readable by the `dokku` user, and their contents are checked with the same rules. Relative paths are resolved from the nginx config directory, and patterns with wildcards are allowed.
- Files loaded when the config is loaded, such as those used by `ssl_certificate`, `ssl_certificate_key`, `ssl_dhparam`, `ssl_trusted_certificate`, `ssl_client_certificate`, `ssl_crl`, `ssl_password_file`, `ssl_stapling_file`, `ssl_session_ticket_key`, their `proxy_`, `grpc_` and `uwsgi_` variants, `js_import`, `js_path`, `js_include`, `xslt_stylesheet`, `geoip_country`, `geoip_city`, `geoip_org` and `geoip2`, must be readable by the `dokku` user. Values that contain variables or start with `data:` are not checked, and `engine:` keys are not allowed.
- `access_log` and `error_log` may write to the nginx log directory (`/var/log/nginx`, or `/var/log/openresty`), or to `off`, `stderr`, `syslog:`, `memory:`, `/dev/null`, `/dev/stdout` and `/dev/stderr`. Variables in a log path follow the same rules as request paths below.
- `proxy_cache_path`, `fastcgi_cache_path`, `uwsgi_cache_path`, `scgi_cache_path`, `client_body_temp_path`, `proxy_temp_path`, `fastcgi_temp_path`, `uwsgi_temp_path` and `scgi_temp_path` must point to a directory inside `/var/cache/nginx` or `/var/lib/nginx` (and `/var/cache/openresty` or `/var/lib/openresty` when OpenResty is in use).
- `load_module`, `ssl_engine`, the `perl` directives and the `init_by_lua` directives are not allowed.

The rules also cover paths and handlers that nginx worker processes use while serving requests:

- `root`, `alias`, `proxy_store`, `fastcgi_store`, `uwsgi_store` and `scgi_store` may only use the shared error page directory (`/var/lib/dokku/data/nginx-vhosts/dokku-errors`), the app's nginx data directory (`/var/lib/dokku/data/nginx-vhosts/app-<app>`) and the host directories of the app's own [storage mounts](/docs/advanced-usage/persistent-storage.md), after following symlinks. Relative paths are not allowed.
- Those paths, `rewrite` replacements, and `try_files`, `index`, `error_page`, `add_before_body`, `add_after_body`, `auth_request` and `mirror` targets may not use variables or regex captures unless the `allow-variable-paths` property is `true`. See [Allowing variable paths](/docs/networking/proxies/nginx.md#allowing-variable-paths). Log paths may use the variables below without it.
- When variables are allowed, they may only be `$host`, `$uri`, `$document_uri` and the regex captures `$1` to `$9`, since nginx does not remove `..` from other variables or from a rewritten uri. Those paths and targets may not have a `.` or `..` segment, also when written as `%2e`, and also once their variables are removed or replaced by a `/`, so `/..$uri` is refused. Only the part before a `?` counts as the path, so `/..?` is refused too. This also refuses captures joined by a dot, such as `$1.$2`; capture the dot inside one group instead, such as `([a-z0-9_-]+\.[a-z]+)`. `rewrite` and `error_page` targets that redirect to an `http://`, `https://` or `$scheme://` url are not checked.
- A capture such as `$1` may only be used when every `location`, `if`, `rewrite` and `server_name` regex, every `map` regex and every other regex written with `~`, such as in `proxy_redirect`, `proxy_cookie_path` or `valid_referers`, in the config that sets that group captures text that can contain no `/` and is never only `.` or `..`, for example `([a-z0-9_-]+)` or `([a-z0-9_-]+\.png)`, since nginx sets captures from whichever regex matched last. Groups such as `(.*)` or `([^/]+)` are refused, as are `$0` and groups that hold an anchor or a word boundary. Every capture is refused when a regex in the config has a named group, uses syntax Go's regexp package cannot read, such as lookarounds or backreferences, or uses syntax PCRE reads differently, such as a backslash before a digit or a brace that is not a `{n}`, `{n,}` or `{n,m}` quantifier. Captures are also refused when an `if` condition matches a regex, with `~` or `!~`, against any variable other than `$host`, `$uri` and `$document_uri`.
- An `alias` in a prefix `location` must end in a `/` exactly when the location prefix does, also when its variables are empty, and an `alias` without a trailing `/` must be inside one of the directories above, since nginx replaces the prefix with the alias.
- Any other argument that starts with `/`, such as a `return` target or a `proxy_redirect` replacement, may not have a `.` or `..` segment before its `?`, also when written as `%2e`.
- `server_name` may not contain a `/`, since nginx uses the server name as `$host` for requests without a `Host` header.
- Directives that run Lua or njs code in worker processes, such as `content_by_lua_block`, `access_by_lua_file` and `js_content`, are not allowed unless the `allow-scripting` property is `true`. See [Allowing scripting](/docs/networking/proxies/nginx.md#allowing-scripting).
- `proxy_pass`, `fastcgi_pass`, `uwsgi_pass`, `scgi_pass`, `grpc_pass`, `memcached_pass` and `server` entries in `upstream` blocks may not use a `unix:` socket. Addresses on the host's loopback interface are still allowed, so a template can reach services that listen on `127.0.0.1`.

`auth_basic_user_file` is not checked. The default template and templates supplied by a plugin through the [`nginx-app-template-source`](/docs/development/plugin-triggers.md#nginx-app-template-source) trigger are not checked. A config that was built before these checks existed is checked the next time it is built, for example during a deploy or a `dokku proxy:build-config` run.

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

The new variables (`DOKKU_APP_<PROC>_LISTENER_HOST` + `NGINX_DNS_RESOLVER` + `NGINX_DNS_RESOLVER_TIMEOUT` + `NGINX_DNS_ZONE`) describe a single hostname per process type of the form `<app>.<proctype>.<network>.<dns-zone>` (for example, `myapp.web.bridge.docker`), where `<network>` is the app's computed `initial-network` or `bridge` when it is unset. An app whose `initial-network` is `host` gets `127.0.0.1`. The hostname is served by [coredns-docker](https://github.com/dokku/coredns-docker) (>= `0.9.0`), which watches Docker events and collapses every running instance of the process type onto one multi-A record set. Combined with an nginx `resolver` directive and a variable-based `proxy_pass`, the upstream re-resolves at request time honoring DNS TTL - which gives runtime IP refresh on container restarts and DNS round-robin across scaled instances.

The bundled template emits this snippet:

```nginx
{{ if $.NGINX_DNS_RESOLVER }}
resolver {{ $.NGINX_DNS_RESOLVER }} valid=10s ipv6=off;
resolver_timeout {{ $.NGINX_DNS_RESOLVER_TIMEOUT }};
proxy_pass http://{{ $.DOKKU_APP_WEB_LISTENER_HOST }}:{{ $upstream_port }}$request_uri;
{{ else }}
proxy_pass http://{{ $.APP }}-{{ $upstream_port }};
{{ end }}
```

The `$request_uri` variable makes nginx build the upstream url, and resolve its host, at request time, while the host itself stays literal. App templates may not put a variable in the host part of a `proxy_pass` or `grpc_pass` target, such as the `set $dokku_upstream "..."; proxy_pass http://$dokku_upstream;` form earlier releases shipped, since nginx accepts a unix socket there. `$request_uri` always starts with `/`, so it passes the original request uri and cannot change the host or port before it.

`NGINX_DNS_RESOLVER` is empty by default, `NGINX_DNS_RESOLVER_TIMEOUT` defaults to `5s`, and `NGINX_DNS_ZONE` defaults to `docker`; all three are configurable via `dokku nginx:set --global dns-resolver ...`, `dokku nginx:set --global dns-resolver-timeout ...`, and `dokku nginx:set --global dns-zone ...`. The bundled template only renders the resolver branch when `NGINX_DNS_RESOLVER` is set, for example to `127.0.0.1:1053`. Unsetting `dns-resolver` switches the bundled template back to the IP-based upstream. The short default `dns-resolver-timeout` keeps clients from waiting on nginx's built-in 30s timeout when coredns-docker is unreachable; nginx returns 502 after the configured interval instead.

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
