#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
  SRC_DIR="$(mktemp -d "/tmp/git-fsck-src.XXXXXX")"
  TARGET_DIR="$(mktemp -d "/tmp/git-fsck-target.XXXXXX")"
}

teardown() {
  rm -rf "${SRC_DIR:?}" "${TARGET_DIR:?}"
  dokku git:set --global fsck-objects "" >/dev/null 2>&1 || true
  destroy_app
  global_teardown
}

@test "(git:set) fsck-objects validates boolean" {
  run /bin/bash -c "dokku git:set $TEST_APP fsck-objects maybe"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for fsck-objects: must be true or false"

  run /bin/bash -c "dokku git:set $TEST_APP fsck-objects false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:set $TEST_APP fsck-objects"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(git:report) fsck-objects raw vs computed vs global" {
  run /bin/bash -c "dokku git:report $TEST_APP --git-fsck-objects"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku git:report $TEST_APP --git-computed-fsck-objects"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku git:set --global fsck-objects false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:report $TEST_APP --git-global-fsck-objects"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run /bin/bash -c "dokku git:report $TEST_APP --git-computed-fsck-objects"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run /bin/bash -c "dokku git:report --global --git-computed-fsck-objects"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run /bin/bash -c "dokku git:set $TEST_APP fsck-objects true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:report $TEST_APP --git-fsck-objects"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku git:report $TEST_APP --git-computed-fsck-objects"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"
}

@test "(git) [fn-git-clone] keeps the caller's cleanup trap when the clone fails" {
  run /bin/bash -c "$(declare -f fn_git_clone_with_cleanup_trap); fn_git_clone_with_cleanup_trap '$TEST_APP' '$SRC_DIR/missing' '$TARGET_DIR/caller'"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run test -e "$TARGET_DIR/caller"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(git) [fsck-objects] enabled on new app repos" {
  run /bin/bash -c "git config --file $DOKKU_ROOT/$TEST_APP/config transfer.fsckObjects"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"
}

@test "(git) [fsck-objects] rejects malformed tree on push" {
  run crafted_commit "$TARGET_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cd $SRC_DIR && git push -f dokku@$DOKKU_DOMAIN:$TEST_APP master:master"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "duplicateEntries"

  run /bin/bash -c "ls -A $TARGET_DIR | wc -l"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"
}

@test "(git) [keep-git-dir] rejects malformed tree at extraction when fsck is disabled" {
  run /bin/bash -c "dokku git:set $TEST_APP fsck-objects false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:set $TEST_APP keep-git-dir true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run crafted_commit "$TARGET_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cd $SRC_DIR && git push -f dokku@$DOKKU_DOMAIN:$TEST_APP master:master"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Archive contains entries beneath a symlink"

  run /bin/bash -c "ls -A $TARGET_DIR | wc -l"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"

  run /bin/bash -c "git config --file $DOKKU_ROOT/$TEST_APP/config transfer.fsckObjects"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"
}

crafted_commit() {
  declare desc="create a commit whose root tree has a symlink and a directory with the same name"
  declare LINK_TARGET="$1"
  local APP_BLOB LINK_BLOB FILE_BLOB SUB_TREE ROOT_TREE COMMIT
  set -e
  cd "$SRC_DIR"
  git init -q .
  git config user.email robot@example.com
  git config user.name "Test Robot"
  APP_BLOB="$(echo hello | git hash-object -w --stdin)"
  LINK_BLOB="$(printf '%s' "$LINK_TARGET" | git hash-object -w --stdin)"
  FILE_BLOB="$(echo hello | git hash-object -w --stdin)"
  SUB_TREE="$(printf '100644 blob %s\tfile.txt\n' "$FILE_BLOB" | git mktree)"
  ROOT_TREE="$({
    tree_entry 100644 app.txt "$APP_BLOB"
    tree_entry 120000 linkdir "$LINK_BLOB"
    tree_entry 40000 linkdir "$SUB_TREE"
  } | git hash-object -t tree -w --literally --stdin)"
  COMMIT="$(git commit-tree "$ROOT_TREE" -m x)"
  git update-ref refs/heads/master "$COMMIT"
  git symbolic-ref HEAD refs/heads/master
}

tree_entry() {
  declare desc="emit one raw tree entry"
  declare MODE="$1" NAME="$2" SHA="$3"
  printf '%s %s\0' "$MODE" "$NAME"
  printf '%s' "$SHA" | sed 's/../\\x&/g' | xargs -0 printf
}

fn_git_clone_with_cleanup_trap() {
  declare desc="clones a remote into an app from a function whose cleanup trap must still remove its directory"
  declare APP="$1" REMOTE="$2" CALLER_DIR="$3"
  export DOKKU_ROOT="${DOKKU_ROOT:-/home/dokku}" DOKKU_LIB_ROOT="${DOKKU_LIB_ROOT:-/var/lib/dokku}"
  export PLUGIN_PATH="${PLUGIN_PATH:-$DOKKU_LIB_ROOT/plugins}"
  export PLUGIN_AVAILABLE_PATH="$PLUGIN_PATH/available" PLUGIN_ENABLED_PATH="$PLUGIN_PATH/enabled"
  export PLUGIN_CORE_AVAILABLE_PATH="$DOKKU_LIB_ROOT/core-plugins/available"
  source "$PLUGIN_AVAILABLE_PATH/git/internal-functions"

  mkdir "$CALLER_DIR"
  trap "rm -rf '$CALLER_DIR'" RETURN INT TERM EXIT
  fn-git-clone "$APP" "$REMOTE" "main"
}
