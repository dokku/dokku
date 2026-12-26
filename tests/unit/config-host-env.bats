#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
  BASH_ENV_MARKER="/tmp/dokku-bash-env-marker-$TEST_APP"
  rm -f "$BASH_ENV_MARKER"
}

teardown() {
  rm -f "$BASH_ENV_MARKER"
  destroy_app
  global_teardown
}

@test "(config) [host env] reserved keys are passed inline in docker-args-deploy" {
  run dokku config:set --no-restart "$TEST_APP" "DOKKU_FOO=it's here" GIT_FOO=bar DATABASE_URL=postgres://db
  echo "output: $output"
  echo "status: $status"
  assert_success

  run dokku config:set --no-restart --encoded "$TEST_APP" "LD_MULTILINE=$(printf 'a\nb' | base64 -w0)"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run dokku plugin:trigger docker-args-deploy "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "--env='DOKKU_FOO=it'\\''s here'"
  assert_output_contains "--env='GIT_FOO=bar'"
  assert_output_contains "--env=DATABASE_URL"
  assert_output_not_contains "DATABASE_URL="
  assert_output_not_contains "--env='LD_MULTILINE"
  assert_output_contains "Skipping LD_MULTILINE"
}

@test "(config) [host env] internal export leaves out reserved keys" {
  run dokku config:set --no-restart "$TEST_APP" BASH_ENV=/tmp/x DOCKER_BIN=sh PATH=/app/bin SIGIL_DELIMS='[[,]]' BUILDX_GIT_INFO=true BUILDX_GIT_LABELS=full DATABASE_URL=postgres://db
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "export $(dokku_env); source '$PLUGIN_AVAILABLE_PATH/config/functions'; config_export app '$TEST_APP' --merged --format exports --exclude-host-reserved"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "export DATABASE_URL='postgres://db'"
  assert_output_not_contains "BASH_ENV"
  assert_output_not_contains "DOCKER_BIN"
  assert_output_not_contains "export PATH"
  assert_output_not_contains "SIGIL_DELIMS"
  assert_output_not_contains "BUILDX_"
}

@test "(config) [host env] app config does not change the calling shell" {
  run dokku config:set --no-restart "$TEST_APP" "BASH_ENV=\$(touch $BASH_ENV_MARKER)" IMAGE=evil APP=other
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "export $(dokku_env); source '$PLUGIN_AVAILABLE_PATH/config/functions'; IMAGE=mine; fn-config-run-with-app-env '$TEST_APP' true /bin/bash -c 'echo \"\$IMAGE \$APP\"'; echo \"after \$IMAGE\""
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(printf '%s\n' 'evil other' 'after mine')"
  [[ ! -e "$BASH_ENV_MARKER" ]] || flunk "BASH_ENV from app config was evaluated"
}

@test "(config) [host env] deploy ignores reserved keys on the host" {
  run dokku config:set --no-restart "$TEST_APP" "BASH_ENV=\$(touch $BASH_ENV_MARKER)" DOCKER_BIN=false SIGIL_DELIMS='[[,]]' DOKKU_FOO=bar GIT_FOO=baz
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP
  echo "output: $output"
  echo "status: $status"
  assert_success
  [[ ! -e "$BASH_ENV_MARKER" ]] || flunk "BASH_ENV from app config was evaluated"

  CID="$(<"$DOKKU_ROOT/$TEST_APP/CONTAINER.web.1")"
  run /bin/bash -c "docker container inspect --format '{{ range .Config.Env }}{{ println . }}{{ end }}' $CID | grep -cxE 'DOKKU_FOO=bar|GIT_FOO=baz'"
  echo "output: $output"
  echo "status: $status"
  assert_output "2"

  run /bin/bash -c "grep -c '{{' $DOKKU_ROOT/$TEST_APP/nginx.conf"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

@test "(config) [host env] app.json env cannot set BASH_ENV for the host" {
  local APP_JSON_MARKER="/tmp/dokku-bash-env-marker-app-json"
  rm -f "$APP_JSON_MARKER"

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP use_bash_env_app_json
  echo "output: $output"
  echo "status: $status"
  assert_success

  local marker_created=false
  [[ -e "$APP_JSON_MARKER" ]] && marker_created=true
  rm -f "$APP_JSON_MARKER"
  [[ "$marker_created" == "false" ]] || flunk "BASH_ENV from app.json was evaluated"

  run /bin/bash -c "dokku config:get $TEST_APP BASH_ENV"
  echo "output: $output"
  echo "status: $status"
  assert_output "\$(touch $APP_JSON_MARKER)"
}

use_bash_env_app_json() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  mv "$APP_REPO_DIR/app-bash-env.json" "$APP_REPO_DIR/app.json"
}
