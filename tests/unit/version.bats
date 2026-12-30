#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
}

teardown() {
  global_teardown
}

@test "(version) version, -v, --version" {
  run /bin/bash -c "dokku version"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku -v"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku --version"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(core) [global-flags] flags after --version are handled" {
  run /bin/bash -c "dokku --version --quiet"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "dokku version"

  run /bin/bash -c "dokku --quiet --version"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "dokku version"
}
