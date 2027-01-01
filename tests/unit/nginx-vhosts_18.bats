#!/usr/bin/env bats

load test_helper

HTTP3_LISTENERS_FILE="$DOKKU_LIB_ROOT/data/nginx-vhosts/http3/listeners.conf"
SECOND_APP="${TEST_APP}-second"

setup_file() {
  install_mainline_nginx
}

teardown_file() {
  restore_distro_nginx
}

setup() {
  global_setup
  create_app
}

teardown() {
  dokku nginx:set --global http3 || true
  global_teardown
}

@test "(nginx-vhosts) [http3] nginx:set http3 renders quic listeners" {
  setup_test_tls wildcard

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set $TEST_APP http3 true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:build-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "skipping quic listeners" 0

  run /bin/bash -c "dokku nginx:show-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "quic;" "$(nginx_bind_address_count "$TEST_APP")"
  assert_output_contains "http3 on;"
  assert_output_contains "add_header Alt-Svc 'h3=\":443\"; ma=86400' always;"
  assert_output_contains "reuseport" 0

  run /bin/bash -c "grep -c 'quic reuseport;' $HTTP3_LISTENERS_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(nginx_bind_address_count "$TEST_APP")"

  run /bin/bash -c "nginx -t"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set $TEST_APP http3"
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
  assert_output_contains "quic" 0

  run /bin/bash -c "grep -c listen $HTTP3_LISTENERS_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

@test "(nginx-vhosts) [http3] apps sharing a quic listener get a single reuseport" {
  setup_test_tls wildcard

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set $TEST_APP http3 true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:build-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  TEST_APP="$SECOND_APP" setup_test_tls wildcard

  run /bin/bash -c "dokku ports:set $SECOND_APP http:80:5000 https:443:5000"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set $SECOND_APP http3 true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:build-config $SECOND_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:show-config $SECOND_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "quic;" "$(nginx_bind_address_count "$SECOND_APP")"

  run /bin/bash -c "grep -c 'quic reuseport;' $HTTP3_LISTENERS_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(nginx_bind_address_count "$SECOND_APP")"

  run /bin/bash -c "grep -h 'reuseport' $DOKKU_ROOT/*/nginx.conf"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "nginx -t"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku --force apps:destroy $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "grep -c 'quic reuseport;' $HTTP3_LISTENERS_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(nginx_bind_address_count "$SECOND_APP")"

  run /bin/bash -c "dokku nginx:set $SECOND_APP http3 false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:build-config $SECOND_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "grep -c listen $HTTP3_LISTENERS_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"

  run /bin/bash -c "nginx -t"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(nginx-vhosts) [http3] nginx:set --global http3" {
  setup_test_tls wildcard

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set --global http3 true"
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
  assert_output_contains "quic;" "$(nginx_bind_address_count "$TEST_APP")"

  run /bin/bash -c "dokku nginx:set $TEST_APP http3 false"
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
  assert_output_contains "quic" 0

  run /bin/bash -c "grep -c listen $HTTP3_LISTENERS_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}
