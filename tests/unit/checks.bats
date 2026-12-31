#!/usr/bin/env bats

load test_helper

#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
}

teardown() {
  dokku checks:set --global wait-to-retire >/dev/null 2>&1 || true
  destroy_app
  global_teardown
}

@test "(checks:report) info-flag works before deploy" {
  run /bin/bash -c "dokku checks:report $TEST_APP --checks-wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:set $TEST_APP wait-to-retire 30"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "30"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-invalid-flag"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid flag passed"
}

@test "(checks:report) --global --format json" {
  run /bin/bash -c "dokku checks:set --global wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report --global --format json | jq -e ."
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report --global --format json | jq -r '.\"global-wait-to-retire\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku checks:report --global --format json | jq -r '.\"computed-wait-to-retire\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "60"

  run /bin/bash -c "dokku checks:set --global wait-to-retire 90"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report --global --format json | jq -r '.\"global-wait-to-retire\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "90"

  run /bin/bash -c "dokku checks:report --global --format json | jq -r '.\"computed-wait-to-retire\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "90"

  run /bin/bash -c "dokku checks:report --global"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "global checks information"

  run /bin/bash -c "dokku checks:set --global wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report --global --checks-global-wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku checks:report --global --checks-computed-wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "60"
}

@test "(checks) checks:help" {
  run /bin/bash -c "dokku checks"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage zero-downtime settings"
  help_output="$output"

  run /bin/bash -c "dokku checks:help"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage zero-downtime settings"
  assert_output "$help_output"
}

@test "(checks) checks:disable" {
  run /bin/bash -c "dokku checks:disable $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "_all_"
}

@test "(checks) checks:disable -> checks:enable" {
  run /bin/bash -c "dokku checks:disable $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "_all_"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "none"

  run /bin/bash -c "dokku checks:enable $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "none"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "none"
}

@test "(checks) checks:disable -> checks:skip" {
  run /bin/bash -c "dokku checks:disable $TEST_APP web,worker,urgentworker,notifications"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "web,worker,urgentworker,notifications"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "none"

  run /bin/bash -c "dokku checks:skip $TEST_APP urgentworker,worker"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "urgentworker,worker"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "web,notifications"
}

@test "(checks) checks:skip" {
  run /bin/bash -c "dokku checks:skip $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "_all_"
}

@test "(checks) checks:skip -> checks:enable" {
  run /bin/bash -c "dokku checks:skip $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "_all_"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "none"

  run /bin/bash -c "dokku checks:enable $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "none"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "none"
}

@test "(checks) checks:skip -> checks:disable" {
  run /bin/bash -c "dokku checks:skip $TEST_APP web,worker,urgentworker,notifications"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "web,worker,urgentworker,notifications"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "none"

  run /bin/bash -c "dokku checks:disable $TEST_APP urgentworker,worker"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "urgentworker,worker"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "web,notifications"
}

@test "(checks) changing a process type keeps others with a similar name" {
  run /bin/bash -c "dokku checks:disable $TEST_APP web,web-admin"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:enable $TEST_APP web"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "web-admin"

  run /bin/bash -c "dokku checks:enable $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:skip $TEST_APP web,web-admin"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:disable $TEST_APP web"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "web-admin"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "web"
}

@test "(checks:disable) single process types cannot be changed while all are disabled" {
  run /bin/bash -c "dokku checks:disable $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:enable $TEST_APP web"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Zero downtime is disabled for all processes of $TEST_APP, run 'dokku checks:enable $TEST_APP' before changing single processes"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "_all_"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "none"

  run /bin/bash -c "dokku checks:skip $TEST_APP web"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Zero downtime is disabled for all processes of $TEST_APP, run 'dokku checks:enable $TEST_APP' before changing single processes"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "_all_"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "none"

  run /bin/bash -c "dokku checks:disable $TEST_APP web"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Zero downtime is disabled for all processes of $TEST_APP, run 'dokku checks:enable $TEST_APP' before changing single processes"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "_all_"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "none"
}

@test "(checks:skip) single process types cannot be changed while all are skipped" {
  run /bin/bash -c "dokku checks:skip $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:enable $TEST_APP web"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Zero downtime checks are skipped for all processes of $TEST_APP, run 'dokku checks:enable $TEST_APP' before changing single processes"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "_all_"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "none"

  run /bin/bash -c "dokku checks:skip $TEST_APP web"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Zero downtime checks are skipped for all processes of $TEST_APP, run 'dokku checks:enable $TEST_APP' before changing single processes"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "_all_"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "none"

  run /bin/bash -c "dokku checks:disable $TEST_APP web"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Zero downtime checks are skipped for all processes of $TEST_APP, run 'dokku checks:enable $TEST_APP' before changing single processes"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "_all_"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "none"
}

@test "(checks) checks:run" {
  run /bin/bash -c "dokku ps:scale $TEST_APP worker=1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" fixed_port_callback
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:run $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "All checks successful (web.1)"
  assert_output_contains "All checks successful (worker.1)"

  run /bin/bash -c "dokku checks:run $TEST_APP web"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:run $TEST_APP web,worker"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:run $TEST_APP worker.1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:run $TEST_APP web2"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku checks:run $TEST_APP web.2"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  # a web process with only udp port mappings
  run /bin/bash -c "dokku ports:set $TEST_APP udp:53:53"
  echo "output: $output"
  echo "status: $status"
  assert_success

  rm -f "$DOKKU_ROOT/$TEST_APP/PORT.web.1"
  run /bin/bash -c "dokku checks:run $TEST_APP web.1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "All checks successful (web.1)"

  # a failure is only reported
  local container_state
  container_state="$(web_container_state)"
  echo '{"healthchecks": {"web": [{"name": "failing check", "type": "startup", "command": ["false"], "attempts": 1}]}}' >"$DOKKU_LIB_ROOT/data/app-json/$TEST_APP/app.json"
  run /bin/bash -c "dokku checks:run $TEST_APP web.1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "failed checks (web.1)"

  run web_container_state
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$container_state"
  assert_output_contains "true"

  # the port of an earlier deploy is not kept
  echo 7000 >"$DOKKU_ROOT/$TEST_APP/PORT.web.1"
  chown dokku:dokku "$DOKKU_ROOT/$TEST_APP/PORT.web.1"
  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "stat -c '%s' $DOKKU_ROOT/$TEST_APP/PORT.web.1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"

  # a deploy still stops a new container that fails its checks
  container_state="$(web_container_state)"
  run /bin/bash -c "dokku app-json:set $TEST_APP appjson-path app-failing-check.json"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "failed checks (web.1)" -1

  run /bin/bash -c "docker container ls --all --filter name=$TEST_APP.web.1.upcoming --format '{{.State}}' | sort -u"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "exited"

  run web_container_state
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$container_state"
}

@test "(checks:run) uses the port the container was deployed with" {
  run /bin/bash -c "dokku ports:set $TEST_APP http:80:5000 http:81:6000"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run checks_container_port web 1
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "5000"

  run checks_container_port worker 1
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  echo 7000 >"$DOKKU_ROOT/$TEST_APP/PORT.web.1"
  run checks_container_port web 1
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "7000"

  : >"$DOKKU_ROOT/$TEST_APP/PORT.web.1"
  run checks_container_port web 1
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  rm -f "$DOKKU_ROOT/$TEST_APP/PORT.web.1"
  run /bin/bash -c "dokku ports:set $TEST_APP udp:53:53"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run checks_container_port web 1
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
}

@test "(checks) checks:disable -> app start with missing containers" {
  run /bin/bash -c "dokku ps:scale $TEST_APP worker=1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:disable $TEST_APP worker"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:stop $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku cleanup"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:start $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(checks) checks:templated" {
  run /bin/bash -c "dokku config:set $TEST_APP HEALTHCHECK_ENDPOINT=/healthcheck"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app nodejs-express dokku@$DOKKU_DOMAIN:$TEST_APP template_checks_file
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "/healthcheck"
  assert_success
}

@test "(checks) listening checks" {
  if [[ "$TERM_PROGRAM" == "vscode" ]]; then
    skip "environment must be running in the host namespace"
  fi

  run /bin/bash -c "dokku config:set $TEST_APP ALT_PORT=5001"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Failure in name='port listening check': container listening on expected IPv4 interface with an unexpected port: expected=5000 actual=5001"
  assert_output_contains "Running healthcheck name='port listening check' attempts=3 port=5000 retries=2 timeout=5 type='listening' wait=5"
}

@test "(checks:disable) concurrent calls for the same app keep every process type" {
  run run_concurrently 20 /bin/bash -c 'dokku checks:disable "$1" "worker$2"' _ "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list | tr ',' '\n' | grep -cx 'worker[0-9]*'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "20"

  run run_concurrently 20 /bin/bash -c 'dokku checks:enable "$1" "worker$2"' _ "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-disabled-list | tr ',' '\n' | grep -cx 'worker[0-9]*'"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

@test "(checks) onFailure command runs as the dokku user" {
  rm -f /tmp/dokku-checks-on-failure-user

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" on_failure_command_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "stat -c '%U' /tmp/dokku-checks-on-failure-user"
  echo "output: $output"
  echo "status: $status"
  rm -f /tmp/dokku-checks-on-failure-user
  assert_success
  assert_output "dokku"
}

@test "(checks:set) wait-to-retire must be an integer" {
  run /bin/bash -c "dokku checks:set $TEST_APP wait-to-retire 30s"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for wait-to-retire: must be an integer"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku checks:set --global wait-to-retire 30s"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for wait-to-retire: must be an integer"

  run /bin/bash -c "dokku checks:report --global --checks-global-wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
}

@test "(checks) wait-to-retire ignores stored values that are not integers" {
  run /bin/bash -c "dokku checks:set $TEST_APP wait-to-retire 10 && dokku checks:set --global wait-to-retire 90"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "echo -n 30s | sudo -u dokku tee $DOKKU_LIB_ROOT/config/checks/$TEST_APP/wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku plugin:trigger checks-get-property $TEST_APP wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "90"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-computed-wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "90"

  run /bin/bash -c "echo -n 30s | sudo -u dokku tee $DOKKU_LIB_ROOT/config/checks/--global/wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku plugin:trigger checks-get-property $TEST_APP wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "60"

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-computed-wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "60"
}

@test "(checks) install unsets wait-to-retire values that are not integers" {
  run /bin/bash -c "dokku checks:set $TEST_APP wait-to-retire 10 && dokku checks:set --global wait-to-retire 90"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "echo -n 30s | sudo -u dokku tee $DOKKU_LIB_ROOT/config/checks/$TEST_APP/wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku plugin:install --core"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku checks:report --global --checks-global-wait-to-retire"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "90"
}

on_failure_command_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/app.json" <<EOF
{
  "healthchecks": {
    "web": [
      {
        "name": "failing check",
        "type": "startup",
        "command": ["sh", "-c", "exit 1"],
        "attempts": 1,
        "onFailure": {
          "command": ["sh", "-c", "id -un > /tmp/dokku-checks-on-failure-user"]
        }
      }
    ]
  }
}
EOF
}

fixed_port_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"

  sed -i 's/^web: /web: env PORT=5000 /' "$APP_REPO_DIR/Procfile"
}

checks_container_port() {
  declare desc="prints the port checks:run uses for a container of the test app"
  declare PROC_TYPE="$1" CONTAINER_INDEX="$2"

  sudo -u dokku env $(dokku_env) /bin/bash -c 'source "$PLUGIN_AVAILABLE_PATH/checks/internal-functions"; fn-checks-container-port "$@"' _ "$TEST_APP" "$PROC_TYPE" "$CONTAINER_INDEX"
}

web_container_state() {
  declare desc="prints the id, state and restart policy of the first web container of the test app"
  docker container inspect --format '{{.Id}} {{.State.Running}} {{.HostConfig.RestartPolicy.Name}}' "$(<"$DOKKU_ROOT/$TEST_APP/CONTAINER.web.1")"
}
