# Cloud Native Buildpacks

> [!IMPORTANT]
> New as of 0.22.0

```
builder-pack:report [<app>] [<flag>]   # Displays a builder-pack report for one or more apps
builder-pack:set <app> <key> (<value>) # Set or clear a builder-pack property for an app
```

```
buildpacks:set-property [--global|<app>] <key> <value>  # Set or clear a buildpacks property for an app
```

Cloud Native Buildpacks are an evolution over the Buildpacks technology provided by the Herokuish builder. See the [herokuish buildpacks documentation](/docs/deployment/builders/herokuish-buildpacks.md) for more information on how to clear buildpack build cache for an application.

> [!NOTE]
> This functionality uses the `pack` cli from the [Cloud Native Buildpacks](https://buildpacks.io) project to build apps.

## Usage

### Requirements

The `pack` cli tool is not included by default with Dokku or as a dependency. It must also be installed as shown on [this page](https://buildpacks.io/docs/tools/pack/).

Builds will proceed with the `pack` cli for the app from then on.

### Caveats

While pack is well-supported in Dokku, there are a number of caveats. Please note that not all issues are listed below.

- The default process type is `web`.
- Build cache is stored in Docker volumes instead of on disk. As such, `repo:purge-cache` currently has no effect.
    - The build cache may be cleared for a single rebuild via `ps:rebuild --no-cache`. See the [rebuilding without the build cache](/docs/processes/process-management.md#rebuilding-without-the-build-cache) documentation for more information.
- `pack` is not currently included with Dokku, nor is it added as a package dependency.
    - A future version will include it as a package dependency.

### Detection

This builder will be auto-detected if a `project.toml` file exists in the root of the app repository.  This file is consumed by `pack-cli` and used to describe how the app is built.

The builder can also be specified via the `builder:set` command:

```shell
dokku builder:set node-js-app selected pack
```

> Dokku will only select the `dockerfile` builder if both the `herokuish` and `pack` builders are not detected and a Dockerfile exists. See the [dockerfile builder documentation](/docs/deployment/builders/dockerfiles.md) for more information on how that builder functions.

### Build-time configuration variables

All environment variables set by the `config` plugin are automatically passed to `pack` as build-time environment variables.

For users that require further customization in the `build` phase, you may use build arguments via the [docker-options plugin](/docs/advanced-usage/docker-options.md). For example, an extra environment variable may be provided in the form of `--env KEY=VALUE`:

```shell
dokku docker-options:add node-js-app build '--env NODE_ENV=production'
```

Variables set by the `config` plugin take precedence over an `--env` value for the same key. Values may be given as `--option value` or `--option=value`, flags must be given without a value, and any other option is ignored. The `--env-file`, `--lifecycle-image`, `--trust-builder`, `--trust-extra-buildpacks` and `--userns-host` options, `--volume` bind mounts, `--cache` values with `format=bind` or a named volume, `--network host` or `container:<name>`, and `--buildpack`, `--pre-buildpack`, `--post-buildpack` and `--extension` values that refer to a path outside of the app source can only be added by `root` on the Dokku server. See [Options that require root](/docs/advanced-usage/docker-options.md#options-that-require-root).

### Specifying buildpacks

By default, the builder image decides which buildpacks are used. To use specific buildpacks, select the `pack` builder, as an app with specified buildpacks is otherwise detected as a herokuish app, and then add the buildpacks with the [`buildpacks` plugin](/docs/deployment/builders/buildpack-management.md):

```shell
dokku builder:set node-js-app selected pack
dokku buildpacks:add node-js-app heroku/nodejs
dokku buildpacks:add node-js-app heroku/procfile
```

Buildpacks can also be specified in the [`app.json`](/docs/appendices/file-formats/app-json.md#buildpacks) or [`.buildpacks`](/docs/appendices/file-formats/buildpacks-file.md) files, or with the `BUILDPACK_URL` environment variable. `BUILDPACK_URL` holds a single buildpack and is used over the other sources.

The specified buildpacks replace the list of buildpacks in `project.toml` and the order defined by the builder. An app that relies on its `Procfile` must therefore also list `heroku/procfile`.

Buildpacks listed in `project.toml`, and the dependencies in a buildpack's `package.toml` file, must be names, images, `http` or `https` urls, or paths within the app source. See [Buildpack locations](/docs/appendices/file-formats/project-toml.md#buildpack-locations).

A buildpack can be specified as follows:

- `heroku/nodejs` or `heroku/nodejs@1.2.3`: a buildpack of the builder or of the buildpack registry.
- `urn:cnb:builder:heroku/nodejs` or `urn:cnb:registry:heroku/nodejs`: a buildpack of only the builder or only the buildpack registry.
- `docker://example/buildpack:1`: an image that contains a buildpack.
- `https://example.com/buildpack.tgz`: the url of a tar or gzipped tar archive. A comma in a url must be written as `%2C`, and any character outside of printable ASCII must be percent-encoded as well.
- `from=builder`: the buildpacks of the builder.

Except for `http` and `https` urls and `from=builder`, a buildpack may only contain letters, numbers, and the characters `.`, `_`, `-`, `:`, `@`, `+` and `/`, and may not have an empty path segment or one that starts with a `.`.

Git repositories cannot be used, as `pack` does not clone them, and neither can paths in the app's source. The build fails when a buildpack is specified in one of these forms, or when a plain name such as `heroku/nodejs` is also a path in the app's source. In the latter case, use the `urn:cnb:builder:`, `urn:cnb:registry:` or `docker://` form instead. The error names `BUILDPACK_URL` or the line of the `.buildpacks` file, which Dokku writes from the buildpacks of the `buildpacks` plugin or `app.json` when those are used.

Buildpacks added as git urls, including names added before 0.39.0, must be replaced with names:

```shell
dokku buildpacks:set --replace node-js-app heroku/nodejs heroku/procfile
```

### Changing the `project.toml` location

The `project.toml` is expected to be found in a specific directory, depending on the deploy approach:

- The `WORKDIR` of the Docker image for deploys resulting from `git:from-image` and `git:load-image` commands.
- The root of the source code tree for all other deploys (git push, `git:from-archive`, `git:sync`).

Sometimes it may be desirable to set a different path for a given app, e.g. when deploying from a monorepo. This can be done via the `projecttoml-path` property:

```shell
dokku builder-pack:set node-js-app projecttoml-path .dokku/project.toml
```

The value is the path to the desired file *relative* to the base search directory, and will never be treated as absolute paths in any context. Absolute values and values that point outside of the repository are rejected. If that file does not exist within the repository, Dokku will continue the build process as if the repository has no `project.toml`.

The default value may be set by passing an empty value for the option:

```shell
dokku builder-pack:set node-js-app projecttoml-path
```

The `projecttoml-path` property can also be set globally. The global default is `project.toml`, and the global value is used when no app-specific value is set.

```shell
dokku builder-pack:set --global projecttoml-path project2.toml
```

The default value may be set by passing an empty value for the option.

```shell
dokku builder-pack:set --global projecttoml-path
```

### Displaying builder-pack reports for an app

> [!IMPORTANT]
> New as of 0.25.0

You can get a report about the app's storage status using the `builder-pack:report` command:

```shell
dokku builder-pack:report
```

```
=====> node-js-app builder-pack information
       Builder pack computed projecttoml path: project2.toml
       Builder pack global projecttoml path:
       Builder pack projecttoml path:          project2.toml
       Builder pack computed stack:            heroku/builder:24
       Builder pack global stack:
       Builder pack stack:
=====> python-sample builder-pack information
       Builder pack computed projecttoml path: project.toml
       Builder pack global projecttoml path:
       Builder pack projecttoml path:
       Builder pack computed stack:            heroku/builder:24
       Builder pack global stack:
       Builder pack stack:
=====> ruby-sample builder-pack information
       Builder pack computed projecttoml path: project.toml
       Builder pack global projecttoml path:
       Builder pack projecttoml path:
       Builder pack computed stack:            heroku/builder:24
       Builder pack global stack:
       Builder pack stack:
```

The `projecttoml-path` and `global-projecttoml-path` keys hold the raw per-app and global value respectively, and are empty when nothing has been set. The `computed-projecttoml-path` key holds the effective value used at build time, falling back to the global value (where one has been set) and then to the built-in default of `project.toml`.

You can run the command for a specific app also.

```shell
dokku builder-pack:report node-js-app
```

```
=====> node-js-app builder-pack information
       Builder pack computed projecttoml path: project2.toml
       Builder pack global projecttoml path:
       Builder pack projecttoml path:          project2.toml
```

You can pass flags which will output only the value of the specific information you want. For example:

```shell
dokku builder-pack:report node-js-app --builder-pack-projecttoml-path
```

```
project2.toml
```

### Customizing the Buildpack stack builder

> [!IMPORTANT]
> New as of 0.23.0. The `stack` property moved from the `buildpacks` plugin to the `builder-pack` plugin in 0.39.0.

The default stack builder in use by CNB buildpacks in Dokku is based on `heroku/builder:24`. Users may desire to switch the stack builder to a custom version, either to update the operating system or to customize packages included with the stack builder. This can be performed via the `builder-pack:set` command.

```shell
dokku builder-pack:set node-js-app stack paketobuildpacks/build:base-cnb
```

The specified stack builder can also be unset by omitting the name of the stack builder when calling `builder-pack:set`.

```shell
dokku builder-pack:set node-js-app stack
```

A change in the stack builder value flags the next build to run with `--clear-cache` so a stale pack cache is not reused.

Finally, stack builders can be set or unset globally as a fallback. This will take precedence over a globally set `DOKKU_CNB_BUILDER` environment variable (`heroku/builder:24` by default).

```shell
# set globally
dokku builder-pack:set --global stack paketobuildpacks/build:base-cnb

# unset globally
dokku builder-pack:set --global stack
```

> [!WARNING]
> The `buildpacks:set-property stack` command is deprecated. It still works but emits a deprecation warning and forwards the value to `builder-pack` (when the value is a CNB builder) or `builder-herokuish` (when the value references a herokuish image).

### Specifying commands via Procfile

See the [Procfile documentation](/docs/processes/process-management.md#procfile) for more information on how to specify different processes for your app.

## Properties

### Settable properties

| Property | Scope | Default | Report flags | Description |
|---|---|---|---|---|
| `projecttoml-path` | app + global | `project.toml` | `--builder-pack-projecttoml-path`, `--builder-pack-global-projecttoml-path`, `--builder-pack-computed-projecttoml-path` | Path within the app to the CNB `project.toml` manifest, relative to the build root |
| `stack` | app + global | `heroku/builder:24` | `--builder-pack-stack`, `--builder-pack-global-stack`, `--builder-pack-computed-stack` | CNB builder image used to build the app (e.g. `paketobuildpacks/build:base-cnb`) |

### Internal properties

The following properties are recorded internally by the builder-pack plugin and are not exposed via `builder-pack:report`:

| Property | Scope | Description | Source |
|---|---|---|---|
| `clear-cache` | per-app | Transient flag set when the pack `stack` changes. The next `pack build` runs with `--clear-cache` and then the flag is deleted, ensuring a stack change does not reuse a stale pack cache | `plugins/builder-pack/subcommands/set` sets it on stack change; `plugins/builder-pack/builder-build` consumes and deletes it |
