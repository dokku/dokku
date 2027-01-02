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

@test "(docker-options:add) --process scopes option to one process type" {
  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '-p 8080:5000'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:list $TEST_APP --process web --phase deploy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "-p 8080:5000"

  run /bin/bash -c "dokku docker-options:list $TEST_APP --phase deploy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "-p 8080:5000" 0
}

@test "(docker-options:add) multiple --process flags add to each process" {
  run /bin/bash -c "dokku docker-options:add --process web --process worker $TEST_APP deploy '-v /shared:/shared'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:list $TEST_APP --process web --phase deploy"
  echo "output: $output"
  assert_output "-v /shared:/shared"

  run /bin/bash -c "dokku docker-options:list $TEST_APP --process worker --phase deploy"
  echo "output: $output"
  assert_output "-v /shared:/shared"
}

@test "(docker-options:add) without --process keeps default-scope behaviour" {
  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '-v /tmp/shared:/shared'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:list $TEST_APP --phase deploy"
  echo "output: $output"
  assert_output_contains "-v /tmp/shared:/shared"

  run /bin/bash -c "dokku docker-options:report $TEST_APP --docker-options-deploy"
  echo "output: $output"
  assert_output_contains "-v /tmp/shared:/shared"
}

@test "(docker-options:add) rejects --process for non-deploy phases" {
  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP build '--shm-size 256m'"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "deploy phase"

  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP run '--shm-size 256m'"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP build,deploy '--shm-size 256m'"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(docker-options:add) rejects reserved _default_ process name" {
  run /bin/bash -c "dokku docker-options:add --process _default_ $TEST_APP deploy '-v /tmp:/tmp'"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "_default_"
}

@test "(docker-options:add) warns on process types missing from Procfile" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:add --process nonexistent $TEST_APP deploy '-v /tmp:/tmp'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "nonexistent"
}

@test "(docker-options:remove) --process removes from a single process" {
  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '-p 8080:5000'"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:add --process worker $TEST_APP deploy '-p 9000:9000'"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:remove --process web $TEST_APP deploy '-p 8080:5000'"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:list $TEST_APP --process web --phase deploy"
  echo "output: $output"
  assert_output ""

  run /bin/bash -c "dokku docker-options:list $TEST_APP --process worker --phase deploy"
  echo "output: $output"
  assert_output "-p 9000:9000"
}

@test "(docker-options:clear) --process clears only that process" {
  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '-p 8080:5000'"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:add --process worker $TEST_APP deploy '-p 9000:9000'"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:clear --process web $TEST_APP deploy"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:list $TEST_APP --process web --phase deploy"
  echo "output: $output"
  assert_output ""

  run /bin/bash -c "dokku docker-options:list $TEST_APP --process worker --phase deploy"
  echo "output: $output"
  assert_output "-p 9000:9000"
}

@test "(docker-options:list) --phase is required" {
  run /bin/bash -c "dokku docker-options:list $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "phase"
}

@test "(docker-options:report) exposes dynamic per-process keys" {
  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '-p 8080:5000'"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:report $TEST_APP --docker-options-deploy.web"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "-p 8080:5000"

  run /bin/bash -c "dokku docker-options:report $TEST_APP"
  echo "output: $output"
  assert_success
  assert_output_contains "Docker options deploy web"
  assert_output_contains "-p 8080:5000"
}

@test "(docker-options:report) --format json carries process-scoped options" {
  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '-p 8080:5000'"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '-v /logs:/logs'"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:report $TEST_APP --format json"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains '"docker-options-deploy.web"'
  assert_output_contains '"deploy.web"'
  assert_output_contains '"deploy.web-list"'
  assert_output_contains "-p 8080:5000" 3
  assert_output_contains '"docker-options-deploy"'
  assert_output_contains '"deploy"'
  assert_output_contains '"deploy-list"'
  assert_output_contains "-v /logs:/logs" 3
}

@test "(docker-options:report) --format json exposes structured -list keys" {
  run /bin/bash -c "dokku docker-options:add $TEST_APP build --build-arg X=Y --link foo --link bar"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '-p 8080:5000'"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '-v /logs:/logs' '--memory=512m'"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy --label 'com.example.description=my app'"
  echo "output: $output"
  assert_success

  run /bin/bash -c "dokku docker-options:report $TEST_APP --format json | jq -e '.\"build-list\" | length == 3'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:report $TEST_APP --format json | jq -e '.\"deploy-list\" | length == 3'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:report $TEST_APP --format json | jq -e '.\"deploy-list\" | index(\"--memory=512m\") != null'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:report $TEST_APP --format json | jq -e '.\"deploy-list\"[] | select(test(\"my app\"))'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:report $TEST_APP --format json | jq -e '.\"deploy.web-list\"[]'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "-p 8080:5000"

  run /bin/bash -c "dokku docker-options:report $TEST_APP --format json | jq -e 'has(\"docker-options-deploy-list\") | not'"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(docker-options:report) --format json emits empty -list arrays for unset phases" {
  run /bin/bash -c "dokku docker-options:report $TEST_APP --format json | jq -e '.\"build-list\" == [] and .\"deploy-list\" == [] and .\"run-list\" == []'"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(docker-options) clone copies default and per-process options" {
  local CLONE_APP="${TEST_APP}-clone"
  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '-p 8080:5000'"
  assert_success
  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '-v /logs:/logs'"
  assert_success

  run /bin/bash -c "dokku apps:clone --skip-deploy $TEST_APP $CLONE_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:list $CLONE_APP --process web --phase deploy"
  echo "output: $output"
  assert_output "-p 8080:5000"

  run /bin/bash -c "dokku docker-options:list $CLONE_APP --phase deploy"
  echo "output: $output"
  assert_output_contains "-v /logs:/logs"

  dokku --force apps:destroy "$CLONE_APP" || true
}

@test "(docker-options) rename moves default and per-process options" {
  local RENAMED_APP="${TEST_APP}-renamed"
  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '-p 8080:5000'"
  assert_success
  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '-v /logs:/logs'"
  assert_success

  run /bin/bash -c "dokku apps:rename $TEST_APP $RENAMED_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:list $RENAMED_APP --process web --phase deploy"
  assert_output "-p 8080:5000"

  run /bin/bash -c "dokku docker-options:list $RENAMED_APP --phase deploy"
  assert_output_contains "-v /logs:/logs"

  [[ ! -d "/var/lib/dokku/config/docker-options/$TEST_APP" ]]

  TEST_APP="$RENAMED_APP"
}

@test "(docker-options) deploy with web-only port mapping does not break worker" {
  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '-p 8080:5000'"
  echo "output: $output"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP web_worker_callback
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "App container failed to start" 0
  assert_output_contains "all ports are allocated" 0

  run /bin/bash -c "dokku ps:report $TEST_APP --ps-status-web-1"
  echo "output: $output"
  assert_output_contains "running"

  run /bin/bash -c "dokku ps:report $TEST_APP --ps-status-worker-1"
  echo "output: $output"
  assert_output_contains "running"
}

@test "(docker-options:add) concurrent calls for the same app keep every option" {
  run run_concurrently 20 /bin/bash -c 'dokku docker-options:add "$1" deploy "--label=race$2"' _ "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:list $TEST_APP --phase deploy | grep -cx -- '--label=race[0-9]*'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "20"

  run run_concurrently 20 /bin/bash -c 'dokku docker-options:remove "$1" deploy "--label=race$2"' _ "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:list $TEST_APP --phase deploy | grep -cx -- '--label=race[0-9]*'"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

web_worker_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  cat >"$APP_REPO_DIR/Procfile" <<EOF
web: python3 -u web.py
worker: python3 -u worker.py
EOF
}

@test "(docker-options:add) refuses reserved labels and invalid process types" {
  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '--label com.dokku.app-name=other-app'"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "are reserved"

  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '-l=org.label-schema.vendor=other'"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '--label com.example.owner=team'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:list $TEST_APP --process ../$TEST_APP/_default_ --phase deploy"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid process type"

  run /bin/bash -c "dokku docker-options:clear --process ../$TEST_APP/_default_ $TEST_APP deploy"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku docker-options:list $TEST_APP --phase deploy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "--label com.example.owner=team"
}

@test "(docker-options:add) refuses control characters" {
  for option in $'--label a=\'b\nc\'' $'--label a=\'b\tc\'' $'--label a=\'b\rc\''; do
    run dokku docker-options:add "$TEST_APP" deploy "$option"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "docker options must not contain control characters"
  done

  run /bin/bash -c "dokku docker-options:list $TEST_APP --phase deploy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
}

@test "(docker-options) [install] warns about options to change" {
  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '--memory 1g'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "echo \"--label 'example\" >>$DOKKU_LIB_ROOT/config/docker-options/$TEST_APP/_default_.deploy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run env $(dokku_env) "$PLUGIN_ENABLED_PATH/docker-options/install"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Unable to parse a deploy docker option of $TEST_APP: --label"
  assert_output_contains "dokku docker-options:clear $TEST_APP deploy"
  assert_output_contains "example" 0
}

@test "(docker-options:add) host options as non-root" {
  for option in "-v /:/h" "--privileged" "--use-api-socket" "--network host" "--network name=host"; do
    run /bin/bash -c "sudo -u dokku -H dokku docker-options:add $TEST_APP deploy '$option'"
    echo "option: $option"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "option can only be added as root on the Dokku server"
  done

  run /bin/bash -c "sudo -u dokku -H dokku docker-options:add $TEST_APP build '--secret id=a,src=/etc/passwd'"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "The --secret option can only be added as root on the Dokku server"

  for option in "--docker-host tcp://127.0.0.1:2375" "--docker-host=unix:///run/other.sock" "--docker-tls-verify 1" "--builder remote" "--cache-from type=s3,region=us-east-1,bucket=x"; do
    run /bin/bash -c "sudo -u dokku -H dokku docker-options:add $TEST_APP build '$option'"
    echo "option: $option"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "option can only be added as root on the Dokku server"
  done

  run /bin/bash -c "dokku docker-options:report $TEST_APP --docker-options-deploy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "sudo -u dokku -H dokku docker-options:add $TEST_APP deploy '-v /data'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '-v /tmp/host:/h'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '--privileged'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:add $TEST_APP build '--secret id=a,src=/etc/passwd'"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(docker-options) [phase] builder filtering only applies to the build phase" {
  run /bin/bash -c "dokku docker-options:add --process worker $TEST_APP deploy '-v /tmp/rdmtest:/data' '--link rdmtest-db'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  for source_type in dockerfile nixpacks railpack herokuish pack; do
    run_plugin_script docker-options docker-args-process-deploy "$TEST_APP $source_type latest worker 1 </dev/null"
    echo "source type: $source_type"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output_contains "-v /tmp/rdmtest:/data"
    assert_output_contains "--link rdmtest-db"
  done

  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy,run,build '-v /tmp/rdmtest:/shared'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  for trigger in docker-args-deploy docker-args-run; do
    run_plugin_script docker-options "$trigger" "$TEST_APP dockerfile </dev/null"
    echo "trigger: $trigger"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output_contains "-v /tmp/rdmtest:/shared"
  done

  run_plugin_script docker-options docker-args-build "$TEST_APP dockerfile </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "/tmp/rdmtest:/shared"
}

@test "(docker-options) [phase] herokuish builds skip --build-arg" {
  run /bin/bash -c "dokku docker-options:add $TEST_APP build '--build-arg RDMTEST=1' '--memory 1g'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugin_script docker-options docker-args-build "$TEST_APP herokuish </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "--memory 1g"
  assert_output_not_contains "--build-arg"

  run_plugin_script docker-options docker-args-build "$TEST_APP dockerfile </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "--build-arg RDMTEST=1"
}
