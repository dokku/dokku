# Backup and Recovery

> The backup plugin was deprecated in 0.4.x, below are backup recommendations for 0.5.x and later.

The best plan for disaster recovery is to always keep multiple (remote) copies of your local repo, static assets and periodic database dumps. Backups should be regularly tested for data integrity and completeness.

## Centralized export and import

> [!IMPORTANT]
> The `backup:export` and `backup:import` commands were introduced in 0.39.0.

Dokku can export an app (and/or service, and/or the global configuration) into a single `tar.gz` archive and restore it again, either on the same host or a fresh one. Each plugin serializes its own slice of state, so the archive captures config, [env groups](/docs/configuration/environment-variable-groups.md), app and global domains, ports, docker-options, process scale, the git repository, and any other plugin's data.

```shell
# export everything (all apps, all services, global config) to /tmp
dokku backup:export

# export a single app
dokku backup:export --app node-js-app

# export specific services (datastore plugins must implement the service-list trigger)
dokku backup:export --service postgres:mydb --service redis:cache

# write the archive somewhere else and include persistent storage volume data
# a --backup-dir other than /tmp can only be used by root on the Dokku server
sudo dokku backup:export --app node-js-app --backup-dir /mnt/backups --include-storage
```

The `--app` flag must be given after the command name. `dokku --app node-js-app backup:export` is refused. A `--service` value without a type, or without a name after the colon, is refused as well. Use `--service postgres` to select every service of a type.

The full path to the created archive is the only thing written to `stdout`; all progress and warnings are written to `stderr`, so the path can be captured directly:

```shell
BACKUP_FILE="$(dokku backup:export --app node-js-app)"
```

To restore, pass the archive to `backup:import` as `root` on the Dokku server:

```shell
# restore everything in the archive
sudo dokku backup:import /tmp/dokku-backup-full-20260618T120000Z.tar.gz

# restore only a single app or service from the archive
sudo dokku backup:import --app node-js-app "$BACKUP_FILE"
sudo dokku backup:import --service postgres:mydb "$BACKUP_FILE"
```

Importing is destructive. Before restoring, the import lists every existing app and service the backup would overwrite, along with the global configuration, and asks you to confirm by typing a name: the app or service when it is the only thing being overwritten, otherwise the backup archive's file name. A mismatch aborts the import before anything is restored. When the import is not run from an interactive terminal it aborts instead, and asks you to re-run with `--force`. Pass `--force` to skip the confirmation:

```shell
sudo dokku backup:import --force "$BACKUP_FILE"
```

A backup records the third-party plugins that were installed (by name and git remote). By default the import only lists the ones that are not installed, before asking for confirmation. A service whose datastore plugin is not installed cannot be restored, and is reported as an error at the end of the import. Pass `--install-plugins` to install them from their recorded remotes before any other restore step, so that datastore and other plugins exist before their state is restored:

```shell
sudo dokku backup:import --install-plugins "$BACKUP_FILE"
```

The import lists each plugin it is about to install, with its remote and its branch or commit, and asks for confirmation. With `--force` the plugins are listed and installed without asking. Plugins are installed even when `--app` or `--service` limits the restore. Only plugins with a git remote can be installed, from a branch or a full commit hash, as a backup records them. A plugin is only enabled once exactly that commit or branch is checked out, and one that cannot be installed is removed and reported while the others are still installed. A plugin that is already installed is never changed, and the import warns when its remote or committish differs from the one in the backup.

Plugins are installed as the `dokku` user, so `install` triggers that need `root` fail and the import reports an error. Install such plugins with [`plugin:install`](/docs/advanced-usage/plugin-management.md#installing-a-plugin) before running the import instead.

### Notes and caveats

- **Secrets are stored unencrypted.** The archive contains environment variables, TLS material, and secrets held in plugin settings (such as log sinks and proxy credentials) in plaintext. Store and transfer it securely.
- **Trusted archives only.** An archive restores global settings, SSH keys, storage entries and docker options, and can name plugins to install. Only import archives from a source you trust with `root` access to the server.
- **Unsupported names.** Apps whose name `apps:create` does not allow, such as older names with an underscore, are skipped and reported as an error. An existing app with that name is left unchanged.
- **Disk space.** Export buffers the archive to the `--backup-dir` (default `/tmp`); import extracts the whole archive before restoring. Ensure roughly twice the archive size is free. A `--backup-dir` other than `/tmp` can only be used by `root` on the Dokku server.
- **Persistent storage data** is only included when `--include-storage` is passed, and only for dokku-managed storage directories. Mount declarations are always captured.
- **Datastore services** managed by the core [datastore plugin](/docs/advanced-usage/datastore-management.md) are discovered and backed up automatically. Services from a third-party datastore plugin are discovered for a full export only when that plugin implements the `service-list` trigger, and are backed up only when it implements the `backup-service-export` and `backup-service-import` triggers; otherwise pass `--service TYPE:NAME` explicitly.
- **Registry credentials** from `registry:login` are not backed up. Log in again on the restored host.
- **Kubernetes node sysctls** set with `scheduler-k3s` are restored as settings but not re-applied to the cluster.
- **Kubernetes cluster settings.** `scheduler-k3s` chart enable and override settings, node profiles and upgrade settings are restored as settings, and take effect on the next `scheduler-k3s:initialize`, `scheduler-k3s:ensure-charts` or `scheduler-k3s:cluster:add`. An optional chart such as longhorn that is installed without an explicit `scheduler-k3s:charts:enable` is exported as enabled. The `ingress-class` of a server with a cluster is always exported, even when it relies on the default. When a backup with `scheduler-k3s` settings has no `ingress-class`, such as one made by a Dokku version that defaulted to `nginx`, `nginx` is restored, unless the server already has an `ingress-class` or a cluster. State held in the cluster itself (upgrade jobs, node and hostPath pins, installed chart versions and pending chart upgrade hooks) is not backed up.
- **Image deploy build directories.** The contents of an app's `/var/lib/dokku/data/git/APP/build-dir` directory, used as a `--build-dir` build context for image deploys, are not backed up. The directory is recreated empty when the app is restored. Global `git` properties, such as `build-dir-allowed-paths`, are backed up.
- **Access control.** `backup:import` can only be run by `root` on the Dokku server, as an archive restores global settings, storage entries with host paths and docker options. Users running commands over ssh, including the default `dokku` user, are not `root`. Callers can only export and import apps and services they have access to via the [user-auth](/docs/development/plugin-triggers.md#user-auth) plugin trigger.
- **Generated config** (nginx vhost files, proxy config) and **log history** are not backed up; they are regenerated when the app is redeployed.
- **Portability.** The declarative `config/*.yml` slices are [docket](https://github.com/dokku/docket) (>= 0.6.0) recipes; a backup also contains aggregate `tasks.yml` recipes that `docket apply` can consume for out-of-band restores.
- **Restore order.** With `--install-plugins`, an import installs recorded plugins first. It then restores global state, then services, then each app. Each app is created, has its config restored (`backup-app-import`, then `post-backup-app-import` for config that depends on another plugin's restored config such as `domains`), and is finally redeployed. Because the redeploy is last, all config is restored before the app is built. A `pre-backup-app-deploy` hook fires right before that redeploy (only when the app is redeployed) for pre-deploy preparation such as refreshing a restored TLS certificate; work that needs the already-running app acts during the normal deploy. See the [import-ordering note in the plugin triggers docs](/docs/development/plugin-triggers.md#backup-pre-and-post-hooks).

## TLDR

> [!WARNING]
> This method has many caveats. Please read this entire document before assuming these backups work as expected, and test your backups on a regular basis.

### Creating a backup

To create a backup, run the following command at a time when not executing any Dokku commands or app deployments:

```shell
export BACKUP_TIME=$(date +%Y-%m-%d-%H-%M)
sudo mkdir -p /var/lib/dokku/services
sudo chown dokku:dokku /var/lib/dokku/services
mkdir -p /tmp/dokku-backups/
sudo tar -czvf "/tmp/dokku-backups/${BACKUP_TIME}.tar.gz" /home/dokku /var/lib/dokku/config /var/lib/dokku/data /var/lib/dokku/services /var/lib/dokku/plugins
```

This will create a point-in-time backup of your entire Dokku installation in the `/tmp/dokku-backups` directory. This backup may be moved offsite to another location via rsync, sftp, or some other protocol.

It is recommended that backups are regularly cleaned from the originating server and tested as necessary.

### Restoring a backup

To extract the backup onto another server, copy the backup to the server and extract it using the following command.

```shell
sudo tar -xzvf path/to/dokku/backup.tar.gz -C /
```

At this point, all datastores should be individually started and checked for data integrity. Once this is complete, individual apps can be rebuilt. Please consult the [process management documentation](/docs/processes/process-management.md#rebuilding-apps) for more information on how to rebuild apps.

## Caveats

### App config

Application config is largely held in a small number of places:

- `/var/lib/dokku/config`: Properties set and managed by plugins
- `/var/lib/dokku/data`: Files generated or extracted by various plugins
- `/home/dokku`: Certain parts of Dokku core store data in this location

Compressing these directories when no Dokku commands are running is enough to ensure a complete backup of the system.

### Code Repositories

Because Dokku is git based, rebuilding a deployed app is as easy as pushing from git. You can push to a new server by updating the `dokku` remote in you local app's repo.

```shell
git remote rm dokku
git remote add dokku dokku@[dokku.me:dokku.me]
git push dokku [master]
```

### Docker Networks

Docker networks generated by Dokku should be recreated. Running `dokku network:report` will output all networks in use by various apps, which can then be used to recreate them via `dokku network:create $NETWORK`.

Networks created by tools other than Dokku may be created as they initially were.

### Docker Image and Tar-based Apps

These apps may fail to rebuild via the normal `ps:rebuild` method. Redeploy these apps by running the original commands used to deploy them

### Datastores

> Please note that point-in-time backups of the `/var/lib/dokku/services` directory may contain partially written data due to how various datastores work. Consult the official datastore documentation for the best documentation surrounding proper backup and restore procedures.

Some plugins, like the official [dokku-postgres](https://github.com/dokku/dokku-postgres) plugin, have built-in commands that allow non-volatile data be exported and imported.

For [dokku-postgres](https://github.com/dokku/dokku-postgres), use:

```shell
dokku postgres:export [db_name] > [db_name].dump
dokku postgres:import [db_name] < [db_name].dump
```

Additionally, data for official datastores is located in the `/var/lib/dokku/services` directory. If the directory is restored and the plugin is available, a `dokku $SERVICE:start` may be enough to restart the service with the underlying data, so long as the datastore version does not change and the underlying data is not corrupt. If this is the case, it may be necessary to re-import all the data onto a fresh version of the datastore service.

### Plugins

The plugin directory is contained at the `/var/lib/dokku/plugins` directory. Core plugins will automatically be included in new installs, but custom plugins may not. The aforementioned `tar` creation command will back all plugins up, and the `tar` extract command will restore the plugins.

Note that restoring a plugin will not trigger any `install` or `dependencies` triggers. You will need to run these manually. See the [plugin management documentation](/docs/advanced-usage/plugin-management.md#installing-a-plugin) for more information on how to trigger these two hooks.

### Volumes and Static Assets

Dokku doesn't enforce a [300mb](https://devcenter.heroku.com/articles/slug-compiler#slug-size) limit on apps, but it's best practice to keep binary assets outside of git. Since containers are considered volatile in Dokku, external stores like s3 or storage mounts should be used for non-volatile items like user uploads. The Dokku storage core plugin can be used to mount local directories / volumes inside the docker container.

System administrators are highly encouraged to store persistent data in app-specific subdirectories of the path `/var/lib/dokku/data/storage`. This will help ensure restores of the aforementioned primary Dokku directories will restore service to all apps.

See the [persistent storage documentation](/docs/advanced-usage/persistent-storage.md) for more information on how to attach persistent storage to your app.

### Restoring on a machine with a different CPU Architecture

When restoring a backup on a machine that has a different CPU architecture, you will need to clear out the `~/.basher`  as it's not portable across different CPU architectures. Do so with the following command immediately after restoring your dokku configs:

```shell
rm -rf /home/dokku/.basher
```

## Recovering app code

In case of an emergency when your git repo and backups are completely lost, you can recover the last pushed copy from your remote Dokku server (assuming you still have the ssh key).

```shell
mkdir [app-name] ; cd !$
git init && git remote add dokku dokku@[dokku.me:app-name]
git pull dokku/master && git checkout dokku/master
```
