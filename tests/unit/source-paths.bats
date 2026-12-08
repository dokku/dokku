#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
  SOURCE_ROOT="$(mktemp -d "/tmp/source-paths.XXXXXX")"
  SOURCE_DIR="$SOURCE_ROOT/source"
  mkdir -p "$SOURCE_DIR"
  echo "external-contents" >"$SOURCE_ROOT/external"
  chown -R dokku:dokku "$SOURCE_ROOT"
}

teardown() {
  dokku git:set --global archive-max-files "" >/dev/null 2>&1 || true
  rm -rf "${SOURCE_ROOT:?}"
  destroy_app
  global_teardown
}

@test "(git) symlinks must point to a path within the repository" {
  run deploy_app dockerfile-noexpose dokku@$DOKKU_DOMAIN:$TEST_APP add_external_symlink
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Symlink points outside of the source directory: \"storage\""
  assert_output_contains "Symlinks must point to a path within the source directory"

  create_app
  run deploy_app dockerfile-noexpose dokku@$DOKKU_DOMAIN:$TEST_APP add_internal_symlink
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(git) [keep-git-dir] symlinks within the repository are allowed" {
  run /bin/bash -c "dokku git:set $TEST_APP keep-git-dir true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:set --global archive-max-files 1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app dockerfile-noexpose dokku@$DOKKU_DOMAIN:$TEST_APP add_internal_symlink
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "[archive-security]"
}

@test "(git) [keep-git-dir] symlinks outside the repository are rejected" {
  run /bin/bash -c "dokku git:set $TEST_APP keep-git-dir true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app dockerfile-noexpose dokku@$DOKKU_DOMAIN:$TEST_APP add_external_symlink
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Symlink points outside of the source directory: \"storage\""
  assert_output_contains "Symlinks must point to a path within the source directory"

  create_app
}

@test "(git) an invalid buildpack fails the deploy" {
  run deploy_app dockerfile-noexpose dokku@$DOKKU_DOMAIN:$TEST_APP add_invalid_buildpack
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid buildpack specified"

  create_app
}

@test "(core-post-extract) files must be within the source directory" {
  local file
  for file in app.json Procfile CHECKS nginx.conf.sigil openresty; do
    sudo -u dokku mkdir -p "$SOURCE_ROOT/source-$file"
    sudo -u dokku ln -s ../external "$SOURCE_ROOT/source-$file/$file"

    run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_ROOT/source-$file"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "must be within the app: $file"
    assert_output_not_contains "external-contents"
  done
}

@test "(core-post-extract) files may be symlinks within the source directory" {
  sudo -u dokku mkdir -p "$SOURCE_DIR/config"
  echo "web: true" | sudo -u dokku tee "$SOURCE_DIR/config/Procfile"
  sudo -u dokku ln -s config/Procfile "$SOURCE_DIR/Procfile"

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(core-post-extract) a configured file replaces a symlink with the default name" {
  echo "web: true" | sudo -u dokku tee "$SOURCE_DIR/second.Procfile"
  echo "unchanged" | sudo -u dokku tee "$SOURCE_DIR/other"
  sudo -u dokku ln -s other "$SOURCE_DIR/Procfile"

  run /bin/bash -c "dokku ps:set $TEST_APP procfile-path second.Procfile"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat $SOURCE_DIR/other $SOURCE_DIR/Procfile"
  echo "output: $output"
  echo "status: $status"
  assert_output $'unchanged\nweb: true'
}

@test "(core-post-extract) a configured builder file may be a symlink" {
  sudo -u dokku mkdir -p "$SOURCE_DIR/docker"
  echo "FROM scratch" | sudo -u dokku tee "$SOURCE_DIR/docker/Dockerfile"
  sudo -u dokku ln -s docker/Dockerfile "$SOURCE_DIR/second.Dockerfile"

  run /bin/bash -c "dokku builder-dockerfile:set $TEST_APP dockerfile-path second.Dockerfile"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "test ! -L $SOURCE_DIR/Dockerfile && test ! -e $SOURCE_DIR/second.Dockerfile && cat $SOURCE_DIR/Dockerfile"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "FROM scratch"
}

@test "(core-post-extract) symlinks outside of the build-dir are removed" {
  sudo -u dokku mkdir -p "$SOURCE_DIR/app/nested"
  sudo -u dokku touch "$SOURCE_DIR/app/nested/file" "$SOURCE_DIR/shared"
  sudo -u dokku ln -s ../shared "$SOURCE_DIR/app/shared"
  sudo -u dokku ln -s nested/file "$SOURCE_DIR/app/file"

  run /bin/bash -c "dokku builder:set $TEST_APP build-dir app"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Removing symlink pointing outside of the source directory: \"shared\""

  run /bin/bash -c "test ! -L $SOURCE_DIR/shared && test -L $SOURCE_DIR/file"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(core-post-extract) existing path properties must be within the source directory" {
  run /bin/bash -c "dokku builder-dockerfile:set $TEST_APP dockerfile-path second.Dockerfile && echo -n ../external | sudo -u dokku tee $DOKKU_LIB_ROOT/config/builder-dockerfile/$TEST_APP/dockerfile-path"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "must be within the app: ../external"

  run /bin/bash -c "test -f $SOURCE_ROOT/external"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(post-extract) the .buildpacks file is replaced" {
  sudo -u dokku ln -s ../external "$SOURCE_DIR/.buildpacks"

  run /bin/bash -c "dokku buildpacks:add $TEST_APP heroku/nodejs"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugn_trigger post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat $SOURCE_ROOT/external $SOURCE_DIR/.buildpacks"
  echo "output: $output"
  echo "status: $status"
  assert_output $'external-contents\nhttps://github.com/heroku/heroku-buildpack-nodejs.git'
}

@test "(source-paths) path properties must be relative paths within the app" {
  local property plugin key value
  for property in app-json:appjson-path builder:build-dir builder-dockerfile:dockerfile-path builder-lambda:lambdayml-path builder-nixpacks:nixpackstoml-path builder-pack:projecttoml-path builder-railpack:railpackjson-path ps:procfile-path; do
    plugin="${property%%:*}"
    key="${property##*:}"

    for value in ../other /etc/other sub/../../other; do
      run /bin/bash -c "dokku $plugin:set $TEST_APP $key $value"
      echo "output: $output"
      echo "status: $status"
      assert_failure
      assert_output_contains "Invalid value for $key: must be a relative path within the app"
    done

    run /bin/bash -c "dokku $plugin:set $TEST_APP $key sub/other"
    echo "output: $output"
    echo "status: $status"
    assert_success

    run /bin/bash -c "dokku $plugin:set $TEST_APP $key"
    echo "output: $output"
    echo "status: $status"
    assert_success
  done
}

@test "(app-json:set) appjson-path is relative to the build-dir" {
  run /bin/bash -c "dokku builder:set $TEST_APP build-dir sub-app"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku app-json:set $TEST_APP appjson-path ../app.json"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku app-json:set $TEST_APP appjson-path ../../app.json"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for appjson-path: must be a relative path within the app"
}

add_external_symlink() {
  declare desc="adds a symlink to a path outside of the repository"
  declare APP="$1" APP_REPO_DIR="$2"
  ln -s /app/data/storage "$APP_REPO_DIR/storage"
}

add_internal_symlink() {
  declare desc="adds symlinks to paths within the repository"
  declare APP="$1" APP_REPO_DIR="$2"
  mkdir -p "$APP_REPO_DIR/links"
  ln -s ../Dockerfile "$APP_REPO_DIR/links/Dockerfile"
  ln -s generated/file "$APP_REPO_DIR/links/generated-file"
}

add_invalid_buildpack() {
  declare desc="adds an app.json with an invalid buildpack"
  declare APP="$1" APP_REPO_DIR="$2"
  echo '{"buildpacks":[{"url":"nodejs"}]}' >"$APP_REPO_DIR/app.json"
}
