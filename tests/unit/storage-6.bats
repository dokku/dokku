#!/usr/bin/env bats

load test_helper

PROTECTED_DIR="/root/rdmtest-storage-helpers"
CHMOD_HELPER="$PLUGIN_AVAILABLE_PATH/storage/bin/chmod-storage-dir"
CHOWN_HELPER="$PLUGIN_AVAILABLE_PATH/storage/bin/chown-storage-dir"
DESTROY_HELPER="$PLUGIN_AVAILABLE_PATH/storage/bin/destroy-storage-dir"

setup() {
  global_setup
  rm -rf "$PROTECTED_DIR" "${DOKKU_LIB_ROOT}"/data/storage/rdmtest*
  mkdir -p "$PROTECTED_DIR/target"
  chmod 0700 "$PROTECTED_DIR/target"
  WORK_DIR="$(sudo -u dokku mktemp -d)"
}

teardown() {
  rm -rf "$PROTECTED_DIR" "$WORK_DIR" "${DOKKU_LIB_ROOT}"/data/storage/rdmtest*
  global_teardown
}

@test "(storage) [helpers] install records the storage directory" {
  run /bin/bash -c "stat -c '%U %a' /etc/dokku/storage-directory"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "root 644"

  run /bin/bash -c "cat /etc/dokku/storage-directory"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(realpath "${DOKKU_LIB_ROOT}/data/storage")"
}

@test "(storage) [helpers] directory helpers ignore the caller environment" {
  sudo -u dokku mkdir -p "$WORK_DIR/data"
  sudo -u dokku ln -s "$PROTECTED_DIR" "$WORK_DIR/data/storage"

  run /bin/bash -c "sudo -u dokku env DOKKU_LIB_ROOT=$WORK_DIR sudo -n $CHMOD_HELPER target 0777"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "stat -c '%a' $PROTECTED_DIR/target"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "700"
}

@test "(storage) [helpers] directory helpers refuse symlinked entries" {
  sudo -u dokku ln -s "$PROTECTED_DIR/target" "${DOKKU_LIB_ROOT}/data/storage/rdmtest-link"

  run /bin/bash -c "sudo -u dokku sudo -n $CHMOD_HELPER rdmtest-link 0777"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "must be a directory under the storage directory"

  run /bin/bash -c "sudo -u dokku sudo -n $CHOWN_HELPER rdmtest-link 1000"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "must be a directory under the storage directory"

  run /bin/bash -c "sudo -u dokku sudo -n $DESTROY_HELPER rdmtest-link"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "must be a directory under the storage directory"

  run /bin/bash -c "stat -c '%a %u' $PROTECTED_DIR/target"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "700 0"
}

@test "(storage) [helpers] directory helpers manage a storage directory" {
  sudo -u dokku mkdir -p "${DOKKU_LIB_ROOT}/data/storage/rdmtest-real/nested"

  run /bin/bash -c "sudo -u dokku sudo -n $CHMOD_HELPER rdmtest-real 0750"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "sudo -u dokku sudo -n $CHOWN_HELPER rdmtest-real 1000"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "stat -c '%a %u %g' ${DOKKU_LIB_ROOT}/data/storage/rdmtest-real"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "750 1000 1000"

  run /bin/bash -c "stat -c '%u' ${DOKKU_LIB_ROOT}/data/storage/rdmtest-real/nested"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1000"

  run /bin/bash -c "sudo -u dokku sudo -n $DESTROY_HELPER rdmtest-real"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "test -e ${DOKKU_LIB_ROOT}/data/storage/rdmtest-real"
  echo "status: $status"
  assert_failure
}
