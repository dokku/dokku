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
  rm -rf "$UNLISTED_CACHE_DIR" "/var/lib/nginx/${TEST_APP}-cache" "$DOKKU_LIB_ROOT/data/storage/${TEST_APP}-static"
  destroy_app
  global_teardown
}

@test "(nginx-vhosts) app nginx.conf.sigil include outside allowed directories" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" include_root_only_file_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains "include path $ROOT_ONLY_FILE cannot be checked"
  assert_output_not_contains "$ROOT_ONLY_VALUE"
}

@test "(nginx-vhosts) app nginx.conf.sigil include of a readable file outside allowed directories" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" include_readable_file_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains "include path /etc/hostname is outside the allowed include paths"
}

@test "(nginx-vhosts) app nginx.conf.sigil log path outside log directory" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" unlisted_log_path_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains "access_log path $UNLISTED_LOG_FILE is not allowed: it is not in an allowed directory"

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
  assert_output_contains "proxy_cache_path path $UNLISTED_CACHE_DIR is not allowed: it is not in an allowed directory"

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

@test "(nginx-vhosts) app nginx.conf.sigil serve path outside allowed directories" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" serve_log_dir_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains "alias path /var/log/nginx/ is not allowed: it is not in an allowed directory"
}

@test "(nginx-vhosts) app nginx.conf.sigil rewrite with request variable" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" rewrite_request_variable_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains 'rewrite /$arg_p may not use the $arg_p variable'
}

@test "(nginx-vhosts) app nginx.conf.sigil rewrite with request variable and allow-variable-paths" {
  run /bin/bash -c "dokku nginx:set $TEST_APP allow-variable-paths true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" rewrite_request_variable_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains 'rewrite /$arg_p may not use the $arg_p variable'
}

@test "(nginx-vhosts) app nginx.conf.sigil dot segment next to a variable" {
  run /bin/bash -c "dokku nginx:set $TEST_APP allow-variable-paths true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" dot_segment_variable_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains 'try_files /..$uri may not use the . or .. segment ..'
}

@test "(nginx-vhosts) app nginx.conf.sigil script handlers" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" script_handler_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains "the content_by_lua_block directive runs code in nginx worker processes, which needs the allow-scripting nginx property"
}

@test "(nginx-vhosts) app nginx.conf.sigil script handlers with allow-scripting" {
  run /bin/bash -c "dokku nginx:set $TEST_APP allow-scripting true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" script_handler_callback
  echo "output: $output"
  echo "status: $status"
  assert_output_not_contains "needs the allow-scripting nginx property"
}

@test "(nginx-vhosts) app nginx.conf.sigil socket upstream" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" socket_upstream_callback
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Custom nginx.conf.sigil failed validation"
  assert_output_contains "proxy_pass http://unix:/var/run/docker.sock:/ may not use a unix socket"
}

@test "(nginx-vhosts) app nginx.conf.sigil with allowed serve paths" {
  run /bin/bash -c "dokku storage:ensure-directory ${TEST_APP}-static"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku storage:mount $TEST_APP $DOKKU_LIB_ROOT/data/storage/${TEST_APP}-static:/app/static"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set $TEST_APP allow-variable-paths true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" allowed_serve_paths_callback
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "Custom nginx.conf.sigil failed"

  run /bin/bash -c "dokku nginx:show-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "alias $DOKKU_LIB_ROOT/data/storage/${TEST_APP}-static/;"
}

@test "(nginx-vhosts) stored log path outside log directory" {
  mkdir -p "$DOKKU_LIB_ROOT/config/nginx/$TEST_APP"
  echo -n "$UNLISTED_LOG_FILE" >"$DOKKU_LIB_ROOT/config/nginx/$TEST_APP/access-log-path"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/config/nginx/$TEST_APP"

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid nginx access-log-path value for $TEST_APP"

  run /bin/bash -c "test -e $UNLISTED_LOG_FILE"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

include_root_only_file_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/nginx.conf.sigil" <<EOF
server {
  listen 80;
  include $ROOT_ONLY_FILE;
}
EOF
}

include_readable_file_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/nginx.conf.sigil" <<EOF
server {
  listen 80;
  include /etc/hostname;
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

serve_log_dir_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/nginx.conf.sigil" <<EOF
server {
  listen 80;
  location /served/ {
    alias /var/log/nginx/;
    autoindex on;
  }
}
EOF
}

rewrite_request_variable_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/nginx.conf.sigil" <<'EOF'
server {
  listen 80;
  root {{ $.DOKKU_LIB_ROOT }}/data/nginx-vhosts/dokku-errors;
  location /page {
    rewrite ^ /$arg_p break;
  }
}
EOF
}

dot_segment_variable_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/nginx.conf.sigil" <<'EOF'
server {
  listen 80;
  root {{ $.DOKKU_LIB_ROOT }}/data/nginx-vhosts/dokku-errors;
  location /page {
    try_files /..$uri =404;
  }
}
EOF
}

script_handler_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/nginx.conf.sigil" <<'EOF'
server {
  listen 80;
  location /handler {
    content_by_lua_block {
      ngx.say("ok")
    }
  }
}
EOF
}

socket_upstream_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/nginx.conf.sigil" <<'EOF'
server {
  listen 80;
  location /upstream/ {
    proxy_pass http://unix:/var/run/docker.sock:/;
  }
}
EOF
}

allowed_serve_paths_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/nginx.conf.sigil" <<'EOF'
server {
  {{ range $bind_ip6 := $.NGINX_BIND_ADDRESS_IP6 | split "," }}
  listen [{{ $bind_ip6 }}]:{{ $.PROXY_PORT }};{{ end }}
  {{ range $bind_ip4 := $.NGINX_BIND_ADDRESS_IP4 | split "," }}
  listen {{ if $bind_ip4 }}{{ $bind_ip4 }}:{{ end }}{{ $.PROXY_PORT }};{{ end }}
  server_name {{ $.NOSSL_SERVER_NAME }};
  location /static/ {
    alias {{ $.DOKKU_LIB_ROOT }}/data/storage/{{ $.APP }}-static/;
    try_files $uri =404;
  }
  location /errors/ {
    root {{ $.DOKKU_LIB_ROOT }}/data/nginx-vhosts/dokku-errors;
  }
  location / {
    return 200 "ok";
  }
}
EOF
}
