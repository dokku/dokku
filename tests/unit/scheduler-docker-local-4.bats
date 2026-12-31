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

@test "(scheduler-docker-local) scheduler-register-retired registers a container with an alternate tags label that is not json" {
  local data_dir="$DOKKU_LIB_ROOT/data/scheduler-docker-local"
  local cid
  cid="$(docker container create --label com.dokku.docker-image-labeler/alternate-tags=not-json busybox true)"

  run_plugn_trigger scheduler-register-retired "$TEST_APP" "$cid" 600
  docker container rm "$cid"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "grep -cxE '$TEST_APP $cid [0-9]+' $data_dir/dead-containers"
  echo "output: $output"
  echo "status: $status"
  sed -i "/^$TEST_APP /d" "$data_dir/dead-containers" "$data_dir/dead-images"
  assert_success
  assert_output "1"
}

@test "(scheduler-docker-local) a new container that fails its checks is always stopped" {
  local failed_containers="$DOKKU_LIB_ROOT/data/scheduler-docker-local/$TEST_APP/failed-containers"

  # the container can't be registered for removal
  run kill_new_container "$DOKKU_LIB_ROOT"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Unable to schedule the removal of the new container (web.1)"
  assert_output_contains "state: exited no"

  run /bin/bash -c "grep -cxE '[0-9a-f]{64} web.1' $failed_containers"
  echo "output: $output"
  echo "status: $status"
  rm -rf "$(dirname "$failed_containers")"
  assert_success
  assert_output "1"

  # the client has disconnected
  run kill_new_container "$DOKKU_LIB_ROOT" disconnected
  echo "output: $output"
  echo "status: $status"
  rm -rf "$(dirname "$failed_containers")"
  assert_success
  assert_output_contains "state: exited no"

  # nothing can be recorded about the container
  run kill_new_container /dev/null
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "state: exited no"
}

@test "(scheduler-docker-local) a new container is stopped once, with exit code 1" {
  for signal in "" INT TERM; do
    run kill_new_calls "$signal"
    echo "signal: $signal"
    echo "output: $output"
    echo "status: $status"
    assert_exit_status 1
    assert_output "register inspect update stop kill"
  done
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

kill_new_container() {
  declare desc="ends a deploy of a new container while plugin triggers fail, and prints the state and restart policy of the container"
  declare LIB_ROOT="$1" CLIENT="$2"
  local cid output
  cid="$(docker container run --detach --init --restart=on-failure:10 busybox sleep 600)"

  output="$(mktemp -u "/tmp/${DOKKU_DOMAIN}.XXXXX")"
  mkfifo "$output"
  if [[ "$CLIENT" == "disconnected" ]]; then
    true <"$output" &
  else
    cat "$output" &
  fi

  {
    sudo -u dokku env $(dokku_env) DOCKER_BIN=docker DOKKU_LIB_ROOT="$LIB_ROOT" /bin/bash -c '
      source "$PLUGIN_AVAILABLE_PATH/scheduler-docker-local/internal-functions"
      plugn() { sleep 1; return 1; }
      trap "fn-scheduler-docker-local-kill-new $1 $2 web 1" EXIT
      exit 1
    ' _ "$TEST_APP" "$cid"
  } &>"$output" || true
  wait
  rm -f "$output"

  echo "state: $(docker container inspect --format '{{.State.Status}} {{.HostConfig.RestartPolicy.Name}}' "$cid")"
  docker container rm --force "$cid" >/dev/null
}

kill_new_calls() {
  declare desc="ends a deploy of a new container, optionally with a signal, and prints the calls made for the container"
  declare SIGNAL="$1"
  local calls exit_code=0
  calls="$(mktemp -d "/tmp/${DOKKU_DOMAIN}.XXXXX")"
  chown dokku:dokku "$calls"

  sudo -u dokku env $(dokku_env) DOCKER_BIN=docker DOKKU_LIB_ROOT="$calls" /bin/bash -c '
    source "$PLUGIN_AVAILABLE_PATH/scheduler-docker-local/internal-functions"
    plugn() { echo register >>"$DOKKU_LIB_ROOT/calls"; }
    docker() {
      echo "$2" >>"$DOKKU_LIB_ROOT/calls"
      [[ "$2" != "kill" ]]
    }
    trap "fn-scheduler-docker-local-kill-new app cid web 1" INT TERM EXIT
    [[ -n "$1" ]] && kill -s "$1" $$
    exit 2
  ' _ "$SIGNAL" || exit_code="$?"

  paste -sd " " "$calls/calls"
  rm -rf "$calls"
  return "$exit_code"
}
