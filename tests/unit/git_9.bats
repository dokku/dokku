#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
  SOURCE_ROOT="$(mktemp -d "/tmp/${DOKKU_DOMAIN}.XXXXX")"
  mkdir -p "$SOURCE_ROOT/src"
  echo "source" >"$SOURCE_ROOT/src/README.md"
  dokku builder:set "$TEST_APP" selected null
  dokku scheduler:set "$TEST_APP" selected null
}

teardown() {
  rm -rf "$SOURCE_ROOT" "/var/lib/dokku/data/git/$TEST_APP/build-dir/src"
  docker image rm "dokku-test/$TEST_APP:latest" || true
  destroy_app
  global_teardown
}

@test "(git:from-archive) archive that includes a git repository" {
  commit_source_repository "$SOURCE_ROOT/src"

  deploy_source_archive
  assert_success

  run /bin/bash -c "$(app_git) rev-list --count master"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"

  run /bin/bash -c "$(app_git) log -1 --format=%an master"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "Dokku"

  run /bin/bash -c "$(app_git) cat-file -t master:README.md"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "blob"
}

@test "(git:from-archive) archive that includes a git repository with hooks" {
  git init -q "$SOURCE_ROOT/src"
  printf '#!/bin/sh\nexit 1\n' >"$SOURCE_ROOT/src/.git/hooks/pre-commit"
  chmod +x "$SOURCE_ROOT/src/.git/hooks/pre-commit"

  deploy_source_archive
  assert_success

  run /bin/bash -c "$(app_git) rev-list --count master"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"
}

@test "(git:from-archive) archive that includes a git repository for an app with code" {
  seed_app_repository
  local SEED_REV="$output"
  commit_source_repository "$SOURCE_ROOT/src"
  local SOURCE_REV
  SOURCE_REV="$(git -C "$SOURCE_ROOT/src" rev-parse HEAD)"

  deploy_source_archive
  assert_success

  run /bin/bash -c "$(app_git) merge-base --is-ancestor $SEED_REV master"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "$(app_git) rev-list --count master"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "2"

  run /bin/bash -c "$(app_git) cat-file -e $SOURCE_REV"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(git:from-archive) archive that includes a nested git repository" {
  commit_source_repository "$SOURCE_ROOT/src/0-nested"

  deploy_source_archive
  assert_success

  run /bin/bash -c "$(app_git) cat-file -t master:0-nested/README.md"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "blob"
}

@test "(git:from-archive) archive that includes a nested git repository for an app with code" {
  seed_app_repository
  commit_source_repository "$SOURCE_ROOT/src/0-nested"

  deploy_source_archive
  assert_success

  run /bin/bash -c "$(app_git) cat-file -t master:0-nested/README.md"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "blob"
}

@test "(git:from-archive) archive laid out as a git repository" {
  run /bin/bash -c "dokku builder:set $TEST_APP selected dockerfile"
  echo "output: $output"
  echo "status: $status"
  assert_success

  add_dockerfile_source_repository_layout "$TEST_APP" "$SOURCE_ROOT/src"

  deploy_source_archive
  assert_success
  assert_source_program_not_run
}

@test "(git:from-image) build directory that includes a git repository" {
  local BUILD_DIR="/var/lib/dokku/data/git/$TEST_APP/build-dir/src"
  commit_source_repository "$SOURCE_ROOT/src"
  cp -R "$SOURCE_ROOT/src" "$BUILD_DIR"
  chown -R dokku:dokku "$BUILD_DIR"

  run /bin/bash -c "printf 'FROM scratch\nLABEL source=build-dir\n' | docker image build -t dokku-test/$TEST_APP:latest -"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:from-image --build-dir $BUILD_DIR $TEST_APP dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "$(app_git) rev-list --count master"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"

  run /bin/bash -c "$(app_git) cat-file -t master:README.md"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "blob"
}

app_git() {
  declare desc="prints the command prefix for running git against the app repository"
  echo "sudo -u dokku git --git-dir=/home/dokku/$TEST_APP"
}

commit_source_repository() {
  declare desc="creates a git repository with one commit in a source directory"
  declare DIRECTORY="$1"
  mkdir -p "$DIRECTORY"
  [[ -f "$DIRECTORY/README.md" ]] || echo "nested" >"$DIRECTORY/README.md"
  git init -q -b master "$DIRECTORY"
  git -C "$DIRECTORY" add --all
  git -C "$DIRECTORY" -c user.name=Source -c user.email=source@example.com commit -q -m "source"
}

seed_app_repository() {
  declare desc="adds a commit to the app repository, printing its revision as the bats output"
  local SEED="$SOURCE_ROOT/seed"
  git init -q -b master "$SEED"
  git -C "$SEED" -c user.name=Seed -c user.email=seed@example.com commit -q --allow-empty -m "seed"
  chown -R dokku:dokku "$SEED"
  chmod 755 "$SOURCE_ROOT"

  run /bin/bash -c "dokku git:initialize $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "sudo -u dokku git --git-dir=/home/dokku/$TEST_APP fetch -q $SEED master:master"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "$(app_git) rev-parse master"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

deploy_source_archive() {
  declare desc="deploys the source directory as a tar.gz archive"
  tar -C "$SOURCE_ROOT" -czf "$SOURCE_ROOT/src.tar.gz" src
  run /bin/bash -c "cat $SOURCE_ROOT/src.tar.gz | dokku git:from-archive --archive-type tar.gz $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
}
