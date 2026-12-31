# Entering containers

> [!IMPORTANT]
> New as of 0.4.0

```
enter <app>  [<container-type> || --container-id <container-id>]  # Connect to a specific app container
```

## Usage

The `enter` command can be used to enter a running container. The following variations of the command exist:

```shell
# enter the first container
dokku enter node-js-app

# enter the web process
dokku enter node-js-app web

# enter the first web process
dokku enter node-js-app web.1

# enter a process for an app by container ID
dokku enter node-js-app --container-id ID
```

On the `docker-local` scheduler, the start of a container ID is enough if only one container of the app matches it. The `k3s` scheduler requires the full name of a pod instead. An ID that matches no container or several containers of the app results in an error.

The `container-type` argument can be one either:

- If your app has a `Procfile`, the name of a process type in your `Procfile`.
- If your app has no `Procfile`, the word `web`.

If the specified process type is scaled up to more than one container, then the first container will be automatically selected. this can be overridden by specifying an integer index denoting the desired container, where the first container's index is `1`.

Additionally, the `enter` command can be executed with no `<container-type>`. If only a single `<container-type>` is defined in the app's Procfile, executing `enter` will drop the terminal into the only running container. On the `k3s` scheduler, the first pod of the app's processes is entered instead, even if there are several process types. Pods of cron tasks and `dokku run` are left out, and can be entered with `--container-id`.

By default, `dokku enter` will run a `/bin/bash`, but can also be used to run custom commands:

```shell
# just echo hi
dokku enter node-js-app web echo hi

# run a long-running command, as one might for a cron task
dokku enter node-js-app web python script/background-worker.py

# run a command in a specific container
dokku enter node-js-app --container-id ID -- echo hi

# run a command without specifying a process type
dokku enter node-js-app -- echo hi
```

Without `--container-id`, the first argument after the app is the process type unless it is `--`. After `--container-id ID`, all arguments belong to the command, and the `--` can be left out.

The arguments of a custom command are passed on unchanged, including flags such as `--app` and `--quiet`.
