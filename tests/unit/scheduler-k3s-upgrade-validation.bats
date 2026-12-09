#!/usr/bin/env bats

load test_helper

DEPENDENCIES_JSON="$BATS_TEST_DIRNAME/../../plugins/scheduler-k3s/dependencies.json"

setup() {
  global_setup
}

teardown() {
  unset_upgrade_properties
  global_teardown
}

@test "(scheduler-k3s) [root] initialize and uninstall require root through the k3s alias" {
  for command in scheduler-k3s:initialize k3s:initialize scheduler-k3s:uninstall k3s:uninstall; do
    run /bin/bash -c "sudo -u dokku dokku $command"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "This command must be run as root"
  done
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

@test "(scheduler-k3s:upgrade) refuses when k3s is not installed" {
  run /bin/bash -c "dokku scheduler-k3s:upgrade"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only dokku-managed k3s clusters can be upgraded with scheduler-k3s:upgrade"
}

@test "(scheduler-k3s:set) validates upgrade properties" {
  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:set $TEST_APP upgrade-concurrency 2"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "can only be set globally"

  for value in 0 two; do
    run /bin/bash -c "dokku scheduler-k3s:set --global upgrade-concurrency $value"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "Invalid value for upgrade-concurrency"
  done

  run /bin/bash -c "dokku scheduler-k3s:set --global upgrade-concurrency 2"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:set --global upgrade-drain yes"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku scheduler-k3s:set --global upgrade-drain true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  for value in 7 funday; do
    run /bin/bash -c "dokku scheduler-k3s:set --global upgrade-window-days $value"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "Invalid value for upgrade-window-days"
  done

  run /bin/bash -c "dokku scheduler-k3s:set --global upgrade-window-days Monday,TUE,0"
  echo "output: $output"
  echo "status: $status"
  assert_success

  for property in upgrade-window-start-time upgrade-window-end-time; do
    for value in 24:00 1:00 noon; do
      run /bin/bash -c "dokku scheduler-k3s:set --global $property $value"
      echo "output: $output"
      echo "status: $status"
      assert_failure
      assert_output_contains "Invalid value for $property"
    done
  done

  run /bin/bash -c "dokku scheduler-k3s:set --global upgrade-window-start-time 01:00"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:set --global upgrade-window-end-time 04:30"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:set --global upgrade-window-time-zone Not/AZone"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for upgrade-window-time-zone"

  run /bin/bash -c "dokku scheduler-k3s:set --global upgrade-window-time-zone Europe/Paris"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:report --global --scheduler-k3s-global-upgrade-concurrency"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "2"

  run /bin/bash -c "dokku scheduler-k3s:report --global --scheduler-k3s-computed-upgrade-drain"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku scheduler-k3s:report --global --scheduler-k3s-global-upgrade-window-days"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "monday,tue,0"

  run /bin/bash -c "dokku scheduler-k3s:report --global --scheduler-k3s-computed-upgrade-window-start-time"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "01:00"

  run /bin/bash -c "dokku scheduler-k3s:report --global --scheduler-k3s-computed-upgrade-window-end-time"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "04:30"

  run /bin/bash -c "dokku scheduler-k3s:report --global --scheduler-k3s-computed-upgrade-window-time-zone"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "Europe/Paris"

  run /bin/bash -c "dokku scheduler-k3s:set --global upgrade-concurrency"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:report --global --scheduler-k3s-computed-upgrade-concurrency"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"
}

unset_upgrade_properties() {
  declare desc="unsets the global upgrade properties"
  local property
  for property in upgrade-concurrency upgrade-drain upgrade-window-days upgrade-window-start-time upgrade-window-end-time upgrade-window-time-zone; do
    dokku scheduler-k3s:set --global "$property" || true
  done
}
