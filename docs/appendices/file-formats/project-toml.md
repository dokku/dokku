# project.toml

The project descriptor file allows app developers to provide configuration for apps deployed to Dokku via the `pack` builder. Please refer to the [project.toml documentation](https://buildpacks.io/docs/reference/config/project-descriptor/) for more information.

## Buildpack locations

Before `pack build` runs, Dokku checks the buildpacks listed in the `io.buildpacks.group`, `io.buildpacks.pre.group` and `io.buildpacks.post.group` lists, and in the `build.buildpacks`, `build.pre.group` and `build.post.group` lists of schema version `0.1`. A buildpack `uri`, or an `id` given without a `uri`, may be a buildpack name, an image (`docker://...`), the `http` or `https` url of an archive, or a relative path within the app source. Absolute paths, paths that resolve outside of the app source, `file://` urls and urls with any other scheme are refused, and the build fails with an error that names the entry. Paths may not contain a `%` character, and a `project.toml` or `package.toml` file with two keys in one table that differ only in letter case is refused, except inside free-form `metadata` tables (`[metadata]` or `[_.metadata]`), whose keys pack does not read.

When a buildpack has a `package.toml` file in the app source, at `<buildpack>/package.toml`, the `uri` of each of its `dependencies` is checked the same way, relative to the directory given by its `buildpack.uri`. This also applies to buildpacks specified with `BUILDPACK_URL`, the `.buildpacks` file and the `pack` options added with `docker-options:add`.

A buildpack outside of the app source can still be used by moving it into the app, or by adding it as `root` on the Dokku server with `dokku docker-options:add <app> build --buildpack <path>`.
