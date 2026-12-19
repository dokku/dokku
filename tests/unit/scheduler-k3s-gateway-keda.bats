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

@test "(scheduler-k3s) [gateway] http autoscaling routes through the keda interceptor" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=traefik-gateway install_k3s

  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" add_http_autoscaling_callback
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "kubectl get httproute -n default -l app.kubernetes.io/part-of=$TEST_APP -o json | jq -r '.items[].spec.rules[].backendRefs[].name' | sort -u"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "keda-add-ons-http-interceptor-proxy"

  assert_http_localhost_response "http" "$TEST_APP.$DOKKU_DOMAIN" "80" "/" "python/http.server"
}

add_http_autoscaling_callback() {
  declare desc="replaces app.json with one that scales web on http requests"
  local APP="$1"
  local APP_REPO_DIR="$2"
  jq -n '{formation: {web: {autoscaling: {min_quantity: 1, max_quantity: 2, triggers: [{type: "http", metadata: {request_rate_target_value: "50"}}]}}}}' >"$APP_REPO_DIR/app.json"
}
