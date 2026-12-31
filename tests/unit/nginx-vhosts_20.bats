#!/usr/bin/env bats

load test_helper
source "$PLUGIN_CORE_AVAILABLE_PATH/nginx-vhosts/internal-functions"

NGINX_CHECK_DIR="/tmp/dokku-nginx-check"
NGINX_CHECK_TARGET="/tmp/dokku-nginx-check-target"
NGINX_CHECK_BROKEN_CONF="/etc/nginx/conf.d/00-dokku-test-unprivileged-broken.conf"

setup() {
  global_setup
  create_app
  rm -rf "$NGINX_CHECK_DIR" "$NGINX_CHECK_TARGET"
  mkdir -p "$NGINX_CHECK_DIR" "$NGINX_CHECK_TARGET"
  chmod 0755 "$NGINX_CHECK_DIR" "$NGINX_CHECK_TARGET"
  chown root:root "$NGINX_CHECK_TARGET"
}

teardown() {
  rm -rf "$NGINX_CHECK_DIR" "$NGINX_CHECK_TARGET"
  rm -f "$NGINX_CHECK_BROKEN_CONF"
  rm -f "/var/log/nginx/$TEST_APP-unprivileged-access.log" "/var/log/nginx/$TEST_APP-unprivileged-error.log"
  rm -rf "/var/lib/nginx/$TEST_APP-unprivileged"
  dokku nginx:set --global validation-image >/dev/null 2>&1 || true
  destroy_app
  global_teardown
}

@test "(nginx-vhosts) [sudoers] the dokku user cannot have nginx -t -c change a directory owner" {
  local nginx_bin
  nginx_bin="$(fn-nginx-vhosts-nginx-location)"
  temp_path_config "$NGINX_CHECK_DIR/nginx.conf"

  run /bin/bash -c "sudo -u dokku sudo -n $nginx_bin -t -c $NGINX_CHECK_DIR/nginx.conf </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "stat -c %U $NGINX_CHECK_TARGET"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "root"
}

@test "(nginx-vhosts:validate-config) keeps a valid app config that logs to the nginx log directory" {
  app_log_config "$DOKKU_ROOT/$TEST_APP/nginx.conf"
  chown dokku:dokku "$DOKKU_ROOT/$TEST_APP/nginx.conf"
  echo 'not_a_directive;' >"$NGINX_CHECK_BROKEN_CONF"

  run /bin/bash -c "dokku nginx:validate-config $TEST_APP --clean"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_not_contains "Failed to validate nginx config for $TEST_APP"

  run /bin/bash -c "test -f $DOKKU_ROOT/$TEST_APP/nginx.conf"
  echo "status: $status"
  assert_success
}

@test "(nginx-vhosts:validate-config) checks an app config without creating its log, cache or temp paths on the host" {
  app_log_config "$DOKKU_ROOT/$TEST_APP/nginx.conf"
  chown dokku:dokku "$DOKKU_ROOT/$TEST_APP/nginx.conf"
  echo 'not_a_directive;' >"$NGINX_CHECK_BROKEN_CONF"

  run /bin/bash -c "dokku nginx:validate-config $TEST_APP --clean"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_not_contains "Failed to validate nginx config for $TEST_APP"
  assert_output_not_contains "Unable to check the nginx config for $TEST_APP"

  run /bin/bash -c "ls -d /var/log/nginx/$TEST_APP-unprivileged-access.log /var/log/nginx/$TEST_APP-unprivileged-error.log /var/lib/nginx/$TEST_APP-unprivileged 2>/dev/null | wc -l"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"

  run /bin/bash -c "find $DOKKU_ROOT -maxdepth 1 -name '.nginx-validate-*' | wc -l"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"
}

@test "(nginx-vhosts:validate-config) keeps the app config when the validation-image cannot run the check" {
  app_log_config "$DOKKU_ROOT/$TEST_APP/nginx.conf"
  chown dokku:dokku "$DOKKU_ROOT/$TEST_APP/nginx.conf"
  echo 'not_a_directive;' >"$NGINX_CHECK_BROKEN_CONF"

  run /bin/bash -c "dokku nginx:set --global validation-image busybox:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:validate-config $TEST_APP --clean"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unable to check the nginx config for $TEST_APP"
  assert_output_not_contains "Removing invalid nginx file"

  run /bin/bash -c "test -f $DOKKU_ROOT/$TEST_APP/nginx.conf"
  echo "status: $status"
  assert_success
}

temp_path_config() {
  declare desc="writes an nginx main config whose client body temp path is the check target"
  declare CONFIG_PATH="$1"
  cat >"$CONFIG_PATH" <<EOC
user dokku;
pid $NGINX_CHECK_DIR/nginx.pid;
error_log $NGINX_CHECK_DIR/error.log;
events {}
http {
  client_body_temp_path $NGINX_CHECK_TARGET;
}
EOC
  chmod 0644 "$CONFIG_PATH"
}

app_log_config() {
  declare desc="writes an app nginx config that listens on port 80, logs to the nginx log directory and caches in the nginx lib directory"
  declare CONFIG_PATH="$1"
  cat >"$CONFIG_PATH" <<EOC
proxy_cache_path /var/lib/nginx/$TEST_APP-unprivileged keys_zone=$TEST_APP-unprivileged:1m;
server {
  listen 80;
  listen [::]:80;
  server_name $TEST_APP.dokku-unprivileged.test;
  access_log /var/log/nginx/$TEST_APP-unprivileged-access.log;
  error_log /var/log/nginx/$TEST_APP-unprivileged-error.log;

  location / {
    proxy_pass http://127.0.0.1:18995;
  }
}
EOC
}
