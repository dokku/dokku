#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  stop_retire_timer
}

teardown() {
  global_teardown
  start_retire_timer
}

@test "(scheduler-docker-local) retire keeps image tagged as the app latest" {
  local CUSTOM_TMP=$(mktemp -d "/tmp/${DOKKU_DOMAIN}.XXXXX")
  trap 'popd &>/dev/null || true; rm -rf "$CUSTOM_TMP"' INT TERM

  run create_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:set $TEST_APP wait-to-retire 1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  rmdir "$CUSTOM_TMP"
  cp -r "${BATS_TEST_DIRNAME}/../../tests/apps/python" "$CUSTOM_TMP"
  dockerfile_callback "$TEST_APP" "$CUSTOM_TMP"
  failing_check_callback "$TEST_APP" "$CUSTOM_TMP"

  run git -C "$CUSTOM_TMP" init -b master
  echo "output: $output"
  echo "status: $status"
  assert_success

  run git -C "$CUSTOM_TMP" config user.email "robot@example.com"
  assert_success
  run git -C "$CUSTOM_TMP" config user.name "Test Robot"
  assert_success
  run git -C "$CUSTOM_TMP" remote add target "dokku@$DOKKU_DOMAIN:$TEST_APP"
  assert_success

  run git -C "$CUSTOM_TMP" add .
  echo "output: $output"
  echo "status: $status"
  assert_success

  run git -C "$CUSTOM_TMP" commit -m 'initial commit'
  echo "output: $output"
  echo "status: $status"
  assert_success

  run git -C "$CUSTOM_TMP" push target master:master
  echo "output: $output"
  echo "status: $status"
  assert_failure

  local failed_image
  failed_image="$(docker image inspect "dokku/$TEST_APP:latest" --format '{{.Id}}')"
  [[ -n "$failed_image" ]]

  sleep 3

  run /bin/bash -c "dokku ps:retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "is the current image for $TEST_APP, skipping rm"

  run /bin/bash -c "docker image inspect dokku/$TEST_APP:latest --format '{{.Id}}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$failed_image"

  rm -rf "$CUSTOM_TMP"
}

@test "(scheduler-docker-local) ip file tracks the new container after restart" {
  run create_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  local old_cid
  old_cid="$(<"$DOKKU_ROOT/$TEST_APP/CONTAINER.web.1")"

  run /bin/bash -c "dokku ps:restart $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  local cid ipaddr
  cid="$(<"$DOKKU_ROOT/$TEST_APP/CONTAINER.web.1")"
  [[ "$cid" != "$old_cid" ]]
  ipaddr="$(docker container inspect --format '{{ (index .NetworkSettings.Networks "bridge").IPAddress }}' "$cid")"
  [[ -n "$ipaddr" ]]

  run /bin/bash -c "cat $DOKKU_ROOT/$TEST_APP/IP.web.1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$ipaddr"

  run /bin/bash -c "grep -F 'server $ipaddr:5000' $DOKKU_ROOT/$TEST_APP/nginx.conf"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(scheduler-docker-local) unresolvable web ip fails deploy and keeps old container" {
  run create_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  local old_cid old_ipaddr
  old_cid="$(<"$DOKKU_ROOT/$TEST_APP/CONTAINER.web.1")"
  old_ipaddr="$(<"$DOKKU_ROOT/$TEST_APP/IP.web.1")"

  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '--network none'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:restart $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unable to determine ip address for new container (web.1)" -1
  assert_output_not_contains "Attempting pre-flight checks (web.1)"

  run /bin/bash -c "cat $DOKKU_ROOT/$TEST_APP/CONTAINER.web.1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$old_cid"

  run /bin/bash -c "cat $DOKKU_ROOT/$TEST_APP/IP.web.1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$old_ipaddr"

  run /bin/bash -c "docker container inspect --format '{{.State.Running}}' $old_cid"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"
}

@test "(scheduler-docker-local) unresolvable web ip with skipped checks removes ip file" {
  run create_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:skip $TEST_APP web"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:add --process web $TEST_APP deploy '--network none'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:restart $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "removing recorded ip address (web.1)"

  run /bin/bash -c "test -f $DOKKU_ROOT/$TEST_APP/IP.web.1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(scheduler-docker-local) unresolvable worker ip removes ip file" {
  run create_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:scale $TEST_APP worker=1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "test -s $DOKKU_ROOT/$TEST_APP/IP.worker.1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:add --process worker $TEST_APP deploy '--network none'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:restart $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "removing recorded ip address (worker.1)"

  run /bin/bash -c "test -f $DOKKU_ROOT/$TEST_APP/IP.worker.1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(scheduler-docker-local) scheduler-register-retired uses the default wait when it is not an integer" {
  local dead_containers="$DOKKU_LIB_ROOT/data/scheduler-docker-local/dead-containers"

  run_plugn_trigger scheduler-register-retired "$TEST_APP" test-retired-cid 30s
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "grep -cxE '$TEST_APP test-retired-cid [0-9]+' $dead_containers"
  echo "output: $output"
  echo "status: $status"
  sed -i '/test-retired-cid/d' "$dead_containers"
  assert_success
  assert_output "1"
}

@test "(scheduler-docker-local) [publish] detects options that publish ports" {
  for args in "-p 80:5000" "-p=80:5000" "-p80:5000" "--publish 80:5000" "--publish=80:5000" "-P" "-P=true" "--publish-all" "--publish-all=true"; do
    run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/scheduler-docker-local/internal-functions'; fn-scheduler-docker-local-publishes-ports --init $args"
    echo "args: $args"
    echo "output: $output"
    echo "status: $status"
    assert_success
  done

  for args in "" "-P=false" "--publish-all=false" "--pid=host" "--privileged" "-v /a:/b"; do
    run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/scheduler-docker-local/internal-functions'; fn-scheduler-docker-local-publishes-ports --init $args"
    echo "args: $args"
    echo "output: $output"
    echo "status: $status"
    assert_failure
  done
}

dockerfile_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  mv "$APP_REPO_DIR/dockerfile.Dockerfile" "$APP_REPO_DIR/Dockerfile"
}

failing_check_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  mv "$APP_REPO_DIR/app-failing-check.json" "$APP_REPO_DIR/app.json"
}
