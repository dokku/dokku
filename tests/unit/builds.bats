#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
}

teardown() {
  rm -rf "$DOKKU_LIB_ROOT/data/builds/$TEST_APP" "$DOKKU_LIB_ROOT/data/nginx-vhosts/app-$TEST_APP" || true
  destroy_app
  global_teardown
}

write_finished_record() {
  local app="$1" id="$2" status="$3" source="${4:-git-hook}" pid="${5:-99999}" kind="${6:-build}" exit_code="${7:-0}"
  local dir="$DOKKU_LIB_ROOT/data/builds/$app"
  mkdir -p "$dir"
  local now
  now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  cat >"$dir/$id.json" <<EOF
{
  "id": "$id",
  "app": "$app",
  "kind": "$kind",
  "pid": $pid,
  "started_at": "$now",
  "finished_at": "$now",
  "status": "$status",
  "source": "$source",
  "exit_code": $exit_code
}
EOF
  : >"$dir/$id.log"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/data/builds"
}

write_running_record() {
  local app="$1" id="$2" pid="$3" source="${4:-git-hook}" kind="${5:-build}"
  local dir="$DOKKU_LIB_ROOT/data/builds/$app"
  mkdir -p "$dir"
  local now
  now="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
  cat >"$dir/$id.json" <<EOF
{
  "id": "$id",
  "app": "$app",
  "kind": "$kind",
  "pid": $pid,
  "started_at": "$now",
  "status": "running",
  "source": "$source"
}
EOF
  : >"$dir/$id.log"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/data/builds"
}

@test "(builds) builds:help" {
  run /bin/bash -c "dokku builds"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage running and historical builds"

  run /bin/bash -c "dokku builds:help"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage running and historical builds"
}

@test "(builds:files) lists deployed files" {
  seed_deployed_files

  run /bin/bash -c "dokku builds:files $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Procfile"
  assert_output_contains "app.json"

  run /bin/bash -c "dokku builds:files $TEST_APP deployed --format json | jq -r '.[] | \"\(.plugin) \(.name) \(.size)\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output $'ps Procfile 20\napp-json app.json 3'
}

@test "(builds:file) prints a deployed file" {
  seed_deployed_files

  run /bin/bash -c "dokku builds:file $TEST_APP deployed Procfile"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "web: python3 web.py"
}

@test "(builds:file) rejects unknown names" {
  seed_deployed_files

  run /bin/bash -c "dokku builds:file $TEST_APP deployed ../Procfile"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "No extracted file named ../Procfile found"

  run /bin/bash -c "dokku builds:file $TEST_APP deployed"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Please specify a file name"
}

@test "(builds:files) build snapshot" {
  write_finished_record "$TEST_APP" "snapshot001" "succeeded"
  mkdir -p "$DOKKU_LIB_ROOT/data/ps/$TEST_APP"
  printf 'web: python3 web.py\n' >"$DOKKU_LIB_ROOT/data/ps/$TEST_APP/Procfile"
  printf 'web: python3 pending.py\n' >"$DOKKU_LIB_ROOT/data/ps/$TEST_APP/Procfile.12345"

  run_plugn_trigger DOKKU_BUILD_ID=snapshot001 DOKKU_PID=12345 builds-record-snapshot "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  rm -f "$DOKKU_LIB_ROOT/data/ps/$TEST_APP/Procfile.12345"

  run /bin/bash -c "dokku builds:files $TEST_APP snapshot001"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Procfile"

  run /bin/bash -c "dokku builds:file $TEST_APP snapshot001 Procfile"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "web: python3 pending.py"

  run /bin/bash -c "dokku builds:file $TEST_APP deployed Procfile"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "web: python3 web.py"
}

@test "(builds:files) reports a build without a snapshot" {
  write_finished_record "$TEST_APP" "nosnapshot01" "succeeded"

  run /bin/bash -c "dokku builds:files $TEST_APP nosnapshot01"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "No extracted files recorded for build nosnapshot01"

  run /bin/bash -c "dokku builds:files $TEST_APP current"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "App not currently deploying"
}

@test "(builds:files) skips symlinks in extracted directories" {
  local APP_DIR="$DOKKU_LIB_ROOT/data/nginx-vhosts/app-$TEST_APP"
  mkdir -p "$APP_DIR/includes"
  printf 'server {}\n' >"$APP_DIR/nginx.conf.sigil"
  printf 'location {}\n' >"$APP_DIR/includes/extra.conf"
  ln -sf /etc/passwd "$APP_DIR/includes/passwd.conf"

  run /bin/bash -c "dokku builds:files $TEST_APP deployed --format json | jq -r '.[].name'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output $'nginx.conf.sigil\nnginx.conf.sigil.d/extra.conf'

  run /bin/bash -c "dokku builds:file $TEST_APP deployed nginx.conf.sigil.d/passwd.conf"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_not_contains "root:"
}

@test "(builds:files) [git] deploy records a Procfile snapshot" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  local BUILD_ID
  BUILD_ID="$(dokku builds:list "$TEST_APP" --format json | jq -r '.[0].id')"

  run /bin/bash -c "dokku builds:files $TEST_APP $BUILD_ID --format json | jq -r '.[] | select(.name == \"Procfile\") | .plugin'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "ps"

  run /bin/bash -c "dokku builds:file $TEST_APP $BUILD_ID Procfile | grep -c '^web:'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"
}

@test "(builds:list) returns empty list when no builds have run" {
  run /bin/bash -c "dokku builds:list $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "No builds recorded"
}

@test "(builds:list) shows a finished record after a successful deploy" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builds:list $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "succeeded"
  assert_output_contains "git-hook"
}

@test "(builds:report) records a ps:rebuild called with flags before the app name" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP convert_to_dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:rebuild --no-cache $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "builds-record" 0

  run /bin/bash -c "dokku builds:report $TEST_APP --build-source"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "ps:rebuild"

  run /bin/bash -c "dokku builds:report $TEST_APP --build-status"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "succeeded"

  run /bin/bash -c "[[ ! -e $DOKKU_LIB_ROOT/data/builds/--no-cache ]]"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(builds:list) shows an abandoned record when the PID is gone but the record is still running" {
  write_running_record "$TEST_APP" "ghost001" 99999 "git-hook"

  run /bin/bash -c "dokku builds:list $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "abandoned"
}

@test "(builds) [lock] a failed build releases the deploy lock and finalizes the record as failed" {
  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP convert_to_dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder-dockerfile:set $TEST_APP dockerfile-path fail.Dockerfile"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "App build failed" -1

  run /bin/bash -c "dokku apps:locked $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "[[ ! -e $DOKKU_LIB_ROOT/data/apps/$TEST_APP/.deploy.lock ]]"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builds:report $TEST_APP --build-status"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "failed"

  run /bin/bash -c "dokku builds:report $TEST_APP --build-exit-code"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_not_output "0"
}

@test "(builds) [lock] a deploy that exits while holding the lock finalizes its record" {
  run /bin/bash -c "sudo -u dokku env PLUGIN_PATH=$PLUGIN_PATH PLUGIN_AVAILABLE_PATH=$PLUGIN_AVAILABLE_PATH PLUGIN_ENABLED_PATH=$PLUGIN_ENABLED_PATH PLUGIN_CORE_AVAILABLE_PATH=$PLUGIN_CORE_AVAILABLE_PATH DOKKU_LIB_ROOT=$DOKKU_LIB_ROOT DOKKU_BUILD_ID=exit0001 bash -c 'source $PLUGIN_CORE_AVAILABLE_PATH/common/functions; plugn trigger builds-record-start $TEST_APP exit0001 \$\$ git-hook; acquire_app_deploy_lock $TEST_APP exclusive; exit 3'"
  echo "output: $output"
  echo "status: $status"
  assert_equal 3 "$status"

  run /bin/bash -c "[[ ! -e $DOKKU_LIB_ROOT/data/apps/$TEST_APP/.deploy.lock ]]"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku apps:locked $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku builds:info $TEST_APP exit0001 --format json | jq -r .status"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "failed"

  run /bin/bash -c "dokku builds:info $TEST_APP exit0001 --format json | jq -r .exit_code"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "3"
}

@test "(builds) [lock] a malformed inherited build id is replaced" {
  run /bin/bash -c "sudo -u dokku env PLUGIN_PATH=$PLUGIN_PATH PLUGIN_AVAILABLE_PATH=$PLUGIN_AVAILABLE_PATH PLUGIN_ENABLED_PATH=$PLUGIN_ENABLED_PATH PLUGIN_CORE_AVAILABLE_PATH=$PLUGIN_CORE_AVAILABLE_PATH DOKKU_LIB_ROOT=$DOKKU_LIB_ROOT DOKKU_BUILD_ID=Bad.Id bash -c 'source $PLUGIN_CORE_AVAILABLE_PATH/common/functions; acquire_app_deploy_lock $TEST_APP exclusive; echo \"build-id=\$DOKKU_BUILD_ID\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "build-id=Bad.Id"

  run grep -cE '^build-id=[a-z0-9][a-z0-9-]*$' <<<"$output"
  echo "output: $output"
  echo "status: $status"
  assert_output "1"
}

@test "(builds:list --kind=build) filters to build-kind records" {
  write_finished_record "$TEST_APP" "b1" "succeeded" "git-hook" 1001 "build"
  write_finished_record "$TEST_APP" "d1" "succeeded" "ps:restart" 1002 "deploy"

  run /bin/bash -c "dokku builds:list $TEST_APP --kind build"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "b1"
  assert_output_not_contains "d1"
}

@test "(builds:list --kind=deploy) filters to deploy-kind records" {
  write_finished_record "$TEST_APP" "b1" "succeeded" "git-hook" 1001 "build"
  write_finished_record "$TEST_APP" "d1" "succeeded" "ps:restart" 1002 "deploy"

  run /bin/bash -c "dokku builds:list $TEST_APP --kind deploy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "d1"
  assert_output_not_contains "b1"
}

@test "(builds:list --kind=invalid) fails with a usage error" {
  run /bin/bash -c "dokku builds:list $TEST_APP --kind=garbage"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid --kind"
}

@test "(builds:set) writes a per-app retention" {
  run /bin/bash -c "dokku builds:set $TEST_APP retention 5"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builds:report $TEST_APP --builds-retention"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "5"
}

@test "(builds:set --global) writes the global retention" {
  run /bin/bash -c "dokku builds:set --global retention 7"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builds:report $TEST_APP --builds-computed-retention"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "7"

  dokku builds:set --global retention "" || true
}

@test "(builds:set) clears the override when called with no value" {
  dokku builds:set "$TEST_APP" retention 5

  run /bin/bash -c "dokku builds:set $TEST_APP retention"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builds:report $TEST_APP --builds-retention"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
}

@test "(builds:set) rejects non-positive-integer values" {
  run /bin/bash -c "dokku builds:set $TEST_APP retention 0"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku builds:set $TEST_APP retention abc"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(builds:info) returns non-zero for a missing build-id" {
  run /bin/bash -c "dokku builds:info $TEST_APP nonexistent"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(builds:info) returns the recorded fields including --format json" {
  write_finished_record "$TEST_APP" "info001" "succeeded" "git-hook" 1234 "build"

  run /bin/bash -c "dokku builds:info $TEST_APP info001"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "info001" -1
  assert_output_contains "succeeded"
  assert_output_contains "Log:"

  run /bin/bash -c "dokku builds:info $TEST_APP info001 --format json"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "\"id\":\"info001\""
  assert_output_contains "\"log_path\":"
}

@test "(builds:info) rejects a malformed build id" {
  run /bin/bash -c "dokku builds:info $TEST_APP bad.id"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid build id"
}

@test "(builds:cancel) returns 0 with a friendly message when no lock is present" {
  run /bin/bash -c "dokku builds:cancel $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "App not currently deploying"
}

@test "(builds:cancel) refuses to cancel a record whose status is not running" {
  write_finished_record "$TEST_APP" "done01" "succeeded" "git-hook" 1234 "build"
  mkdir -p "$DOKKU_LIB_ROOT/data/apps/$TEST_APP"
  echo "done01" >"$DOKKU_LIB_ROOT/data/apps/$TEST_APP/.deploy.lock"
  chown dokku:dokku "$DOKKU_LIB_ROOT/data/apps/$TEST_APP/.deploy.lock"

  run /bin/bash -c "dokku builds:cancel $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "no longer running"

  rm -f "$DOKKU_LIB_ROOT/data/apps/$TEST_APP/.deploy.lock"
}

@test "(builds:cancel) marks an abandoned record as failed instead of canceled" {
  write_running_record "$TEST_APP" "abnd01" 99999 "git-hook"
  mkdir -p "$DOKKU_LIB_ROOT/data/apps/$TEST_APP"
  echo "abnd01" >"$DOKKU_LIB_ROOT/data/apps/$TEST_APP/.deploy.lock"
  chown dokku:dokku "$DOKKU_LIB_ROOT/data/apps/$TEST_APP/.deploy.lock"

  run /bin/bash -c "dokku builds:cancel $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "already terminated"

  run /bin/bash -c "dokku builds:info $TEST_APP abnd01"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "failed"
}

@test "(builds:output) cats the log file for a finished build" {
  write_finished_record "$TEST_APP" "out001" "succeeded" "git-hook" 1234 "build"
  echo "build log line" >"$DOKKU_LIB_ROOT/data/builds/$TEST_APP/out001.log"
  chown dokku:dokku "$DOKKU_LIB_ROOT/data/builds/$TEST_APP/out001.log"

  run /bin/bash -c "dokku builds:output $TEST_APP out001"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "build log line"
}

@test "(builds:output) rejects a malformed build id" {
  run /bin/bash -c "dokku builds:output $TEST_APP bad.id"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid build id"
}

@test "(builds:prune) prunes an app's records to retention" {
  dokku builds:set "$TEST_APP" retention 2

  for i in 1 2 3 4 5; do
    write_finished_record "$TEST_APP" "p$i" "succeeded" "git-hook" $((1000 + i)) "build"
    sleep 1
  done

  run /bin/bash -c "dokku builds:prune $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  count="$(ls $DOKKU_LIB_ROOT/data/builds/$TEST_APP/*.json 2>/dev/null | wc -l)"
  echo "remaining: $count"
  [[ "$count" -le 2 ]] || (echo "expected <=2 records, got $count" && false)
}

@test "(builds:prune) reaps an abandoned record and finalizes it as failed" {
  write_running_record "$TEST_APP" "ghost02" 99999 "git-hook"

  run /bin/bash -c "dokku builds:prune $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builds:info $TEST_APP ghost02"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "failed"
}

@test "(builds:prune) skips live-running records" {
  local pid=$$
  write_running_record "$TEST_APP" "alive02" "$pid" "git-hook"

  run /bin/bash -c "dokku builds:prune $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builds:info $TEST_APP alive02"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "running"
}

@test "(builds) [storage] directory is removed on apps:destroy" {
  write_finished_record "$TEST_APP" "del01" "succeeded" "git-hook" 1234 "build"
  [[ -d "$DOKKU_LIB_ROOT/data/builds/$TEST_APP" ]]

  run /bin/bash -c "dokku --force apps:destroy $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  [[ ! -d "$DOKKU_LIB_ROOT/data/builds/$TEST_APP" ]]

  # Recreate so teardown can run cleanly.
  create_app
}

@test "(builds:report) emits new stripped JSON keys alongside legacy" {
  run /bin/bash -c "dokku builds:report $TEST_APP --format json | jq -r 'has(\"retention\") and has(\"builds-retention\")'"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku builds:report $TEST_APP --format json | jq -r 'has(\"global-retention\") and has(\"builds-global-retention\")'"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku builds:report $TEST_APP --format json | jq -r 'has(\"computed-retention\") and has(\"builds-computed-retention\")'"
  assert_success
  assert_output "true"

  # build-* status keys have no plugin-prefix collision, so they pass through unchanged
  run /bin/bash -c "dokku builds:report $TEST_APP --format json | jq -r 'has(\"build-id\")'"
  assert_success
  assert_output "true"
}

seed_deployed_files() {
  declare desc="writes a stored Procfile and app.json for the test app"
  mkdir -p "$DOKKU_LIB_ROOT/data/ps/$TEST_APP" "$DOKKU_LIB_ROOT/data/app-json/$TEST_APP"
  printf 'web: python3 web.py\n' >"$DOKKU_LIB_ROOT/data/ps/$TEST_APP/Procfile"
  printf '{}\n' >"$DOKKU_LIB_ROOT/data/app-json/$TEST_APP/app.json"
}
