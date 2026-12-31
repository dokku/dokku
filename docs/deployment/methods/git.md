# Git Deployment

> [!IMPORTANT]
> Subcommands new as of 0.12.0

```
git:allow-host <host>                             # Adds a host to known_hosts
git:auth <host> [<username> <password>]           # Configures netrc authentication for a given git server
git:auth-status <host> [<username> <password>]    # Reports whether the netrc entry matches the requested state
git:from-archive [--archive-type ARCHIVE_TYPE] <app> <archive-url> [<git-username> <git-email>] # Updates an app's git repository with a given archive file
git:from-image [--build-dir DIRECTORY] [--force] <app> <docker-image> [<git-username> <git-email>] # Updates an app's git repository with a given docker image
git:generate-deploy-key                           # Generates a deploy ssh key
git:load-image [--build-dir DIRECTORY] <app> <docker-image> [<git-username> <git-email>] # Updates an app's git repository with a docker image loaded from stdin
git:sync [--build|--build-if-changes] [--skip-deploy-branch] <app> <repository> [<git-ref>] # Clone or fetch an app from remote git repo
git:initialize <app>                              # Initialize a git repository for an app
git:public-key                                    # Outputs the dokku public deploy key
git:report [<app>] [<flag>|--format json]         # Displays a git report for one or more apps
git:set <app> <key> (<value>)                     # Set or clear a git property for an app
git:status <app>                                  # Show the working tree status for an app
```

The `--archive-type` and `--build-dir` flags can be given as `--flag value` or `--flag=value`. The `git:from-archive`, `git:from-image`, `git:load-image` and `git:sync` commands refuse unknown flags and flags without a value.

Git-based deployment has been the traditional method of deploying applications in Dokku. As of v0.12.0, Dokku introduces a few ways to customize the experience of deploying via `git push`. A Git-based deployment currently supports building applications via:

- [Cloud Native Buildpacks](/docs/deployment/builders/cloud-native-buildpacks.md)
- [Herokuish Buildpack](/docs/deployment/builders/herokuish-buildpacks.md)
- [Dockerfiles](/docs/deployment/builders/dockerfiles.md)

## Usage

> [!WARNING]
> Pushing from a shallow clone is not currently supported and may have undefined behavior. Please unshallow your local repository before pushing to a Dokku app to avoid potential errors in the deployment process.

### Initializing an application

When an application is created via `git push`, Dokku will create the proper `pre-receive` hook in order to execute the build pipeline. In certain cases - such as when fronting deploys with the [`git-http-backend`](https://git-scm.com/docs/git-http-backend) - this may not be correctly created. As an alternative, the `git:initialize` command can be used to trigger this creation:

```shell
# on the Dokku host

# overrides any existing pre-receive hook
dokku git:initialize node-js-app
```

In order for the above command to succeed, the application _must_ already exist.

> [!WARNING]
> If the `pre-receive` hook was customized in any way, this will overwrite that hook with the current defaults for Dokku.

### Changing the deploy branch

By default, Dokku will deploy code pushed to the `master` branch. In order to quickly deploy a different local branch, the following Git command can be used:

```shell
# on the local machine

# where `SOME_BRANCH_NAME` is the name of the branch
git push dokku SOME_BRANCH_NAME:master
```

In `0.12.0`, the correct way to change the deploy branch is to use the `git:set` Dokku command.

```shell
# on the Dokku host

# override for all applications
dokku git:set --global deploy-branch SOME_BRANCH_NAME

# override for a specific app
# where `SOME_BRANCH_NAME` is the name of the branch
dokku git:set node-js-app deploy-branch SOME_BRANCH_NAME
```

The `deploy-branch` value must be a valid git branch name, as checked by `git check-ref-format`, and may not start with a hyphen. `git:set` refuses any other value. If an app or the global setting already holds an invalid value, pushes, `git:sync`, `ps:rebuild` and other builds from the app's repository fail until the value is changed or cleared with `git:set`.

As of 0.22.1, Dokku will also respect the first pushed branch as the primary branch, and automatically set the `deploy-branch` value at that time.

Pushing multiple branches can also be supported by creating a [receive-branch](/docs/development/plugin-triggers.md#receive-branch) plugin trigger in a custom plugin.

### Configuring the `GIT_REV` environment variable

> [!IMPORTANT]
> New as of 0.12.0

Application deployments will include a special `GIT_REV` environment variable containing the current deployment sha being deployed. For rebuilds, this SHA will remain the same.

To configure the name of the `GIT_REV` environment variable, run the `git:set` command as follows:

```shell
# on the Dokku host

# override for a specific app
dokku git:set node-js-app rev-env-var DOKKU_GIT_REV
```

This behavior can be disabled entirely on a per-app basis by setting the `rev-env-var` value to an empty string:

```shell
# on the Dokku host

# override for a specific app
dokku git:set node-js-app rev-env-var ""
```

### Keeping the `.git` directory

By default, Dokku will remove the contents of the `.git` before triggering a build for a given app. This is generally a safe default as shipping the entire source code history of your app in the deployed image artifact is unnecessary as it increases bloat and potentially can leak information if there are any security issues with your app code.

To enable the `.git` directory, run the `git:set` command as follows:

```shell
# on the Dokku host

# keep the .git directory during builds
dokku git:set node-js-app keep-git-dir true
```

The default behavior is to delete this directory and it's contents. To revert to the default behavior, the `keep-git-dir` value can be set to either an empty string or `false`.

```shell
# on the Dokku host

# delete the .git directory during builds (default)
dokku git:set node-js-app keep-git-dir false

# delete the .git directory during builds (default)
dokku git:set node-js-app keep-git-dir ""
```

Please keep in mind that setting `keep-git-dir` to `true` may result in unstaged changes shown within the built container due to the build process generating application changes within the built app directory.

When `keep-git-dir` is `true`, the build directory is extracted from a `git archive` of the pushed revision with the same entry validation used for [archive deploys](/docs/deployment/methods/archive.md), except that the `archive-max-files` and `archive-max-size` limits do not apply. Revisions that contain entries beneath a symlink, or a symlink that shares its name with another entry, are rejected.

### Verifying pushed objects

By default, Dokku sets `transfer.fsckObjects` on each app repository, so git checks every object received by `git push`, fetched by `git:sync`, or cloned by `git:sync` for a new app, and rejects malformed objects such as trees with duplicate entries. The setting is written to the app repository right before each transfer, and can be changed per app or globally with the `fsck-objects` property.

```shell
# on the Dokku host

# skip object verification for an app
dokku git:set node-js-app fsck-objects false

# skip object verification for all apps
dokku git:set --global fsck-objects false

# revert to the default (verify objects)
dokku git:set node-js-app fsck-objects ""
```

Older repositories sometimes contain objects with problems that git otherwise tolerates, such as zero-padded file modes. Rather than disabling verification entirely, a single check can be ignored for an app by setting `receive.fsck.<msg-id>` (for pushes) or `fetch.fsck.<msg-id>` (for `git:sync`) in the app repository's git config.

```shell
# on the Dokku host
sudo -u dokku git config --file /home/dokku/node-js-app/config receive.fsck.zeroPaddedFilemode ignore
```

### Using symlinks

Git submodules are fetched during the build, and must use a remote url. Builds fail for submodules whose url is a path on the Dokku server or a `file://` url.

Symlinks committed to a repository or any of its submodules must point to a path within the repository. Deploys of a repository with any other symlink are rejected, including rebuilds of an existing app. If the app requires a symlink to a path that only exists within the container, create the symlink while building the image instead.

### Initializing an app repository from a remote repository

> [!IMPORTANT]
> New as of 0.23.0

A Dokku app repository can be initialized or updated from a remote git repository via the `git:sync` command. This command will either clone or fetch updates from a remote repository and has undefined behavior if the history cannot be fast-fowarded to the referenced repository reference. Any remote repository that can be cloned by the `dokku` user can be specified. Repositories on the Dokku server itself, given as a path or a `file://` url, can only be synced by `root` on the server.

> The application must exist before the repository can be initialized

```shell
dokku git:sync node-js-app https://github.com/heroku/node-js-getting-started.git
```

The `git:sync` command optionally takes an optional third parameter containing a git reference, which may be a branch, tag, or specific commit.

```shell
# specify a branch
dokku git:sync node-js-app https://github.com/heroku/node-js-getting-started.git main

# specify a tag
dokku git:sync node-js-app https://github.com/heroku/node-js-getting-started.git 1

# specify a commit
dokku git:sync node-js-app https://github.com/heroku/node-js-getting-started.git 97e6c72491c7531507bfc5413903e0e00e31e1b0
```

The remote repository and the git reference cannot start with a `-`.

By default, this command does not trigger an application build. To do so during a `git:sync`, specify the `--build` flag.

```shell
dokku git:sync --build node-js-app https://github.com/heroku/node-js-getting-started.git
```

When running `git:sync` without a reference, it may be useful to only build when there are changes. To do so, specify the `--build-if-changes` flag.

```shell
dokku git:sync --build-if-changes node-js-app https://github.com/heroku/node-js-getting-started.git
```

By default, when running `git:sync` with a git branch reference, Dokku will automatically set the `deploy-branch` property to the specified branch. To skip setting the deploy branch, specify the `--skip-deploy-branch` flag.

```shell
dokku git:sync --skip-deploy-branch node-js-app https://github.com/heroku/node-js-getting-started.git main
```

The `git:sync` command holds the app's deploy lock while fetching, and will fail if a deploy is already in progress or the app has been locked via `apps:lock`. When the fetched code changes the repository or a build is triggered, the `source-image` property set by [image deploys](/docs/deployment/methods/image.md) is cleared. As the synced code is kept even when a build fails, the property is not restored on build failure.

### Initializing from private repositories

> [!IMPORTANT]
> New as of 0.24.0

Initializing from a private repository requires one of the following:

- A Public SSH Key (`id_rsa.pub` file) configured on the remote server, with the associated private key (`id_rsa`) in the Dokku server's `/home/dokku/.ssh/` directory.
- A configured [`.netrc`](https://www.gnu.org/software/inetutils/manual/html_node/The-_002enetrc-file.html) entry.

Dokku provides the `git:auth` command which can be used to configure a `netrc` entry for the remote server. This command can be used to add or remove configuration for any remote server.

```shell
# add credentials for github.com
dokku git:auth github.com username personal-access-token

# remove credentials for github.com
dokku git:auth github.com
```

For syncing to a private repository stored on a remote Git product such as GitHub or GitLab, Dokku's recommendation is to use a personal access token on a bot user where possible. Please see your service's documentation for information regarding the recommended best practices.

The password for `git:auth` may also be provided over `STDIN` to avoid placing it on the command line:

```shell
# pipe the password into git:auth
echo "personal-access-token" | dokku git:auth github.com username
```

#### Checking the configured auth state

> [!IMPORTANT]
> New as of 0.38.0

The `git:auth-status` command reports whether the configured `netrc` entry matches a desired state without exposing the underlying file. This allows external tooling such as configuration management systems to perform idempotent updates without reading `$DOKKU_ROOT/.netrc` directly.

```shell
# check whether github.com is configured with the expected credentials
dokku git:auth-status github.com username personal-access-token

# check whether no credentials are configured for github.com
dokku git:auth-status github.com
```

The result is reported via the exit code:

| Exit code | Description |
| --------- | ----------- |
| `0` | The configured `netrc` entry matches the requested state. |
| `1` | There is no `netrc` entry for the specified host. |
| `2` | There is a `netrc` entry for the specified host, but it does not match the requested state. |
| `3` | The command was called with invalid arguments and the state could not be checked. |

The distinction between `1` and `2` allows a caller to tell a host that needs a `netrc` entry created apart from a host whose existing credentials would be replaced, without issuing a second call.

When called without a username, the requested state is that no `netrc` entry exists for the host. An existing entry is therefore reported as `2`, and `1` is never returned.

As with `git:auth`, the password may be provided via `STDIN`:

```shell
echo "personal-access-token" | dokku git:auth-status github.com username
```

### Allowing remote repository hosts

By default, the Dokku host may not have access to a server containing the remote repository. This can be initialized via the `git:allow-host` command.

```shell
dokku git:allow-host github.com
```

Note that this command is currently not idempotent and may add duplicate entries to the `~dokku/.ssh/known_hosts` file.

### Creating a cloning ssh key pair

> [!IMPORTANT]
> New as of 0.33.0

While most repositories can be authenticated to via the `git:auth` command, some users may prefer to use an ssh key. This can be generated via the `git:generate-deploy-key` command, which generates a passwordless ed25519 key-pair.

```shell
dokku git:generate-deploy-key
```

```
Generating public/private ed25519 key pair.
Your identification has been saved in /home/dokku/.ssh/id_ed25519
Your public key has been saved in /home/dokku/.ssh/id_ed25519.pub
The key fingerprint is:
SHA256:PvlvVfbpYvkmA87rTfLUq07e3GarRN1BcLqDSjod+p8 dokku@ubuntu
The key's randomart image is:
+--[ED25519 256]--+
|             ..o |
|              +  |
|             . . |
|            . o =|
|        So . + ++|
|       .=.o.. +..|
|       ++oo..*o. |
|        oo o%*oo=|
|         .+E=BOOo|
+----[SHA256]-----+
```

### Verifying the cloning public key

In order to clone a remote repository, the remote server should have the Dokku host's public key configured. This plugin does not currently create this key, but if can be shown via the `git:public-key` command.

```shell
dokku git:public-key
```

If there is no key, an error message is shown that displays the command that can be run on the Dokku server to generate a new public/private ssh key pair.

### Displaying git reports for an app

You can get a report about the app's git configuration using the `git:report` command:

```shell
dokku git:report
```

```
=====> node-js-app git information
       Git computed archive max files: 10000
       Git computed archive max size:  1073741824
       Git computed deploy branch:    master
       Git computed fsck objects:     true
       Git computed keep git dir:     false
       Git deploy branch:
       Git fsck objects:
       Git global archive max files:
       Git global archive max size:
       Git global deploy branch:
       Git global fsck objects:
       Git global keep git dir:
       Git keep git dir:
       Git rev env var:               GIT_REV
       Git sha:                       a1b2c3d
       Git source image:
       Git last updated at:           1700000000
```

The bare per-app keys (`deploy-branch`, `fsck-objects`, `keep-git-dir`) and the `global-<prop>` keys hold the raw per-app or global value respectively, and are empty when nothing has been set. The `computed-<prop>` keys hold the effective value used at deploy time, falling back to the global value (where one has been set) and then to the built-in default.

You can run the command for a specific app also.

```shell
dokku git:report node-js-app
```

You can pass flags which will output only the value of the specific information you want. For example:

```shell
dokku git:report node-js-app --git-deploy-branch
```

The `git:report` command also takes a `--format` flag, with the valid options including `stdout` (default) and `json`. The `json` output format can be used for automation purposes:

```shell
dokku git:report node-js-app --format json
```

The `--format` flag cannot be combined with an info flag.

## Properties

### Settable properties

| Property | Scope | Default | Report flags | Description |
| --- | --- | --- | --- | --- |
| `archive-max-files` | app + global | none | `--git-global-archive-max-files`, `--git-computed-archive-max-files` | Maximum number of files allowed in an uploaded archive deploy, as a whole number; does not apply to the `keep-git-dir` build directory |
| `archive-max-size` | app + global | none | `--git-global-archive-max-size`, `--git-computed-archive-max-size` | Maximum total size of an uploaded archive deploy, as a whole number of bytes; does not apply to the `keep-git-dir` build directory |
| `build-dir-allowed-paths` | global | none | `--git-global-build-dir-allowed-paths` | Comma-separated absolute paths that `git:from-image` and `git:load-image` accept as a `--build-dir`, in addition to each app's own build directory |
| `deploy-branch` | app + global | `master` | `--git-deploy-branch`, `--git-global-deploy-branch`, `--git-computed-deploy-branch` | Branch name pushed by the git remote that triggers a deploy; must be a valid git branch name that does not start with a hyphen |
| `fsck-objects` | app + global | `true` | `--git-fsck-objects`, `--git-global-fsck-objects`, `--git-computed-fsck-objects` | When `true`, sets `transfer.fsckObjects` on the app repository so malformed objects are rejected on push, `git:sync` and clone |
| `keep-git-dir` | app + global | `false` | `--git-keep-git-dir`, `--git-global-keep-git-dir`, `--git-computed-keep-git-dir` | When `true`, retains the `.git` directory inside the build context |
| `rev-env-var` | app + global | `GIT_REV` | `--git-rev-env-var` | Environment variable name receiving the deployed commit SHA; empty disables injection |

### Read-only flags

The following flags surface in `git:report` but are not managed by `git:set` - they are derived from repository state:

| Flag | Description |
| --- | --- |
| `--git-sha` | HEAD commit SHA of the app's git repo |
| `--git-last-updated-at` | UNIX timestamp of the last write to the deploy branch ref |
| `--git-source-image` | Docker image the app was last deployed from via `git:from-image` or `git:load-image` |
