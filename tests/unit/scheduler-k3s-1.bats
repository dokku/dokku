#!/usr/bin/env bats

load test_helper

TEST_APP="rdmtestapp"

setup() {
  uninstall_k3s || true
  global_setup
  dokku nginx:stop
  export KUBECONFIG="/etc/rancher/k3s/k3s.yaml"
}

teardown() {
  global_teardown
  dokku nginx:start
  uninstall_k3s || true
}

@test "(scheduler-k3s) install traefik with taint" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  TAINT_SCHEDULING=true install_k3s

  run /bin/bash -c "dokku scheduler-k3s:report --global --scheduler-k3s-global-token | grep -cE '^[0-9a-f]{64}$'"
  echo "status: $status"
  assert_output "1"

  run /bin/bash -c "stat -c '%U:%G %a' /etc/rancher/k3s/k3s.yaml"
  echo "output: $output"
  echo "status: $status"
  assert_output "root:dokku 640"

  run /bin/bash -c "sudo -u dokku test -r /etc/rancher/k3s/k3s.yaml"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "sudo -u nobody test -r /etc/rancher/k3s/k3s.yaml"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "grep -c -- --token /etc/systemd/system/k3s.service"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"

  run /bin/bash -c "grep -c '^K3S_TOKEN=.' /etc/systemd/system/k3s.service.env"
  echo "output: $output"
  echo "status: $status"
  assert_output "1"

  run /bin/bash -c "stat -c %a /etc/systemd/system/k3s.service.env"
  echo "output: $output"
  echo "status: $status"
  assert_output "600"
}

@test "(scheduler-k3s) install nginx with taint" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=nginx TAINT_SCHEDULING=true install_k3s
}

@test "(scheduler-k3s) deploy dockerfile exposed port" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=nginx install_k3s

  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku domains:set $TEST_APP $TEST_APP.dokku.me"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:from-image $TEST_APP metabase/metabase:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "sleep 30"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response_contains "http" "$TEST_APP.dokku.me" "80" "" "<title>Metabase</title>"
}
