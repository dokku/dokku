# Log Management

```
logs <app> [-h|--help] [-t|--tail] [-n|--num num] [-q|--quiet] [-p|--ps process]  # Display recent log output
logs:failed --all|<app>                                                    # Shows the last failed deploy logs
logs:report [<app>] [<flag>]                                               # Displays a logs report for one or more apps
logs:set [--global|<app>] <key> <value>                                    # Set or clear a logs property for an app
logs:vector-logs [--num num] [--tail]                                      # Display vector log output
logs:vector-start                                                          # Start the vector logging container
logs:vector-stop                                                           # Stop the vector logging container
```

## Usage

### Application logs

You can easily get logs of an app using the `logs` command:

```shell
dokku logs node-js-app
```

Logs are pulled via integration with the scheduler for the specified application via "live tailing". As such, logs from previously running deployments are usually not available. Users that desire to see logs from previous deployments for debugging purposes should persist those logs to external services. Please see Dokku's [vector integration](/docs/deployment/logs.md#vector-logging-shipping) for more information on how to persist logs across deployments to ship logs to another service or a third-party platform.

#### Behavioral modifiers

Dokku also supports certain command-line arguments that augment the `log` command's behavior.

```
-n, --num NUM        # the number of lines to display
-p, --ps PS          # only display logs from the given process
-t, --tail           # continually stream logs
-q, --quiet          # display raw logs without colors, time and names
```

You can use these modifiers as follows:

```shell
dokku logs node-js-app -t -p web
```

The above command will show logs continually from the web process.

### Failed deploy logs

> [!WARNING]
> The default [docker-local scheduler](/docs/deployment/schedulers/docker-local.md) will "store" these until the next deploy or until the old containers are garbage collected - whichever runs first. If you require the logs beyond this point in time, please ship the logs to a centralized log server.

In some cases, it may be useful to retrieve the logs from a previously failed deploy.

You can retrieve these logs by using the `logs:failed` command.

```shell
dokku logs:failed node-js-app
```

You may also fetch all failed app logs by using the `--all` flag.

```shell
dokku logs:failed --all
```

### Docker Log Retention

Docker log retention can be specified via the `logs:set` command by specifying a value for `max-size`. Log retention is set via injected docker options for all applications, but is also available via the `logs-get-property` trigger for alternative schedulers.

```shell
dokku logs:set node-js-app max-size 20m
```

The default value may be set by passing an empty value for the option:

```shell
dokku logs:set node-js-app max-size
```

Valid values include any integer number followed by a unit of measure (`k`, `m`, or `g`) or the string `unlimited`. Setting to `unlimited` will result in Dokku omitting the log option.

The `max-size` value is only applied to containers that use the `local` or `json-file` log driver. The log driver is taken from a `--log-driver` [docker option](/docs/advanced-usage/docker-options.md) in the `deploy` phase, with an option scoped to the process type used over an app-wide one. If neither is set, the default log driver of the Docker daemon is used.

The `max-size` property can also be set globally. The global default is `10m`, and the global value is used when no app-specific value is set.

```shell
dokku logs:set --global max-size 20m
```

The default value may be set by passing an empty value for the option.

```shell
dokku logs:set --global max-size
```

### Vector Logging Shipping

> [!IMPORTANT]
> New as of 0.22.6

Vector is an open-source, lightweight and ultra-fast tool for building observability pipelines. Dokku integrates with it for shipping container logs for the `docker-local` scheduler. Users may configure log-shipping on a per-app or global basis, neither of which interfere with the `dokku logs` commands.

#### Starting the Vector container

> [!WARNING]
> While the default vector image may be updated over time, this will not impact running vector containers. Users are encouraged to view any Dokku and Vector changelogs to ensure their system will continue running as expected.

Vector may be started via the `logs:vector-start` command.

```shell
dokku logs:vector-start
```

This will start a new container named `vector` with Dokku's vector config mounted and ready for use. If a running container already exists, this command will do nothing. Additionally, if a container exists but is not running, this command will attempt to start the container.

While the default vector image is hardcoded, users may specify an alternative via the `--vector-image` flag:

```shell
dokku logs:vector-start --vector-image timberio/vector:latest-debian
```

The `vector` container will be started with the following volume mounts:

- `/var/lib/dokku/data/logs:/etc/vector`
- `/var/run/docker.sock:/var/run/docker.sock`
- `/var/log/dokku/apps:/var/log/dokku/apps`

The `/etc/vector` mount includes the `vector.json` configuration file, but also may be used to provide extra files to the vector container.

The final volume mount - `/var/log/dokku/apps` - may be used for users that wish to ship logs to a file on disk that may be later logrotated. This directory is owned by the `dokku` user and group, with permissions set to `0755`. At this time, log-rotation is not configured for this directory.

Operators using a `file` sink are encouraged to configure rotation themselves, as Dokku will not truncate these files. A minimal `/etc/logrotate.d/dokku-app-logs` might look like:

```
/var/log/dokku/apps/*/*.log {
  daily
  rotate 14
  compress
  missingok
  notifempty
  copytruncate
}
```

`copytruncate` is used because Vector holds the file open between writes.

#### Stopping the Vector container

Vector may be stopped via the `logs:vector-stop` command.

```shell
dokku logs:vector-stop
```

The `vector` container will be stopped and removed from the system. If the container is not running, this command will do nothing.

#### Checking Vector's Logs

It may be necessary to check the vector container's logs to ensure that vector is operating as expected. This can be performed with the `logs:vector-logs` command.

```shell
dokku logs:vector-logs
```

This command also supports the following modifiers:

```shell
--num NUM        # the number of lines to display
--tail           # continually stream logs
```

You can use these modifiers as follows:

```shell
dokku logs:vector-logs --tail --num 10
```

The above command will show logs continually from the vector container, with an initial history of 10 log lines

#### Changing the vector image

Dokku integrates with a Vector docker image version that is known to be compatible with the documentation. In some cases, it may be useful to specify an alternative image version. To do so, set the global `vector-image` property.

```shell
dokku logs:set --global vector-image timberio/vector:0.35.X-debian
```

Once set, the vector container will need to be stopped and then started. Note that specifying the `--vector-image` flag on the `logs:vector-start` will override the setting.

```shell
dokku logs:vector-stop
dokku logs:vector-start
```

Setting this to an empty string will reset the version to the version currently compatible with the Dokku installation.

```shell
dokku logs:set --global vector-image
```

#### Attaching Vector to additional Docker networks

By default, the Vector container runs with `network_mode: bridge` and can only reach app containers that are also on the default bridge network. Apps deployed onto a per-app network or a custom network - typically via `dokku network:set <app> initial-network <name>` - are not reachable from Vector over Docker's internal DNS, so sinks that need to talk to those apps directly (for example, an in-host log search service such as [Logpond](https://github.com/dokku/logpond)) would have to route traffic out through the external proxy.

The global `vector-networks` property accepts a comma-separated list of Docker networks for Vector to join.

```shell
dokku logs:set --global vector-networks dokku-logs
```

Multiple networks may be specified by separating them with a comma.

```shell
dokku logs:set --global vector-networks dokku-logs,observability
```

Setting this property **replaces** the default bridge attachment: the Vector container will be on the configured user-defined networks only, not the default Docker `bridge` network. Outbound traffic continues to work through the user-defined networks' NAT, so external sinks such as Datadog or hosted HTTP endpoints remain reachable.

Each network must already exist; setting a non-existent network or the reserved `bridge` value will fail. The list can be cleared by setting an empty value, which restores the default `network_mode: bridge` configuration.

```shell
dokku logs:set --global vector-networks
```

Network attachments are reconciled by `docker compose` on every `logs:vector-start`, so after changing the value the Vector container must be cycled.

```shell
dokku logs:vector-stop
dokku logs:vector-start
```

Once attached, an app on `dokku-logs` (for example via `dokku network:set node-js-app initial-network dokku-logs`) is reachable from Vector at `<app>.<process>:<port>` over the shared network without round-tripping through the external proxy.

#### Configuring a log sink

Vector uses the concept of log "sinks" to send logs to a given endpoint. Log sinks may be configured globally or on a per-app basis by specifying a `vector-sink` in DSN form with the `logs:set` command. Specifying a sink value will reload any running vector container.

```shell
# setting the sink value in quotes is encouraged to avoid
# issues with ampersand encoding in shell commands
dokku logs:set node-js-app vector-sink "console://?encoding[codec]=json"
```

A sink may be removed by setting an empty value, which will also reload the running vector container.

```shell
dokku logs:set node-js-app vector-sink
```

Only one sink may be specified on a per-app basis at a given time.

Log sinks can also be specified globally by specifying the `--global` flag to `logs:set` with no app name specified:

```shell
dokku logs:set --global vector-sink "console://?encoding[codec]=json"
```

As with app-specific sink settings, the global value may also be cleared by setting no value.

```shell
dokku logs:set --global vector-sink
```

The generated vector configuration is also rewritten whenever an app is renamed, cloned or destroyed. A renamed app keeps shipping to its sink under the new name, a cloned app gets a source of its own for the sink it inherited, and a destroyed app's source and sink are removed rather than left pointing at an endpoint that was decommissioned with the app. When an app is renamed, a `file` sink path in the old app's log directory is rewritten to the new app's directory. A clone keeps the original path, so its file sink is skipped with a warning until it is set again.

##### App sink values

A `vector-sink` or `vector-cron-sink` set for an app may only use the following options. Global values set with `--global` are not restricted.

- A `file` sink path must be within the app's own log directory, `/var/log/dokku/apps/APP/`, and be in clean form, with no `.` or `..` segments.
    - In a `vector-cron-sink` file path, the only template fields allowed are `dokku_app` and `dokku_cron_id`. A `vector-sink` file path may not use template fields. Templates in other options are unchanged.
    - `dokku_cron_id` may be empty, so a segment that would then render as empty, `.` or `..` is refused, such as `{{ dokku_cron_id }}.` or a bare `{{ dokku_cron_id }}`.
    - Every `%` must start a supported strftime specifier, such as `%Y`, `%m`, `%d`, `%F` or `%H`, or `%%` for a literal percent sign. The `-`, `_` and `0` pad flags are allowed only on numeric specifiers. `%#z` and the dot-prefixed fractional seconds forms `%.f`, `%.3f`, `%.6f` and `%.9f` are not allowed, while `%f`, `%3f`, `%6f` and `%9f` are.
- A `socket` or `statsd` sink must set `mode` to `tcp` or `udp`, and may not set `path`.
- No option may be a unix socket address, such as `unix:///path` or `redis+unix:///path`.
- A `postgres` endpoint must name a network host, and no `host=` query value may be a socket path. Its query must be well formed, with no `;` and no invalid escapes.
- `librdkafka_options` may not be set.
- Option names may not contain `$`.

When the vector configuration is written, a stored app value that these rules refuse is left out with a warning, as is a value in either scope that no longer parses. If only `vector-cron-sink` is left out, cron output goes to `vector-sink`. If only `vector-sink` is left out, the app's other output is no longer sent to its own sink, though a global `vector-sink`, if set, still receives it. The default `logs:report` output redacts sink values, so use `dokku logs:report APP --logs-vector-sink` and `--logs-vector-cron-sink` to see the stored values.

Some options are allowed for an app and still reach the vector container's filesystem or network:

- options that read a file, such as `tls.crt_file` and the other `tls.*_file` options, `credentials_path`, `auth.credentials_file`, `encoding.protobuf.desc_file`, a Pulsar `auth.oauth2.credentials_url` set to a `file://` URL, and the `sslrootcert`, `sslcert` and `sslkey` query parameters of a `postgres` endpoint;
- listening sinks such as `prometheus_exporter` and `websocket_server`, which bind ports on the vector container's network;
- an option Vector rejects, which stops the shared vector configuration from loading for every app.

If `vector-image` is set to a Vector release older than 0.57, `${VAR}` references in app sink values are interpolated again.

##### Log Sink DSN Format

The DSN form of a sink is as follows:

```
SINK_TYPE://?SINK_OPTIONS
```

Valid values for `SINK_TYPE` include all log vector log sinks, while `SINK_OPTIONS` is a query-string form for the sink's options. The following is a short description on how to set various values:

- `bool`: form: `key=bool`
- `string`: form: `key=string`
- `int`: form: `key=int`
- `[string]`: form: `key[]=string`
- `[int]`: form: `key[]=int`
- `table`: form: `option[key]=value`
- `[table]`: form: `option[N][key]=value`, where `N` is the element's index

Each key and value is url decoded once. Values are taken literally, except for these:

- A JSON number, `true`, `false` or `null` keeps its type.
- A value in double quotes with no `"` or `\` inside, such as `"5000"`, is a string. Use this for options that must be strings but look like numbers, such as `librdkafka_options` values, the influxdb `version`, or numeric header values and ids. Any other quoted value is taken literally, quotes included.
- An exact `{}` or `[]` is an empty table or array. It can't be combined with any other pair for the same key.

The `healthcheck` and `acknowledgements` options of a sink, and the `jetstream` option of the `nats` sink, are tables with an `enabled` key. Set them as `healthcheck[enabled]=false`, not `healthcheck=false`, which Vector `0.64` and later [reject](https://vector.dev/deprecations/#boolean-configuration-shorthand).

Any literal value can also be sent as a `base64enc:` value, described below, including one that is itself quoted or looks like a number. Leading and trailing whitespace is trimmed from the decoded value.

A literal `+` must be sent as `%2B`, since `+` decodes to a space. A literal `%` must be sent as `%25`, and a `#` as `%23`.

`option[N][key]=value` writes element `N` of an array of tables, for options such as a chained `buffer`. Indexes start at 0, have no gaps, go up to 1023, and can't be mixed with `[]`. `option[N]=value`, with nothing after the index, is a table key, so a table keyed by numbers can still be written, but a table of tables keyed by numbers, such as `tags[2024][x]=y`, can't.

Repeated keys, a key given as both a value and a table or array, malformed or too deep (over 32) brackets, and invalid array indexes are errors.

For some sinks - such as the `http` sink - it may be useful to use special characters such as `&`. These characters must be url escaped as per [RFC 3986](https://datatracker.ietf.org/doc/html/rfc3986.html).

```shell
# the following command will set the `http` sink with a uri config value
# for a uri config value: https://loggerservice.com:1234/?token=abc1234&type=vector
# the url quoted version: https%3A//loggerservice.com%3A1234/%3Ftoken%3Dabc1234%26type%3Dvector
dokku logs:set test vector-sink "http://?uri=https%3A//loggerservice.com%3A1234/%3Ftoken%3Dabc1234%26type%3Dvector"
```

For kubernetes, it may be necessary to use template syntax - `{{ .parent.child }}` - in the sink configuration. Naively using brackets will fail due to the Helm chart install process assuming that the template should be interpreted at Helm install time vs by Vector itself. To avoid this, use `base64enc:` values, which work at any depth. The following example shows how to use `{{ pod }}` as a value.

```shell
# encode the value with a Helm `print` statement wrapper
encoded="$(echo '{{ print "{{ pod }}" }}' | base64)"
# the value of encoded should be: e3sgcHJpbnQgInt7IHBvZCB9fSIgfX0K

# set the value 
dokku logs:set test vector-sink "http://?process=base64enc%3A${encoded}"
```

This will transform the value to it's encoded form when configuring Vector sinks for Kubernetes.

Please read the [sink documentation](https://vector.dev/docs/reference/configuration/sinks/) for your sink of choice to configure the sink as desired.

#### Configuring a cron task log sink

Scheduled cron tasks run in one-off containers that carry the app's usual labels, so their output is already collected by the `vector-sink` configured for the app or globally. To send that output somewhere separate, set a `vector-cron-sink`.

```shell
dokku logs:set node-js-app vector-cron-sink "console://?encoding[codec]=text"
```

As with `vector-sink`, the value may be cleared by setting an empty value, and may also be set globally:

```shell
dokku logs:set --global vector-cron-sink "console://?encoding[codec]=text"
```

Setting a cron sink **moves** cron task output rather than copying it. Vector routes each log line to exactly one of the two sinks:

| Configuration | Where cron output goes | Where all other output goes |
| --- | --- | --- |
| `vector-sink` only | `vector-sink` | `vector-sink` |
| `vector-cron-sink` only | `vector-cron-sink` | nowhere |
| both | `vector-cron-sink` | `vector-sink` |

If an app is already shipping to a metered service via `vector-sink`, adding a cron sink will stop cron output from arriving there.

Events on the cron branch have two extra fields added to them, so that they can be used in sink options that support templating:

- `dokku_app`: the name of the app the task belongs to
- `dokku_cron_id`: the cron task ID, as shown by `dokku cron:list`

> [!WARNING]
> Cron task containers are removed as soon as the task exits. Vector attaches to a container after it starts, so output from tasks that finish almost immediately - a bare `echo`, for instance - may be missed. Log shipping should not be relied on as the sole record that a task ran; use an external check for that.

##### Writing cron output to a file on disk

The `file` sink writes to a path within the vector container. The `/var/log/dokku/apps` directory is mounted into that container from the host at the same path, so it is the correct destination for output that should survive on the host. An app's file sink must write within that app's own directory, as described in [App sink values](#app-sink-values).

```shell
dokku logs:set node-js-app vector-cron-sink "file://?path=/var/log/dokku/apps/node-js-app/cron.log&encoding[codec]=text"
```

Because `path` supports templating, `dokku_cron_id` can be used to give each task its own file:

```shell
dokku logs:set node-js-app vector-cron-sink "file://?path=/var/log/dokku/apps/node-js-app/cron-{{ dokku_cron_id }}.log&encoding[codec]=text"
```

Quoting the value is required, both for the `&` separators and for the spaces inside the template.

> [!WARNING]
> Vector drops any event whose templated `path` references a field it cannot resolve. Only `dokku_app` and `dokku_cron_id` are guaranteed to exist on cron events, so an app's `vector-cron-sink` path may only use those two fields, and an app's `vector-sink` path may use none.

Vector creates missing parent directories, and buffers writes before flushing. Set `idle_timeout_secs` to shorten that delay for infrequent tasks:

```shell
dokku logs:set node-js-app vector-cron-sink "file://?path=/var/log/dokku/apps/node-js-app/cron.log&encoding[codec]=text&idle_timeout_secs=5"
```

##### Configuring the app label

Dokku labels every app container with `com.dokku.app-name`, and events shipped by vector carry that label as the field `label."com.dokku.app-name"`. Some sinks cannot use a field named that way - Loki label names, for instance, may only contain letters, digits and underscores - so the field can be renamed on the way to the sink via the `app-label-alias` logs property. Specifying a new alias will reload any running vector container.

```shell
dokku logs:set node-js-app app-label-alias "app_name"
```

Events for `node-js-app` then carry `label.app_name` and no longer carry `label."com.dokku.app-name"`.

An alias may be removed by setting an empty value, which will also reload the running vector container.

```shell
dokku logs:set node-js-app app-label-alias
```

Only one alias may be specified on a per-app basis at a given time. Valid values start with a letter or number and may otherwise contain letters, numbers, underscores, periods and hyphens.

App label aliases can also be specified globally by specifying the `--global` flag to `logs:set` with no app name specified:

```shell
dokku logs:set --global app-label-alias "app_name"
```

As with app-specific label alias settings, the global value may also be cleared by setting no value.

```shell
dokku logs:set --global app-label-alias
```

An app-specific value takes precedence over the global one, and is applied to that app's events whether they are shipped by the app's own `vector-sink` or by the global one.

The alias only changes the shipped event. Containers are always discovered by the `com.dokku.app-name` label, so changing this property never affects which logs are collected, and a change takes effect on the next vector reload without redeploying the app. Cron events are unaffected in another respect too: `dokku_app` is read from the container label before the rename, so it holds the app name regardless of the configured alias.

## Properties

### Settable properties

> [!NOTE]
> The `Report flags` column lists the CLI argument names accepted by `logs:report`. The JSON keys emitted by `logs:report --format json` are the same names with the leading `--logs-` stripped (e.g. `max-size`, `global-max-size`, `computed-max-size`). Legacy keys with the `logs-` prefix are also emitted during the 0.38.x deprecation window and will be removed in a future major release.

| Property | Scope | Default | Report flags | Description |
| --- | --- | --- | --- | --- |
| `app-label-alias` | app + global | `com.dokku.app-name` | `--logs-app-label-alias`, `--logs-global-app-label-alias`, `--logs-computed-app-label-alias` | Field name the app name is shipped under, renamed from `com.dokku.app-name` on the event |
| `max-size` | app + global | `10m` | `--logs-max-size`, `--logs-global-max-size`, `--logs-computed-max-size` | Maximum size of an individual log file before rotation |
| `vector-image` | global only | _parsed from `plugins/logs/Dockerfile`_ | `--logs-global-vector-image`, `--logs-computed-vector-image` | Docker image used to run the vector log-shipper container |
| `vector-networks` | global only | none | `--logs-global-vector-networks`, `--logs-computed-vector-networks` | Comma-separated list of docker networks the vector container is attached to |
| `vector-cron-sink` | app + global | none | `--logs-vector-cron-sink`, `--logs-global-vector-cron-sink`, `--logs-computed-vector-cron-sink` | DSN-style sink configuration for scheduled cron task output; when set, cron output is routed here instead of to `vector-sink` |
| `vector-sink` | app + global | none | `--logs-vector-sink`, `--logs-global-vector-sink`, `--logs-computed-vector-sink` | DSN-style sink configuration for vector (e.g. `console://` or `loki://...`) |
