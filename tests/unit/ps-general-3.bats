#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  stop_retire_timer
  create_app
}

teardown() {
  destroy_app
  global_teardown
  start_retire_timer
}

@test "(ps:scale) --replace scales down unspecified processes" {
  run /bin/bash -c "dokku builder-herokuish:set $TEST_APP allowed true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:scale $TEST_APP worker=1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker ps --filter label=com.dokku.app-name=$TEST_APP --filter label=com.dokku.process-type=worker --format '{{.Names}}' | wc -l"
  output=$(echo "$output" | tr -d " ")
  echo "output: ($output)"
  echo "status: $status"
  assert_output "1"

  run /bin/bash -c "dokku ps:scale --replace $TEST_APP web=1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku --quiet ps:scale $TEST_APP"
  output=$(echo "$output" | tr -s " ")
  echo "output: ($output)"
  echo "status: $status"
  assert_output $'cron: 0\ncustom: 0\nrelease: 0\ntask: 0\nweb: 1\nworker: 0'

  sleep 2

  run /bin/bash -c "dokku ps:retire"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker ps --filter label=com.dokku.app-name=$TEST_APP --filter label=com.dokku.process-type=worker --format '{{.Names}}' | wc -l"
  output=$(echo "$output" | tr -d " ")
  echo "output: ($output)"
  echo "status: $status"
  assert_output "0"
}

@test "(ps:scale) --clear without a web process type" {
  run /bin/bash -c "dokku ps:scale $TEST_APP web=0 console=0"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python-console-only
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:scale --skip-deploy $TEST_APP console=2"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku --quiet ps:scale $TEST_APP"
  output=$(echo "$output" | tr -s " ")
  echo "output: ($output)"
  echo "status: $status"
  assert_output "console: 2"

  run /bin/bash -c "dokku ps:scale --clear $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku --quiet ps:scale $TEST_APP"
  output=$(echo "$output" | tr -s " ")
  echo "output: ($output)"
  echo "status: $status"
  assert_output "console: 0"
}

@test "(ps:retire) missing app" {
  run /bin/bash -c "dokku ps:retire missing-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "App missing-app does not exist"
}

@test "(ps:set) restart-policy and stop-timeout-seconds formats" {
  run /bin/bash -c "dokku ps:set $TEST_APP restart-policy 'on-failure:1 --privileged'"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid restart-policy"

  run /bin/bash -c "dokku ps:set $TEST_APP restart-policy on-failure:0"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku ps:set $TEST_APP restart-policy on-failure:5"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:set $TEST_APP stop-timeout-seconds '5 other.web.1'"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid stop-timeout-seconds"

  run /bin/bash -c "dokku ps:set --global stop-timeout-seconds abc"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku ps:set $TEST_APP stop-timeout-seconds 45"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(ps) [restart-policy] --restart docker options are migrated on install" {
  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '--restart always'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "DOKKU_ROOT=$DOKKU_ROOT PLUGIN_PATH=$PLUGIN_PATH PLUGIN_AVAILABLE_PATH=$PLUGIN_AVAILABLE_PATH PLUGIN_ENABLED_PATH=$PLUGIN_ENABLED_PATH PLUGIN_CORE_AVAILABLE_PATH=$PLUGIN_CORE_AVAILABLE_PATH DOKKU_LIB_ROOT=$DOKKU_LIB_ROOT $PLUGIN_ENABLED_PATH/ps/install"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:report $TEST_APP --ps-restart-policy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "always"

  run /bin/bash -c "dokku docker-options:list $TEST_APP --phase deploy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku ps:set $TEST_APP restart-policy unless-stopped"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '--restart always'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "DOKKU_ROOT=$DOKKU_ROOT PLUGIN_PATH=$PLUGIN_PATH PLUGIN_AVAILABLE_PATH=$PLUGIN_AVAILABLE_PATH PLUGIN_ENABLED_PATH=$PLUGIN_ENABLED_PATH PLUGIN_CORE_AVAILABLE_PATH=$PLUGIN_CORE_AVAILABLE_PATH DOKKU_LIB_ROOT=$DOKKU_LIB_ROOT $PLUGIN_ENABLED_PATH/ps/install"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:report $TEST_APP --ps-restart-policy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "unless-stopped"

  run /bin/bash -c "dokku docker-options:list $TEST_APP --phase deploy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
}

@test "(ps) [stored-values] invalid stored values are not passed to docker" {
  run /bin/bash -c "dokku ps:set $TEST_APP restart-policy always && dokku ps:set $TEST_APP stop-timeout-seconds 5"
  echo "output: $output"
  echo "status: $status"
  assert_success

  printf '%s' 'on-failure:1 --privileged' >"/var/lib/dokku/config/ps/$TEST_APP/restart-policy"
  printf '%s' '5 other.web.1' >"/var/lib/dokku/config/ps/$TEST_APP/stop-timeout-seconds"

  run_plugn_trigger docker-args-process-deploy "$TEST_APP" herokuish latest web 1
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid restart-policy"

  run_plugn_trigger ps-get-property "$TEST_APP" stop-timeout-seconds
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid stop-timeout-seconds"
}
