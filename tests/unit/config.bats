#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  mkdir -p "${DOKKU_LIB_ROOT}/config/--global"
  [[ -f ${DOKKU_LIB_ROOT}/config/--global/ENV ]] && mv -f ${DOKKU_LIB_ROOT}/config/--global/ENV ${DOKKU_LIB_ROOT}/config/--global/ENV.bak
  sudo -H -u dokku /bin/bash -c "echo 'export global_test=true' > ${DOKKU_LIB_ROOT}/config/--global/ENV"
  create_app
}

teardown() {
  restore_app_config_dir
  destroy_app
  if [[ -f ${DOKKU_LIB_ROOT}/config/--global/ENV.bak ]]; then
    mv -f ${DOKKU_LIB_ROOT}/config/--global/ENV.bak ${DOKKU_LIB_ROOT}/config/--global/ENV
  fi
  global_teardown
}

@test "(config) config:help" {
  run /bin/bash -c "dokku config --help"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage global and app-specific config vars"
  help_output="$output"

  run /bin/bash -c "dokku config:help"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage global and app-specific config vars"
  assert_output "$help_output"
}

@test "(config) config:set --global" {
  run ssh "dokku@$DOKKU_DOMAIN" config:set --global test_var=true test_var2=\"hello world\" test_var3='double\"quotes'
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(config) config:get --global" {
  run ssh "dokku@$DOKKU_DOMAIN" config:set --global test_var=true test_var2=\"hello world\" test_var3=\"with\\nnewline\" test_var4='double\"quotes'
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get --global test_var2"
  echo "output: $output"
  echo "status: $status"
  assert_output 'hello world'
  run /bin/bash -c "dokku config:get --global test_var3"
  echo "output: $output"
  echo "status: $status"
  assert_output 'with\nnewline'
  run /bin/bash -c "dokku config:get --global test_var4 | grep 'double\"quotes'"
  echo "output: $output"
  echo "status: $status"
  assert_output 'double"quotes'
}

@test "(config) config:unset --global" {
  run ssh "dokku@$DOKKU_DOMAIN" config:set --global test_var=true test_var2=\"hello world\"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get --global test_var"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:unset --global test_var"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get --global test_var"
  echo "output: $output"
  echo "status: $status"
  assert_output_not_exists
}

@test "(config) config:import stdin" {
  run /bin/bash -c "dokku config:set $TEST_APP first_key=first_value"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "echo 'second_key=second_value' | dokku config:import $TEST_APP -"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "first_value"
  run /bin/bash -c "dokku config:get $TEST_APP second_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "second_value"

  run /bin/bash -c "echo 'test_var=TESTING2' | dokku config:import $TEST_APP -"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "first_value"
  run /bin/bash -c "dokku config:get $TEST_APP second_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "second_value"
  run /bin/bash -c "dokku config:get $TEST_APP test_var"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "TESTING2"

  run /bin/bash -c "echo 'test_var=TESTING3' | dokku config:import --replace $TEST_APP -"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  run /bin/bash -c "dokku config:get $TEST_APP second_key"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  run /bin/bash -c "dokku config:get $TEST_APP test_var"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "TESTING3"
}

@test "(config) config:import file" {
  local TMP_FILE=$(mktemp "/tmp/config-import.XXXXX")
  trap 'popd &>/dev/null || true; rm -rf "$TMP"' INT TERM

  run /bin/bash -c "dokku config:set $TEST_APP first_key=first_value"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "echo 'second_key=second_value' > $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:import $TEST_APP $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "chown dokku:dokku $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:import $TEST_APP $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "first_value"
  run /bin/bash -c "dokku config:get $TEST_APP second_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "second_value"
  run /bin/bash -c "rm -f $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "echo 'test_var=TESTING2' > $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "chown dokku:dokku $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:import $TEST_APP $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "first_value"
  run /bin/bash -c "dokku config:get $TEST_APP second_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "second_value"
  run /bin/bash -c "dokku config:get $TEST_APP test_var"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "TESTING2"
  run /bin/bash -c "rm -f $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "echo 'test_var=TESTING3' > $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "chown dokku:dokku $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:import --replace $TEST_APP $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  run /bin/bash -c "dokku config:get $TEST_APP second_key"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  run /bin/bash -c "dokku config:get $TEST_APP test_var"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "TESTING3"
  run /bin/bash -c "rm -f $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(config) config:import file json" {
  local TMP_FILE=$(mktemp "/tmp/config-import.XXXXX")
  trap 'popd &>/dev/null || true; rm -rf "$TMP"' INT TERM

  run /bin/bash -c "dokku config:set $TEST_APP first_key=first_value"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "echo '{\"second_key\": \"second_value\"}' > $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:import --format json $TEST_APP $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "chown dokku:dokku $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:import --format json $TEST_APP $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "first_value"
  run /bin/bash -c "dokku config:get $TEST_APP second_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "second_value"
  run /bin/bash -c "rm -f $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "echo '{\"test_var\": \"TESTING2\"}' > $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "chown dokku:dokku $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:import --format json $TEST_APP $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "first_value"
  run /bin/bash -c "dokku config:get $TEST_APP second_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "second_value"
  run /bin/bash -c "dokku config:get $TEST_APP test_var"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "TESTING2"
  run /bin/bash -c "rm -f $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "echo '{\"test_var\": \"TESTING3\"}' > $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "chown dokku:dokku $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:import --replace --format json $TEST_APP $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  run /bin/bash -c "dokku config:get $TEST_APP second_key"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  run /bin/bash -c "dokku config:get $TEST_APP test_var"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "TESTING3"
  run /bin/bash -c "rm -f $TMP_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(config) config:set/get" {
  run ssh "dokku@$DOKKU_DOMAIN" config:set $TEST_APP test_var1=true test_var2=\"hello world\" test_var3='double\"quotes'
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_output " !     At least one env pair must be given"
  assert_failure

  run /bin/bash -c "dokku config:get $TEST_APP test_var1 | grep true"
  echo "output: $output"
  echo "status: $status"
  assert_output "true"
  run /bin/bash -c "dokku config:get $TEST_APP test_var2 | grep 'hello world'"
  echo "output: $output"
  echo "status: $status"
  assert_output "hello world"
  run /bin/bash -c "dokku config:get $TEST_APP test_var3 | grep 'double\"quotes'"
  echo "output: $output"
  echo "status: $status"
  assert_output 'double"quotes'
}

@test "(config) config:set/get (with --app)" {
  run /bin/bash -c "dokku --app $TEST_APP config:set test_var1=true test_var2=\"hello world\""
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku --app $TEST_APP config:set"
  echo "output: $output"
  echo "status: $status"
  assert_output " !     At least one env pair must be given"
  assert_failure

  run /bin/bash -c "dokku --app $TEST_APP config:get test_var1 | grep true"
  echo "output: $output"
  echo "status: $status"
  assert_output "true"
  run /bin/bash -c "dokku --app $TEST_APP config:get test_var2 | grep 'hello world'"
  echo "output: $output"
  echo "status: $status"
  assert_output "hello world"
}

@test "(config) config:set --encoded preserves decoded bytes" {
  local encoded_echo encoded_printf encoded_echo_n encoded_cat tmpfile
  encoded_echo="$(echo "myvalue" | base64 -w 0)"
  encoded_printf="$(printf '%s' "myvalue" | base64 -w 0)"
  encoded_echo_n="$(echo -n "myvalue" | base64 -w 0)"
  tmpfile="$(mktemp)"
  printf 'filecontent' >"$tmpfile"
  encoded_cat="$(cat "$tmpfile" | base64 -w 0)"
  rm -f "$tmpfile"

  run /bin/bash -c "dokku config:set --encoded --no-restart $TEST_APP test_echo=$encoded_echo"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:get $TEST_APP test_echo | wc -c"
  echo "output: $output"
  echo "status: $status"
  assert_output "9"

  run /bin/bash -c "dokku config:set --encoded --no-restart $TEST_APP test_printf=$encoded_printf"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:get $TEST_APP test_printf | wc -c"
  echo "output: $output"
  echo "status: $status"
  assert_output "8"

  run /bin/bash -c "dokku config:set --encoded --no-restart $TEST_APP test_echo_n=$encoded_echo_n"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:get $TEST_APP test_echo_n | wc -c"
  echo "output: $output"
  echo "status: $status"
  assert_output "8"

  run /bin/bash -c "dokku config:set --encoded --no-restart $TEST_APP test_cat=$encoded_cat"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:get $TEST_APP test_cat | wc -c"
  echo "output: $output"
  echo "status: $status"
  assert_output "12"
}

@test "(config) config:clear" {
  run ssh "dokku@$DOKKU_DOMAIN" config:set $TEST_APP test_var=true test_var2=\"hello world\" test_var3=\"with\\nnewline\"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:clear $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP test_var"
  echo "output: $output"
  echo "status: $status"
  assert_output_not_exists
}

@test "(config) config:unset" {
  run ssh "dokku@$DOKKU_DOMAIN" config:set $TEST_APP test_var=true test_var2=\"hello world\" test_var3=\"with\\nnewline\"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP test_var"
  echo "output: $output"
  echo "status: $status"
  assert_output "true"
  run /bin/bash -c "dokku config:unset $TEST_APP test_var"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP test_var"
  echo "output: $output"
  echo "status: $status"
  assert_output_not_exists
  run /bin/bash -c "dokku config:get $TEST_APP test_var3"
  echo "output: $output"
  echo "status: $status"
  assert_output 'with\nnewline'
  run /bin/bash -c "dokku config:unset $TEST_APP test_var3"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "dokku config:get $TEST_APP test_var3"
  echo "output: $output"
  echo "status: $status"
  assert_output_not_exists
  run /bin/bash -c "dokku config:unset $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_output " !     At least one key must be given"
  assert_failure
}

@test "(config) global config (herokuish)" {
  run /bin/bash -c "dokku config:set --global HASURA_GRAPHQL_JWT_SECRET='{ \"type\": \"HS256\", \"key\": \"347a4efd2dbb6b91aebf38db5dcf2c4e\" }'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --global VAR='\$123*&456$'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run $TEST_APP env | grep -E '^HASURA_GRAPHQL_JWT_SECRET='"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains '{ "type": "HS256", "key": "347a4efd2dbb6b91aebf38db5dcf2c4e" }'

  run /bin/bash -c "dokku run $TEST_APP env | grep -E '^VAR='"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains '123*&456$'

  run /bin/bash -c "dokku run $TEST_APP env | grep -E '^global_test=true'"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(config) global config (dockerfile)" {
  run deploy_app dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku run $TEST_APP env"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "global_test=true"
}

@test "(config) config:show" {
  run /bin/bash -c "dokku --app $TEST_APP config:set zKey=true bKey=true BKEY=true aKey=true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku --app $TEST_APP config:show"
  echo "output: $output"
  echo "status: $status"
  assert_output "=====> $TEST_APP env vars"$'\nBKEY:  true\naKey:  true\nbKey:  true\nzKey:  true'
}

@test "(config) config:export" {
  run /bin/bash -c "dokku --app $TEST_APP config:set zKey=true bKey=true BKEY=true aKey=true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:export --format docker-args $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_output "--env=BKEY='true' --env=aKey='true' --env=bKey='true' --env=zKey='true'"

  run /bin/bash -c "dokku config:export --format shell $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_output "BKEY='true' aKey='true' bKey='true' zKey='true' "

  run /bin/bash -c "dokku config:export --format json $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_output '{"BKEY":"true","aKey":"true","bKey":"true","zKey":"true"}'

  run /bin/bash -c "dokku config:export --format json-list $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_output '[{"name":"BKEY","value":"true"},{"name":"aKey","value":"true"},{"name":"bKey","value":"true"},{"name":"zKey","value":"true"}]'
}

@test "(config) install migrates a pre-0.38 ENV file before plugins read it" {
  # The checks plugin installs before the config plugin, so before this was
  # fixed it read the not-yet-relocated ENV file, found nothing, and migrated
  # DOKKU_CHECKS_SKIPPED to the checks property silently doing nothing.
  run /bin/bash -c "sudo rm -f ${DOKKU_LIB_ROOT}/config/config/$TEST_APP/env-migrated ${DOKKU_LIB_ROOT}/config/checks/$TEST_APP/skipped ${DOKKU_LIB_ROOT}/config/checks/--global/config-migrations"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "echo 'export DOKKU_CHECKS_SKIPPED=worker' | sudo tee $DOKKU_ROOT/$TEST_APP/ENV && sudo chown dokku:dokku $DOKKU_ROOT/$TEST_APP/ENV"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku plugin:install --core"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "worker"

  run /bin/bash -c "dokku config:show $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "DOKKU_CHECKS_SKIPPED" 0

  run /bin/bash -c "test -f $DOKKU_ROOT/$TEST_APP/ENV"
  echo "status: $status"
  assert_failure
}

@test "(config) config-migrate-env preserves a stale ENV file without importing it" {
  # drain once so the migration is on record, which is the state releases 0.38.0
  # through 0.38.25 left behind alongside the ENV file staged below
  run_plugn_trigger config-migrate-env
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --no-restart $TEST_APP KEEP=new"
  echo "output: $output"
  echo "status: $status"
  assert_success

  stage_stale_env "KEEP=old" "RESURRECTED=yes"

  run_plugn_trigger config-migrate-env
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "the current config takes precedence for KEEP RESURRECTED"
  assert_output_contains "$DOKKU_ROOT/$TEST_APP/ENV.migrated"
  assert_output_contains "then delete it"

  run /bin/bash -c "dokku config:get $TEST_APP KEEP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "new"

  run /bin/bash -c "dokku config:get $TEST_APP RESURRECTED"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "test -f $DOKKU_ROOT/$TEST_APP/ENV"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "sudo cat $DOKKU_ROOT/$TEST_APP/ENV.migrated"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "RESURRECTED"

  run /bin/bash -c "sudo rm -f $DOKKU_ROOT/$TEST_APP/ENV.migrated"
  echo "status: $status"
  assert_success
}

@test "(config) install reports a stale ENV file it did not import" {
  # the apps plugin installs before config and drains through a captured
  # trigger, so the report only reaches the operator if that stderr is streamed
  run_plugn_trigger config-migrate-env
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --no-restart $TEST_APP KEEP=new"
  echo "output: $output"
  echo "status: $status"
  assert_success

  stage_stale_env "KEEP=old"

  run /bin/bash -c "dokku plugin:install --core"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "$DOKKU_ROOT/$TEST_APP/ENV.migrated"

  run /bin/bash -c "dokku config:get $TEST_APP KEEP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "new"

  run /bin/bash -c "sudo rm -f $DOKKU_ROOT/$TEST_APP/ENV.migrated"
  echo "status: $status"
  assert_success
}

@test "(config:set) fails when the config file cannot be written" {
  run /bin/bash -c "dokku config:set --no-restart $TEST_APP first_key=first_value"
  echo "output: $output"
  echo "status: $status"
  assert_success

  block_app_config_dir

  run /bin/bash -c "dokku config:set --no-restart $TEST_APP second_key=second_value"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unable to write config vars"

  restore_app_config_dir

  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "first_value"

  run /bin/bash -c "dokku config:get $TEST_APP second_key"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(config:unset) fails when the config file cannot be written" {
  run /bin/bash -c "dokku config:set --no-restart $TEST_APP first_key=first_value"
  echo "output: $output"
  echo "status: $status"
  assert_success

  block_app_config_dir

  run /bin/bash -c "dokku config:unset --no-restart $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unable to write config vars"

  restore_app_config_dir

  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "first_value"
}

@test "(config:clear) fails when the config file cannot be written" {
  run /bin/bash -c "dokku config:set --no-restart $TEST_APP first_key=first_value"
  echo "output: $output"
  echo "status: $status"
  assert_success

  block_app_config_dir

  run /bin/bash -c "dokku config:clear --no-restart $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unable to write config vars"

  restore_app_config_dir

  run /bin/bash -c "dokku config:get $TEST_APP first_key"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "first_value"
}

@test "(config) config-unset plugin trigger reports a failure" {
  run_plugn_trigger config-unset "$TEST_APP" invalid-key false
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid key name"
}

@test "(config:set) concurrent calls for the same app keep every key" {
  run run_concurrently 20 /bin/bash -c 'dokku config:set --no-restart "$1" "RACE_KEY_$2=value"' _ "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:keys $TEST_APP | grep -cx 'RACE_KEY_[0-9]*'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "20"

  run run_concurrently 20 /bin/bash -c 'dokku config:unset --no-restart "$1" "RACE_KEY_$2"' _ "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:keys $TEST_APP | grep -cx 'RACE_KEY_[0-9]*'"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

@test "(config:set) --replace unsets keys not given" {
  run /bin/bash -c "dokku config:set --no-restart $TEST_APP FIRST_KEY=1 SECOND_KEY=2"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --no-restart --replace $TEST_APP SECOND_KEY=20 THIRD_KEY=3"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Unsetting FIRST_KEY"

  run /bin/bash -c "dokku config:get $TEST_APP FIRST_KEY"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku config:get $TEST_APP SECOND_KEY"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "20"

  run /bin/bash -c "dokku config:get $TEST_APP THIRD_KEY"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "3"
}

@test "(config:set) --replace --global replaces the global environment" {
  run /bin/bash -c "dokku config:set --global --replace REPLACED_GLOBAL=true"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Unsetting global_test"

  run /bin/bash -c "dokku config:keys --global"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "REPLACED_GLOBAL"
}

@test "(config:set) --replace requires a pair" {
  run /bin/bash -c "dokku config:set --replace $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "At least one env pair must be given"
}

@test "(config:set) --replace keeps dokku-managed keys" {
  run /bin/bash -c "dokku domains:disable $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --no-restart $TEST_APP GIT_REV=abc OLD_KEY=old"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --no-restart --replace $TEST_APP NEW_KEY=new"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Keeping dokku-managed config var GIT_REV"
  assert_output_contains "Keeping dokku-managed config var NO_VHOST" 0
  assert_output_contains "Unsetting OLD_KEY"

  run /bin/bash -c "dokku config:get $TEST_APP GIT_REV"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "abc"

  run /bin/bash -c "dokku config:get $TEST_APP OLD_KEY"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku domains:report $TEST_APP --domains-app-enabled"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run /bin/bash -c "dokku config:set --no-restart --replace $TEST_APP NEW_KEY=new GIT_REV=xyz"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:get $TEST_APP GIT_REV"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "xyz"
}

@test "(config:set) --replace keeps a custom rev env var" {
  run /bin/bash -c "dokku git:set $TEST_APP rev-env-var MY_REV"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --no-restart $TEST_APP MY_REV=def GIT_REV=abc"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --no-restart --replace $TEST_APP NEW_KEY=new"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:get $TEST_APP MY_REV"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "def"

  run /bin/bash -c "dokku config:get $TEST_APP GIT_REV"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(config:set) --replace skips the restart when nothing changes" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --replace $TEST_APP REPLACE_KEY=1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Restarting app $TEST_APP"

  run /bin/bash -c "dokku config:set --replace $TEST_APP REPLACE_KEY=1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "No changes to config vars"
  assert_output_not_contains "Restarting app"

  run /bin/bash -c "dokku config:set --replace $TEST_APP REPLACE_KEY=2"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Restarting app $TEST_APP"

  run /bin/bash -c "echo 'REPLACE_KEY=2' | dokku config:import --replace $TEST_APP -"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "No changes to config vars"
  assert_output_not_contains "Restarting app"
}

@test "(config:import) file outside the app directory as non-root" {
  local IMPORT_FILE
  IMPORT_FILE="$(mktemp "/tmp/config-import.XXXXXX")"
  echo "IMPORT_KEY=import-value" >"$IMPORT_FILE"
  chown dokku:dokku "$IMPORT_FILE"
  chmod 644 "$IMPORT_FILE"

  run /bin/bash -c "sudo -u dokku -H dokku config:import $TEST_APP $IMPORT_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "File paths must be within the app directory, pass the contents on stdin instead"

  run /bin/bash -c "sudo -u dokku -H dokku config:import --format json $TEST_APP $IMPORT_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "File paths must be within the app directory, pass the contents on stdin instead"

  run /bin/bash -c "dokku config:get $TEST_APP IMPORT_KEY"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku config:import $TEST_APP $IMPORT_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:get $TEST_APP IMPORT_KEY"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "import-value"
  rm -f "$IMPORT_FILE"
}

@test "(config:import) file within the app directory as non-root" {
  echo "IMPORT_KEY=import-value" >"$DOKKU_ROOT/$TEST_APP/import.env"
  chown dokku:dokku "$DOKKU_ROOT/$TEST_APP/import.env"
  chmod 644 "$DOKKU_ROOT/$TEST_APP/import.env"

  run /bin/bash -c "sudo -u dokku -H dokku config:import $TEST_APP $DOKKU_ROOT/$TEST_APP/import.env"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:get $TEST_APP IMPORT_KEY"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "import-value"
}

@test "(config:import) symlink in the app directory" {
  local IMPORT_FILE
  IMPORT_FILE="$(mktemp "/tmp/config-import.XXXXXX")"
  echo "IMPORT_KEY=import-value" >"$IMPORT_FILE"
  chown dokku:dokku "$IMPORT_FILE"
  chmod 644 "$IMPORT_FILE"
  ln -s "$IMPORT_FILE" "$DOKKU_ROOT/$TEST_APP/link.env"

  run /bin/bash -c "sudo -u dokku -H dokku config:import $TEST_APP $DOKKU_ROOT/$TEST_APP/link.env"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "File paths must be within the app directory, pass the contents on stdin instead"

  run /bin/bash -c "sudo -u dokku -H dokku config:import $TEST_APP $DOKKU_ROOT/$TEST_APP/../$TEST_APP/link.env"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "File paths must be within the app directory, pass the contents on stdin instead"

  run /bin/bash -c "dokku config:get $TEST_APP IMPORT_KEY"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  rm -f "$IMPORT_FILE"
}

@test "(config:import) stdin as non-root" {
  run /bin/bash -c "echo 'IMPORT_KEY=import-value' | sudo -u dokku -H dokku config:import $TEST_APP -"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:get $TEST_APP IMPORT_KEY"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "import-value"
}

@test "(config:import) global file path as non-root" {
  echo "IMPORT_KEY=import-value" >"$DOKKU_ROOT/$TEST_APP/import.env"
  chown dokku:dokku "$DOKKU_ROOT/$TEST_APP/import.env"
  chmod 644 "$DOKKU_ROOT/$TEST_APP/import.env"

  run /bin/bash -c "sudo -u dokku -H dokku config:import --global $DOKKU_ROOT/$TEST_APP/import.env"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "File paths must be within the app directory, pass the contents on stdin instead"

  run /bin/bash -c "dokku config:get --global IMPORT_KEY"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(config:import) source file is unchanged" {
  local IMPORT_FILE
  IMPORT_FILE="$(mktemp "/tmp/config-import.XXXXXX")"
  printf 'IMPORT_KEY=import-value\nnot a valid line\n1INVALID=value\n' >"$IMPORT_FILE"
  chown dokku:dokku "$IMPORT_FILE"
  chmod 644 "$IMPORT_FILE"
  local CHECKSUM
  CHECKSUM="$(sha256sum "$IMPORT_FILE")"

  run /bin/bash -c "dokku config:import $TEST_APP $IMPORT_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:get $TEST_APP IMPORT_KEY"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "import-value"

  run /bin/bash -c "sha256sum $IMPORT_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$CHECKSUM"
  rm -f "$IMPORT_FILE"
}

block_app_config_dir() {
  declare desc="makes the app config directory unwritable for the dokku user"

  run /bin/bash -c "sudo chown root:root ${DOKKU_LIB_ROOT}/config/$TEST_APP && sudo chmod 0555 ${DOKKU_LIB_ROOT}/config/$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

restore_app_config_dir() {
  declare desc="hands the app config directory back to the dokku user"

  if [[ ! -d "${DOKKU_LIB_ROOT}/config/$TEST_APP" ]]; then
    return 0
  fi

  sudo chmod 0755 "${DOKKU_LIB_ROOT}/config/$TEST_APP"
  sudo chown -R dokku:dokku "${DOKKU_LIB_ROOT}/config/$TEST_APP"
}

stage_stale_env() {
  declare desc="writes a legacy ENV file at the pre-0.38 path for the test app"

  local contents=""
  for pair in "$@"; do
    contents+="export $pair\n"
  done

  run /bin/bash -c "printf '$contents' | sudo tee $DOKKU_ROOT/$TEST_APP/ENV && sudo chown dokku:dokku $DOKKU_ROOT/$TEST_APP/ENV"
  echo "output: $output"
  echo "status: $status"
  assert_success
}
