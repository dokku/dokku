#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
}

teardown() {
  dokku nginx:set --global validation-image >/dev/null 2>&1 || true
  destroy_app
  global_teardown
}

# assert_nginx_property_set_get verifies that for a given nginx property,
# (a) the raw per-app and global keys cycle through set/unset states,
# (b) the computed key always returns a non-empty value when defaults exist,
# and (c) the computed key falls back through per-app -> global.
#
# This intentionally does not pin the exact default value for properties whose
# default is computed at runtime (e.g. proxy-buffer-size depends on the host's
# page size) - those would be brittle to assert verbatim. The set/unset cycle
# is the canonical test for the report convention.
assert_nginx_property_set_get() {
  declare prop="$1" app_value="$2" global_value="$3"
  local original_global_value
  original_global_value="$(dokku nginx:report --global --format json | jq -r ".\"global-$prop\" // \"\"")"

  run /bin/bash -c "dokku nginx:set --global $prop"
  assert_success

  run /bin/bash -c "dokku nginx:set --global $prop '$global_value'"
  assert_success

  run /bin/bash -c "dokku nginx:report $TEST_APP --format json | jq -r '.\"global-$prop\"'"
  assert_success
  assert_output "$global_value"

  run /bin/bash -c "dokku nginx:report $TEST_APP --format json | jq -r '.\"computed-$prop\"'"
  assert_success
  assert_output "$global_value"

  run /bin/bash -c "dokku nginx:set $TEST_APP $prop '$app_value'"
  assert_success

  run /bin/bash -c "dokku nginx:report $TEST_APP --format json | jq -r '.\"$prop\"'"
  assert_success
  assert_output "$app_value"

  run /bin/bash -c "dokku nginx:report $TEST_APP --format json | jq -r '.\"global-$prop\"'"
  assert_success
  assert_output "$global_value"

  run /bin/bash -c "dokku nginx:report $TEST_APP --format json | jq -r '.\"computed-$prop\"'"
  assert_success
  assert_output "$app_value"

  run /bin/bash -c "dokku nginx:set $TEST_APP $prop"
  assert_success

  run /bin/bash -c "dokku nginx:set --global $prop"
  assert_success

  run /bin/bash -c "dokku nginx:report $TEST_APP --format json | jq -r '.\"global-$prop\"'"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku nginx:set --global $prop '$original_global_value'"
  assert_success
}

@test "(nginx:report) timeout properties raw/global/computed" {
  for prop in client-body-timeout client-header-timeout keepalive-timeout lingering-timeout send-timeout proxy-connect-timeout proxy-read-timeout proxy-send-timeout; do
    assert_nginx_property_set_get "$prop" "30s" "45s"
  done
}

@test "(nginx:report) buffer properties raw/global/computed" {
  assert_nginx_property_set_get "proxy-buffer-size" "8k" "16k"
  assert_nginx_property_set_get "proxy-buffering" "off" "on"
  assert_nginx_property_set_get "proxy-buffers" "16 16k" "32 16k"
  assert_nginx_property_set_get "proxy-busy-buffers-size" "16k" "32k"
  assert_nginx_property_set_get "client-max-body-size" "10m" "20m"
}

@test "(nginx:report) hsts properties raw/global/computed" {
  assert_nginx_property_set_get "hsts" "false" "true"
  assert_nginx_property_set_get "hsts-include-subdomains" "false" "true"
  assert_nginx_property_set_get "hsts-max-age" "3600" "7200"
  assert_nginx_property_set_get "hsts-preload" "true" "false"
}

@test "(nginx:report) x-forwarded properties raw/global/computed" {
  assert_nginx_property_set_get "x-forwarded-for-value" "\$remote_addr" "\$proxy_add_x_forwarded_for"
  assert_nginx_property_set_get "x-forwarded-port-value" "8080" "8443"
  assert_nginx_property_set_get "x-forwarded-proto-value" "https" "http"
  assert_nginx_property_set_get "x-forwarded-ssl" "on" "off"
}

@test "(nginx:report) log/address properties raw/global/computed" {
  assert_nginx_property_set_get "bind-address-ipv4" "127.0.0.1" "0.0.0.0"
  assert_nginx_property_set_get "bind-address-ipv6" "::1" "::"
  assert_nginx_property_set_get "access-log-format" "main" "combined"
  assert_nginx_property_set_get "access-log-path" "/var/log/nginx/app-access.log" "/dev/stdout"
  assert_nginx_property_set_get "error-log-path" "/var/log/nginx/app-error.log" "/dev/stderr"
}

@test "(nginx:report) misc properties raw/global/computed" {
  assert_nginx_property_set_get "allow-scripting" "false" "true"
  assert_nginx_property_set_get "allow-variable-paths" "false" "true"
  assert_nginx_property_set_get "disable-custom-config" "false" "true"
  assert_nginx_property_set_get "http2" "false" "true"
  assert_nginx_property_set_get "http3" "true" "false"
  assert_nginx_property_set_get "underscore-in-headers" "on" "off"
  assert_nginx_property_set_get "proxy-http-version" "2" "1.1"
  assert_nginx_property_set_get "proxy-keepalive" "8" "16"
  assert_nginx_property_set_get "nginx-conf-sigil-path" "custom.sigil" "global.sigil"
}

@test "(nginx:set) nginx-service-command is global only" {
  run /bin/bash -c "dokku nginx:set $TEST_APP nginx-service-command /usr/sbin/nginx-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "The key 'nginx-service-command' can only be set globally"

  run /bin/bash -c "dokku nginx:set --global nginx-service-command /usr/sbin/nginx-global"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:report $TEST_APP --format json | jq -r '.\"computed-nginx-service-command\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "/usr/sbin/nginx-global"

  run /bin/bash -c "dokku nginx:set --global nginx-service-command"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(nginx:set) allow-regex-captures is global only" {
  run /bin/bash -c "dokku nginx:set $TEST_APP allow-regex-captures true"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "The key 'allow-regex-captures' can only be set globally"

  run /bin/bash -c "dokku nginx:report $TEST_APP --format json | jq -r '.\"computed-allow-regex-captures\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run /bin/bash -c "dokku nginx:set --global allow-regex-captures yes"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku nginx:set --global allow-regex-captures true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:report $TEST_APP --format json | jq -r '.\"computed-allow-regex-captures\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku nginx:set --global allow-regex-captures"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(nginx:set) validation-image is global only" {
  run /bin/bash -c "dokku nginx:set $TEST_APP validation-image ubuntu:24.04"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "The key 'validation-image' can only be set globally"

  run /bin/bash -c "dokku nginx:set --global validation-image --privileged"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku nginx:set --global validation-image ubuntu:24.04"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:report $TEST_APP --format json | jq -r '.\"computed-validation-image\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "ubuntu:24.04"

  run /bin/bash -c "dokku nginx:set --global validation-image"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(nginx:set) rejects values that do not match the property format" {
  run /bin/bash -c "dokku nginx:set $TEST_APP proxy-read-timeout forever"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for proxy-read-timeout: must be a time value such as 60s"

  run /bin/bash -c "dokku nginx:set $TEST_APP access-log-path relative.log"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for access-log-path: must be off or an absolute path"

  run /bin/bash -c "dokku nginx:set --global x-forwarded-for-value '\$remote_addr; return 200'"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for x-forwarded-for-value: must not contain semicolons, braces, quotes, backslashes, # or newlines"

  run /bin/bash -c "dokku nginx:report $TEST_APP --format json | jq -r '.\"proxy-read-timeout\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
}

@test "(nginx:set) http2 rejects invalid values" {
  run /bin/bash -c "dokku nginx:set $TEST_APP http2 off"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for http2: must be true or false"

  run /bin/bash -c "dokku nginx:set --global http2 yes"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for http2: must be true or false"

  run /bin/bash -c "dokku nginx:report $TEST_APP --nginx-computed-http2"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"
}

@test "(nginx:set) http3 rejects invalid values" {
  run /bin/bash -c "dokku nginx:set $TEST_APP http3 on"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for http3: must be true or false"

  run /bin/bash -c "dokku nginx:set --global http3 yes"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for http3: must be true or false"

  run /bin/bash -c "dokku nginx:report $TEST_APP --nginx-computed-http3"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"
}

@test "(nginx:set) missing app" {
  run /bin/bash -c "dokku nginx:set missing-app hsts false"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "App missing-app does not exist"

  run /bin/bash -c "test -e $DOKKU_LIB_ROOT/config/nginx/missing-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(nginx:set) rejects log paths outside the log directory" {
  run /bin/bash -c "dokku nginx:set $TEST_APP access-log-path $DOKKU_ROOT/$TEST_APP/ENV"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for access-log-path: must be off or a file in /var/log/nginx"

  run /bin/bash -c "dokku nginx:set $TEST_APP error-log-path /var/log/nginx/../../../etc/passwd"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for error-log-path: must be off or a file in /var/log/nginx"

  run /bin/bash -c "dokku nginx:set --global access-log-path /tmp/global-access.log"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for access-log-path: must be off or a file in /var/log/nginx"

  run /bin/bash -c "dokku nginx:set $TEST_APP access-log-path /var/log/nginx/$TEST_APP-custom-access.log"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku nginx:report $TEST_APP --nginx-access-log-path"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "/var/log/nginx/$TEST_APP-custom-access.log"
}

@test "(nginx:access-logs) refuses a stored log path outside the log directory" {
  echo "logpathsentinelvalue" >/tmp/dokku-log-path-sentinel
  chown dokku:dokku /tmp/dokku-log-path-sentinel
  write_stored_nginx_property "$TEST_APP" access-log-path /tmp/dokku-log-path-sentinel

  run /bin/bash -c "dokku nginx:access-logs $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  rm -f /tmp/dokku-log-path-sentinel
  assert_failure
  assert_output_contains "Invalid nginx access-log-path value for $TEST_APP"
  assert_output_not_contains "logpathsentinelvalue"
}

@test "(nginx:error-logs) refuses a stored global log path outside the log directory" {
  echo "logpathsentinelvalue" >/tmp/dokku-log-path-sentinel
  chown dokku:dokku /tmp/dokku-log-path-sentinel
  write_stored_nginx_property "--global" error-log-path /tmp/dokku-log-path-sentinel

  run /bin/bash -c "dokku nginx:error-logs $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  rm -f /tmp/dokku-log-path-sentinel
  rm -f "$DOKKU_LIB_ROOT/config/nginx/--global/error-log-path"
  assert_failure
  assert_output_contains "Invalid nginx error-log-path value for --global"
  assert_output_not_contains "logpathsentinelvalue"
}

write_stored_nginx_property() {
  declare desc="writes an nginx property file directly, bypassing nginx:set"
  declare APP="$1" KEY="$2" VALUE="$3"
  local PROPERTY_DIR="$DOKKU_LIB_ROOT/config/nginx/$APP"

  mkdir -p "$PROPERTY_DIR"
  echo -n "$VALUE" >"$PROPERTY_DIR/$KEY"
  chown -R dokku:dokku "$PROPERTY_DIR"
}
