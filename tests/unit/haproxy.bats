#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  dokku nginx:stop
  dokku haproxy:set --global letsencrypt-server https://acme-staging-v02.api.letsencrypt.org/directory
  dokku haproxy:set --global letsencrypt-email
  dokku haproxy:set --global refresh-conf 2
  dokku haproxy:start
  create_app
}

teardown() {
  if [[ -n "${RESTORE_PUBLISH_ADDRESSES+x}" ]]; then
    dokku haproxy:set --global publish-addresses "$RESTORE_PUBLISH_ADDRESSES" >/dev/null || true
  fi
  dokku haproxy:set --global log-level >/dev/null || true
  global_teardown
  destroy_app
  dokku haproxy:stop
  dokku haproxy:set --global refresh-conf
  dokku nginx:start
}

@test "(haproxy) haproxy:help" {
  run /bin/bash -c "dokku haproxy"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage the haproxy proxy integration"
  help_output="$output"

  run /bin/bash -c "dokku haproxy:help"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage the haproxy proxy integration"
  assert_output "$help_output"
}

@test "(haproxy) global-only keys" {
  for key in image log-level letsencrypt-email letsencrypt-server refresh-conf; do
    run /bin/bash -c "dokku haproxy:set $TEST_APP $key somevalue"
    echo "key: $key"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "can only be set globally"
  done
}

@test "(haproxy) refresh-conf" {
  run /bin/bash -c "dokku haproxy:set $TEST_APP refresh-conf 2"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "can only be set globally"

  run /bin/bash -c "dokku haproxy:set --global refresh-conf 5"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku haproxy:report --global --haproxy-global-refresh-conf"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "5"

  run /bin/bash -c "dokku haproxy:report --global --haproxy-computed-refresh-conf"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "5"

  run /bin/bash -c "dokku haproxy:show-config"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "EASYHAPROXY_REFRESH_CONF=5"

  run /bin/bash -c "dokku haproxy:set --global refresh-conf"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku haproxy:report --global --haproxy-global-refresh-conf"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku haproxy:report --global --haproxy-computed-refresh-conf"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "10"
}

@test "(haproxy:report) --global raw and computed keys in --format json" {
  run /bin/bash -c "dokku haproxy:set --global refresh-conf"
  assert_success

  run /bin/bash -c "dokku haproxy:report --global --format json | jq -r '.\"global-image\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku haproxy:report --global --format json | jq -r '.\"computed-image\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_exists

  run /bin/bash -c "dokku haproxy:report --global --format json | jq -r '.\"global-refresh-conf\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku haproxy:report --global --format json | jq -r '.\"computed-refresh-conf\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "10"
}

@test "(haproxy) log-level" {
  run /bin/bash -c "dokku haproxy:set --global log-level DEBUG"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku haproxy:stop"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku haproxy:start"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(haproxy) single domain" {
  run /bin/bash -c "dokku proxy:set $TEST_APP haproxy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP convert_to_dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response_contains "http" "$TEST_APP.$DOKKU_DOMAIN" "80" "/" "python/http.server"
}

@test "(haproxy) multiple domains" {
  run /bin/bash -c "dokku proxy:set $TEST_APP haproxy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku domains:add $TEST_APP $TEST_APP.${DOKKU_DOMAIN}"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku domains:add $TEST_APP $TEST_APP-2.${DOKKU_DOMAIN}"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP convert_to_dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku logs $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:inspect $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker logs haproxy-haproxy-1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response "http" "$TEST_APP.$DOKKU_DOMAIN" "80" "/" "python/http.server"
  assert_http_localhost_response "http" "$TEST_APP-2.$DOKKU_DOMAIN" "80" "/" "python/http.server"
}

@test "(haproxy) ssl" {
  run /bin/bash -c "dokku builder-herokuish:set $TEST_APP allowed true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:set $TEST_APP haproxy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"haproxy.$TEST_APP-web.redirect_ssl\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run /bin/bash -c "dokku haproxy:set --global letsencrypt-email test@example.com"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku haproxy:stop"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku haproxy:start"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:inspect $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"haproxy.$TEST_APP-web.redirect_ssl\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"haproxy.$TEST_APP-web.certbot\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku ports:report $TEST_APP --ports-map"
  echo "output: $output"
  echo "status: $status"
  assert_output_not_exists

  run /bin/bash -c "dokku ports:report $TEST_APP --ports-map-detected"
  echo "output: $output"
  echo "status: $status"
  assert_output "http:80:5000 https:443:5000"
}

@test "(haproxy) label management" {
  run /bin/bash -c "dokku proxy:set $TEST_APP haproxy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku haproxy:labels:add $TEST_APP haproxy.$TEST_APP-web.directive value"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku haproxy:labels:show $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "haproxy.$TEST_APP-web.directive=value"

  run /bin/bash -c "dokku haproxy:labels:show $TEST_APP haproxy.$TEST_APP-web.directive"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "value"

  run /bin/bash -c "dokku haproxy:labels:show $TEST_APP haproxy.$TEST_APP-web.directive2"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists

  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"haproxy.$TEST_APP-web.directive\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "value"

  run /bin/bash -c "dokku haproxy:labels:remove $TEST_APP haproxy.$TEST_APP-web.directive"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku haproxy:labels:show $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "haproxy.$TEST_APP-web.directive=value"

  run /bin/bash -c "dokku haproxy:labels:show $TEST_APP haproxy.$TEST_APP-web.directive"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"haproxy.$TEST_APP-web.directive\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists
}

@test "(haproxy:labels:add) refuses label values with quotes or line breaks" {
  run dokku haproxy:labels:add "$TEST_APP" "haproxy.$TEST_APP-web.directive" "x' --privileged -v /:/host '"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku haproxy:labels:add "$TEST_APP" "haproxy.$TEST_APP-web.directive" $'x\nother=value'
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "test -s $DOKKU_LIB_ROOT/config/haproxy/$TEST_APP/labels"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(haproxy:labels:add) refuses label names the app does not own" {

  run dokku haproxy:labels:add "$TEST_APP" "haproxy.$TEST_APP-web.host" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku haproxy:labels:add "$TEST_APP" "haproxy.$TEST_APP-web.redirect" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku haproxy:labels:add "$TEST_APP" "haproxy.other-web.directive" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku haproxy:labels:add "$TEST_APP" "com.dokku.app-name" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "test -s $DOKKU_LIB_ROOT/config/haproxy/$TEST_APP/labels"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(haproxy:labels:add) stores backslashes literally" {
  run dokku haproxy:labels:add "$TEST_APP" "haproxy.$TEST_APP-web.directive" 'x\x27 --privileged -v /:/host \n'
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat $DOKKU_LIB_ROOT/config/haproxy/$TEST_APP/labels"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "haproxy.$TEST_APP-web.directive=x\x27 --privileged -v /:/host \n"
}

@test "(haproxy) [labels] each stored label is passed as a single argument" {
  dokku proxy:set "$TEST_APP" haproxy
  dokku ports:set "$TEST_APP" http:80:5000
  run dokku haproxy:labels:add "$TEST_APP" "haproxy.$TEST_APP-web.directive" 'x\x27 --privileged -v /:/host \n'
  echo "output: $output"
  echo "status: $status"
  assert_success

  run proxy_docker_args_fields haproxy "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  local fields="$output"

  run /bin/bash -c 'grep -cxF -- "$2" <<<"$1"' _ "$fields" "haproxy.$TEST_APP-web.directive=x\x27 --privileged -v /:/host \n"
  echo "output: $output"
  echo "status: $status"
  assert_output "1"

  run /bin/bash -c 'grep -cxE -- "--privileged|-v|/:/host" <<<"$1"' _ "$fields"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

@test "(haproxy) [labels] invalid stored labels stop the deploy" {
  dokku proxy:set "$TEST_APP" haproxy
  dokku ports:set "$TEST_APP" http:80:5000
  mkdir -p "$DOKKU_LIB_ROOT/config/haproxy/$TEST_APP"
  printf '%s\n' "haproxy.$TEST_APP-web.directive=x' --privileged -v /:/host '" >"$DOKKU_LIB_ROOT/config/haproxy/$TEST_APP/labels"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/config/haproxy/$TEST_APP"

  run proxy_docker_args_fields haproxy "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "haproxy:labels:remove"
}

@test "(haproxy:set) --global publish-addresses" {
  RESTORE_PUBLISH_ADDRESSES="$(dokku haproxy:report --global --haproxy-global-publish-addresses)"

  run /bin/bash -c "dokku haproxy:set --global publish-addresses 127.0.0.1,::1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku haproxy:report --global --haproxy-global-publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_output "127.0.0.1,::1"

  run /bin/bash -c "dokku haproxy:report --global --haproxy-computed-publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_output "127.0.0.1,::1"

  run /bin/bash -c "dokku haproxy:show-config | grep -cxE ' *- \"(127\\.0\\.0\\.1|\\[::1\\]):80:80\"'"
  echo "output: $output"
  echo "status: $status"
  assert_output "2"

  run /bin/bash -c "dokku haproxy:set --global publish-addresses 127.0.0.1,localhost"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku haproxy:set --global publish-addresses '127.0.0.1, ::1'"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku haproxy:set $TEST_APP publish-addresses 127.0.0.1"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku haproxy:report --global --haproxy-global-publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_output "127.0.0.1,::1"

  run /bin/bash -c "dokku haproxy:set --global publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku haproxy:show-config | grep -cxE ' *- \"80:80\"'"
  echo "output: $output"
  echo "status: $status"
  assert_output "1"
}

@test "(haproxy:show-config) keeps special characters but not trailing spaces in a value" {
  local value=$'INFO "a" \\ # b: c\n    hostname: example'
  dokku haproxy:set --global log-level "$value "
  dokku haproxy:show-config >"$BATS_TEST_TMPDIR/compose.yml"
  dokku haproxy:set --global log-level

  run /bin/bash -c "docker compose -p haproxy -f '$BATS_TEST_TMPDIR/compose.yml' config --format json >'$BATS_TEST_TMPDIR/compose.json'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run jq -r '.services.haproxy.environment.HAPROXY_LOG_LEVEL' "$BATS_TEST_TMPDIR/compose.json"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "${value^^}"

  run jq -r '.services.haproxy | has("hostname")' "$BATS_TEST_TMPDIR/compose.json"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"
}
