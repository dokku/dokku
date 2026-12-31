# Scheduled Cron Tasks

> [!IMPORTANT]
> New as of 0.23.0

```
cron:list <app> [--format json|stdout]                      # List scheduled cron tasks for an app
cron:report [<app>] [<flag>]                                # Display report about an app
cron:resume <app> <cron_id>                                 # Resume a cron task
cron:run <app> <cron_id> [--detach] [--ttl-seconds SECONDS] # Run a cron task on the fly
cron:set [--global|<app>] <key> <value>                     # Set or clear a cron property for an app
cron:suspend <app> <cron_id>                                # Suspend a cron task
```

## Usage

### Dokku Managed Cron

Dokku automates scheduled `dokku run` commands via it's `app.json` cron integration.

#### Specifying commands

The `app.json` file for a given app can define a special `cron` key that contains a list of commands to run on given schedules. The following is a simple example `app.json` that effectively runs the command `dokku run $APP npm run send-email` once a day:

```json
{
  "cron": [
    {
      "command": "npm run send-email",
      "schedule": "@daily"
    }
  ]
}
```

A cron task takes the following properties:

- `command`: A command to be run within the built app image. Specified commands can also be `Procfile` entries.
- `maintenance`: A boolean value that decides whether the cron task is in maintenance and therefore executable or not.
- `schedule`: A [cron-compatible](https://en.wikipedia.org/wiki/Cron#Overview) scheduling definition upon which to run the command. Seconds are generally not supported. The schedule must fit on a single line.
- `concurrency_policy`: A string (default: `allow`), that controls whether the cron task can be run concurrently with another invocation of itself. Valid options are `allow` (allow concurrency), `forbid` (exit the new cron task if there is an existing one), `replace` (delete any existing cron task and start the new one).

Zero or more cron tasks can be specified per app. Cron tasks are validated after the build artifact is created but before the app is deployed, and the cron schedule is updated during the post-deploy phase.

Cron tasks can run for a maximum of 24 hours, after which they are reaped from the system. The `docker-local` scheduler reaps expired tasks via the `dokku ps:retire` pass that runs every 5 minutes, so a task may overrun its deadline by up to 5 minutes. The `k3s` scheduler enforces the deadline directly through the job's `activeDeadlineSeconds`.

See the [app.json location documentation](/docs/advanced-usage/deployment-tasks.md#changing-the-appjson-location) for more information on where to place your `app.json` file.

#### Task Environment

When running scheduled cron tasks, there are a few items to be aware of:

- Scheduled cron tasks are performed within the app environment available at runtime. If the app image does not exist, the command may fail to execute.
- Schedules are performed on the hosting server's timezone, which is typically UTC.
- At this time, only the `PATH`, `SHELL`, `USER`, and `NAME` environment variables are specified in the cron template.
    - `USER` and `NAME` are both set to `dokku`, the user that runs the crontab. Cron sets neither, and Dokku reads them as `SSH_USER` and `SSH_NAME`, so plugin triggers see a scheduled task as `SSH_USER=dokku` and `SSH_NAME=dokku`.
    - A `MAILTO` value can be set via the `cron:set` command.
    - A `MAILFROM` value can be set via the `cron:set` command.
    - Tasks injected by plugins via the [`cron-entries` trigger](/docs/development/plugin-triggers.md#cron-entries) may set a `MAILTO` value of their own, which is used for that task instead of the global value. `MAILTO` is reset after the task to the global value, or to the `dokku` user when no global value is set, so no other task is mailed to that address. The output of such a task is mailed to that address as well as appended to the task's log file. A value that does not follow the rules for the global `mailto` value is left out with a warning, and `dokku cron:list --global` shows which task it belongs to. The output of that task then only goes to its log file. When it has none, the output is mailed to the global value, or to the `dokku` user when no global value is set.
- Each scheduled task is executed within a one-off `run` container, and thus inherit any docker-options specified for `run` containers. Resources are never shared between scheduled tasks.
- Scheduled cron tasks are supported on a per-scheduler basis. Schedulers that use the host crontab - such as `docker-local` - have their `app.json` cron tasks written to the `dokku` user crontab, while schedulers that manage their own cron backend - such as `k3s` - schedule them natively.
- Tasks for _all_ apps managed by a host-crontab scheduler such as `docker-local` are written to a single crontab file owned by the `dokku` user. The `dokku` user's crontab should be considered reserved for this purpose.
- The `command` is tokenized and exec'd directly inside the container. Shell features such as `;`, `&&`, `|`, and `>` are _not_ interpreted. Commands that contain a bare shell operator are rejected when `app.json` is validated at deploy time, so a malformed cron command will fail the deploy rather than silently fail to run. If shell semantics are required, wrap the command explicitly, for example `"sh -c 'do-thing > /var/log/x.log'"`.
- Task output is written to the container's stdout and stderr, and can be persisted via Dokku's [vector integration](/docs/deployment/logs.md#configuring-a-cron-task-log-sink). See [persisting cron task output](#persisting-cron-task-output) below.
- A cron task cannot declare a log file path in `app.json`. The crontab written for the `dokku` user contains only `dokku cron:run <app> <cron_id>` lines, and no path from a deployed repository is ever interpolated into it.

#### Persisting cron task output

Without further configuration, a task's output is only delivered to the `MAILTO` address configured for cron. To retain it, configure a sink via Dokku's [vector integration](/docs/deployment/logs.md#vector-logging-shipping).

Any sink configured for the app already receives cron task output alongside the app's other logs:

```shell
dokku logs:set node-js-app vector-sink "console://?encoding[codec]=json"
```

To keep cron output separate, set a `vector-cron-sink` instead. Cron output is then routed there rather than to the app's sink:

```shell
dokku logs:set node-js-app vector-cron-sink "console://?encoding[codec]=text"
```

To write it to a file on the host, target the `/var/log/dokku/apps` directory, which is mounted into the vector container. The `dokku_cron_id` field is available for templating, so each task can be given its own file:

```shell
dokku logs:set node-js-app vector-cron-sink "file://?path=/var/log/dokku/apps/node-js-app/cron-{{ dokku_cron_id }}.log&encoding[codec]=text"
```

See [configuring a cron task log sink](/docs/deployment/logs.md#configuring-a-cron-task-log-sink) for the routing rules, the available fields, and the caveat around very short-lived tasks.

### Changing cron management settings

The `cron` plugin provides a number of settings that can be used to managed deployments on a per-app basis. The following table outlines ones not covered elsewhere:

| Name                  | Description                                                    | Level       | Global Default |
|-----------------------|----------------------------------------------------------------|-------------|----------------|
| `mailfrom`            | Sets the `MAILFROM` variable in a cron file for cron reporting | Global-only | empty string   |
| `maintenance`         | Whether to have cron running for the app or not.               | App and Global | `false`     |
| `mailto`              | Sets the `MAILTO` variable in a cron file for cron reporting   | Global-only | empty string   |

The `mailfrom` and `mailto` values must each be a single line of at most 900 characters that starts with a letter or digit and contains only letters, digits and the characters `@!:%-.,_+=/`, as cron does not use other values. The value may be quoted. The `mailto` value can be an email address, a local user, or a comma-separated list of either without spaces, and a value of `""` turns mail off. A stored value that is not valid is left out of the crontab with a warning, and cron uses its default for that variable until the value is changed.

All settings can be set via the `cron:set` command. Using `maintenance` as an example:

```shell
dokku cron:set node-js-app maintenance true
```

The default value may be set by passing an empty value for the option in question:

```shell
dokku cron:set node-js-app maintenance
```

If a property can be set globally - such as `mailto`, use the `--global` flag. If not set for an app, the global value will apply if it exists.

```shell
dokku cron:set --global maintenance true
```

The global default value may be set by passing an empty value for the option.

```shell
dokku cron:set --global maintenance
```

A change to the global `maintenance` value applies to every app at once. If the cron tasks of some apps can't be read or updated, or the update of an app takes longer than 2 minutes, the command names those apps and fails, with the setting saved. Run it again, or deploy those apps.

#### Listing Cron tasks

Cron tasks for an app can be listed via the `cron:list` command. This command takes an `app` argument.

```shell
dokku cron:list node-js-app
```

```
ID                                    Schedule   Command
cGhwPT09cGhwIHRlc3QucGhwPT09QGRhaWx5  @daily     node index.js
cGhwPT09dHJ1ZT09PSogKiAqICogKg==      * * * * *  true
```

The output can also be displayed in json format:

```shell
dokku cron:list node-js-app --format json
```

```
[{"id":"cGhwPT09cGhwIHRlc3QucGhwPT09QGRhaWx5","app":"node-js-app","command":"node index.js","schedule":"@daily"}]
```

To fetch global tasks, use the `--global` flag:

```shell
dokku cron:list --global
```

```
ID                            Schedule  Command
5cruaotm4yzzpnjlsdunblj8qyjp  @daily    /bin/true
```

#### Suspending and resuming a specific cron task

Cron tasks can be suspended to temporarily prevent them from running, and later resumed to re-enable them. This is useful for maintenance or debugging purposes.

To suspend a specific cron task, use the `cron:suspend` command with the app name and cron ID:

```shell
dokku cron:suspend node-js-app cGhwPT09cGhwIHRlc3QucGhwPT09QGRhaWx5
```

A suspended task will not execute according to its schedule. You can verify a task is suspended by checking the `Maintenance` column in the `cron:list` output, which will show `true (task)` for suspended tasks.

To resume a suspended cron task, use the `cron:resume` command:

```shell
dokku cron:resume node-js-app cGhwPT09cGhwIHRlc3QucGhwPT09QGRhaWx5
```

Once resumed, the task will execute according to its schedule again. The cron ID can be retrieved from the `cron:list` output.

The tasks of a stopped app on the `k3s` scheduler stay suspended until the app is started with `ps:start`. Until then, `cron:resume` only saves the setting and shows a warning. An app that is stopped with `ps:stop` during a deploy is stopped again when the deploy ends.

The `cron:resume` command also clears the suspension of a task that was removed from `app.json`. The `cron:report` command shows the IDs of all suspended tasks.

#### Settings for cron tasks

Scheduled cron tasks on the `k3s` scheduler use resource limits, reservations, annotations and labels from three places. The most specific value of each setting wins:

1. The settings of the whole app, which are set without `--process-type`.
2. The settings of the process type `cron`, which apply to every cron task of the app.
3. The settings of a single task, which are set with its cron ID as the process type.

```shell
dokku resource:limit --memory 200 node-js-app
dokku resource:limit --memory 300 --process-type cron node-js-app
dokku resource:limit --memory 400 --process-type 5fie4j8nqejlgrwuldlylg0642xx67brzc50b8mss9letexuz6wibwqh node-js-app
```

The cron ID can be retrieved from the `cron:list` output. Limits and reservations can only be set for a task that is in the deployed `app.json`, so deploy the app before setting them. The settings apply from the next deploy or restart on.

Settings of a single task belong to its exact command and schedule, so the task gets a new cron ID and loses its own settings when either changes. Use the process type `cron` for settings that should be kept.

#### Executing a cron task on the fly

Cron tasks can be invoked via the `cron:run` command. This command takes an `app` argument and a `cron id` (retrievable from `cron:list` output).

```shell
dokku cron:run node-js-app cGhwPT09cGhwIHRlc3QucGhwPT09QGRhaWx5
```

By default, the task is run in an attached container - as supported by the scheduler. To run in a background detached container, specify the `--detach` flag:

```shell
dokku cron:run node-js-app cGhwPT09cGhwIHRlc3QucGhwPT09QGRhaWx5 --detach
```

An on-the-fly invocation runs for a maximum of 24 hours (86400 seconds), the same deadline scheduled invocations receive. A different deadline can be requested with the `--ttl-seconds` argument:

```shell
dokku cron:run node-js-app cGhwPT09cGhwIHRlc3QucGhwPT09QGRhaWx5 --detach --ttl-seconds 600
```

The value applies only to that invocation - tasks started by the schedule keep the 24 hour default.

All one-off cron executions have their containers terminated after invocation.

#### Displaying reports

You can get a report about the cron configuration for apps using the `cron:report` command:

```shell
dokku cron:report
```

```
=====> node-js-app cron information
       Cron task count:               2
=====> python-sample cron information
       Cron task count:               0
=====> ruby-sample cron information
       Cron task count:               10
```

You can run the command for a specific app also.

```shell
dokku cron:report node-js-app
```

```
=====> node-js-app cron information
       Cron task count:               2
```

You can pass flags which will output only the value of the specific information you want. For example:

```shell
dokku cron:report node-js-app --cron-task-count
```

### Self Managed Cron

> [!WARNING]
> Self-managed cron tasks should be considered advanced usage. While the instructions are available, users are highly encouraged to use the built-in scheduled cron task support unless absolutely necessary.

Some installations may require more fine-grained control over cron usage. The following are advanced instructions for configuring cron.

#### Using `run` for cron tasks

You can always use a one-off container to run an app task:

```shell
dokku run node-js-app some-command
```

For tasks that should not be interrupted, run is the _preferred_ method of handling cron tasks, as the container will continue running even during a deploy or scaling event. The trade-off is that there will be an increase in memory usage if there are multiple concurrent tasks running.

#### Using `enter` for cron tasks

Your Procfile can have the following entry:

```Procfile
cron: sleep infinity
```

With the `cron` process scaled to `1`:

```shell
dokku ps:scale node-js-app cron=1
```

You can now run all your commands in that container:

```shell
dokku enter node-js-app cron some-command
```

Note that you can also run multiple commands at the same time to reduce memory usage, though that may result in polluting the container environment.

For tasks that will properly resume, you _should_ use the above method, as running tasks will be interrupted during deploys and scaling events, and subsequent commands will always run with the latest container. Note that if you scale the cron container down, this may interrupt proper running of the task.

#### General cron recommendations

Regularly scheduled tasks can be a bit of a pain with Dokku. The following are general recommendations to follow to help ensure successful task runs.

- Use the `dokku` user in your cron task.
    - If you do not, the `dokku` binary will attempt to execute with `sudo`, and your cron run with fail with `sudo: no tty present and no askpass program specified`.
- Add a `MAILTO` environment variable to ship cron emails to yourself.
- Add a `PATH` environment variable or specify the full path to binaries on the host.
- Add a `SHELL` environment variable to specify Bash when running commands.
- Keep your cron tasks in time-sorted order.
- Keep your server time in UTC so you don't need to translate daylight savings time when reading the cronfile.
- Run tasks at the lowest traffic times if possible.
- Use cron to _trigger_ jobs, not run them. Use a real queuing system such as rabbitmq to actually process jobs.
- Try to keep tasks quiet so that mails only send on errors.
- Do not silence standard error or standard out. If you silence the former, you will miss failures. Silencing the latter means you should actually make app changes to handle log levels.
- Use a service such as [Dead Man's Snitch](https://deadmanssnitch.com) to verify that cron tasks completed successfully.
- Add lots of comments to your cronfile, including what a task is doing, so that you don't spend time deciphering the file later.
- Place your cronfiles in a pattern such as `/etc/cron.d/APP`.
- Do not use non-ASCII characters in your cronfile names. cron is finicky.
- Remember to have trailing newlines in your cronfile! cron is finicky.

The following is a sample cronfile that you can use for your apps:

```cron
# server cron jobs
MAILTO="mail@dokku.me"
PATH=/usr/local/bin:/usr/bin:/bin
SHELL=/bin/bash

# m   h   dom mon dow   username command
# *   *   *   *   *     dokku    command to be executed
# -   -   -   -   -
# |   |   |   |   |
# |   |   |   |   +----- day of week (0 - 6) (Sunday=0)
# |   |   |   +------- month (1 - 12)
# |   |   +--------- day of month (1 - 31)
# |   +----------- hour (0 - 23)
# +----------- min (0 - 59)

### HIGH TRAFFIC TIME IS B/W 00:00 - 04:00 AND 14:00 - 23:59
### RUN YOUR TASKS FROM 04:00 - 14:00
### KEEP SORTED IN TIME ORDER

### PLACE ALL CRON TASKS BELOW

# removes unresponsive users from the subscriber list to decrease bounce rates
0 0 * * * dokku dokku run node-js-app some-command

# sends out our email alerts to users
0 1 * * * dokku dokku ps:scale node-js-app cron=1 && dokku enter node-js-app cron some-other-command && dokku ps:scale node-js-app cron=0

### PLACE ALL CRON TASKS ABOVE, DO NOT REMOVE THE WHITESPACE AFTER THIS LINE

```

## Properties

### Settable properties

> [!NOTE]
> The `Report flags` column lists the CLI argument names accepted by `cron:report`. The JSON keys emitted by `cron:report --format json` are the same names with the leading `--cron-` stripped (e.g. `global-mailto`, `computed-mailto`, `maintenance`). Legacy keys with the `cron-` prefix (e.g. `cron-global-mailto`) are also emitted during the 0.38.x deprecation window and will be removed in a future major release.

| Property | Scope | Default | Report flags | Description |
| --- | --- | --- | --- | --- |
| `mailfrom` | global only | none | `--cron-global-mailfrom`, `--cron-computed-mailfrom` | `From:` address used in cron failure emails |
| `mailto` | global only | none | `--cron-global-mailto`, `--cron-computed-mailto` | Recipient address for cron failure emails; empty disables email |
| `maintenance` | app + global | `false` | `--cron-maintenance`, `--cron-global-maintenance`, `--cron-computed-maintenance` | When `true`, suspends all cron tasks for the app (or globally) |
| `maintenance.<cron-id>` | app only | `false` | `--cron-maintenance-<cron-id>` (dynamic per task) | Suspends an individual cron task by its computed ID (one row per task); written by `cron:suspend`/`cron:resume` |
