#!/usr/bin/env bats

load test_helper

DEPENDENCIES_JSON="$BATS_TEST_DIRNAME/../../plugins/scheduler-k3s/dependencies.json"
GLOBAL_PROPERTY_PATH="/var/lib/dokku/config/scheduler-k3s/--global"

setup() {
  uninstall_k3s || true
  global_setup
  dokku nginx:stop
  export KUBECONFIG="/etc/rancher/k3s/k3s.yaml"
}

teardown() {
  rm -f "$GLOBAL_PROPERTY_PATH/chart-enabled.keda"
  dokku storage:destroy --force rdmtest-longhorn >/dev/null 2>/dev/null || true
  global_teardown
  dokku nginx:start
  uninstall_k3s || true
}

@test "(scheduler-k3s:ensure-charts) reinstalls a chart named with --charts at the pinned version" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  install_k3s

  local traefik_version
  traefik_version="$(jq -r '.charts[] | select(.release_name == "traefik") | .version' "$DEPENDENCIES_JSON")"

  run /bin/bash -c "helm list -n traefik -o json | jq -r '.[] | select(.name == \"traefik\") | .chart'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "traefik-$traefik_version"

  run /bin/bash -c "helm list -n traefik -o json | jq -r '.[] | select(.name == \"traefik\") | .revision'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  local initial_revision="$output"

  run /bin/bash -c "dokku scheduler-k3s:ensure-charts --charts traefik"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "helm list -n traefik -o json | jq -r '.[] | select(.name == \"traefik\") | .chart'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "traefik-$traefik_version"

  run /bin/bash -c "helm list -n traefik -o json | jq -r '.[] | select(.name == \"traefik\") | .revision'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  local upgraded_revision="$output"
  [[ "$upgraded_revision" -gt "$initial_revision" ]]

  run /bin/bash -c "dokku scheduler-k3s:ensure-charts"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "helm list -n traefik -o json | jq -r '.[] | select(.name == \"traefik\") | .revision'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$upgraded_revision"
}

@test "(scheduler-k3s:initialize) installs the pinned k3s release without optional charts" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  install_k3s

  local k3s_version
  k3s_version="$(jq -r '.k3s.version' "$DEPENDENCIES_JSON")"

  run /bin/bash -c "kubectl version -o json | jq -r '.serverVersion.gitVersion'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$k3s_version"

  run /bin/bash -c "helm list -A -o json | jq -r '.[] | select(.name == \"longhorn\") | .name'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku scheduler-k3s:charts:report longhorn"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "false (default)"

  run /bin/bash -c "dokku storage:create rdmtest-longhorn --scheduler k3s --size 1Gi --access-mode ReadWriteOnce --storage-class-name longhorn"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "storage class \"longhorn\" does not exist" -1
  assert_output_contains "dokku scheduler-k3s:charts:enable longhorn" -1
}

@test "(scheduler-k3s:ensure-charts) refuses keda-add-ons-http without keda" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  install_k3s

  run /bin/bash -c "helm list -A -o json | jq -r '.[] | \"\\(.name)=\\(.revision)\"' | sort"
  echo "output: $output"
  echo "status: $status"
  assert_success
  local initial_revisions="$output"

  run /bin/bash -c "dokku scheduler-k3s:charts:disable keda"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:ensure-charts --charts keda-add-ons-http"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Chart preflight failed"
  assert_output_contains "Chart keda-add-ons-http requires chart keda"

  run /bin/bash -c "helm list -A -o json | jq -r '.[] | \"\\(.name)=\\(.revision)\"' | sort"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$initial_revisions"
}
