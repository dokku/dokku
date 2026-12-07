# Docker Image Deployment

## Initializing an app repository from a docker image

> [!IMPORTANT]
> New as of 0.24.0

A Dokku app repository can be initialized or updated from a Docker image via the `git:from-image` command. This command will either initialize the app repository or update it to include the specified Docker image via a `FROM` stanza. This is an excellent way of tracking changes when deploying only a given docker image, especially if deploying an image from a remote CI/CD pipeline.

```shell
dokku git:from-image node-js-app my-registry/node-js-getting-started:latest
```

In the above example, Dokku will build the app as if the repository contained _only_ a `Dockerfile` with the following content:

```Dockerfile
FROM my-registry/node-js-getting-started:latest
```

If the specified image already exists on the Dokku host, it will not be pulled again. To force a pull even when the image exists locally, use the `--force` flag:

```shell
dokku git:from-image --force node-js-app my-registry/node-js-getting-started:latest
```

This is useful when the remote image has been updated but the tag remains the same.

An image whose repository is used by another app on the Dokku host - such as `dokku/other-app`, or the `image-repo` another app pushes to via the [registry plugin](/docs/advanced-usage/registry-management.md) - cannot be specified for `git:from-image`. To deploy an image built for one app in another app, push it to a registry under a repository of its own and deploy it from there.

Triggering a build with the same arguments multiple times will result in Dokku exiting `0` early as there will be no changes detected. If the image tag is reused but the underlying image is different, it is recommended to use the image digest instead of the tag. This can be retrieved via the following command:

```shell
# for images pushed to a remote registry
docker inspect --format='{{index .RepoDigests 0}}' $IMAGE_NAME

# for images built locally and not pushed to a registry
# use when the previous command output is empty
docker images --no-trunc --quiet $IMAGE_NAME
```

The resulting `git:from-image` call would then be:

```shell
# where the image sha is: sha256:9d187c3025d03c033dcc71e3a284fee53be88cc4c0356a19242758bc80cab673
dokku git:from-image node-js-app my-registry/node-js-getting-started@sha256:9d187c3025d03c033dcc71e3a284fee53be88cc4c0356a19242758bc80cab673
```

The `git:from-image` command can optionally take a git `user.name` and `user.email` argument (in that order) to customize the author. If the arguments are left empty, they will fallback to `Dokku` and `automated@dokku.sh`, respectively.

```shell
dokku git:from-image node-js-app my-registry/node-js-getting-started:latest "Camila" "camila@example.com"
```

If the image is a private image that requires a docker login to access, the `registry:login` command should be used to log into the registry. See the [registry documentation](/docs/advanced-usage/registry-management.md#logging-into-a-registry) for more details on this process.

Finally, certain images may require a custom build context in order for `ONBUILD ADD` and `ONBUILD COPY` statements to succeed. A custom build context can be specified via the `--build-dir` flag. All files in the specified `build-dir` will be copied into the repository for use within the `docker build` process. The build context _must_ be specified on each deploy, and is not otherwise persisted between builds. Any `.git` directories or files in the build directory, including those in nested directories, are not copied into the repository. See [specifying a build directory](#specifying-a-build-directory) for the directories that may be used.

```shell
dokku git:from-image --build-dir /var/lib/dokku/data/git/node-js-app/build-dir node-js-app my-registry/node-js-getting-started:latest "Camila" "camila@example.com"
```

See the [dockerfile documentation](/docs/deployment/builders/dockerfiles.md) to learn about the different ways to configure Dockerfile-based deploys.

The image used for a `git:from-image` or `git:load-image` deploy is stored in the `source-image` git property, which can be viewed via `dokku git:report node-js-app --git-source-image`. This property is only changed while the app's deploy lock is held. If the deploy fails, the deploy branch is rolled back and the property is restored to its previous value, so it always refers to the image the repository was last successfully deployed from. Deploying via other methods - such as `git push`, `git:from-archive`, or `git:sync` - clears the property. The property is managed by these deploys, and cannot be set via `git:set`.

## Initializing an app repository from a remote image without a registry

> [!IMPORTANT]
> New as of 0.30.0

A Dokku app repository can be initialized or updated from the contents of an image archive tar file via the `git:load-image` command. This method can be used when a Docker Registry is unavailable to act as an intermediary for storing an image, such as when building an image in CI and deploying directly from that image.

```shell
docker image save my-registry/node-js-getting-started:latest | ssh dokku@dokku.me git:load-image node-js-app my-registry/node-js-getting-started:latest
```

In the above example, we are saving the image to a tar file via `docker image save`, streaming that to the Dokku host, and then running `git:load-image` on the incoming stream. The specified docker image is used to select an image from the archive, and that image is loaded under an app-specific tag in the form `dokku/node-js-app:load-<id>`, where `<id>` is derived from the image's digest. No other image names contained in the archive are loaded. Dokku will then build the app as if the repository contained _only_ a `Dockerfile` with the following content:

```Dockerfile
FROM dokku/node-js-app:load-9d187c3025d0
```

As the app-specific tag changes whenever the loaded image changes, reusing an image tag for a different image will still result in a new deploy.

The specified docker image must either be a `name:tag` contained in the archive, or a `name@sha256:<digest>` reference where the digest is the image ID or the manifest digest of an image in the archive. The image ID can be retrieved via the following command:

```shell
docker images --no-trunc --quiet $IMAGE_NAME
```

The resulting `git:load-image` call would then be:

```shell
# where the image sha is: sha256:9d187c3025d03c033dcc71e3a284fee53be88cc4c0356a19242758bc80cab673
docker image save my-registry/node-js-getting-started:latest | ssh dokku@dokku.me git:load-image node-js-app my-registry/node-js-getting-started@sha256:9d187c3025d03c033dcc71e3a284fee53be88cc4c0356a19242758bc80cab673
```

The `git:load-image` command can optionally take a git `user.name` and `user.email` argument (in that order) to customize the author. If the arguments are left empty, they will fallback to `Dokku` and `automated@dokku.sh`, respectively.

```shell
docker image save my-registry/node-js-getting-started:latest | ssh dokku@dokku.me git:load-image node-js-app my-registry/node-js-getting-started:latest "Camila" "camila@example.com"
```

Finally, certain images may require a custom build context in order for `ONBUILD ADD` and `ONBUILD COPY` statements to succeed. A custom build context can be specified via the `--build-dir` flag. All files in the specified `build-dir` will be copied into the repository for use within the `docker build` process. The build context _must_ be specified on each deploy, and is not otherwise persisted between builds. Any `.git` directories or files in the build directory, including those in nested directories, are not copied into the repository. See [specifying a build directory](#specifying-a-build-directory) for the directories that may be used.

```shell
docker image save my-registry/node-js-getting-started:latest | ssh dokku@dokku.me git:load-image --build-dir /var/lib/dokku/data/git/node-js-app/build-dir node-js-app my-registry/node-js-getting-started:latest "Camila" "camila@example.com"
```

See the [dockerfile documentation](/docs/deployment/builders/dockerfiles.md) to learn about the different ways to configure Dockerfile-based deploys.

## Specifying a build directory

The directory passed to the `--build-dir` flag of `git:from-image` and `git:load-image` must exist on the Dokku host, and must be within one of the following locations:

- The app's own build directory, `/var/lib/dokku/data/git/$APP/build-dir`. This directory is created for every app, and is moved or copied along with the app when it is renamed or cloned.
- A path listed in the global `build-dir-allowed-paths` git property, as a comma-separated list of absolute paths.

```shell
dokku git:set --global build-dir-allowed-paths /srv/build-contexts,/opt/ci/contexts
```

Paths are compared after resolving symlinks. Directories within the Dokku home directory or within `/var/lib/dokku` are never accepted, with the exception of the app's own build directory.

Symlinks within the directory must point to a path within the directory.
