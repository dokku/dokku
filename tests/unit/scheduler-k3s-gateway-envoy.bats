#!/usr/bin/env bats

load test_helper

TEST_APP="rdmtestapp"

setup_local_tls() {
  declare desc="extracts the test certificate"
  TLS=$BATS_TMPDIR/tls
  mkdir -p $TLS
  tar xf $BATS_TEST_DIRNAME/server_ssl_wildcard.tar -C $TLS
  sudo chown -R dokku:dokku $TLS
}

teardown_local_tls() {
  declare desc="removes the test certificate"
  TLS=$BATS_TMPDIR/tls
  rm -R $TLS
}

setup() {
  uninstall_k3s || true
  global_setup
  dokku nginx:stop
  export KUBECONFIG="/etc/rancher/k3s/k3s.yaml"
  setup_local_tls
}

teardown() {
  global_teardown
  dokku nginx:start
  uninstall_k3s || true
  teardown_local_tls
}

@test "(scheduler-k3s) [gateway] envoy-gateway routes domains and path routes" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=envoy-gateway install_k3s

  run /bin/bash -c "kubectl wait --for=condition=Programmed gateways.gateway.networking.k8s.io/dokku -n envoy-gateway-system --timeout=120s"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" add_api_process_callback
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:scale --skip-deploy $TEST_APP web=1 api=1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:route:set $TEST_APP api /api/v0 --port 5001 --strip-prefix"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response "http" "$TEST_APP.$DOKKU_DOMAIN" "80" "/" "python/http.server"
  assert_http_localhost_response_contains "http" "$TEST_APP.$DOKKU_DOMAIN" "80" "/api/v0/Procfile" "python3 -m http.server"
  assert_http_localhost_header "http" "$TEST_APP.$DOKKU_DOMAIN" "80" "/api/v0/numbers.txt" "gzip" "content-encoding: gzip"
}

@test "(scheduler-k3s) [gateway] envoy-gateway serves an imported certificate and redirects to https" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=envoy-gateway install_k3s

  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku certs:add $TEST_APP $BATS_TMPDIR/tls/server.crt $BATS_TMPDIR/tls/server.key"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response "https" "$TEST_APP.$DOKKU_DOMAIN" "443" "/" "python/http.server"
  assert_http_localhost_redirect "http" "$TEST_APP.$DOKKU_DOMAIN" "80" "/some/path?query=1" "301" "https://$TEST_APP.$DOKKU_DOMAIN/some/path?query=1"

  local expected_fingerprint
  expected_fingerprint="$(openssl x509 -noout -fingerprint -sha256 -in "$BATS_TMPDIR/tls/server.crt")"
  run /bin/bash -c "openssl s_client -connect localhost:443 -servername $TEST_APP.$DOKKU_DOMAIN </dev/null 2>/dev/null | openssl x509 -noout -fingerprint -sha256"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$expected_fingerprint"
}

@test "(scheduler-k3s) [gateway] envoy-gateway redirects a source domain covered by a wildcard domain" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=envoy-gateway install_k3s

  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku domains:set $TEST_APP $TEST_APP.$DOKKU_DOMAIN '*.$TEST_APP.$DOKKU_DOMAIN'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:redirect:set $TEST_APP www.$TEST_APP.$DOKKU_DOMAIN $TEST_APP.$DOKKU_DOMAIN --code 302"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_redirect "http" "www.$TEST_APP.$DOKKU_DOMAIN" "80" "/some/path?query=1" "302" "http://$TEST_APP.$DOKKU_DOMAIN/some/path?query=1"
  assert_http_localhost_response "http" "other.$TEST_APP.$DOKKU_DOMAIN" "80" "/" "python/http.server"
}

add_api_process_callback() {
  declare desc="adds an api process that serves the app directory"
  local APP="$1"
  local APP_REPO_DIR="$2"
  echo "api: python3 -m http.server 5001" >>"$APP_REPO_DIR/Procfile"
  seq 1 1000 >"$APP_REPO_DIR/numbers.txt"
}
