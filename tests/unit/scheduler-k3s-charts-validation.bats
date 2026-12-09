#!/usr/bin/env bats

load test_helper

GLOBAL_PROPERTY_PATH="/var/lib/dokku/config/scheduler-k3s/--global"

setup() {
  global_setup
}

teardown() {
  rm -f "$GLOBAL_PROPERTY_PATH/chart-enabled.keda"
  global_teardown
}

@test "(scheduler-k3s:ensure-charts) rejects --allow-downgrade without --force or --charts" {
  run /bin/bash -c "dokku scheduler-k3s:ensure-charts --allow-downgrade"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "The --allow-downgrade flag requires --force or --charts"
}
