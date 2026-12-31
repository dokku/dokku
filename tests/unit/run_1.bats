#!/usr/bin/env bats

load test_helper

setup_file() {
  install_pack
}

setup() {
  global_setup
  create_app
}

teardown() {
  destroy_app
  global_teardown
}

@test "(run) run:help" {
  run /bin/bash -c "dokku run:help"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Run a one-off process inside a container"
}

@test "(run) run (with --options)" {
  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku --force --quiet run $TEST_APP python3 -V"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(run) run herokuish (with --env / -e)" {
  run /bin/bash -c "dokku config:set --no-restart --global GLOBAL_SECRET=fjdkslafjdk"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --no-restart $TEST_APP SECRET_KEY=fjdkslafjdk"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP add_requirements_txt
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run --env TEST=testvalue -e TEST2=testvalue2 $TEST_APP env | grep -E '^TEST=testvalue'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run --env TEST=testvalue -e TEST2=testvalue2 $TEST_APP env | grep -E '^TEST2=testvalue2'"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(run) run cnb (with --env / -e)" {
  run /bin/bash -c "dokku config:set --no-restart --global GLOBAL_SECRET=fjdkslafjdk"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --no-restart $TEST_APP SECRET_KEY=fjdkslafjdk"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder:set $TEST_APP selected pack"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP add_requirements_txt_cnb
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run --env TEST=testvalue -e TEST2=testvalue2 $TEST_APP env"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run --env TEST=testvalue -e TEST2=testvalue2 $TEST_APP env | grep -E '^TEST=testvalue'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run --env TEST=testvalue -e TEST2=testvalue2 $TEST_APP env | grep -E '^TEST2=testvalue2'"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(run) run:retire" {
  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run:detached --ttl-seconds=1 $TEST_APP sleep 300"
  echo "output: $output"
  echo "status: $status"
  assert_success
  container_id="$output"

  # check the labels on the container to ensure the active deadline seconds is set
  run /bin/bash -c "docker container inspect $container_id --format '{{ index .Config.Labels \"com.dokku.active-deadline-seconds\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"

  run /bin/bash -c "dokku run:list --quiet $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "$container_id"

  run /bin/bash -c "sleep 2"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run:retire"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run:list --quiet $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "$container_id"
}

@test "(run:logs) run:logs" {
  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run:detached $TEST_APP worker"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run:list $TEST_APP --format json | jq -r '.[0].name'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  local RUN_CONTAINER="$output"
  sleep 5

  run /bin/bash -c "dokku run:logs $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "sleeping for 60 seconds"

  run /bin/bash -c "dokku run:logs $TEST_APP -n 1 -q"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "sleeping for 60 seconds"

  run /bin/bash -c "dokku run:logs $TEST_APP --num=1 -q"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "sleeping for 60 seconds"

  run /bin/bash -c "dokku run:list $TEST_APP --format ''"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "$TEST_APP run containers"
  assert_output_contains "NAMES"

  run /bin/bash -c "dokku run:logs --container $RUN_CONTAINER -q"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "sleeping for 60 seconds"

  run /bin/bash -c "dokku run:stop $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(run:logs) invalid arguments" {
  run /bin/bash -c "dokku run:logs $TEST_APP -n abc"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for num: must be an integer"

  run /bin/bash -c "dokku run:logs $TEST_APP --container other-app.run.1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Specified app does not match app in container name"

  run /bin/bash -c "dokku run:logs --container $TEST_APP.run.1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Specified container does not exist"
}

@test "(run:logs) [flags] accepts --num=value and refuses -n without a value" {
  run /bin/bash -c "dokku run:logs --num=abc $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for num: must be an integer"

  run /bin/bash -c "dokku run:logs $TEST_APP -n"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected -n to have an argument"

  run /bin/bash -c "dokku run:logs --app $TEST_APP --num=abc --force"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for num: must be an integer"

  run /bin/bash -c "dokku run:logs $TEST_APP --container"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --container to have an argument"

  run /bin/bash -c "dokku run:logs $TEST_APP --app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --app to have an argument"
}

@test "(run:list) [flags] accepts trailing global flags and refuses --app without a value" {
  run /bin/bash -c "dokku run:list --app $TEST_APP --format json --force"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run:list $TEST_APP --app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --app to have an argument"

  run /bin/bash -c "dokku run:list $TEST_APP --format"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --format to have an argument"
}

@test "(run:stop) [flags] refuses --container without a value" {
  run /bin/bash -c "dokku run:stop $TEST_APP --container"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --container to have an argument"

  run /bin/bash -c "dokku run:stop $TEST_APP --container ''"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --container to have an argument"

  run /bin/bash -c "dokku run:stop $TEST_APP --container="
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --container to have an argument"

  run /bin/bash -c "dokku run:stop --app $TEST_APP --container other-app.run.1 --force"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Specified app does not match app in container name"

  run /bin/bash -c "dokku run:stop $TEST_APP --app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --app to have an argument"
}

@test "(run) [flags] run:list, run:logs and run:stop refuse unknown flags" {
  run /bin/bash -c "dokku run:list --unknown $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag --unknown"

  run /bin/bash -c "dokku run:logs --unknown $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag --unknown"

  run /bin/bash -c "dokku run:stop --unknown $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag --unknown"

  run /bin/bash -c "dokku run:list $TEST_APP -x"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag -x"

  run /bin/bash -c "dokku run:logs $TEST_APP -x"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag -x"

  run /bin/bash -c "dokku run:stop $TEST_APP -x"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag -x"
}

@test "(run:list) [flags] refuses two different app names" {
  run /bin/bash -c "dokku run:list $TEST_APP --app other-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku --app other-app run:list $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:list --app other-app $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:list $TEST_APP other-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:list $TEST_APP ''"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"
}

@test "(run:logs) [flags] refuses two different app names" {
  run /bin/bash -c "dokku run:logs $TEST_APP --app other-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku --app other-app run:logs $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:logs --app other-app $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:logs $TEST_APP other-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:logs $TEST_APP ''"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"
}

@test "(run:stop) [flags] refuses two different app names" {
  run /bin/bash -c "dokku run:stop $TEST_APP --app other-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku --app other-app run:stop $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:stop --app other-app $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:stop $TEST_APP other-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:stop $TEST_APP ''"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"
}

@test "(run) [flags] run:list, run:logs and run:stop check the value of every --app" {
  run /bin/bash -c "dokku run:list --app $TEST_APP --app other-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:logs --app $TEST_APP --app other-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:stop --app $TEST_APP --app other-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"

  run /bin/bash -c "dokku run:list $TEST_APP --app ''"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run:logs $TEST_APP --app '' -n abc"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for num"

  run /bin/bash -c "dokku run:stop $TEST_APP --app ''"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --app to have an argument"
}

@test "(run) [flags] run:list, run:logs and run:stop accept the same app name twice" {
  run /bin/bash -c "dokku run:list $TEST_APP --app $TEST_APP --format json"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku --app $TEST_APP run:list $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run:list '' $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku --app $TEST_APP run:logs $TEST_APP -n abc"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for num: must be an integer"

  run /bin/bash -c "dokku --app $TEST_APP run:stop $TEST_APP --container other-app.run.1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Specified app does not match app in container name"

  run /bin/bash -c "dokku run:list '' $TEST_APP other-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Only one app can be specified"
}

@test "(run) [flags] refuses unknown flags" {
  run /bin/bash -c "dokku run --cron-id abc123 $TEST_APP true"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag --cron-id"

  run /bin/bash -c "dokku run:detached --concurrency-policy replace $TEST_APP true"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag --concurrency-policy"
}

@test "(run) [flags] flags of run are read after a leading --app" {
  run /bin/bash -c "dokku --app $TEST_APP run --unknown true"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag --unknown"

  run /bin/bash -c "dokku run $TEST_APP --unknown"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_not_contains "Unknown flag"

  run /bin/bash -c "dokku --app $TEST_APP run -- --unknown"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_not_contains "Unknown flag"

  run /bin/bash -c "dokku --app $TEST_APP run --ttl-seconds abc true"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "--ttl-seconds must be a positive integer"

  run /bin/bash -c "dokku --app $TEST_APP run:detached --ttl-seconds abc true"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "--ttl-seconds must be a positive integer"

  run /bin/bash -c "dokku run -- $TEST_APP true"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag --"
}

@test "(run) [flags] refuses flags without a value" {
  run /bin/bash -c "dokku --app $TEST_APP run --ttl-seconds"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --ttl-seconds to have an argument"

  run /bin/bash -c "dokku --app $TEST_APP run -e '' true"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected -e to have an argument"
}

@test "(run) [args] env values and labels are passed as single arguments" {
  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run -e 'SPACED=a --label=com.example.audit=1' $TEST_APP env | grep -cx -- 'SPACED=a --label=com.example.audit=1'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"

  run /bin/bash -c "dokku --app $TEST_APP run --no-tty -e A=B env | grep -cx A=B"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"

  run /bin/bash -c "dokku run -e '1BAD=x' $TEST_APP true"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid environment variable"

  RUN_CID="$(dokku --label=com.example.leading=1 '--label=com.example.note=hello world' run:detached $TEST_APP sh -c 'sleep 60' --label=com.example.trailing=1)"
  run /bin/bash -c "docker container inspect $RUN_CID --format '{{ index .Config.Labels \"com.example.leading\" }}|{{ index .Config.Labels \"com.example.note\" }}|{{ index .Config.Labels \"com.example.trailing\" }}|{{ index .Config.Labels \"com.dokku.app-name\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1|hello world||$TEST_APP"
  docker container rm -f "$RUN_CID" >/dev/null 2>&1 || true

  run /bin/bash -c "dokku --label=com.dokku.app-name=other-app run $TEST_APP true"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "are reserved"

  run /bin/bash -c "dokku --label-file=/etc/hostname run $TEST_APP true"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "must be specified as --label=KEY=VALUE"
}
