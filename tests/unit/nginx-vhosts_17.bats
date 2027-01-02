#!/usr/bin/env bats

load test_helper

setup_file() {
  install_mainline_nginx
}

teardown_file() {
  restore_distro_nginx
}

setup() {
  global_setup
  [[ -f "$DOKKU_ROOT/VHOST" ]] && cp -fp "$DOKKU_ROOT/VHOST" "$DOKKU_ROOT/VHOST.bak"
  create_app
}

teardown() {
  sudo systemctl start coredns-docker >/dev/null 2>&1 || true
  dokku --quiet nginx:set --global dns-resolver
  dokku --quiet nginx:set --global dns-zone
  destroy_app
  delete_network "$TEST_NETWORK" || true
  [[ -f "$DOKKU_ROOT/VHOST.bak" ]] && mv "$DOKKU_ROOT/VHOST.bak" "$DOKKU_ROOT/VHOST" && chown dokku:dokku "$DOKKU_ROOT/VHOST"
  global_teardown
}

@test "(nginx-vhosts:set) dns-resolver defaults to empty and dns-zone defaults to docker" {
  run /bin/bash -c "dokku nginx:report $TEST_APP --nginx-computed-dns-resolver"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku nginx:report $TEST_APP --nginx-computed-dns-zone"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "docker"
}

@test "(nginx-vhosts:set) dns-resolver and dns-zone can be overridden globally" {
  run /bin/bash -c "dokku nginx:set --global dns-resolver 127.0.0.2:5353"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set --global dns-zone test"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:report $TEST_APP --nginx-computed-dns-resolver"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "127.0.0.2:5353"

  run /bin/bash -c "dokku nginx:report $TEST_APP --nginx-computed-dns-zone"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "test"
}

@test "(nginx-vhosts) generated nginx.conf uses IP-based upstream by default" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:show-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "resolver "
  assert_output_not_contains " resolve;"
  assert_output_contains "upstream dokku_${TEST_APP}_"
}

@test "(nginx-vhosts) generated nginx.conf resolves the upstream host name when dns-resolver is set" {
  run /bin/bash -c "dokku nginx:set --global dns-resolver 127.0.0.1:1053"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:show-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "resolver 127.0.0.1:1053 valid=10s ipv6=off"
  assert_output_contains "upstream dokku_${TEST_APP}_"
  assert_output_contains "zone dokku_${TEST_APP}_"
  assert_output_contains " $(($(getconf PAGESIZE) * 16 / 1024))k;"
  assert_output_contains "server ${TEST_APP}.web.bridge.docker:"
  assert_output_contains " resolve;"
  assert_output_contains "proxy_pass  http://dokku_${TEST_APP}_"
  assert_output_not_contains "\$request_uri;"
  assert_output_not_contains "\$dokku_upstream"

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 200
}

@test "(nginx-vhosts) dns-resolver upstream uses the app's initial-network" {
  run create_network "$TEST_NETWORK"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku network:set $TEST_APP initial-network $TEST_NETWORK"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set --global dns-resolver 127.0.0.1:1053"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:show-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "server ${TEST_APP}.web.${TEST_NETWORK}.docker:"

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 200
}

@test "(nginx-vhosts) unsetting dns-resolver reverts to IP-based upstream" {
  run /bin/bash -c "dokku nginx:set --global dns-resolver 127.0.0.1:1053"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:show-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "resolver 127.0.0.1:1053 valid=10s ipv6=off"

  run /bin/bash -c "dokku nginx:set --global dns-resolver"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:build-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:show-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "resolver 127.0.0.1:1053"
  assert_output_not_contains " resolve;"
  assert_output_contains "upstream dokku_${TEST_APP}_"
}

@test "(nginx-vhosts) vendored nginx.conf.sigil renders IP-based upstream regardless of dns-resolver" {
  run /bin/bash -c "dokku nginx:set --global dns-resolver 127.0.0.1:1053"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP custom_nginx_template
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:show-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "resolver 127.0.0.1:1053"
  assert_output_not_contains " resolve;"
  assert_output_contains "upstream ${TEST_APP}-"
  assert_output_not_contains "upstream dokku_"
}

@test "(nginx-vhosts) nginx keeps the last resolved address when coredns-docker is stopped" {
  run /bin/bash -c "dokku nginx:set --global dns-resolver 127.0.0.1:1053"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 200

  run sudo systemctl stop coredns-docker
  echo "output: $output"
  echo "status: $status"
  assert_success

  sleep 15

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 200

  run sudo systemctl start coredns-docker
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 200
}

@test "(nginx-vhosts) nginx returns 502 when the app container is not running" {
  run /bin/bash -c "dokku nginx:set --global dns-resolver 127.0.0.1:1053"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 200

  run /bin/bash -c "docker container stop $TEST_APP.web.1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:show-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains " resolve;"

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 502

  run /bin/bash -c "docker container start $TEST_APP.web.1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  sleep 15

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 200
}

@test "(nginx-vhosts) dns-resolver resolves upstream servers on nginx 1.27.3 or newer" {
  run /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/nginx-vhosts/functions && for version in 1.18.0 1.24.0 1.26.3 1.27.2 1.27.3 1.28.0 1.31.11 2.0.0; do echo \"\$version=\$(is_upstream_resolve_supported \$version)\"; done"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(printf '%s\n' 1.18.0=false 1.24.0=false 1.26.3=false 1.27.2=false 1.27.3=true 1.28.0=true 1.31.11=true 2.0.0=true)"
}

@test "(nginx-vhosts) dns-resolver variable prefix of an app" {
  run /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/nginx-vhosts/functions && for app in app my-app my.app my_app a-b.c_d; do echo \"\$app=\$(fn-nginx-variable-prefix \$app)\"; done"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(printf '%s\n' app=dokku_app__ my-app=dokku_my_happ__ my.app=dokku_my_dapp__ my_app=dokku_my_uapp__ a-b.c_d=dokku_a_hb_dc_ud__)"
}
