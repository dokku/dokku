#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
  sudo -u dokku env $(dokku_env) "$PLUGIN_CORE_AVAILABLE_PATH/common/prop" set common "$TEST_APP" deployed true

  CID1="$(start_container)"
  CID2="$(start_container)"
  write_container_file web.1 "$CID1"
  write_container_file web.2 "$CID2"
}

teardown() {
  docker container ls --all --quiet --filter "label=com.dokku.app-name=$TEST_APP" | xargs --no-run-if-empty docker container rm -f || true
  destroy_app
  global_teardown
}

@test "(enter) [--container-id] runs a command in the given container" {
  run /bin/bash -c "dokku enter $TEST_APP --container-id $CID2 -- hostname"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "${CID2:0:12}"

  run /bin/bash -c "dokku enter $TEST_APP --container-id $CID2 hostname"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "${CID2:0:12}"

  run /bin/bash -c "dokku enter $TEST_APP --container-id=${CID2:0:12} -- hostname"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "${CID2:0:12}"

  run /bin/bash -c "dokku --app $TEST_APP enter --container-id $CID2 -- hostname"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "${CID2:0:12}"

  run /bin/bash -c "dokku enter $TEST_APP --container-id $CID2 echo web -- -x"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "web -- -x"
}

@test "(enter) [process type] runs a command in the container of a process" {
  run /bin/bash -c "dokku enter $TEST_APP web.2 hostname"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "${CID2:0:12}"

  run /bin/bash -c "dokku enter $TEST_APP web -- hostname"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "${CID1:0:12}"

  run /bin/bash -c "dokku enter $TEST_APP -- hostname"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "${CID1:0:12}"

  run /bin/bash -c "dokku enter $TEST_APP web.0"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "No containers found for type 'web.0'"
}

@test "(enter) [--container-id] refuses an id that does not match one container of the app" {
  local other_cid

  run /bin/bash -c "dokku enter $TEST_APP --container-id . -- hostname"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid container id for app: ."

  other_cid="$(start_container)"
  run /bin/bash -c "dokku enter $TEST_APP --container-id $other_cid -- hostname"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid container id for app: $other_cid"

  run /bin/bash -c "dokku enter $TEST_APP --container-id $other_cid"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid container id for app: $other_cid"

  write_container_file web.1 "abc1111111111111111111111111111111111111111111111111111111111111"
  write_container_file web.2 "abc2222222222222222222222222222222222222222222222222222222222222"
  run /bin/bash -c "dokku enter $TEST_APP --container-id abc"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Container id abc matches more than one container for app"
}

@test "(enter) [--container-id] refuses a missing or empty value" {
  run /bin/bash -c "dokku enter $TEST_APP --container-id"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --container-id to have an argument"

  run /bin/bash -c "dokku enter $TEST_APP --container-id= -- hostname"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --container-id to have an argument"

  run /bin/bash -c "dokku enter $TEST_APP --container-id '' -- hostname"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --container-id to have an argument"
}

@test "(enter) fails without an app" {
  run /bin/bash -c "dokku enter"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Please specify an app to run the command on"

  run /bin/bash -c "dokku enter '' web"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Please specify an app to run the command on"

  run /bin/bash -c "dokku --app '' enter"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Please specify an app to run the command on"
}

start_container() {
  declare desc="starts a container that is not known to dokku and prints its id"
  docker container run --detach --label "com.dokku.app-name=$TEST_APP" busybox sleep 600
}

write_container_file() {
  declare desc="records a container id for a process of the test app"
  declare PROCESS="$1" CID="$2"

  echo "$CID" >"$DOKKU_ROOT/$TEST_APP/CONTAINER.$PROCESS"
  chown dokku:dokku "$DOKKU_ROOT/$TEST_APP/CONTAINER.$PROCESS"
}
