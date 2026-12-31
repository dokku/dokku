#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  stop_retire_timer
  create_app
  mkdir -p /var/lib/dokku/plugins/available/cron-entries
  mkdir -p /var/lib/dokku/plugins/enabled/cron-entries
  cat >"/var/lib/dokku/plugins/available/cron-entries/plugin.toml" <<EOF
[plugin]
description = "dokku test cron-entries plugin"
version = "0.0.1"
[plugin.config]
EOF
  cp /var/lib/dokku/plugins/available/cron-entries/plugin.toml /var/lib/dokku/plugins/enabled/cron-entries/plugin.toml
}

teardown() {
  rm -rf /var/lib/dokku/plugins/available/cron-entries /var/lib/dokku/plugins/enabled/cron-entries
  # restore the default scheduler before destroy: a k3s-scheduled app cannot be
  # torn down cleanly without a cluster, and would otherwise leak into the next
  # test's cleanup_apps
  dokku scheduler:set "$TEST_APP" selected docker-local 2>/dev/null || true
  dokku cron:set --global mailfrom 2>/dev/null || true
  dokku cron:set --global mailto 2>/dev/null || true
  destroy_app
  global_teardown
  start_retire_timer
}

@test "(cron) create [empty]" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat /var/spool/cron/crontabs/dokku"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(cron) injected entries" {
  echo "echo '@daily;/bin/true'" >/var/lib/dokku/plugins/enabled/cron-entries/cron-entries
  chmod +x /var/lib/dokku/plugins/enabled/cron-entries/cron-entries

  run /bin/bash -c "dokku plugin:trigger scheduler-cron-write"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku cron:list --global --format json"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output '[{"id":"5cruaotm4yzzpnjlsdunblj8qyjp","command":"/bin/true","global":true,"schedule":"@daily","concurrency_policy":"","app-in-maintenance":false,"task-in-maintenance":false,"maintenance":false}]'

  run /bin/bash -c "cat /var/spool/cron/crontabs/dokku"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "@daily /bin/true"

  # log file
  echo "echo '@daily;/bin/true;/var/log/dokku/log.log'" >/var/lib/dokku/plugins/enabled/cron-entries/cron-entries
  chmod +x /var/lib/dokku/plugins/enabled/cron-entries/cron-entries

  run /bin/bash -c "dokku plugin:trigger scheduler-cron-write"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat /var/spool/cron/crontabs/dokku"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "@daily /bin/true &>> /var/log/dokku/log.log"

  # specify matching scheduler
  echo "[[ \$1 == 'docker-local' ]] && echo '@daily;/bin/true'" >/var/lib/dokku/plugins/enabled/cron-entries/cron-entries
  chmod +x /var/lib/dokku/plugins/enabled/cron-entries/cron-entries

  run /bin/bash -c "dokku plugin:trigger scheduler-cron-write"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat /var/spool/cron/crontabs/dokku"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "@daily /bin/true"

  # specify non-matching scheduler
  echo "[[ \$1 == 'kubernetes' ]] && echo '@daily;/bin/true'" >/var/lib/dokku/plugins/enabled/cron-entries/cron-entries
  chmod +x /var/lib/dokku/plugins/enabled/cron-entries/cron-entries

  run /bin/bash -c "dokku plugin:trigger scheduler-cron-write"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat /var/spool/cron/crontabs/dokku"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(cron) injected json entries" {
  cat >/var/lib/dokku/plugins/enabled/cron-entries/cron-entries <<'EOF'
#!/usr/bin/env bash
[[ "$2" == "json" ]] || exit 0
echo '@daily;/bin/true'
echo '{"schedule":"@hourly","command":"/bin/false","log-file":"/var/log/dokku/log.log","mailto":"ops@example.com"}'
EOF
  chmod +x /var/lib/dokku/plugins/enabled/cron-entries/cron-entries

  run /bin/bash -c "dokku cron:set --global mailto global@example.com"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku plugin:trigger scheduler-cron-write"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat /var/spool/cron/crontabs/dokku"
  echo "output: $output"
  echo "status: $status"
  assert_success
  # once in the header, and once to reset it after the task with its own
  assert_output_contains "MAILTO=global@example.com" 2
  assert_output_contains "@daily /bin/true"
  assert_output_contains "MAILTO=ops@example.com"
  assert_output_contains "@hourly /bin/false 2>&1 | tee -a /var/log/dokku/log.log"

  # the global MAILTO is restored for every task after the one with its own
  run /bin/bash -c "grep -A1 -F 'tee -a /var/log/dokku/log.log' /var/spool/cron/crontabs/dokku | tail -n 1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "MAILTO=global@example.com"

  run /bin/bash -c "dokku cron:list --global --format json | jq -r '.[] | select(.schedule == \"@hourly\") | .mailto'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "ops@example.com"

  run /bin/bash -c "dokku cron:set --global mailto"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(cron:set) --global mailfrom and mailto must be valid" {
  echo "echo '@daily;/bin/true'" >/var/lib/dokku/plugins/enabled/cron-entries/cron-entries
  chmod +x /var/lib/dokku/plugins/enabled/cron-entries/cron-entries

  for property in mailfrom mailto; do
    run /bin/bash -c "dokku cron:set --global $property ops@example.com"
    echo "output: $output"
    echo "status: $status"
    assert_success

    run dokku cron:set --global "$property" $'dev@example.com\nsecond line'
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "Invalid $property value, must be a single line without tabs or other control characters"

    run dokku cron:set --global "$property" "ops@example.com, dev@example.com"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "Invalid $property value, must start with a letter or digit"

    run /bin/bash -c "grep -cxF '${property^^}=ops@example.com' /var/spool/cron/crontabs/dokku"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output "1"

    printf 'dev@example.com\nsecond line' >"/var/lib/dokku/config/cron/--global/$property"
    run /bin/bash -c "dokku plugin:trigger scheduler-cron-write"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output_contains "Leaving $property out of the crontab"

    run /bin/bash -c "cat /var/spool/cron/crontabs/dokku"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output_contains "@daily /bin/true"
    assert_output_not_contains "${property^^}="
    assert_output_not_contains "second line"

    run /bin/bash -c "dokku cron:set --global $property"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output_not_contains "out of the crontab"
  done
}

@test "(cron) cron-entries task with an invalid mailto" {
  cat >/var/lib/dokku/plugins/enabled/cron-entries/cron-entries <<'EOF'
#!/usr/bin/env bash
echo '{"schedule":"@daily","command":"/bin/true","mailto":"_ops@example.com"}'
echo '{"schedule":"@hourly","command":"/bin/false","mailto":"dev@example.com"}'
EOF
  chmod +x /var/lib/dokku/plugins/enabled/cron-entries/cron-entries

  run /bin/bash -c "dokku plugin:trigger scheduler-cron-write"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Leaving an invalid mailto out of the crontab for 1 cron task(s)"
  assert_output_not_contains "Leaving the mailto of cron task"

  run /bin/bash -c "cat /var/spool/cron/crontabs/dokku"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "@daily /bin/true"
  assert_output_contains "@hourly /bin/false"
  assert_output_contains "MAILTO=dev@example.com"
  assert_output_not_contains "_ops@example.com"

  run /bin/bash -c "dokku cron:list --global"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Leaving the mailto of cron task"

  run /bin/bash -c "dokku cron:list --global --format json 2>/dev/null | jq -c 'map({schedule, mailto}) | sort_by(.schedule)'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output '[{"schedule":"@daily","mailto":null},{"schedule":"@hourly","mailto":"dev@example.com"}]'
}

@test "(cron) invalid [command]" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP template_cron_file_injection
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(cron) cron:run concurrency_policy forbid" {
  run deploy_app dockerfile dokku@$DOKKU_DOMAIN:$TEST_APP template_cron_file_concurrency_forbid
  echo "output: $output"
  echo "status: $status"
  assert_success

  cron_id="$(dokku cron:list $TEST_APP --format json | jq -r '.[0].id')"
  run /bin/bash -c "echo cron $cron_id"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_exists

  run /bin/bash -c "dokku cron:run $TEST_APP $cron_id --detach"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker ps --filter "label=com.dokku.cron-id=$cron_id" -q | xargs docker inspect -f '{{ index .Config.Labels \"com.dokku.concurrency-policy\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "forbid"

  run /bin/bash -c "dokku cron:run $TEST_APP $cron_id"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "currently has a cron lock in place for $cron_id"
  assert_failure
}

@test "(cron:run) concurrency_policy forbid only considers the app's containers" {
  run deploy_app dockerfile dokku@$DOKKU_DOMAIN:$TEST_APP template_cron_file_concurrency_forbid
  echo "output: $output"
  echo "status: $status"
  assert_success

  cron_id="$(dokku cron:list $TEST_APP --format json | jq -r '.[0].id')"
  other_cid="$(docker container run -d --label "com.dokku.cron-id=$cron_id" --label com.dokku.app-name=other-app "dokku/$TEST_APP:latest" sleep 60)"

  run /bin/bash -c "dokku cron:run $TEST_APP $cron_id --detach"
  echo "output: $output"
  echo "status: $status"
  docker container rm -f "$other_cid" >/dev/null 2>&1 || true
  assert_success
}

@test "(cron) container labels regression" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP template_cron_file_long_running
  echo "output: $output"
  echo "status: $status"
  assert_success

  cron_id="$(dokku cron:list $TEST_APP --format json | jq -r '.[0].id')"

  run /bin/bash -c "dokku cron:run $TEST_APP $cron_id --detach"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker ps --filter \"label=com.dokku.cron-id=$cron_id\" -q | xargs docker inspect -f '{{ index .Config.Labels \"com.dokku.cron-id\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$cron_id"

  run /bin/bash -c "docker ps --filter \"label=com.dokku.cron-id=$cron_id\" -q | xargs docker inspect -f '{{ index .Config.Labels \"com.dokku.concurrency-policy\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "allow"

  run /bin/bash -c "docker ps --filter \"label=com.dokku.cron-id=$cron_id\" -q | xargs docker inspect -f '{{ index .Config.Labels \"com.dokku.container-type\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "cron"

  run /bin/bash -c "docker ps --filter \"label=com.dokku.cron-id=$cron_id\" -q | xargs docker inspect -f '{{ index .Config.Labels \"com.dokku.app-name\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$TEST_APP"

  run /bin/bash -c "docker ps --filter \"label=com.dokku.cron-id=$cron_id\" -q | xargs docker inspect -f '{{ index .Config.Labels \"com.dokku.active-deadline-seconds\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "86400"
}

@test "(cron:run) retires containers past their active deadline" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP template_cron_file_long_running
  echo "output: $output"
  echo "status: $status"
  assert_success

  cron_id="$(dokku cron:list $TEST_APP --format json | jq -r '.[0].id')"

  run /bin/bash -c "dokku cron:run $TEST_APP $cron_id --detach --ttl-seconds 1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  expiring_container="$output"

  run /bin/bash -c "docker container inspect $expiring_container --format '{{ index .Config.Labels \"com.dokku.active-deadline-seconds\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"

  run /bin/bash -c "docker container inspect $expiring_container --format '{{ index .Config.Labels \"com.dokku.container-type\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "cron"

  run /bin/bash -c "dokku cron:run $TEST_APP $cron_id --detach --ttl-seconds 300"
  echo "output: $output"
  echo "status: $status"
  assert_success
  surviving_container="$output"

  run /bin/bash -c "sleep 2"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:retire"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker container ls --filter \"label=com.dokku.container-type=cron\" --format '{{ .Names }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "$expiring_container"
  assert_output_contains "$surviving_container"
}

@test "(cron:run) --ttl-seconds must be a positive integer" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP template_cron_file_long_running
  echo "output: $output"
  echo "status: $status"
  assert_success

  cron_id="$(dokku cron:list $TEST_APP --format json | jq -r '.[0].id')"

  run /bin/bash -c "dokku cron:run $TEST_APP $cron_id --detach --ttl-seconds 0"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "--ttl-seconds must be a positive integer"

  run /bin/bash -c "dokku cron:run $TEST_APP $cron_id --detach --ttl-seconds -1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "--ttl-seconds must be a positive integer"
}

template_cron_file_injection() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  echo "injecting injection-attempt cron app.json -> $APP_REPO_DIR/app.json"
  cat <<EOF >"$APP_REPO_DIR/app.json"
{
  "cron": [
    {
      "command": "echo CRON_OK; echo hi > /tmp/appjson-injection-test.txt",
      "schedule": "* * * * *"
    }
  ]
}
EOF
}

template_cron_file_concurrency_forbid() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  echo "injecting valid cron app.json -> $APP_REPO_DIR/app.json"
  cat <<EOF >"$APP_REPO_DIR/app.json"
{
  "cron": [
    {
      "command": "sleep 30",
      "schedule": "0 0 * * *",
      "concurrency_policy": "forbid"
    }
  ]
}
EOF
}

template_cron_file_long_running() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  echo "injecting long-running cron app.json -> $APP_REPO_DIR/app.json"
  cat <<EOF >"$APP_REPO_DIR/app.json"
{
  "cron": [
    {
      "command": "sleep 30",
      "schedule": "0 0 * * *"
    }
  ]
}
EOF
}
