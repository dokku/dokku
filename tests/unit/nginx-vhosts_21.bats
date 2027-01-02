#!/usr/bin/env bats

load test_helper

NGINX_POLICY_DIR="/tmp/dokku-nginx-validator-policy"
NGINX_CHECK_CONF="/tmp/dokku-nginx-validator-policy/nginx.conf"
SECOND_TEST_APP="${TEST_APP}-second"

setup() {
  global_setup
  create_app
  rm -rf "$NGINX_POLICY_DIR"
  mkdir -p "$NGINX_POLICY_DIR"
  chmod 0755 "$NGINX_POLICY_DIR"
}

teardown() {
  dokku nginx:set --global validator-policy >/dev/null 2>&1 || true
  dokku nginx:set --global allow-loopback >/dev/null 2>&1 || true
  dokku nginx:set --global allow-unmapped-ports >/dev/null 2>&1 || true
  dokku domains:enable "$TEST_APP" >/dev/null 2>&1 || true
  rm -rf "$NGINX_POLICY_DIR"
  dokku --force apps:destroy "$SECOND_TEST_APP" >/dev/null 2>&1 || true
  destroy_app
  global_teardown
}

@test "(nginx-vhosts:set) validator-policy is global only and must be a valid policy file" {
  write_policy "$NGINX_POLICY_DIR/policy.yml" "version: 1"
  write_policy "$NGINX_POLICY_DIR/invalid.yml" "version: 1
unknown: true"

  run /bin/bash -c "dokku nginx:set $TEST_APP validator-policy $NGINX_POLICY_DIR/policy.yml"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "can only be set globally"

  run /bin/bash -c "dokku nginx:set --global validator-policy policy.yml"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku nginx:set --global validator-policy $NGINX_POLICY_DIR/missing.yml"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku nginx:set --global validator-policy $NGINX_POLICY_DIR/invalid.yml"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku nginx:set --global validator-policy $NGINX_POLICY_DIR/policy.yml"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:report --global --nginx-global-validator-policy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$NGINX_POLICY_DIR/policy.yml"

  run /bin/bash -c "dokku nginx:report $TEST_APP --nginx-computed-validator-policy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$NGINX_POLICY_DIR/policy.yml"

  run /bin/bash -c "dokku nginx:set --global validator-policy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:report $TEST_APP --nginx-computed-validator-policy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
}

@test "(nginx-vhosts) [validator-policy] app configs are checked against the policy file instead of the built-in preset" {
  write_check_conf "server {
  location / {
    content_by_lua_block { ngx.say(1) }
  }
}"

  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "needs the allow-scripting nginx property"

  write_policy "$NGINX_POLICY_DIR/policy.yml" "version: 1
allow:
  scripting: true"
  run /bin/bash -c "dokku nginx:set --global validator-policy $NGINX_POLICY_DIR/policy.yml"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_policy "$NGINX_POLICY_DIR/policy.yml" "version: 1"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "needs allow.scripting"
}

@test "(nginx-vhosts) [validator-policy] the app's domains and ports still apply with a policy file" {
  run /bin/bash -c "dokku domains:set $TEST_APP $TEST_APP.${DOKKU_DOMAIN}"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ports:set $TEST_APP http:80:5000"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set --global allow-unmapped-ports false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_policy "$NGINX_POLICY_DIR/policy.yml" "version: 1
domains:
  allow: [\"shared.${DOKKU_DOMAIN}\"]"
  run /bin/bash -c "dokku nginx:set --global validator-policy $NGINX_POLICY_DIR/policy.yml"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  listen 80;
  server_name $TEST_APP.${DOKKU_DOMAIN} shared.${DOKKU_DOMAIN};
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  listen 80;
  server_name other.${DOKKU_DOMAIN};
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "domains.allow"

  write_check_conf "server {
  listen 8081;
  server_name $TEST_APP.${DOKKU_DOMAIN};
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "listen.ports"
}

@test "(nginx-vhosts) [sockets] app configs may only name the app's domains" {
  run /bin/bash -c "dokku domains:set $TEST_APP $TEST_APP.${DOKKU_DOMAIN}"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  listen 80;
  server_name other.${DOKKU_DOMAIN};
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "is not in the app's domains"

  write_check_conf "server {
  listen 80;
  server_name $TEST_APP.${DOKKU_DOMAIN};
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:redirect:set $TEST_APP www.$TEST_APP.${DOKKU_DOMAIN} $TEST_APP.${DOKKU_DOMAIN}"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  listen 80;
  server_name www.$TEST_APP.${DOKKU_DOMAIN};
  return 301 https://$TEST_APP.${DOKKU_DOMAIN}\$request_uri;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(nginx-vhosts) [sockets] app configs may only listen on the app's ports, use ssl on https ports and may not take the default server" {
  run /bin/bash -c "dokku ports:set $TEST_APP http:80:5000 http:8081:5000 https:8443:5000"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set --global allow-unmapped-ports false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  create_app "$SECOND_TEST_APP"
  run /bin/bash -c "dokku ports:set $SECOND_TEST_APP http:80:5000 http:8082:5000"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  listen 8443 ssl;
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  listen 8081 ssl;
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "is not in the https or grpcs ports of any app"

  write_check_conf "server {
  listen 8082;
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "may not use a port outside the app's port mappings"

  write_check_conf "server {
  listen 80 default_server;
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "may not use default_server"
}

@test "(nginx-vhosts) [sockets] app configs may only use http2 on grpc and https ports" {
  run /bin/bash -c "dokku ports:set $TEST_APP http:80:5000 grpc:50051:50051"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  listen 50051 http2;
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  listen 80 http2;
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "may not use http2"
}

@test "(nginx-vhosts) [sockets] app configs may only listen on the wildcard and bind addresses" {
  run /bin/bash -c "dokku ports:set $TEST_APP http:80:5000"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  listen 127.0.0.2:80;
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "bind-address-ipv4 and bind-address-ipv6 nginx properties"

  run /bin/bash -c "dokku nginx:set $TEST_APP bind-address-ipv4 127.0.0.2"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(nginx-vhosts) [sockets] apps with domains disabled may use the global domain" {
  local global_domain listen_port
  global_domain="$(head -n1 "$DOKKU_ROOT/VHOST")"
  [[ -n "$global_domain" ]] || skip "no global domain is set"

  write_check_conf "server {
  listen 80;
  server_name $global_domain;
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "is not in the app's domains"

  run /bin/bash -c "dokku domains:disable $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku --quiet ports:report $TEST_APP --ports-map-detected-json | jq -r '.[0].host_port'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  listen_port="$output"
  [[ "$listen_port" =~ ^[0-9]+$ ]]
  [[ "$listen_port" != "80" ]]

  write_check_conf "server {
  listen $listen_port;
  server_name $global_domain;
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(nginx-vhosts) [sockets] app configs may only define variables and upstreams of their own" {
  local prefix
  prefix="$(variable_prefix "$TEST_APP")"

  write_check_conf "map \$http_upgrade \$connection_upgrade {
  default upgrade;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "the variable prefix of the app"

  write_check_conf "map \$http_upgrade \$${prefix}connection_upgrade {
  default upgrade;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  location / {
    proxy_pass http://dokku_${SECOND_TEST_APP}_5000;
  }
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "that dokku keeps for its own upstreams and zones"

  run /bin/bash -c "dokku ports:set $TEST_APP http:80:5000"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "upstream dokku_${TEST_APP}_5000 {
  server 127.0.0.1:5000;
}
server {
  location / {
    proxy_pass http://dokku_${TEST_APP}_5000;
  }
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

write_policy() {
  declare desc="writes a validator policy file the dokku user can read"
  declare POLICY_PATH="$1" CONTENTS="$2"

  echo "$CONTENTS" >"$POLICY_PATH"
  chmod 0644 "$POLICY_PATH"
}

@test "(nginx-vhosts:set) allow-loopback and allow-unmapped-ports are global only and default to true" {
  local key
  for key in allow-loopback allow-unmapped-ports; do
    run /bin/bash -c "dokku nginx:set $TEST_APP $key false"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "can only be set globally"

    run /bin/bash -c "dokku nginx:set --global $key yes"
    echo "output: $output"
    echo "status: $status"
    assert_failure

    run /bin/bash -c "dokku nginx:report $TEST_APP --nginx-computed-$key"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output "true"

    run /bin/bash -c "dokku nginx:set --global $key false"
    echo "output: $output"
    echo "status: $status"
    assert_success

    run /bin/bash -c "dokku nginx:report --global --nginx-global-$key"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output "false"

    run /bin/bash -c "dokku nginx:report $TEST_APP --nginx-computed-$key"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output "false"

    run /bin/bash -c "dokku nginx:set --global $key"
    echo "output: $output"
    echo "status: $status"
    assert_success
  done
}

@test "(nginx-vhosts) [sockets] app configs may listen on loopback addresses unless allow-loopback is false" {
  run /bin/bash -c "dokku ports:set $TEST_APP http:80:5000"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  listen 127.0.0.1:18999;
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set --global allow-loopback false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "may not use the address 127.0.0.1"
  assert_output_contains "allow-loopback"
}

@test "(nginx-vhosts) [sockets] app configs may listen on unmapped ports unless allow-unmapped-ports is false" {
  run /bin/bash -c "dokku ports:set $TEST_APP http:80:5000"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_check_conf "server {
  listen 18999;
  return 204;
}"
  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:set --global allow-unmapped-ports false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run check_app_config "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "may not use a port outside the app's port mappings"
}

write_check_conf() {
  declare desc="writes the app nginx config the checker is run on"
  declare CONTENTS="$1"

  echo "$CONTENTS" >"$NGINX_CHECK_CONF"
  chmod 0644 "$NGINX_CHECK_CONF"
}

check_app_config() {
  declare desc="runs the app nginx config checker on the test config as the dokku user"
  declare APP="$1"

  /bin/bash -c "sudo -u dokku env $(dokku_env) $PLUGIN_CORE_AVAILABLE_PATH/nginx-vhosts/app-config-check $APP $NGINX_CHECK_CONF"
}

variable_prefix() {
  declare desc="prints the prefix of the variables an app's nginx config may define"
  declare APP="$1"

  echo "dokku_$(echo "$APP" | sed -e 's/_/_u/g' -e 's/-/_h/g' -e 's/\./_d/g')__"
}
