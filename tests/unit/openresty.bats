#!/usr/bin/env bats

load test_helper

OPENRESTY_OTHER_APP="${TEST_APP}-other"

setup() {
  global_setup
  dokku nginx:stop
  dokku openresty:set --global letsencrypt-server https://acme-staging-v02.api.letsencrypt.org/directory
  dokku openresty:set --global letsencrypt-email
  dokku openresty:start
  create_app
}

teardown() {
  if [[ -n "${RESTORE_PUBLISH_ADDRESSES+x}" ]]; then
    dokku openresty:set --global publish-addresses "$RESTORE_PUBLISH_ADDRESSES" >/dev/null || true
  fi
  dokku openresty:set --global log-level >/dev/null 2>&1 || true
  dokku openresty:set --global validator-policy >/dev/null 2>&1 || true
  dokku openresty:set --global allow-loopback >/dev/null 2>&1 || true
  dokku openresty:set --global allow-unmapped-ports >/dev/null 2>&1 || true
  dokku --force apps:destroy "$OPENRESTY_OTHER_APP" >/dev/null 2>&1 || true
  rm -rf /tmp/dokku-openresty-validator-policy
  for key in bind-address-ipv6 keepalive-timeout client-body-timeout client-header-timeout client-max-body-size; do
    dokku openresty:set --global "$key" >/dev/null || true
  done
  global_teardown
  destroy_app
  dokku openresty:stop
  dokku nginx:start
}

@test "(openresty:report) --global --openresty-computed-letsencrypt-server" {
  run /bin/bash -c "dokku openresty:report --global --openresty-computed-letsencrypt-server"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "https://acme-staging-v02.api.letsencrypt.org/directory"

  run /bin/bash -c "dokku openresty:report --global --openresty-global-letsencrypt-server"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "https://acme-staging-v02.api.letsencrypt.org/directory"
}

@test "(openresty:report) --global raw and computed keys in --format json" {
  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"global-letsencrypt-server\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "https://acme-staging-v02.api.letsencrypt.org/directory"

  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"computed-letsencrypt-server\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "https://acme-staging-v02.api.letsencrypt.org/directory"

  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"global-letsencrypt-email\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"computed-letsencrypt-email\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"global-image\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"computed-image\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_exists

  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"global-allowed-letsencrypt-domains-func-base64\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"computed-allowed-letsencrypt-domains-func-base64\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_exists

  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"global-hsts\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"computed-hsts\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  for key in image letsencrypt-email letsencrypt-server allowed-letsencrypt-domains-func-base64; do
    run /bin/bash -c "dokku openresty:report --global --format json | jq -e \"has(\\\"$key\\\")\""
    echo "key: $key"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output "false"
  done
}

@test "(openresty:report) --global global vs computed image" {
  run /bin/bash -c "dokku openresty:report --global --openresty-global-image"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report --global --openresty-computed-image"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_exists

  run /bin/bash -c "dokku openresty:set --global image dokku/openresty-docker-proxy:0.5.6"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report --global --openresty-global-image"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "dokku/openresty-docker-proxy:0.5.6"

  run /bin/bash -c "dokku openresty:report --global --openresty-computed-image"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "dokku/openresty-docker-proxy:0.5.6"

  run /bin/bash -c "dokku openresty:set --global image"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report --global --openresty-global-image"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report --global --openresty-computed-image"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_exists
}

@test "(openresty:report) --global log-level raw vs computed" {
  run /bin/bash -c "dokku openresty:report --global --openresty-global-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report --global --openresty-computed-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "ERROR"

  run /bin/bash -c "dokku openresty:set --global log-level DEBUG"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report --global --openresty-global-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "DEBUG"

  run /bin/bash -c "dokku openresty:report --global --openresty-computed-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "DEBUG"

  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"global-log-level\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "DEBUG"

  run /bin/bash -c "dokku openresty:report --global --format json | jq -r '.\"computed-log-level\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "DEBUG"

  run /bin/bash -c "dokku openresty:set --global log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report --global --openresty-global-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report --global --openresty-computed-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "ERROR"
}

@test "(openresty:report) per-app raw vs global vs computed for bind-address-ipv6" {
  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-bind-address-ipv6"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-global-bind-address-ipv6"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-bind-address-ipv6"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "::"

  run /bin/bash -c "dokku openresty:set $TEST_APP bind-address-ipv6 ::1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-bind-address-ipv6"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "::1"

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-bind-address-ipv6"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "::1"

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-global-bind-address-ipv6"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:set $TEST_APP bind-address-ipv6"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-bind-address-ipv6"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "::"
}

@test "(openresty:report) per-app inherits global value, per-app overrides global" {
  run /bin/bash -c "dokku openresty:set --global keepalive-timeout 90s"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-keepalive-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-global-keepalive-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "90s"

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-keepalive-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "90s"

  run /bin/bash -c "dokku openresty:set $TEST_APP keepalive-timeout 30s"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-keepalive-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "30s"

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-keepalive-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "30s"

  run /bin/bash -c "dokku openresty:report $TEST_APP --format json | jq -r '.\"keepalive-timeout\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "30s"

  run /bin/bash -c "dokku openresty:report $TEST_APP --format json | jq -r '.\"global-keepalive-timeout\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "90s"

  run /bin/bash -c "dokku openresty:report $TEST_APP --format json | jq -r '.\"computed-keepalive-timeout\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "30s"

  run /bin/bash -c "dokku openresty:set $TEST_APP keepalive-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:set --global keepalive-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-keepalive-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "75s"
}

@test "(openresty:report) client-header-timeout reads its own property key" {
  run /bin/bash -c "dokku openresty:set $TEST_APP client-body-timeout 99s"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-client-header-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "60s"

  run /bin/bash -c "dokku openresty:set $TEST_APP client-header-timeout 30s"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-client-header-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "30s"

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-client-header-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "30s"

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-client-body-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "99s"
}

@test "(openresty:report) client-max-body-size computed default is 1m" {
  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-client-max-body-size"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-client-max-body-size"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1m"
}

@test "(openresty) per-app properties are settable globally" {
  run /bin/bash -c "dokku openresty:set --global keepalive-timeout 90s"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report --global --openresty-global-keepalive-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "90s"

  run /bin/bash -c "dokku openresty:report --global --openresty-computed-keepalive-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "90s"

  run /bin/bash -c "dokku openresty:set --global keepalive-timeout"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(openresty) global-only keys" {
  for key in allow-loopback allow-regex-captures allow-unmapped-ports allowed-letsencrypt-domains-func-base64 image log-level letsencrypt-email letsencrypt-server validator-policy; do
    run /bin/bash -c "dokku openresty:set $TEST_APP $key somevalue"
    echo "key: $key"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "can only be set globally"
  done

  run /bin/bash -c "dokku openresty:set $TEST_APP bind-address-ipv4 127.0.0.1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-bind-address-ipv4"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "127.0.0.1"

  run /bin/bash -c "dokku openresty:set $TEST_APP bind-address-ipv4"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(openresty:set) validator-policy must be a valid policy file" {
  mkdir -p /tmp/dokku-openresty-validator-policy
  chmod 0755 /tmp/dokku-openresty-validator-policy
  echo "version: 1" >/tmp/dokku-openresty-validator-policy/policy.yml
  printf 'version: 1\nunknown: true\n' >/tmp/dokku-openresty-validator-policy/invalid.yml
  chmod 0644 /tmp/dokku-openresty-validator-policy/policy.yml /tmp/dokku-openresty-validator-policy/invalid.yml

  run /bin/bash -c "dokku openresty:set --global validator-policy policy.yml"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku openresty:set --global validator-policy /tmp/dokku-openresty-validator-policy/invalid.yml"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku openresty:set --global validator-policy /tmp/dokku-openresty-validator-policy/policy.yml"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report --global --openresty-global-validator-policy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "/tmp/dokku-openresty-validator-policy/policy.yml"

  run /bin/bash -c "dokku openresty:set --global validator-policy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report --global --openresty-global-validator-policy"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
}

@test "(openresty) openresty:help" {
  run /bin/bash -c "dokku openresty"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage the openresty proxy integration"
  help_output="$output"

  run /bin/bash -c "dokku openresty:help"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage the openresty proxy integration"
  assert_output "$help_output"
}

@test "(openresty) single domain" {
  run /bin/bash -c "dokku proxy:set $TEST_APP openresty"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP convert_to_dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response "http" "$TEST_APP.dokku.me" "80" "" "python/http.server"
}

@test "(openresty) multiple domains" {
  run /bin/bash -c "dokku proxy:set $TEST_APP openresty"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku domains:add $TEST_APP $TEST_APP.dokku.me"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku domains:add $TEST_APP $TEST_APP-2.dokku.me"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP convert_to_dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response "http" "$TEST_APP.dokku.me" "80" "" "python/http.server"
  assert_http_localhost_response "http" "$TEST_APP-2.dokku.me" "80" "" "python/http.server"
}

@test "(openresty) ssl" {
  run /bin/bash -c "dokku builder-herokuish:set $TEST_APP allowed true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:set $TEST_APP openresty"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_http_localhost_response "http" "$TEST_APP.dokku.me" "80" "" "python/http.server"

  run /bin/bash -c "dokku ports:report $TEST_APP --ports-map-detected"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "http:80:5000"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.letsencrypt\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run /bin/bash -c "dokku openresty:set --global letsencrypt-email test@example.com"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:stop"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:start"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:inspect $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.letsencrypt\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku ports:report $TEST_APP --ports-map-detected"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "http:80:5000 https:443:5000"
}

@test "(openresty) allowed-domains" {
  run /bin/bash -c "dokku proxy:set $TEST_APP openresty"
  echo "output: $output"
  echo "status: $status"
  assert_success

  value="$(echo 'return true' | base64 -w 0)"
  run /bin/bash -c "dokku openresty:set --global allowed-letsencrypt-domains-func-base64 $value"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:start"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker exec openresty-openresty-1 /usr/local/openresty/nginx/sbin/nginx -t"
  echo "output: $output"
  echo "status: $status"
  assert_success

  body='allowed_domains = {"domain.com", "extra-domain.com"}
  for index, value in ipairs(allowed_domains) do
    if value == domain then
      return true
    end
  end
  return false
  '
  value="$(echo "$body" | base64 -w 0)"
  run /bin/bash -c "dokku openresty:set --global allowed-letsencrypt-domains-func-base64 $value"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:stop"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:start"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker exec openresty-openresty-1 /usr/local/openresty/nginx/sbin/nginx -t"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:set --global allowed-letsencrypt-domains-func-base64"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:stop"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:start"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(openresty) includes" {
  run /bin/bash -c "dokku proxy:set $TEST_APP openresty"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP add_openresty_include
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:inspect $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.include-http-example.conf\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "IyBmb3JjZSB0aGUgY2hhcmFjdGVyIHNldCB0byB1dGYtOApjaGFyc2V0IFVURi04Owo="

  run /bin/bash -c "docker logs openresty-openresty-1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker exec openresty-openresty-1 /usr/local/openresty/nginx/sbin/nginx -t"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker exec openresty-openresty-1 cat /etc/nginx/sites-enabled/sites.conf"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "force the character set to utf-8"
  assert_output_contains "charset UTF-8;"
}

@test "(openresty) [security] eval injection via malicious include filename" {
  rm -f /tmp/openresty-include

  run /bin/bash -c "dokku proxy:set $TEST_APP openresty"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP add_openresty_include_unsafe
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "unsafe filename" -1

  # No injection payload to test since we're using a simple space character
  # The test should have failed during core-post-extract, not during eval
}

@test "(openresty) label management" {
  run /bin/bash -c "dokku proxy:set $TEST_APP openresty"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:labels:add $TEST_APP openresty.directive value"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:labels:show $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "openresty.directive=value"

  run /bin/bash -c "dokku openresty:labels:show $TEST_APP openresty.directive"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "value"

  run /bin/bash -c "dokku openresty:labels:show $TEST_APP openresty.directive2"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists

  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.directive\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "value"

  run /bin/bash -c "dokku openresty:labels:remove $TEST_APP openresty.directive"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:labels:show $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "openresty.directive=value"

  run /bin/bash -c "dokku openresty:labels:show $TEST_APP openresty.directive"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.directive\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists
}

@test "(openresty) healthcheck labels from app.json" {
  run /bin/bash -c "dokku proxy:set $TEST_APP openresty"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP setup_openresty_readiness_healthcheck
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.upstream-max-fails\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.upstream-fail-timeout\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "2s"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.proxy-next-upstream-timeout\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "5s"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.healthcheck-path\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "/"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.healthcheck-interval\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "2"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.healthcheck-timeout\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "5"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.healthcheck-fall\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "3"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.healthcheck-host\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$TEST_APP.dokku.me"

  run /bin/bash -c "docker exec openresty-openresty-1 /usr/local/openresty/nginx/sbin/nginx -t"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker exec openresty-openresty-1 cat /etc/nginx/sites-enabled/sites.conf"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "max_fails=1 fail_timeout=2s;"
  assert_output_contains "proxy_next_upstream_timeout 5s;"

  sleep 5

  run /bin/bash -c "docker exec openresty-openresty-1 wget -qO- http://127.0.0.1:8999/upstream-healthcheck-status"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Upstream $TEST_APP-web-5000"
  assert_output_contains " UP"
  assert_output_contains "(NO checkers)" 0

  assert_http_localhost_response "http" "$TEST_APP.dokku.me" "80" "" "python/http.server"
}

@test "(openresty) no healthcheck labels without readiness check" {
  run /bin/bash -c "dokku proxy:set $TEST_APP openresty"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP convert_to_dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.upstream-max-fails\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.proxy-next-upstream-timeout\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.healthcheck-path\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists
}

@test "(openresty) healthcheck headers from app.json" {
  run /bin/bash -c "dokku proxy:set $TEST_APP openresty"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP setup_openresty_readiness_healthcheck_headers
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.healthcheck-header.X-Check\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "dokku"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.healthcheck-host\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "check.dokku.me"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"openresty.healthcheck-header.Host\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists

  assert_http_localhost_response "http" "$TEST_APP.dokku.me" "80" "" "python/http.server"
}

@test "(openresty) invalid stored healthcheck path fails restart" {
  run /bin/bash -c "dokku proxy:set $TEST_APP openresty"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP setup_openresty_readiness_healthcheck
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "jq '.healthchecks.web[0].path = \"/health check\"' /var/lib/dokku/data/app-json/$TEST_APP/app.json > /var/lib/dokku/data/app-json/$TEST_APP/app.json.tmp && mv /var/lib/dokku/data/app-json/$TEST_APP/app.json.tmp /var/lib/dokku/data/app-json/$TEST_APP/app.json"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:restart $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid app.json healthcheck path for openresty" -1
}
@test "(openresty:labels:add) refuses label values with quotes or line breaks" {
  run dokku openresty:labels:add "$TEST_APP" "openresty.directive" "x' --privileged -v /:/host '"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku openresty:labels:add "$TEST_APP" "openresty.directive" $'x\nother=value'
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "test -s $DOKKU_LIB_ROOT/config/openresty/$TEST_APP/labels"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(openresty:labels:add) refuses label names the app does not own" {

  run dokku openresty:labels:add "$TEST_APP" "openresty.domains" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku openresty:labels:add "$TEST_APP" "openresty.include-http-test.conf" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku openresty:labels:add "$TEST_APP" "openresty.route.0.path" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku openresty:labels:add "$TEST_APP" "com.dokku.app-name" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "test -s $DOKKU_LIB_ROOT/config/openresty/$TEST_APP/labels"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(openresty:labels:add) refuses backslashes" {
  run dokku openresty:labels:add "$TEST_APP" "openresty.directive" 'x\x27 --privileged -v /:/host \n'
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "test -s $DOKKU_LIB_ROOT/config/openresty/$TEST_APP/labels"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(openresty) [labels] each stored label is passed as a single argument" {
  dokku proxy:set "$TEST_APP" openresty
  dokku ports:set "$TEST_APP" http:80:5000
  run dokku openresty:labels:add "$TEST_APP" "openresty.directive" "x --privileged -v /:/host"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  local fields="$output"

  run /bin/bash -c 'grep -cxF -- "$2" <<<"$1"' _ "$fields" "openresty.directive=x --privileged -v /:/host"
  echo "output: $output"
  echo "status: $status"
  assert_output "1"

  run /bin/bash -c 'grep -cxE -- "--privileged|-v|/:/host" <<<"$1"' _ "$fields"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

@test "(openresty) [labels] invalid stored labels stop the deploy" {
  dokku proxy:set "$TEST_APP" openresty
  dokku ports:set "$TEST_APP" http:80:5000
  mkdir -p "$DOKKU_LIB_ROOT/config/openresty/$TEST_APP"
  printf '%s\n' "openresty.directive=x' --privileged -v /:/host '" >"$DOKKU_LIB_ROOT/config/openresty/$TEST_APP/labels"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/config/openresty/$TEST_APP"

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "openresty:labels:remove"
}
@test "(openresty:set) refuses values that do not match the property format" {
  run dokku openresty:set "$TEST_APP" client-max-body-size "1m' --privileged '"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku openresty:set "$TEST_APP" client-max-body-size "1m; lua_code_cache off"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku openresty:set "$TEST_APP" x-forwarded-for-value "\$remote_addr }"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku openresty:set "$TEST_APP" x-forwarded-for-value $'$remote_addr\nreturn 200'
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku openresty:set "$TEST_APP" disable-custom-config yes
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku openresty:set "$TEST_APP" client-max-body-size 10m
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-client-max-body-size"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "10m"
}

@test "(openresty) [settings] invalid stored values stop the deploy" {
  dokku proxy:set "$TEST_APP" openresty
  dokku ports:set "$TEST_APP" http:80:5000
  mkdir -p "$DOKKU_LIB_ROOT/config/openresty/$TEST_APP"
  printf '%s' "1m' --privileged '" >"$DOKKU_LIB_ROOT/config/openresty/$TEST_APP/client-max-body-size"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/config/openresty/$TEST_APP"

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid openresty client-max-body-size value"
}

@test "(openresty:set) disable-custom-config skips include files" {
  dokku proxy:set "$TEST_APP" openresty
  dokku ports:set "$TEST_APP" http:80:5000
  mkdir -p "$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP/openresty-http-includes"
  printf 'add_header X-Test 1;\n' >"$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP/openresty-http-includes/test.conf"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP"

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  local fields="$output"

  run /bin/bash -c 'grep -c "^--label=openresty.include-http-test.conf=" <<<"$1"' _ "$fields"
  echo "output: $output"
  echo "status: $status"
  assert_output "1"

  run dokku openresty:set "$TEST_APP" disable-custom-config true
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-disable-custom-config"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  fields="$output"

  run /bin/bash -c 'grep -c "^--label=openresty.include-http-test.conf=" <<<"$1"' _ "$fields"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

@test "(openresty) [includes] include files with disallowed directives stop the deploy" {
  dokku proxy:set "$TEST_APP" openresty
  dokku ports:set "$TEST_APP" http:80:5000
  mkdir -p "$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP/openresty-http-includes"
  printf 'init_by_lua_block {\n  ngx.log(ngx.ERR, "test")\n}\n' >"$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP/openresty-http-includes/test.conf"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP"

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "include file is not allowed: test.conf"
}

@test "(openresty) [includes] include files that serve paths or use sockets stop the deploy" {
  local INCLUDE_DIR="$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP/openresty-http-includes"
  dokku proxy:set "$TEST_APP" openresty
  dokku ports:set "$TEST_APP" http:80:5000
  mkdir -p "$INCLUDE_DIR"
  printf 'location /served/ {\n  alias /etc/resty-auto-ssl/;\n  autoindex on;\n}\n' >"$INCLUDE_DIR/test.conf"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP"

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains 'alias /etc/resty-auto-ssl/ is not allowed'

  printf 'location /upstream/ {\n  proxy_pass http://unix:/var/run/docker.sock:/;\n}\n' >"$INCLUDE_DIR/test.conf"
  chown dokku:dokku "$INCLUDE_DIR/test.conf"

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains 'proxy_pass http://unix:/var/run/docker.sock:/ may not use a unix socket'
}

@test "(openresty) [includes] script handlers need allow-scripting" {
  local INCLUDE_DIR="$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP/openresty-http-includes"
  dokku proxy:set "$TEST_APP" openresty
  dokku ports:set "$TEST_APP" http:80:5000
  mkdir -p "$INCLUDE_DIR"
  printf 'location /handler {\n  content_by_lua_block {\n    ngx.say("ok")\n  }\n}\n' >"$INCLUDE_DIR/test.conf"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP"

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains 'the content_by_lua_block directive runs code in nginx worker processes, which needs the allow-scripting openresty property'

  run dokku openresty:set "$TEST_APP" allow-scripting true
  echo "output: $output"
  echo "status: $status"
  assert_success

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  local fields="$output"

  run /bin/bash -c 'grep -c "^--label=openresty.include-http-test.conf=" <<<"$1"' _ "$fields"
  echo "output: $output"
  echo "status: $status"
  assert_output "1"
}

@test "(openresty) [includes] variable uri targets need allow-variable-paths" {
  local INCLUDE_DIR="$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP/openresty-http-includes"
  dokku proxy:set "$TEST_APP" openresty
  dokku ports:set "$TEST_APP" http:80:5000
  mkdir -p "$INCLUDE_DIR"
  printf 'location /files/ {\n  try_files $uri =404;\n}\n' >"$INCLUDE_DIR/test.conf"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP"

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains 'try_files $uri may not use variables or regex captures unless the allow-variable-paths openresty property is set'

  run dokku openresty:set "$TEST_APP" allow-variable-paths true
  echo "output: $output"
  echo "status: $status"
  assert_success

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  printf 'location ~ ^/files/([a-z0-9_-]+)$ {\n  try_files /$1 =404;\n}\n' >"$INCLUDE_DIR/test.conf"
  chown dokku:dokku "$INCLUDE_DIR/test.conf"

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains 'try_files /$1 may not use $1'
}

@test "(openresty) [includes] snippets may only use the app's domains, ports and upstreams" {
  local INCLUDE_DIR="$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP/openresty-http-includes"
  local LOCATION_INCLUDE_DIR="$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP/openresty-location-includes"
  local OTHER_APP="$OPENRESTY_OTHER_APP"
  dokku proxy:set "$TEST_APP" openresty
  dokku ports:set "$TEST_APP" http:80:5000
  dokku domains:set "$TEST_APP" "$TEST_APP.${DOKKU_DOMAIN}"
  dokku apps:create "$OTHER_APP"
  dokku proxy:set "$OTHER_APP" openresty
  dokku ports:set "$OTHER_APP" http:80:5000 http:8082:5000
  mkdir -p "$INCLUDE_DIR"

  printf 'server_name other.%s;\n' "$DOKKU_DOMAIN" >"$INCLUDE_DIR/test.conf"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP"
  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "is not in the app's domains"

  printf 'server_name %s.%s;\n' "$TEST_APP" "$DOKKU_DOMAIN" >"$INCLUDE_DIR/test.conf"
  chown dokku:dokku "$INCLUDE_DIR/test.conf"
  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:set --global allow-unmapped-ports false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  printf 'listen 8082;\n' >"$INCLUDE_DIR/test.conf"
  chown dokku:dokku "$INCLUDE_DIR/test.conf"
  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "may not use a port outside the app's port mappings"

  printf 'listen 80 default_server;\n' >"$INCLUDE_DIR/test.conf"
  chown dokku:dokku "$INCLUDE_DIR/test.conf"
  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "may not use default_server"

  rm -f "$INCLUDE_DIR/test.conf"
  mkdir -p "$LOCATION_INCLUDE_DIR"
  printf 'proxy_pass http://%s-web-5000;\n' "$OTHER_APP" >"$LOCATION_INCLUDE_DIR/test.conf"
  chown -R dokku:dokku "$LOCATION_INCLUDE_DIR"
  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "that dokku keeps for its own upstreams and zones"

  printf 'proxy_pass http://%s-web-5000;\n' "$TEST_APP" >"$LOCATION_INCLUDE_DIR/test.conf"
  chown dokku:dokku "$LOCATION_INCLUDE_DIR/test.conf"
  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(openresty:set) allow-loopback and allow-unmapped-ports default to true" {
  local key
  for key in allow-loopback allow-unmapped-ports; do
    run /bin/bash -c "dokku openresty:set --global $key yes"
    echo "output: $output"
    echo "status: $status"
    assert_failure

    run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-$key"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output "true"

    run /bin/bash -c "dokku openresty:set --global $key false"
    echo "output: $output"
    echo "status: $status"
    assert_success

    run /bin/bash -c "dokku openresty:report --global --openresty-global-$key"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output "false"

    run /bin/bash -c "dokku openresty:report $TEST_APP --openresty-computed-$key"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output "false"

    run /bin/bash -c "dokku openresty:set --global $key"
    echo "output: $output"
    echo "status: $status"
    assert_success
  done
}

@test "(openresty) [includes] snippets may listen on loopback addresses and unmapped ports unless turned off" {
  local INCLUDE_DIR="$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP/openresty-http-includes"
  dokku proxy:set "$TEST_APP" openresty
  dokku ports:set "$TEST_APP" http:80:5000
  mkdir -p "$INCLUDE_DIR"

  printf 'listen 127.0.0.1:18999;\n' >"$INCLUDE_DIR/test.conf"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP"
  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:set --global allow-loopback false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "may not use the address 127.0.0.1"

  printf 'listen 18999;\n' >"$INCLUDE_DIR/test.conf"
  chown dokku:dokku "$INCLUDE_DIR/test.conf"
  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:set --global allow-unmapped-ports false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "may not use a port outside the app's port mappings"
}

@test "(openresty:set) refuses log paths outside the log directory" {
  run dokku openresty:set "$TEST_APP" access-log-path /etc/resty-auto-ssl/app.log
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for access-log-path: must be off or a file in /var/log/nginx"

  run dokku openresty:set --global error-log-path /var/log/nginx/../../etc/app.log
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for error-log-path: must be off or a file in /var/log/nginx"

  run dokku openresty:set "$TEST_APP" access-log-path /var/log/nginx/custom-access.log
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(openresty) [settings] stored log paths outside the log directory stop the deploy" {
  dokku proxy:set "$TEST_APP" openresty
  dokku ports:set "$TEST_APP" http:80:5000
  mkdir -p "$DOKKU_LIB_ROOT/config/openresty/$TEST_APP"
  printf '%s' "/etc/resty-auto-ssl/app.log" >"$DOKKU_LIB_ROOT/config/openresty/$TEST_APP/access-log-path"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/config/openresty/$TEST_APP"

  run proxy_docker_args_fields openresty "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid openresty access-log-path value"
}

add_openresty_include() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  mkdir -p "$APP_REPO_DIR/openresty/http-includes"
  touch "$APP_REPO_DIR/openresty/http-includes/example.conf"
  echo "# force the character set to utf-8" >>"$APP_REPO_DIR/openresty/http-includes/example.conf"
  echo "charset UTF-8;" >>"$APP_REPO_DIR/openresty/http-includes/example.conf"

  mkdir -p "$APP_REPO_DIR/openresty/http-location-includes"
  touch "$APP_REPO_DIR/openresty/http-location-includes/example.conf"
  echo "# location-block" >>"$APP_REPO_DIR/openresty/http-location-includes/example.conf"
}

add_openresty_include_unsafe() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  mkdir -p "$APP_REPO_DIR/openresty/http-includes"
  # Create a filename with a space - simpler test that should be rejected by [^a-zA-Z0-9_.-]
  printf 'charset UTF-8;\n' >"$APP_REPO_DIR/openresty/http-includes/unsafe filename.conf"

  mkdir -p "$APP_REPO_DIR/openresty/http-location-includes"
  printf '# location\n' >"$APP_REPO_DIR/openresty/http-location-includes/unsafe filename.conf"
}

setup_openresty_readiness_healthcheck() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  APP_REPO_DIR="$(realpath "$APP_REPO_DIR")"

  convert_to_dockerfile "$APP" "$APP_REPO_DIR"
  mv "$APP_REPO_DIR/app-readiness.json" "$APP_REPO_DIR/app.json"
}

setup_openresty_readiness_healthcheck_headers() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  APP_REPO_DIR="$(realpath "$APP_REPO_DIR")"

  convert_to_dockerfile "$APP" "$APP_REPO_DIR"
  jq '.healthchecks.web[0].httpHeaders = [{"name": "X-Check", "value": "dokku"}, {"name": "Host", "value": "check.dokku.me"}]' "$APP_REPO_DIR/app-readiness.json" >"$APP_REPO_DIR/app.json"
}

@test "(openresty:set) --global publish-addresses" {
  RESTORE_PUBLISH_ADDRESSES="$(dokku openresty:report --global --openresty-global-publish-addresses)"

  run /bin/bash -c "dokku openresty:set --global publish-addresses 127.0.0.1,::1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:report --global --openresty-global-publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_output "127.0.0.1,::1"

  run /bin/bash -c "dokku openresty:report --global --openresty-computed-publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_output "127.0.0.1,::1"

  run /bin/bash -c "dokku openresty:show-config | grep -cxE ' *- \"(127\\.0\\.0\\.1|\\[::1\\]):80:80\"'"
  echo "output: $output"
  echo "status: $status"
  assert_output "2"

  run /bin/bash -c "dokku openresty:set --global publish-addresses 127.0.0.1,localhost"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku openresty:set --global publish-addresses '127.0.0.1, ::1'"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku openresty:set $TEST_APP publish-addresses 127.0.0.1"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku openresty:report --global --openresty-global-publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_output "127.0.0.1,::1"

  run /bin/bash -c "dokku openresty:set --global publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:show-config | grep -cxE ' *- \"80:80\"'"
  echo "output: $output"
  echo "status: $status"
  assert_output "1"
}

@test "(openresty:set) bind addresses only accept a single address" {
  run /bin/bash -c "dokku openresty:set $TEST_APP bind-address-ipv4 127.0.0.1,10.0.0.2"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "only accepts a single address"

  run /bin/bash -c "dokku openresty:set $TEST_APP bind-address-ipv4 127.0.0.1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku openresty:set $TEST_APP bind-address-ipv4"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(openresty:show-config) keeps special characters but not trailing spaces in a value" {
  local value=$'INFO "a" \\ # b: c\n    hostname: example'
  dokku openresty:set --global letsencrypt-email "$value "
  dokku openresty:show-config >"$BATS_TEST_TMPDIR/compose.yml"
  dokku openresty:set --global letsencrypt-email

  run /bin/bash -c "docker compose -p openresty -f '$BATS_TEST_TMPDIR/compose.yml' config --format json >'$BATS_TEST_TMPDIR/compose.json'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run jq -r '.services.openresty.environment.OPENRESTY_LETSENCRYPT_EMAIL' "$BATS_TEST_TMPDIR/compose.json"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$value"

  run jq -r '.services.openresty | has("hostname")' "$BATS_TEST_TMPDIR/compose.json"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"
}
