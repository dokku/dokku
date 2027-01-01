#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  dokku nginx:stop
  dokku caddy:set --global letsencrypt-server https://acme-staging-v02.api.letsencrypt.org/directory
  dokku caddy:set --global letsencrypt-email
  dokku caddy:start
  create_app
}

teardown() {
  if [[ -n "${RESTORE_PUBLISH_ADDRESSES+x}" ]]; then
    dokku caddy:set --global publish-addresses "$RESTORE_PUBLISH_ADDRESSES" >/dev/null || true
  fi
  dokku caddy:set --global log-level >/dev/null || true
  global_teardown
  destroy_app
  dokku caddy:stop
  dokku nginx:start
}

@test "(caddy:report) --global global vs computed log-level" {
  run /bin/bash -c "dokku caddy:report --global --caddy-global-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku caddy:report --global --caddy-computed-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "ERROR"

  run /bin/bash -c "dokku caddy:set --global log-level DEBUG"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:report --global --caddy-global-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "DEBUG"

  run /bin/bash -c "dokku caddy:report --global --caddy-computed-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "DEBUG"

  run /bin/bash -c "dokku caddy:set --global log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:report --global --caddy-global-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku caddy:report --global --caddy-computed-log-level"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "ERROR"
}

@test "(caddy:report) --global raw and computed keys in --format json" {
  run /bin/bash -c "dokku caddy:report --global --format json | jq -r '.\"global-image\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku caddy:report --global --format json | jq -r '.\"computed-image\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_exists

  run /bin/bash -c "dokku caddy:report --global --format json | jq -r '.\"global-polling-interval\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku caddy:report --global --format json | jq -r '.\"computed-polling-interval\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "5s"
}

@test "(caddy) global-only keys" {
  for key in image letsencrypt-email letsencrypt-server log-level polling-interval; do
    run /bin/bash -c "dokku caddy:set $TEST_APP $key somevalue"
    echo "key: $key"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "can only be set globally"
  done

  run /bin/bash -c "dokku caddy:set $TEST_APP tls-internal true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku caddy:set $TEST_APP tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(caddy:report) tls-internal raw vs computed vs global" {
  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-computed-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-global-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku caddy:set $TEST_APP tls-internal true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-computed-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku caddy:set $TEST_APP tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-computed-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"
}

@test "(caddy:set) --global tls-internal" {
  run /bin/bash -c "dokku caddy:set --global tls-internal true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:report --global --caddy-global-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-computed-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-global-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku caddy:set $TEST_APP tls-internal false"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run /bin/bash -c "dokku caddy:report $TEST_APP --caddy-computed-tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run /bin/bash -c "dokku caddy:set $TEST_APP tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:set --global tls-internal"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(caddy) caddy:help" {
  run /bin/bash -c "dokku caddy"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage the caddy proxy integration"
  help_output="$output"

  run /bin/bash -c "dokku caddy:help"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "Manage the caddy proxy integration"
  assert_output "$help_output"
}

@test "(caddy) single domain" {
  run /bin/bash -c "dokku proxy:set $TEST_APP caddy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP convert_to_dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "curl --silent $(dokku url $TEST_APP)"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "python/http.server"
}

@test "(caddy) multiple domains" {
  run /bin/bash -c "dokku proxy:set $TEST_APP caddy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku domains:add $TEST_APP $TEST_APP.${DOKKU_DOMAIN}"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku domains:add $TEST_APP $TEST_APP-2.${DOKKU_DOMAIN}"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP convert_to_dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "curl --silent $TEST_APP.${DOKKU_DOMAIN}"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "python/http.server"

  run /bin/bash -c "curl --silent $TEST_APP-2.${DOKKU_DOMAIN}"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "python/http.server"
}

@test "(caddy) ssl" {
  run /bin/bash -c "dokku builder-herokuish:set $TEST_APP allowed true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:set $TEST_APP caddy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$TEST_APP.${DOKKU_DOMAIN}:80"

  run /bin/bash -c "dokku caddy:set --global letsencrypt-email test@example.com"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:stop"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:start"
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

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$TEST_APP.${DOKKU_DOMAIN}"

  run /bin/bash -c "dokku ports:report $TEST_APP --ports-map"
  echo "output: $output"
  echo "status: $status"
  assert_output_not_exists

  run /bin/bash -c "dokku ports:report $TEST_APP --ports-map-detected"
  echo "output: $output"
  echo "status: $status"
  assert_output "http:80:5000 https:443:5000"
}

@test "(caddy) label management" {
  run /bin/bash -c "dokku proxy:set $TEST_APP caddy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:labels:add $TEST_APP caddy.directive value"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:labels:show $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "caddy.directive=value"

  run /bin/bash -c "dokku caddy:labels:show $TEST_APP caddy.directive"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "value"

  run /bin/bash -c "dokku caddy:labels:show $TEST_APP caddy.directive2"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists

  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.directive\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "value"

  run /bin/bash -c "dokku caddy:labels:remove $TEST_APP caddy.directive"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:labels:show $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "caddy.directive=value"

  run /bin/bash -c "dokku caddy:labels:show $TEST_APP caddy.directive"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.directive\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists
}

@test "(caddy:labels:add) concurrent calls for the same app keep every label" {
  run run_concurrently 20 /bin/bash -c 'dokku caddy:labels:add "$1" "caddy.race$2" value' _ "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:labels:show $TEST_APP | grep -c 'caddy\.race[0-9]*=value'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "20"

  run run_concurrently 20 /bin/bash -c 'dokku caddy:labels:remove "$1" "caddy.race$2"' _ "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:labels:show $TEST_APP 2>/dev/null | grep -c 'caddy\.race[0-9]*=value'"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

@test "(caddy) healthcheck labels from app.json" {
  run /bin/bash -c "dokku proxy:set $TEST_APP caddy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP setup_caddy_readiness_healthcheck
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.reverse_proxy.health_uri\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "/"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.reverse_proxy.health_interval\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "2s"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.reverse_proxy.health_timeout\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "5s"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.reverse_proxy.health_headers.Host\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$TEST_APP.$DOKKU_DOMAIN"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.reverse_proxy.lb_try_duration\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "5s"

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.reverse_proxy.lb_try_interval\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "250ms"

  assert_http_localhost_response "http" "$TEST_APP.dokku.me" "80" "" "python/http.server"

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_http_localhost_response "http" "$TEST_APP.dokku.me" "80" "" "python/http.server"
}

@test "(caddy) healthcheck labels can be overridden" {
  run /bin/bash -c "dokku proxy:set $TEST_APP caddy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:labels:add $TEST_APP caddy.reverse_proxy.lb_try_duration 10s"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP setup_caddy_readiness_healthcheck
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.reverse_proxy.lb_try_duration\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "10s"

  assert_http_localhost_response "http" "$TEST_APP.dokku.me" "80" "" "python/http.server"
}

@test "(caddy) no healthcheck labels without readiness check" {
  run /bin/bash -c "dokku proxy:set $TEST_APP caddy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP convert_to_dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.reverse_proxy.health_uri\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.reverse_proxy.lb_try_duration\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_exists
}

@test "(caddy) invalid stored healthcheck path fails restart" {
  run /bin/bash -c "dokku proxy:set $TEST_APP caddy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP setup_caddy_readiness_healthcheck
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
  assert_output_contains "Invalid app.json healthcheck path for caddy" -1
}

@test "(caddy) healthcheck headers from app.json" {
  run /bin/bash -c "dokku proxy:set $TEST_APP caddy"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP setup_caddy_readiness_healthcheck_headers
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.reverse_proxy.health_headers.X-Check\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output '"dokku check"'

  run /bin/bash -c "docker inspect $TEST_APP.web.1 --format '{{ index .Config.Labels \"caddy.reverse_proxy.health_fails\" }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "2"

  sleep 5

  run /bin/bash -c "docker cp caddy-caddy-1:/config/caddy/Caddyfile.autosave - | tar -xO"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains 'X-Check "dokku check"'
  assert_output_contains "health_fails 2"

  run /bin/bash -c "docker logs caddy-caddy-1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Failed to convert caddyfile" 0

  assert_http_localhost_response "http" "$TEST_APP.dokku.me" "80" "" "python/http.server"
}
@test "(caddy:labels:add) refuses label values with quotes or line breaks" {
  run dokku caddy:labels:add "$TEST_APP" "caddy.header" "x' --privileged -v /:/host '"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku caddy:labels:add "$TEST_APP" "caddy.header" $'x\nother=value'
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "test -s $DOKKU_LIB_ROOT/config/caddy/$TEST_APP/labels"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(caddy:labels:add) refuses label names the app does not own" {

  run dokku caddy:labels:add "$TEST_APP" "caddy" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku caddy:labels:add "$TEST_APP" "caddy_1" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku caddy:labels:add "$TEST_APP" "caddy_1.reverse_proxy" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku caddy:labels:add "$TEST_APP" "traefik.enable" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku caddy:labels:add "$TEST_APP" "com.dokku.app-name" value
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "test -s $DOKKU_LIB_ROOT/config/caddy/$TEST_APP/labels"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(caddy:labels:add) refuses file and socket directives" {
  run dokku caddy:labels:add "$TEST_APP" "caddy.reverse_proxy" "unix//var/run/docker.sock"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "must not use a unix socket address"

  run dokku caddy:labels:add "$TEST_APP" "caddy.root" "* /data"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "the caddy root directive is not allowed"

  run dokku caddy:labels:add "$TEST_APP" "caddy.handle_path.0_file_server" "browse"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "the caddy file_server directive is not allowed"

  run /bin/bash -c "test -s $DOKKU_LIB_ROOT/config/caddy/$TEST_APP/labels"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run dokku caddy:labels:add "$TEST_APP" "caddy.route.0_reverse_proxy" "{{upstreams 5000}}"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(caddy:labels:add) stores backslashes literally" {
  run dokku caddy:labels:add "$TEST_APP" "caddy.header" 'x\x27 --privileged -v /:/host \n'
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat $DOKKU_LIB_ROOT/config/caddy/$TEST_APP/labels"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "caddy.header=x\x27 --privileged -v /:/host \n"
}

@test "(caddy) [labels] each stored label is passed as a single argument" {
  dokku proxy:set "$TEST_APP" caddy
  dokku ports:set "$TEST_APP" http:80:5000
  dokku domains:set "$TEST_APP" "$TEST_APP.dokku.me"
  run dokku caddy:labels:add "$TEST_APP" "caddy.header" 'x\x27 --privileged -v /:/host \n'
  echo "output: $output"
  echo "status: $status"
  assert_success

  run proxy_docker_args_fields caddy "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  local fields="$output"

  run /bin/bash -c 'grep -cxF -- "$2" <<<"$1"' _ "$fields" "caddy.header=x\x27 --privileged -v /:/host \n"
  echo "output: $output"
  echo "status: $status"
  assert_output "1"

  run /bin/bash -c 'grep -cxE -- "--privileged|-v|/:/host" <<<"$1"' _ "$fields"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

@test "(caddy) [labels] invalid stored labels stop the deploy" {
  dokku proxy:set "$TEST_APP" caddy
  dokku ports:set "$TEST_APP" http:80:5000
  dokku domains:set "$TEST_APP" "$TEST_APP.dokku.me"
  mkdir -p "$DOKKU_LIB_ROOT/config/caddy/$TEST_APP"
  printf '%s\n' "caddy.header=x' --privileged -v /:/host '" >"$DOKKU_LIB_ROOT/config/caddy/$TEST_APP/labels"
  chown -R dokku:dokku "$DOKKU_LIB_ROOT/config/caddy/$TEST_APP"

  run proxy_docker_args_fields caddy "$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "caddy:labels:remove"
}

setup_caddy_readiness_healthcheck() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  APP_REPO_DIR="$(realpath "$APP_REPO_DIR")"

  convert_to_dockerfile "$APP" "$APP_REPO_DIR"
  mv "$APP_REPO_DIR/app-readiness.json" "$APP_REPO_DIR/app.json"
}

setup_caddy_readiness_healthcheck_headers() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  APP_REPO_DIR="$(realpath "$APP_REPO_DIR")"

  convert_to_dockerfile "$APP" "$APP_REPO_DIR"
  jq '.healthchecks.web[0].attempts = 2 | .healthchecks.web[0].httpHeaders = [{"name": "X-Check", "value": "dokku check"}]' "$APP_REPO_DIR/app-readiness.json" >"$APP_REPO_DIR/app.json"
}

@test "(caddy:set) --global publish-addresses" {
  RESTORE_PUBLISH_ADDRESSES="$(dokku caddy:report --global --caddy-global-publish-addresses)"

  run /bin/bash -c "dokku caddy:set --global publish-addresses 127.0.0.1,::1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:report --global --caddy-global-publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_output "127.0.0.1,::1"

  run /bin/bash -c "dokku caddy:report --global --caddy-computed-publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_output "127.0.0.1,::1"

  run /bin/bash -c "dokku caddy:show-config | grep -cxE ' *- \"(127\\.0\\.0\\.1|\\[::1\\]):80:80\"'"
  echo "output: $output"
  echo "status: $status"
  assert_output "2"

  run /bin/bash -c "dokku caddy:set --global publish-addresses 127.0.0.1,localhost"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku caddy:set --global publish-addresses '127.0.0.1, ::1'"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku caddy:set $TEST_APP publish-addresses 127.0.0.1"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku caddy:report --global --caddy-global-publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_output "127.0.0.1,::1"

  run /bin/bash -c "dokku caddy:set --global publish-addresses"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:show-config | grep -cxE ' *- \"80:80\"'"
  echo "output: $output"
  echo "status: $status"
  assert_output "1"
}

@test "(caddy) publish-addresses binds the published ports" {
  RESTORE_PUBLISH_ADDRESSES="$(dokku caddy:report --global --caddy-global-publish-addresses)"

  run /bin/bash -c "dokku caddy:set --global publish-addresses 127.0.0.1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:stop"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku caddy:start"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker port caddy-caddy-1 80"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "127.0.0.1:80"
}

@test "(caddy:show-config) keeps special characters but not trailing spaces in a value" {
  local value=$'INFO "a" \\ # b: c\n    hostname: example'
  dokku caddy:set --global log-level "$value "
  dokku caddy:show-config >"$BATS_TEST_TMPDIR/compose.yml"
  dokku caddy:set --global log-level

  run /bin/bash -c "docker compose -p caddy -f '$BATS_TEST_TMPDIR/compose.yml' config --format json >'$BATS_TEST_TMPDIR/compose.json'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run jq -r '.services.caddy.labels["caddy.log.level"]' "$BATS_TEST_TMPDIR/compose.json"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "${value^^}"

  run jq -r '.services.caddy | has("hostname")' "$BATS_TEST_TMPDIR/compose.json"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"
}
