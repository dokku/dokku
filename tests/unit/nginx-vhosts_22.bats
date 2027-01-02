#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
}

teardown() {
  dokku --quiet nginx:set --global dns-resolver
  destroy_app
  global_teardown
}

@test "(nginx-vhosts) dns-resolver resolves the upstream host name in the location on nginx older than 1.27.3" {
  skip_if_upstream_resolve_supported

  run /bin/bash -c "dokku nginx:set --global dns-resolver 127.0.0.1:1053"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  local prefix="$(fn_nginx_variable_prefix "$TEST_APP")"
  run /bin/bash -c "dokku nginx:show-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "resolver 127.0.0.1:1053 valid=10s ipv6=off"
  assert_output_contains "set \$${prefix}upstream_port 5000;"
  assert_output_contains "proxy_pass http://${TEST_APP}.web.bridge.docker:\$${prefix}upstream_port;"
  assert_output_not_contains " resolve;"
  assert_output_not_contains "upstream dokku_${TEST_APP}_"

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 200

  run /bin/bash -c "docker container stop $TEST_APP.web.1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 502

  run /bin/bash -c "docker container start $TEST_APP.web.1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  sleep 15

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 200
}

skip_if_upstream_resolve_supported() {
  declare desc="skips the test when the installed nginx resolves upstream server names itself"
  local supported
  supported="$(/bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/nginx-vhosts/functions && is_upstream_resolve_supported \"\$(\"\$(get_nginx_location)\" -v 2>&1 | cut -d'/' -f 2 | awk '{print \$1}')\"")"
  if [[ "$supported" == "true" ]]; then
    skip "nginx 1.27.3 or newer is installed"
  fi
}

fn_nginx_variable_prefix() {
  declare desc="prints the nginx variable prefix of an app"
  declare APP="$1"
  /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/nginx-vhosts/functions && fn-nginx-variable-prefix $APP"
}
