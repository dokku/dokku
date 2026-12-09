#!/usr/bin/env bats

load test_helper

GLOBAL_PROPERTY_PATH="/var/lib/dokku/config/scheduler-k3s/--global"

setup() {
  global_setup
}

teardown() {
  rm -f "$GLOBAL_PROPERTY_PATH/chart-enabled.longhorn" "$GLOBAL_PROPERTY_PATH/chart-enabled.cert-manager"
  global_teardown
}

@test "(scheduler-k3s:charts:enable) enables and disables an optional chart" {
  run /bin/bash -c "dokku scheduler-k3s:charts:report longhorn"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Chart enabled:"
  assert_output_contains "Chart release status:"
  assert_output_contains "false (default)"

  run /bin/bash -c "dokku scheduler-k3s:charts:enable longhorn"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Enabling chart longhorn"

  run /bin/bash -c "dokku scheduler-k3s:charts:report longhorn"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "true (property)"

  run /bin/bash -c "dokku scheduler-k3s:report --global --format json | jq -r '.\"scheduler-k3s-global-chart-enabled.longhorn\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku scheduler-k3s:charts:disable longhorn"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Disabling chart longhorn"

  run /bin/bash -c "dokku scheduler-k3s:charts:report longhorn"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "false (property)"

  run /bin/bash -c "dokku scheduler-k3s:report --global --scheduler-k3s-global-chart-enabled.longhorn"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"
}

@test "(scheduler-k3s:charts:disable) disables a chart that is enabled by default" {
  run /bin/bash -c "dokku scheduler-k3s:charts:report cert-manager"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "true (default)"

  run /bin/bash -c "dokku scheduler-k3s:report --global --format json | jq -r '.\"scheduler-k3s-global-chart-enabled.cert-manager\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku scheduler-k3s:charts:disable cert-manager"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:charts:report cert-manager"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "false (property)"

  run /bin/bash -c "dokku scheduler-k3s:charts:report cert-manager --format json"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "{}"
}

@test "(scheduler-k3s:charts:enable) rejects ingress charts and unknown charts" {
  run /bin/bash -c "dokku scheduler-k3s:charts:enable"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Missing chart name"

  run /bin/bash -c "dokku scheduler-k3s:charts:enable not-a-chart"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid chart name"

  run /bin/bash -c "dokku scheduler-k3s:charts:disable traefik"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "ingress-class"

  run /bin/bash -c "dokku scheduler-k3s:charts:enable ingress-nginx"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "ingress-class"
}
