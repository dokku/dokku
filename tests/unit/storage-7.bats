#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
  rm -rf "${DOKKU_LIB_ROOT}"/data/storage/rdmtest*
}

teardown() {
  destroy_app
  dokku storage:destroy rdmtest-outside --force >/dev/null 2>&1 || true
  dokku storage:destroy rdmtest-inside --force >/dev/null 2>&1 || true
  dokku storage:destroy rdmtest-outside-k3s --force >/dev/null 2>&1 || true
  rm -rf "${DOKKU_LIB_ROOT}"/data/storage/rdmtest*
  global_teardown
}

@test "(storage:mount) host path outside the storage directory as non-root" {
  run /bin/bash -c "sudo -u dokku -H dokku storage:mount $TEST_APP /etc:/x"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "run the command as root on the Dokku server to use other paths"

  run /bin/bash -c "dokku storage:list $TEST_APP --format json | jq -r '. | length'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"

  mkdir -p "${DOKKU_LIB_ROOT}/data/storage/rdmtest-data"
  run /bin/bash -c "sudo -u dokku -H dokku storage:mount $TEST_APP ${DOKKU_LIB_ROOT}/data/storage/rdmtest-data:/x"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku storage:unmount $TEST_APP ${DOKKU_LIB_ROOT}/data/storage/rdmtest-data:/x"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku storage:mount $TEST_APP /etc:/x"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(storage:create) host path outside the storage directory as non-root" {
  run /bin/bash -c "sudo -u dokku -H dokku storage:create rdmtest-outside /etc"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "run the command as root on the Dokku server to use other paths"

  run /bin/bash -c "sudo -u dokku -H dokku storage:create rdmtest-outside-k3s /etc --scheduler k3s --size 1Gi"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "run the command as root on the Dokku server to use other paths"

  run /bin/bash -c "dokku storage:list-entries --format json | jq -r '.[].name' | grep -c '^rdmtest-outside'"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"

  run /bin/bash -c "sudo -u dokku -H dokku storage:create rdmtest-inside ${DOKKU_LIB_ROOT}/data/storage/rdmtest-inside"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku storage:create rdmtest-outside /etc"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku storage:create rdmtest-outside-k3s /etc --scheduler k3s --size 1Gi"
  echo "output: $output"
  echo "status: $status"
  assert_output_not_contains "run the command as root on the Dokku server to use other paths"
}

@test "(storage:mount) storage entry outside the storage directory as non-root" {
  run /bin/bash -c "dokku storage:create rdmtest-outside /etc"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "sudo -u dokku -H dokku storage:mount $TEST_APP rdmtest-outside --container-dir /x"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "run the command as root on the Dokku server to use other paths"

  run /bin/bash -c "sudo -u dokku -H dokku storage:mount --replace $TEST_APP rdmtest-outside:/x"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "run the command as root on the Dokku server to use other paths"

  run /bin/bash -c "sudo -u dokku -H dokku storage:exec rdmtest-outside -- ls /"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "run the command as root on the Dokku server to use other paths"

  run /bin/bash -c "dokku storage:mount $TEST_APP rdmtest-outside --container-dir /x"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(storage:mount) re-declaring an existing mount as non-root" {
  run /bin/bash -c "dokku storage:mount $TEST_APP /etc:/x:ro"
  echo "output: $output"
  echo "status: $status"
  assert_success

  local entry_name
  entry_name="$(dokku storage:list "$TEST_APP" --format json | jq -r '.[0].entry_name')"
  echo "entry_name: $entry_name"

  run /bin/bash -c "sudo -u dokku -H dokku storage:mount --replace $TEST_APP $entry_name:/x:ro"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "sudo -u dokku -H dokku storage:mount --replace $TEST_APP $entry_name:/x"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "run the command as root on the Dokku server to use other paths"

  run /bin/bash -c "dokku storage:list $TEST_APP --format json | jq -r '.[0].readonly'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"
}
