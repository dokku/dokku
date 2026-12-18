#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
  SRC_DIR="$(mktemp -d "/tmp/git-sync-src.XXXXXX")"
  WORK_DIR="$(mktemp -d "/tmp/git-sync-work.XXXXXX")"
}

teardown() {
  git config --global --unset protocol.file.allow || true
  rm -rf "${SRC_DIR:?}" "${WORK_DIR:?}"
  destroy_app
  global_teardown
}

@test "(git:sync) local repository as non-root" {
  create_local_repository "$SRC_DIR"

  run /bin/bash -c "sudo -u dokku -H dokku git:sync $TEST_APP $SRC_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "transport 'file' not allowed"

  run /bin/bash -c "sudo -u dokku -H dokku git:sync $TEST_APP file://$SRC_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "transport 'file' not allowed"

  run sudo -u dokku -H /bin/bash -c "cd $DOKKU_ROOT/$TEST_APP && git rev-parse --verify master"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(git:sync) local repository fetch as non-root" {
  create_local_repository "$SRC_DIR"

  run /bin/bash -c "dokku git:sync $TEST_APP $SRC_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  local FIRST_REV
  FIRST_REV="$(cd "$SRC_DIR" && git rev-parse HEAD)"
  add_local_commit "$SRC_DIR"

  run /bin/bash -c "sudo -u dokku -H dokku git:sync $TEST_APP $SRC_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "transport 'file' not allowed"

  run sudo -u dokku -H /bin/bash -c "cd $DOKKU_ROOT/$TEST_APP && git rev-parse master"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$FIRST_REV"
}

@test "(git:sync) local repository as root" {
  create_local_repository "$SRC_DIR"

  run /bin/bash -c "dokku git:sync $TEST_APP $SRC_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  add_local_commit "$SRC_DIR"
  local SECOND_REV
  SECOND_REV="$(cd "$SRC_DIR" && git rev-parse HEAD)"

  run /bin/bash -c "dokku git:sync $TEST_APP file://$SRC_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run sudo -u dokku -H /bin/bash -c "cd $DOKKU_ROOT/$TEST_APP && git rev-parse master"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$SECOND_REV"
}

@test "(git) submodule from a local path" {
  git config --global protocol.file.allow always
  create_local_repository "$SRC_DIR/sub"
  chown -R root:root "$SRC_DIR/sub"

  mkdir -p "$SRC_DIR/super"
  run /bin/bash -c "cd $SRC_DIR/super && git init -q -b master && git config user.email robot@example.com && git config user.name 'Test Robot' && git submodule add -q $SRC_DIR/sub sub && git commit -qm submodule"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "git clone -q $SRC_DIR/super $WORK_DIR/control && git clone -q $SRC_DIR/super $WORK_DIR/build"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cd $WORK_DIR/control && git submodule update --init && test -f sub/README"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "$(declare -f setup_build_dir_submodules); setup_build_dir_submodules '$TEST_APP' '$WORK_DIR/build'"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "transport 'file' not allowed" -1

  run test -f "$WORK_DIR/build/sub/README"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

create_local_repository() {
  declare desc="creates a git repository with a single commit, owned by the dokku user"
  declare REPO_DIR="$1"

  mkdir -p "$REPO_DIR"
  pushd "$REPO_DIR" >/dev/null || return 1
  git init -q -b master
  git config user.email "robot@example.com"
  git config user.name "Test Robot"
  echo "first" >README
  git add README
  git commit -qm first
  popd >/dev/null || return 1
  chown -R dokku:dokku "$REPO_DIR"
}

add_local_commit() {
  declare desc="adds a commit to a repository created by create_local_repository"
  declare REPO_DIR="$1"

  sudo -u dokku -H /bin/bash -c "cd '$REPO_DIR' && echo second >>README && git commit -qam second"
}

setup_build_dir_submodules() {
  declare desc="runs the submodule setup of a build directory"
  declare APP="$1" BUILD_DIR="$2"
  export DOKKU_ROOT="${DOKKU_ROOT:-/home/dokku}" DOKKU_LIB_ROOT="${DOKKU_LIB_ROOT:-/var/lib/dokku}"
  export PLUGIN_PATH="${PLUGIN_PATH:-$DOKKU_LIB_ROOT/plugins}"
  export PLUGIN_AVAILABLE_PATH="$PLUGIN_PATH/available" PLUGIN_ENABLED_PATH="$PLUGIN_PATH/enabled"
  export PLUGIN_CORE_AVAILABLE_PATH="$DOKKU_LIB_ROOT/core-plugins/available"
  source "$PLUGIN_AVAILABLE_PATH/git/internal-functions"

  fn-git-setup-build-dir-submodules "$APP" "$BUILD_DIR"
}
