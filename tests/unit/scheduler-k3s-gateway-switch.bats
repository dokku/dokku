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
  dokku scheduler-k3s:set --global ingress-class || true
}

@test "(scheduler-k3s:ensure-charts) switches the ingress class to the gateway classes" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=traefik install_k3s

  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response "http" "$TEST_APP.$DOKKU_DOMAIN" "80" "/" "python/http.server"

  run /bin/bash -c "dokku scheduler-k3s:set --global ingress-class traefik-gateway"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:ensure-charts"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "helm list -A -o json | jq -r '.[] | select(.name == \"dokku-gateway\") | .namespace'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "traefik"

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response "http" "$TEST_APP.$DOKKU_DOMAIN" "80" "/" "python/http.server"

  run /bin/bash -c "dokku scheduler-k3s:set --global ingress-class nginx-gateway"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:ensure-charts"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "helm list -A -o json | jq -r '.[] | select(.name == \"dokku-gateway\") | .namespace'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "nginx-gateway"

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response "http" "$TEST_APP.$DOKKU_DOMAIN" "80" "/" "python/http.server"

  run /bin/bash -c "helm list -n traefik -o json | jq length"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"
}
