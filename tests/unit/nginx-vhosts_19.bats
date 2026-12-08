#!/usr/bin/env bats

load test_helper

ROOT_ONLY_FILE="/root/dokku-nginx-template-value"
ROOT_ONLY_VALUE="nginxtemplatevaluesentinel"
UNLISTED_LOG_FILE="/tmp/dokku-nginx-template-log"
UNLISTED_CACHE_DIR="/tmp/dokku-nginx-template-cache"

setup() {
  global_setup
  echo "$ROOT_ONLY_VALUE" >"$ROOT_ONLY_FILE"
  chown root:root "$ROOT_ONLY_FILE"
  chmod 0600 "$ROOT_ONLY_FILE"
  rm -f "$UNLISTED_LOG_FILE"
  mkdir -p "$UNLISTED_CACHE_DIR"
  chown root:root "$UNLISTED_CACHE_DIR"
  create_app
}

teardown() {
  rm -f "$ROOT_ONLY_FILE" "$UNLISTED_LOG_FILE"
  rm -rf "$UNLISTED_CACHE_DIR" "/var/lib/nginx/${TEST_APP}-cache"
  destroy_app
  global_teardown
}

@test "(nginx-vhosts) app nginx.conf.sigil include outside allowed directories" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" include_root_only_file_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains "include path $ROOT_ONLY_FILE is not readable"
  assert_output_not_contains "$ROOT_ONLY_VALUE"
}

@test "(nginx-vhosts) app nginx.conf.sigil log path outside log directory" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" unlisted_log_path_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains "access_log path $UNLISTED_LOG_FILE is not in an allowed directory"

  run /bin/bash -c "test -e $UNLISTED_LOG_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(nginx-vhosts) app nginx.conf.sigil cache path outside allowed directories" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" unlisted_cache_path_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains "proxy_cache_path path $UNLISTED_CACHE_DIR is not in an allowed directory"

  run /bin/bash -c "stat -c %U $UNLISTED_CACHE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "root"
}

@test "(nginx-vhosts) app nginx.conf.sigil with allowed paths" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" allowed_paths_callback
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "Custom nginx.conf.sigil failed"

  run /bin/bash -c "dokku nginx:show-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "proxy_cache_path /var/lib/nginx/${TEST_APP}-cache"
}

include_root_only_file_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/nginx.conf.sigil" <<EOF
server {
  listen 80;
  server_name localhost;
  include $ROOT_ONLY_FILE;
}
EOF
}

unlisted_log_path_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/nginx.conf.sigil" <<EOF
server {
  listen 80;
  server_name localhost;
  access_log $UNLISTED_LOG_FILE;
}
EOF
}

unlisted_cache_path_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/nginx.conf.sigil" <<EOF
proxy_cache_path $UNLISTED_CACHE_DIR keys_zone=$APP-unlisted:1m;
server {
  listen 80;
  server_name localhost;
}
EOF
}

allowed_paths_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  echo "proxy_cache_path /var/lib/nginx/${APP}-cache levels=1:2 keys_zone=${APP}-allowed:1m;" >"$APP_REPO_DIR/nginx.conf.sigil"
  cat "$PLUGIN_CORE_AVAILABLE_PATH/nginx-vhosts/templates/nginx.conf.sigil" >>"$APP_REPO_DIR/nginx.conf.sigil"
}
