#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
}

teardown() {
  destroy_app
  global_teardown
}

@test "(ps:scale) invalid process types" {
  run /bin/bash -c "dokku ps:scale --skip-deploy $TEST_APP worker.one=1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains 'Invalid process type "worker.one"'

  run_plugn_trigger ps-set-scale $TEST_APP true false worker.one=1
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains 'Invalid process type "worker.one"'

  run /bin/bash -c "dokku ps:scale --skip-deploy $TEST_APP urgent-worker=1 urgent_worker=1"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(ps:scale) clearing a stored process type that is not valid" {
  echo "web=1
worker.one=1" >/var/lib/dokku/config/ps/$TEST_APP/scale

  run /bin/bash -c "dokku --quiet ps:scale $TEST_APP"
  output=$(echo "$output" | tr -s " ")
  echo "output: ($output)"
  echo "status: $status"
  assert_success
  assert_output $'web: 1\nworker.one: 1'

  run /bin/bash -c "dokku plugin:trigger ps-current-scale $TEST_APP 2>/dev/null </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "web=1"

  run /bin/bash -c "dokku ps:scale --clear --skip-deploy $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku --quiet ps:scale $TEST_APP"
  output=$(echo "$output" | tr -s " ")
  echo "output: ($output)"
  echo "status: $status"
  assert_success
  assert_output $'web: 1\nworker.one: 0'
}

@test "(app-json) invalid formation process types" {
  local app_json="$BATS_TEST_TMPDIR/app.json"

  echo '{"formation": {"worker.one": {"quantity": 1}}}' >"$app_json"
  run_plugin_script app-json app-json-is-valid "$TEST_APP" "$app_json"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains 'Invalid app.json formation: Invalid process type "worker.one"'

  echo '{"formation": {"worker": {"quantity": 1}}}' >"$app_json"
  run_plugin_script app-json app-json-is-valid "$TEST_APP" "$app_json"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(common) get_app_container_ids matches process types literally" {
  echo "web-cid" >"$DOKKU_ROOT/$TEST_APP/CONTAINER.web.1"
  echo "worker-cid" >"$DOKKU_ROOT/$TEST_APP/CONTAINER.worker.1"

  run get_container_ids_for_type "worker"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "worker-cid"

  run get_container_ids_for_type "worker.1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "worker-cid"

  run get_container_ids_for_type ""
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "web-cid worker-cid"

  run get_container_ids_for_type "w*"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  rm -f "$DOKKU_ROOT/$TEST_APP/CONTAINER.web.1" "$DOKKU_ROOT/$TEST_APP/CONTAINER.worker.1"
}

get_container_ids_for_type() {
  declare desc="prints the container ids recorded for a process type of the test app"
  declare PROCESS_TYPE="$1"

  DOKKU_ROOT="$DOKKU_ROOT" PLUGIN_CORE_AVAILABLE_PATH="$PLUGIN_CORE_AVAILABLE_PATH" /bin/bash -c 'source "$PLUGIN_CORE_AVAILABLE_PATH/common/functions"; get_app_container_ids "$1" "$2" | xargs' _ "$TEST_APP" "$PROCESS_TYPE"
}
