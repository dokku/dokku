#!/usr/bin/env bats

load test_helper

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
  assert_output_not_contains "\$dokku_upstream"
  assert_output_contains "upstream ${TEST_APP}-"
}

@test "(nginx-vhosts) generated nginx.conf uses resolver and variable-based proxy_pass when dns-resolver is set" {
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
  assert_output_contains "set \$dokku_upstream"
  assert_output_contains "${TEST_APP}.web.bridge.docker:"
  assert_output_contains "proxy_pass http://\$dokku_upstream"
  assert_output_not_contains "upstream ${TEST_APP}-"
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
  assert_output_contains "set \$dokku_upstream \"${TEST_APP}.web.${TEST_NETWORK}.docker:"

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
  assert_output_contains "upstream ${TEST_APP}-"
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
  assert_output_not_contains "\$dokku_upstream"
  assert_output_contains "upstream ${TEST_APP}-"
}

@test "(nginx-vhosts) nginx returns 502 when coredns-docker is stopped" {
  run /bin/bash -c "dokku nginx:set --global dns-resolver 127.0.0.1:1053"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run sudo systemctl stop coredns-docker
  echo "output: $output"
  echo "status: $status"
  assert_success

  run curl --connect-to "$TEST_APP.$DOKKU_DOMAIN:80:localhost:80" -kSso /dev/null -w "%{http_code}" -m 10 "http://$TEST_APP.$DOKKU_DOMAIN/"
  echo "output: $output"
  echo "status: $status"
  assert_output "502"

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
  assert_output_contains "proxy_pass http://\$dokku_upstream"

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 502

  run /bin/bash -c "docker container start $TEST_APP.web.1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response http "$TEST_APP.$DOKKU_DOMAIN" 80 / "" 200
}
