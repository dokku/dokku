#!/usr/bin/env bats

load test_helper

DEPENDENCIES_JSON="$BATS_TEST_DIRNAME/../../plugins/scheduler-k3s/dependencies.json"

setup() {
  global_setup
}

teardown() {
  global_teardown
}

@test "(scheduler-k3s:initialize) rejects invalid k3s versions" {
  run /bin/bash -c "dokku scheduler-k3s:initialize --k3s-version 1.36.7"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid k3s version"
  assert_output_contains "Updating apt" 0

  run /bin/bash -c "dokku scheduler-k3s:initialize --k3s-version v1.36.7+k3s1-extra --skip-version-check"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid k3s version"
  assert_output_contains "Updating apt" 0

  PINNED_MINOR="$(jq -r '.k3s.version' "$DEPENDENCIES_JSON" | cut -d. -f2)"
  run /bin/bash -c "dokku scheduler-k3s:initialize --k3s-version v1.$PINNED_MINOR.99+k3s1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "does not exist"
  assert_output_contains "--skip-version-check"
  assert_output_contains "Updating apt" 0
}
