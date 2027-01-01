#!/usr/bin/env bash

# constants
DOKKU_ROOT=${DOKKU_ROOT:=~dokku}
DOCKER_BIN=${DOCKER_BIN:="docker"}
DOKKU_LIB_ROOT=${DOKKU_LIB_PATH:="/var/lib/dokku"}
DOKKU_DOMAIN=${DOKKU_DOMAIN:="dokku.me"}
PLUGIN_PATH=${PLUGIN_PATH:="$DOKKU_LIB_ROOT/plugins"}
PLUGIN_AVAILABLE_PATH=${PLUGIN_AVAILABLE_PATH:="$PLUGIN_PATH/available"}
PLUGIN_ENABLED_PATH=${PLUGIN_ENABLED_PATH:="$PLUGIN_PATH/enabled"}
PLUGIN_CORE_PATH=${PLUGIN_CORE_PATH:="$DOKKU_LIB_ROOT/core-plugins"}
PLUGIN_CORE_AVAILABLE_PATH=${PLUGIN_CORE_AVAILABLE_PATH:="$PLUGIN_CORE_PATH/available"}
CUSTOM_TEMPLATE_SSL_DOMAIN="customssltemplate.${DOKKU_DOMAIN}"
UUID=$(uuidgen)
TEST_APP="rdmtestapp-${UUID}"
TEST_NETWORK="test-network-${UUID}"
SKIPPED_TEST_ERR_MSG="previous test failed! skipping remaining tests..."
TEST_PLUGIN_NAME=smoke-test-plugin
TEST_PLUGIN_GIT_REPO=https://github.com/dokku/${TEST_PLUGIN_NAME}.git
TEST_PLUGIN_LOCAL_REPO="$(mktemp -d)/$TEST_PLUGIN_NAME"

# global setup() and teardown()
# skips remaining tests on first failure
global_setup() {
  [[ ! -f "${BATS_PARENT_TMPNAME}.skip" ]] || skip "$SKIPPED_TEST_ERR_MSG"

  free -m
  cleanup_apps
  cleanup_containers
}

global_teardown() {
  [[ -n "$BATS_TEST_COMPLETED" ]] || touch "${BATS_PARENT_TMPNAME}.skip"
  rm -f "${BATS_PARENT_TMPNAME}.skip" || true
  cleanup_apps
  cleanup_containers
}

cleanup_apps() {
  rm -rf $DOKKU_ROOT/*/nginx.conf

  dokku --quiet apps:list | xargs --no-run-if-empty -n1 dokku --force apps:destroy
}

cleanup_containers() {
  declare desc="removes containers created by dokku or the test suite, leaving other containers on the docker host alone"
  local filter devcontainers
  local filters=(
    "label=com.dokku.app-name"
    "label=dokku"
    "label=com.docker.compose.project=caddy"
    "label=com.docker.compose.project=haproxy"
    "label=com.docker.compose.project=openresty"
    "label=com.docker.compose.project=traefik"
    "label=com.docker.compose.project=vector"
    "name=^buildkit$"
  )

  devcontainers="$(docker container ls --quiet --no-trunc --filter "label=com.dokku.devcontainer=true")"
  for filter in "${filters[@]}"; do
    docker container ls --quiet --no-trunc --filter "$filter"
  done | sort -u | grep -vxF -e "${devcontainers:-__none__}" | xargs --no-run-if-empty -n1 docker container rm -f || true
}

clone_test_plugin() {
  git clone "$TEST_PLUGIN_GIT_REPO" "$TEST_PLUGIN_LOCAL_REPO"
}

remove_test_plugin() {
  rm -rf "${PLUGIN_ENABLED_PATH:?}/$TEST_PLUGIN_NAME" "${PLUGIN_AVAILABLE_PATH:?}/$TEST_PLUGIN_NAME"
  rm -rf "$TEST_PLUGIN_LOCAL_REPO"
}

# test functions
flunk() {
  {
    if [[ "$#" -eq 0 ]]; then
      cat -
    else
      echo "$*"
    fi
  }
  return 1
}

# ShellCheck doesn't know about $status from Bats
assert_success() {
  if [[ "$status" -ne 0 ]]; then
    flunk "command failed with exit status $status"
  elif [[ "$#" -gt 0 ]]; then
    assert_output "$1"
  fi
}

# ShellCheck doesn't know about $status from Bats
assert_failure() {
  if [[ "$status" -eq 0 ]]; then
    flunk "expected failed exit status"
  elif [[ "$#" -gt 0 ]]; then
    assert_output "$1"
  fi
}

assert_equal() {
  if [[ "$1" != "$2" ]]; then
    {
      echo "expected: $1"
      echo "actual:   $2"
    } | flunk
  fi
}

assert_not_equal() {
  if [[ "$1" == "$2" ]]; then
    {
      echo "unexpected: $1"
      echo "actual:     $2"
    } | flunk
  fi
}

# ShellCheck doesn't know about $output from Bats
assert_output() {
  local expected
  if [[ $# -eq 0 ]]; then
    expected="$(cat -)"
  else
    expected="$1"
  fi
  assert_equal "$expected" "$output"
}

# ShellCheck doesn't know about $output from Bats
assert_not_output() {
  local expected
  if [[ $# -eq 0 ]]; then
    unexpected="$(cat -)"
  else
    unexpected="$1"
  fi
  assert_not_equal "$unexpected" "$output"
}

# ShellCheck doesn't know about $output from Bats
assert_output_exists() {
  [[ -n "$output" ]] || flunk "expected output, found none"
}

# ShellCheck doesn't know about $output from Bats
assert_output_not_exists() {
  [[ -z "$output" ]] || flunk "expected no output, found some"
}

# ShellCheck doesn't know about $output from Bats
assert_output_contains() {
  local input="$output"
  local expected="$1"
  local count="${2:-1}"
  local found
  found=$(printf '%s' "$input" | { grep -F -o -- "$expected" || true; } | wc -l | tr -d ' ')

  if [[ "$count" -eq -1 ]]; then
    if [[ "$found" -gt 0 ]]; then
      return 0
    fi
    flunk "expected at least 1 occurrence of '$expected', found $found"
  fi

  [[ "$count" -eq "$found" ]] || flunk "expected $count occurrences of '$expected', found $found"
}

assert_output_not_contains() {
  assert_output_contains "$1" 0
}

# ShellCheck doesn't know about $lines from Bats
assert_line() {
  if [[ "$1" -ge 0 ]] 2>/dev/null; then
    assert_equal "$2" "${lines[$1]}"
  else
    local line
    for line in "${lines[@]}"; do
      [[ "$line" == "$1" ]] && return 0
    done
    flunk "expected line \`$1'"
  fi
}

# ShellCheck doesn't know about $lines from Bats
assert_line_count() {
  declare EXPECTED="$1"
  local num_lines="${#lines[@]}"
  assert_equal "$EXPECTED" "$num_lines"
}

refute_line() {
  if [[ "$1" -ge 0 ]] 2>/dev/null; then
    local num_lines="${#lines[@]}"
    if [[ "$1" -lt "$num_lines" ]]; then
      flunk "output has $num_lines lines"
    fi
  else
    local line
    for line in "${lines[@]}"; do
      if [[ "$line" == "$1" ]]; then
        flunk "expected to not find line \`$line'"
      fi
    done
  fi
}

assert() {
  if ! "$*"; then
    flunk "failed: $*"
  fi
}

assert_exit_status() {
  assert_equal "$status" "$1"
}

# dokku functions
create_app() {
  local APP="$1"
  local TEST_APP=${APP:=$TEST_APP}
  dokku apps:create "$TEST_APP"
}

create_key() {
  ssh-keygen -P "" -f /tmp/testkey &>/dev/null
}

destroy_app() {
  declare RC="${1:-0}" APP="$2"
  local TEST_APP=${APP:=$TEST_APP}
  dokku --force apps:destroy "$TEST_APP"
  return "$RC"
}

destroy_key() {
  rm -f /tmp/testkey* &>/dev/null || true
}

# Run a plugn trigger via `dokku plugin:trigger`, capturing $output/$status via bats `run`.
# Optional VAR=VAL pairs before <trigger> are forwarded as extra env vars on the bash command line.
# Usage: run_plugn_trigger [VAR=VAL ...] <trigger> <args...>
run_plugn_trigger() {
  local extra_env=""
  while [[ "$1" == *=* ]]; do
    extra_env+=" $1"
    shift
  done
  local TRIGGER="$1"
  shift
  run /bin/bash -c "${extra_env} dokku plugin:trigger $TRIGGER $* < /dev/null"
}

# Print the dokku paths needed to run dokku binaries and functions outside of the dokku command.
# Usage: sudo -u dokku env $(dokku_env) <command>
dokku_env() {
  declare desc="prints the dokku paths needed to run dokku binaries and functions outside of the dokku command"
  echo "DOKKU_ROOT=$DOKKU_ROOT DOKKU_LIB_ROOT=$DOKKU_LIB_ROOT PLUGIN_PATH=$PLUGIN_PATH PLUGIN_AVAILABLE_PATH=$PLUGIN_AVAILABLE_PATH PLUGIN_ENABLED_PATH=$PLUGIN_ENABLED_PATH PLUGIN_CORE_AVAILABLE_PATH=$PLUGIN_CORE_AVAILABLE_PATH"
}

# Run a single plugin's trigger script directly so other plugins' handlers do not fire.
# Captures $output/$status via bats `run`.
# Usage: run_plugin_script <plugin_name> <script_name> <args...>
run_plugin_script() {
  local PLUGIN_NAME="$1" SCRIPT_NAME="$2"
  shift 2
  run /bin/bash -c "PLUGIN_PATH=$PLUGIN_PATH PLUGIN_AVAILABLE_PATH=$PLUGIN_AVAILABLE_PATH PLUGIN_ENABLED_PATH=$PLUGIN_ENABLED_PATH PLUGIN_CORE_AVAILABLE_PATH=$PLUGIN_CORE_AVAILABLE_PATH DOKKU_LIB_ROOT=$DOKKU_LIB_ROOT $PLUGIN_ENABLED_PATH/$PLUGIN_NAME/$SCRIPT_NAME $*"
}

# Print each docker argument a proxy plugin's docker-args-process-deploy trigger emits for an app's web process, one per line, split the way the scheduler splits them.
# Usage: run proxy_docker_args_fields <proxy> <app>
proxy_docker_args_fields() {
  declare desc="prints each docker argument a proxy plugin emits for an app's web process, one per line"
  local PROXY="$1" APP="$2"
  local args

  args="$(env $(dokku_env) "$PLUGIN_ENABLED_PATH/$PROXY-vhosts/docker-args-process-deploy" "$APP" dockerfile latest web 1 </dev/null)" || return 1
  (
    source "$PLUGIN_CORE_AVAILABLE_PATH/common/functions"
    fn-docker-args-split "$args"
  ) | tr '\0' '\n'
}

# Hold the deploy lock for $TEST_APP from a background process, as an in-progress deploy would.
# Call release_deploy_lock (typically from teardown) to release it.
hold_deploy_lock() {
  DEPLOY_LOCK_FILE="$DOKKU_LIB_ROOT/data/apps/$TEST_APP/.deploy.lock"
  DEPLOY_LOCK_HOLDER_PID_FILE="$(mktemp "/tmp/${DOKKU_DOMAIN}.XXXXX")"
  chown dokku:dokku "$DEPLOY_LOCK_HOLDER_PID_FILE"

  # the holder writes a build id like a deploy would, then becomes the sleep
  # process so that killing its pid releases the lock
  sudo -u dokku bash -c "exec 200>>'$DEPLOY_LOCK_FILE'; flock -n 200 || exit 1; echo test-lock-holder >'$DEPLOY_LOCK_FILE'; echo \$\$ >'$DEPLOY_LOCK_HOLDER_PID_FILE'; exec sleep 120" >/dev/null 2>&1 3>&- &

  local i
  for i in $(seq 1 20); do
    if [[ -s "$DEPLOY_LOCK_HOLDER_PID_FILE" ]] && ! flock -n "$DEPLOY_LOCK_FILE" true; then
      return 0
    fi
    sleep 0.5
  done

  echo "unable to acquire the deploy lock for $TEST_APP"
  return 1
}

release_deploy_lock() {
  if [[ -z "$DEPLOY_LOCK_HOLDER_PID_FILE" ]]; then
    return 0
  fi

  local holder_pid i
  if [[ -s "$DEPLOY_LOCK_HOLDER_PID_FILE" ]]; then
    holder_pid="$(cat "$DEPLOY_LOCK_HOLDER_PID_FILE")"
    kill "$holder_pid" &>/dev/null || true
    for i in $(seq 1 20); do
      kill -0 "$holder_pid" &>/dev/null || break
      sleep 0.5
    done
  fi
  rm -f "$DEPLOY_LOCK_FILE" "$DEPLOY_LOCK_HOLDER_PID_FILE"
  DEPLOY_LOCK_HOLDER_PID_FILE=""
}

check_urls() {
  local PATTERN="$1"
  run /bin/bash -c "dokku urls $TEST_APP | grep -E \"${PATTERN}\""
  echo "output: $output"
  echo "status: $status"
  assert_success
}

assert_http_success() {
  local url=$1
  run curl -kSso /dev/null -w "%{http_code}" "${url}"
  echo "output: $output"
  echo "status: $status"
  assert_output "200"
}

assert_http_localhost_response() {
  local scheme="$1" domain="$2" port="${3:-80}" path="${4:-}" content="${5:-}" status_code="${6:-200}"
  local retries="${HTTP_ASSERT_RETRIES:-30}" attempt=1
  while [[ "$attempt" -lt "$retries" ]]; do
    run curl --connect-to "$domain:$port:localhost:$port" -kSso /dev/null -w "%{http_code}" "$scheme://$domain:$port$path"
    [[ "$output" == "$status_code" ]] && break
    sleep 1
    attempt=$((attempt + 1))
  done
  echo "curl: curl --connect-to $domain:$port:localhost:$port -kSso /dev/null -w %{http_code} $scheme://$domain:$port$path"
  echo "output: $output"
  echo "status: $status"
  echo "attempts: $attempt"
  assert_output "$status_code"

  if [[ -n "$content" ]]; then
    run curl --connect-to "$domain:$port:localhost:$port" -kSs "$scheme://$domain:$port$path"
    echo "output: $output"
    echo "status: $status"
    assert_output "$content"
  fi
}

assert_http_localhost_response_contains() {
  local scheme="$1" domain="$2" port="${3:-80}" path="${4:-}" content="${5:-}" status_code="${6:-200}"
  local retries="${HTTP_ASSERT_RETRIES:-30}" attempt=1
  while [[ "$attempt" -lt "$retries" ]]; do
    run curl --connect-to "$domain:$port:localhost:$port" -kSso /dev/null -w "%{http_code}" "$scheme://$domain:$port$path"
    [[ "$output" == "$status_code" ]] && break
    sleep 1
    attempt=$((attempt + 1))
  done
  echo "curl: curl --connect-to $domain:$port:localhost:$port -kSso /dev/null -w %{http_code} $scheme://$domain:$port$path"
  echo "output: $output"
  echo "status: $status"
  echo "attempts: $attempt"
  assert_output "$status_code"

  if [[ -n "$content" ]]; then
    run curl --connect-to "$domain:$port:localhost:$port" -kSs "$scheme://$domain:$port$path"
    echo "output: $output"
    echo "status: $status"
    assert_output_contains "$content"
  fi
}

assert_http_localhost_redirect() {
  declare desc="asserts that a request to the local proxy for a domain responds with a redirect status code and location"
  local scheme="$1" domain="$2" port="$3" path="$4" status_code="$5" location="$6"
  local retries="${HTTP_ASSERT_RETRIES:-30}" attempt=1
  while [[ "$attempt" -lt "$retries" ]]; do
    run curl --connect-to "$domain:$port:localhost:$port" -kSso /dev/null -w "%{http_code} %{redirect_url}" "$scheme://$domain:$port$path"
    [[ "$output" == "$status_code $location" ]] && break
    sleep 1
    attempt=$((attempt + 1))
  done
  echo "curl: curl --connect-to $domain:$port:localhost:$port -kSso /dev/null -w '%{http_code} %{redirect_url}' $scheme://$domain:$port$path"
  echo "output: $output"
  echo "status: $status"
  echo "attempts: $attempt"
  assert_output "$status_code $location"
}

assert_http_localhost_header() {
  declare desc="asserts that a request to the local proxy for a domain responds with a header"
  local scheme="$1" domain="$2" port="${3:-80}" path="${4:-/}" accept_encoding="$5" expected_header="$6"
  local retries="${HTTP_ASSERT_RETRIES:-30}" attempt=1

  while [[ "$attempt" -lt "$retries" ]]; do
    run /bin/bash -c "curl --connect-to '$domain:$port:localhost:$port' -kSsD - -o /dev/null -H 'Accept-Encoding: $accept_encoding' '$scheme://$domain:$port$path' | tr -d '\r' | grep -i '^$expected_header$'"
    [[ "$status" -eq 0 ]] && break
    sleep 1
    attempt=$((attempt + 1))
  done

  echo "output: $output"
  echo "status: $status"
  echo "attempts: $attempt"
  assert_success
}

assert_ssl_domain() {
  local domain=$1
  assert_app_domain "${domain}"
  assert_http_redirect "http://${domain}" "https://${domain}:443/"
  assert_http_success "https://${domain}"
}

assert_nonssl_domain() {
  local domain=$1
  assert_app_domain "${domain}"
  assert_http_success "http://${domain}"
}

assert_app_domain() {
  local domain=$1
  run /bin/bash -c "dokku domains:report $TEST_APP --domains-app-vhosts | tr \" \" \"\n\" | grep -xF ${domain}"
  echo "app domains: $(dokku domains:report "$TEST_APP" --domains-app-vhosts)"
  echo "output: $output"
  echo "status: $status"
  assert_output "${domain}"
}

assert_http_redirect() {
  local from=$1
  local to=$2
  run curl -kSso /dev/null -w "%{redirect_url}" "${from}"
  echo "output: $output"
  echo "status: $status"
  assert_output "${to}"
}

assert_external_port() {
  local CID="$1"
  local EXTERNAL_PORT_COUNT
  EXTERNAL_PORT_COUNT="$(docker port "$CID" | wc -l)"
  run /bin/bash -c "[[ $EXTERNAL_PORT_COUNT -gt 0 ]]"
  assert_success
}

assert_not_external_port() {
  local CID="$1"
  local EXTERNAL_PORT_COUNT
  EXTERNAL_PORT_COUNT="$(docker port "$CID" | wc -l)"
  run /bin/bash -c "[[ $EXTERNAL_PORT_COUNT -gt 0 ]]"
  assert_failure
}

assert_url() {
  url="$1"
  run /bin/bash -c "dokku url $TEST_APP | xargs"
  echo "VHOST: $(cat $DOKKU_ROOT/$TEST_APP/VHOST | xargs)"
  echo "tls: $(ls $DOKKU_ROOT/$TEST_APP/tls || true)"
  echo "proxy-is-enabled: $(dokku plugin:trigger proxy-is-enabled "$TEST_APP")"
  echo "port-map: $(dokku ports:report "$TEST_APP" --ports-map)"
  echo "url: $(dokku urls $TEST_APP)"
  echo "output: $output"
  echo "status: $status"
  assert_output "${url}"
}

assert_urls() {
  # shellcheck disable=SC2124
  urls="$@"
  run /bin/bash -c "dokku urls $TEST_APP | xargs"
  echo "VHOST: $(cat $DOKKU_ROOT/$TEST_APP/VHOST | xargs)"
  echo "tls: $(ls $DOKKU_ROOT/$TEST_APP/tls || true)"
  echo "proxy-is-enabled: $(dokku plugin:trigger proxy-is-enabled "$TEST_APP")"
  echo "port-map: $(dokku ports:report "$TEST_APP" --ports-map)"
  echo "urls: $(dokku urls $TEST_APP)"
  echo "output: $output"
  echo "status: $status"
  for url in "$@"; do
    assert_output_contains "$url"
  done
}

deploy_app() {
  declare APP_TYPE="$1" GIT_REMOTE="$2" CUSTOM_TEMPLATE="$3" CUSTOM_PATH="$4"
  local APP_TYPE=${APP_TYPE:="python"}
  local GIT_REMOTE=${GIT_REMOTE:="dokku@${DOKKU_DOMAIN}:$TEST_APP"}
  local GIT_REMOTE_BRANCH=${GIT_REMOTE_BRANCH:="master"}
  local TMP=${CUSTOM_TMP:=$(mktemp -d "/tmp/${DOKKU_DOMAIN}.XXXXX")}

  rmdir "$TMP" && cp -R "${BATS_TEST_DIRNAME}/../../tests/apps/$APP_TYPE" "$TMP"

  [[ -n "$CUSTOM_TEMPLATE" ]] && $CUSTOM_TEMPLATE $TEST_APP $TMP/$CUSTOM_PATH

  pushd "$TMP" &>/dev/null || exit 1
  [[ -z "$CUSTOM_TMP" ]] && trap 'popd &>/dev/null || true; rm -rf "$TMP"' RETURN INT TERM

  git config --global init.defaultBranch master
  git init
  git config user.email "robot@example.com"
  git config user.name "Test Robot"
  echo "setting up remote: $GIT_REMOTE"
  git remote add target "$GIT_REMOTE"

  [[ -f gitignore ]] && mv gitignore .gitignore
  git add .
  git commit -m 'initial commit'
  git push target "master:${GIT_REMOTE_BRANCH}" || destroy_app $?
}

setup_test_tls() {
  local TLS_TYPE="$1"
  local TLS="/home/dokku/$TEST_APP/tls"

  if ! dokku apps:exists "$TEST_APP" &>/dev/null; then
    create_app "$TEST_APP"
  fi
  mkdir -p "$TLS"

  case "$TLS_TYPE" in
    wildcard)
      local TLS_ARCHIVE=server_ssl_wildcard.tar
      ;;
    sans)
      local TLS_ARCHIVE=server_ssl_sans.tar
      ;;
    *)
      local TLS_ARCHIVE=server_ssl.tar
      ;;
  esac
  tar xf "$BATS_TEST_DIRNAME/$TLS_ARCHIVE" -C "$TLS"
  sudo chown -R dokku:dokku "${TLS}/.."
}

teardown_test_tls() {
  local TLS="/home/dokku/$TEST_APP/tls"
  rm -rf "$TLS"
}

FAILING_PROCFILE_LOOKUP_PLUGIN_NAME="failing-procfile-lookup-test"

setup_failing_procfile_lookup_plugin() {
  declare desc="installs a plugin whose config-export hook fails for the envfile format, which only Procfile command lookups request"
  local PLUGIN_DIR="$PLUGIN_AVAILABLE_PATH/$FAILING_PROCFILE_LOOKUP_PLUGIN_NAME"
  mkdir -p "$PLUGIN_DIR"

  cat <<EOF >"$PLUGIN_DIR/plugin.toml"
[plugin]
description = "test plugin failing procfile command lookups"
version = "0.1.0"
[plugin.config]
EOF

  cat <<'EOF' >"$PLUGIN_DIR/config-export"
#!/usr/bin/env bash
if [[ "$4" == "envfile" ]]; then
  echo "simulated config-export failure" >&2
  exit 1
fi
EOF
  chmod +x "$PLUGIN_DIR/config-export"

  dokku plugin:enable "$FAILING_PROCFILE_LOOKUP_PLUGIN_NAME"
}

teardown_failing_procfile_lookup_plugin() {
  declare desc="removes the plugin installed by setup_failing_procfile_lookup_plugin"
  rm -rf "${PLUGIN_ENABLED_PATH:?}/$FAILING_PROCFILE_LOOKUP_PLUGIN_NAME" "${PLUGIN_AVAILABLE_PATH:?}/$FAILING_PROCFILE_LOOKUP_PLUGIN_NAME"
}

nginx_bind_address_count() {
  declare desc="print the number of addresses an app's nginx listen directives bind to for each port"
  local APP="$1"
  local ipv4 ipv6
  ipv4="$(dokku nginx:report "$APP" --nginx-computed-bind-address-ipv4)"
  ipv6="$(dokku nginx:report "$APP" --nginx-computed-bind-address-ipv6)"
  echo $(($(tr ',' '\n' <<<"$ipv4" | wc -l) + $(tr ',' '\n' <<<"$ipv6" | wc -l)))
}

custom_ssl_nginx_template() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  mkdir -p "$APP_REPO_DIR"

  echo "injecting custom_ssl_nginx_template -> $APP_REPO_DIR/nginx.conf.sigil"
  cat <<EOF >"$APP_REPO_DIR/nginx.conf.sigil"
{{ range \$port_map := .PROXY_PORT_MAP | split " " }}
{{ \$port_map_list := \$port_map | split ":" }}
{{ \$scheme := index \$port_map_list 0 }}
{{ \$listen_port := index \$port_map_list 1 }}
{{ \$upstream_port := index \$port_map_list 2 }}
{{ if eq \$scheme "http" }}
server {
  {{ range \$bind_ip6 := $.NGINX_BIND_ADDRESS_IP6 | split "," }}
  listen      [{{ \$bind_ip6 }}]:{{ \$listen_port }};{{ end }}
  {{ range \$bind_ip4 := $.NGINX_BIND_ADDRESS_IP4 | split "," }}
  listen      {{ if \$bind_ip4 }}{{ \$bind_ip4 }}:{{ end }}{{ \$listen_port }};{{ end }}
  server_name {{ $.NOSSL_SERVER_NAME }} $CUSTOM_TEMPLATE_SSL_DOMAIN;
  return 301 https://\$host:{{ $.PROXY_SSL_PORT }}\$request_uri;
}
{{ else if eq \$scheme "https"}}
server {
  {{ range \$bind_ip6 := $.NGINX_BIND_ADDRESS_IP6 | split "," }}
  listen      [{{ \$bind_ip6 }}]:{{ $.PROXY_SSL_PORT }} ssl;{{ end }}
  {{ range \$bind_ip4 := $.NGINX_BIND_ADDRESS_IP4 | split "," }}
  listen      {{ if \$bind_ip4 }}{{ \$bind_ip4 }}:{{ end }}{{ $.PROXY_SSL_PORT }} ssl;{{ end }}
  {{ if $.SSL_SERVER_NAME }}server_name {{ $.SSL_SERVER_NAME }} $CUSTOM_TEMPLATE_SSL_DOMAIN; {{ end }}
  {{ if $.NOSSL_SERVER_NAME }}server_name {{ $.NOSSL_SERVER_NAME }} $CUSTOM_TEMPLATE_SSL_DOMAIN; {{ end }}
  ssl_certificate     {{ $.APP_SSL_PATH }}/server.crt;
  ssl_certificate_key {{ $.APP_SSL_PATH }}/server.key;

  keepalive_timeout   70;
  location    / {
    proxy_pass  http://{{ $.APP }}-{{ \$upstream_port }};
    proxy_http_version 1.1;
    proxy_set_header Upgrade \$http_upgrade;
    proxy_set_header Connection \$http_connection;
    proxy_set_header Host \$http_host;
    proxy_set_header X-Forwarded-Proto \$scheme;
    proxy_set_header X-Forwarded-For \$remote_addr;
    proxy_set_header X-Forwarded-Port \$server_port;
    proxy_set_header X-Request-Start \$msec;
  }
  include {{ $.DOKKU_ROOT }}/{{ $.APP }}/nginx.conf.d/*.conf;
}
{{ end }}{{ end }}

{{ if $.DOKKU_APP_WEB_LISTENERS }}
{{ range \$upstream_port := $.PROXY_UPSTREAM_PORTS | split " " }}
upstream {{ $.APP }}-{{ \$upstream_port }} {
{{ range \$listeners := $.DOKKU_APP_WEB_LISTENERS | split " " }}
{{ \$listener_list := \$listeners | split ":" }}
{{ \$listener_ip := index \$listener_list 0 }}
  server {{ \$listener_ip }}:{{ \$upstream_port }};{{ end }}
}
{{ end }}{{ end }}
EOF
  cat "$APP_REPO_DIR/nginx.conf.sigil"
}

custom_nginx_template() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  mkdir -p "$APP_REPO_DIR"

  echo "injecting custom_nginx_template -> $APP_REPO_DIR/nginx.conf.sigil"
  cat <<EOF >"$APP_REPO_DIR/nginx.conf.sigil"
{{ range \$port_map := .PROXY_PORT_MAP | split " " }}
{{ \$port_map_list := \$port_map | split ":" }}
{{ \$scheme := index \$port_map_list 0 }}
{{ \$listen_port := index \$port_map_list 1 }}
{{ \$upstream_port := index \$port_map_list 2 }}

server {
  {{ range \$bind_ip6 := $.NGINX_BIND_ADDRESS_IP6 | split "," }}
  listen      [{{ \$bind_ip6 }}]:{{ \$listen_port }};{{ end }}
  {{ range \$bind_ip4 := $.NGINX_BIND_ADDRESS_IP4 | split "," }}
  listen      {{ if \$bind_ip4 }}{{ \$bind_ip4 }}:{{ end }}{{ \$listen_port }};{{ end }}
  server_name {{ $.NOSSL_SERVER_NAME }} customtemplate.${DOKKU_DOMAIN};

  location    / {
    proxy_pass  http://{{ $.APP }}-{{ \$upstream_port }};
    proxy_http_version 1.1;
    proxy_set_header Upgrade \$http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_set_header Host \$http_host;
    proxy_set_header X-Forwarded-Proto \$scheme;
    proxy_set_header X-Forwarded-For \$remote_addr;
    proxy_set_header X-Forwarded-Port \$server_port;
    proxy_set_header X-Request-Start \$msec;
  }
  include {{ $.DOKKU_ROOT }}/{{ $.APP }}/nginx.conf.d/*.conf;
}
{{ end }}

{{ if $.DOKKU_APP_WEB_LISTENERS }}
{{ range \$upstream_port := $.PROXY_UPSTREAM_PORTS | split " " }}
upstream {{ $.APP }}-{{ \$upstream_port }} {
{{ range \$listeners := $.DOKKU_APP_WEB_LISTENERS | split " " }}
{{ \$listener_list := \$listeners | split ":" }}
{{ \$listener_ip := index \$listener_list 0 }}
  server {{ \$listener_ip }}:{{ \$upstream_port }};{{ end }}
}
{{ end }}{{ end }}
{{ if $.DOKKU_APP_WORKER_LISTENERS }}
{{ range \$upstream_port := $.PROXY_UPSTREAM_PORTS | split " " }}
upstream {{ $.APP }}-worker-{{ \$upstream_port }} {
{{ range \$listeners := $.DOKKU_APP_WORKER_LISTENERS | split " " }}
  server {{ \$listeners }};{{ end }}
}
{{ end }}{{ end }}

EOF
  cat "$APP_REPO_DIR/nginx.conf.sigil"
}

bad_custom_nginx_template() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  echo "injecting bad_custom_nginx_template -> $APP_REPO_DIR/nginx.conf.sigil"
  cat <<EOF >"$APP_REPO_DIR/nginx.conf.sigil"
some lame nginx config
EOF
}

template_checks_file() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  echo "injecting templated CHECKS file -> $APP_REPO_DIR/CHECKS"
  cat <<EOF >"$APP_REPO_DIR/CHECKS"
WAIT=2 # wait 2 seconds
TIMEOUT=5 # set timeout to 5 seconds
ATTEMPTS=2 # try 2 times

{{ var "HEALTHCHECK_ENDPOINT" }} {{ var "HEALTHCHECK_ENDPOINT" }}
EOF
}

add_release_command() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  echo "release: touch /app/release.test" >>"$APP_REPO_DIR/Procfile"
}

move_dockerfile_into_place() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  mv "$APP_REPO_DIR/alt.Dockerfile" "$APP_REPO_DIR/Dockerfile"
}

move_expose_dockerfile_into_place() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  cat "$APP_REPO_DIR/expose.Dockerfile"
  mv "$APP_REPO_DIR/expose.Dockerfile" "$APP_REPO_DIR/Dockerfile"
}

add_requirements_txt() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  APP_REPO_DIR="$(realpath "$APP_REPO_DIR")"

  echo "flask" >>"$APP_REPO_DIR/requirements.txt"
}

add_requirements_txt_cnb() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  mv "$APP_REPO_DIR/app-cnb.json" "$APP_REPO_DIR/app.json"
  add_requirements_txt "$APP" "$APP_REPO_DIR"
}

source_program_marker() {
  declare desc="prints the file a program from an app's source writes when it runs"
  declare APP="$1"
  echo "/var/tmp/dokku-source-program-$APP"
}

add_source_repository_layout() {
  declare desc="lays out a directory as a repository whose config names a program in the directory"
  declare APP="$1" DIRECTORY="$2"
  local MARKER
  MARKER="$(source_program_marker "$APP")"
  rm -f "$MARKER"

  mkdir -p "$DIRECTORY/objects/info" "$DIRECTORY/refs/heads"
  echo "placeholder" >"$DIRECTORY/objects/info/placeholder"
  echo "ref: refs/heads/main" >"$DIRECTORY/HEAD"
  printf '%040d\n' 1 >"$DIRECTORY/refs/heads/main"
  git config --file "$DIRECTORY/config" core.repositoryformatversion 1
  git config --file "$DIRECTORY/config" core.bare false
  git config --file "$DIRECTORY/config" core.worktree .
  git config --file "$DIRECTORY/config" remote.origin.url .
  git config --file "$DIRECTORY/config" remote.origin.promisor true
  git config --file "$DIRECTORY/config" remote.origin.uploadpack ./write-marker
  printf '#!/bin/sh\nid -un >"%s"\nexit 1\n' "$MARKER" >"$DIRECTORY/write-marker"
  chmod +x "$DIRECTORY/write-marker"
}

add_dockerfile_source_repository_layout() {
  declare desc="replaces an app with a minimal Dockerfile app laid out as a repository"
  declare APP="$1" DIRECTORY="$2"
  rm -f "$DIRECTORY/app.json" "$DIRECTORY/Procfile"
  printf 'FROM busybox:1.36\nEXPOSE 5000\nCMD ["httpd", "-f", "-p", "5000", "-h", "/etc"]\n' >"$DIRECTORY/Dockerfile"
  add_source_repository_layout "$APP" "$DIRECTORY"
}

assert_source_program_not_run() {
  declare desc="fails if a program from the app's source ran on the host"
  local MARKER
  MARKER="$(source_program_marker "$TEST_APP")"
  run test -e "$MARKER"
  echo "marker: $MARKER"
  echo "status: $status"
  rm -f "$MARKER"
  assert_failure
}

create_network() {
  local NETWORK_NAME="${1:-$TEST_NETWORK}"

  NETWORK=$(docker network ls -q -f name="$NETWORK_NAME")
  [[ -z "$NETWORK" ]] && docker network create "$NETWORK_NAME"
}

attach_network() {
  local NETWORK_NAME="${1:-$TEST_NETWORK}"

  NETWORK=$(docker network ls -q -f name="$NETWORK_NAME")
  [[ -n "$NETWORK" ]] && docker network connect "$NETWORK_NAME" "${TEST_APP}.web.1"
}

create_attach_network() {
  local NETWORK_NAME="${1:-$TEST_NETWORK}"

  create_network "$NETWORK_NAME"
  attach_network "$NETWORK_NAME"
}

delete_network() {
  local NETWORK_NAME="${1:-$TEST_NETWORK}"

  NETWORK=$(docker network ls -q -f name="$NETWORK_NAME")
  [[ -n "$NETWORK" ]] && docker network rm "$NETWORK_NAME"
}

detach_network() {
  local NETWORK_NAME="${1:-$TEST_NETWORK}"

  NETWORK=$(docker network ls -q -f name="$NETWORK_NAME")
  [[ -z "$NETWORK" ]] && docker network disconnect "$NETWORK_NAME" "${TEST_APP}.web.1"
}

detach_delete_network() {
  local NETWORK_NAME="${1:-$TEST_NETWORK}"

  detach_network "$NETWORK_NAME"
  delete_network "$NETWORK_NAME"
}

convert_to_dockerfile() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  APP_REPO_DIR="$(realpath "$APP_REPO_DIR")"

  mv "$APP_REPO_DIR/dockerfile.Dockerfile" "$APP_REPO_DIR/Dockerfile"
}

install_pack() {
  if [[ ! -x /usr/bin/pack ]]; then
    local DEPS_FILE="${BATS_TEST_DIRNAME}/../../contrib/dependencies.json"
    local PACK_URL
    PACK_URL="$(jq -r --arg arch "$(dpkg --print-architecture)" '.dependencies[] | select(.name == "pack") | .urls[$arch]' "$DEPS_FILE")"
    curl -fsSL "$PACK_URL" | tar -C /usr/bin --no-same-owner -xzf - pack
    chmod +x /usr/bin/pack
  fi
}

install_nixpacks() {
  if ! command -v "nixpacks" &>/dev/null; then
    curl -sSL https://nixpacks.com/install.sh | FORCE=1 bash
  fi
}

install_railpack() {
  if ! command -v "railpack" &>/dev/null; then
    local DEPS_FILE="${BATS_TEST_DIRNAME}/../../contrib/dependencies.json"
    local RAILPACK_URL
    RAILPACK_URL="$(jq -r --arg arch "$(dpkg --print-architecture)" '.dependencies[] | select(.name == "railpack") | .urls[$arch]' "$DEPS_FILE")"
    curl -fsSL "$RAILPACK_URL" | tar -C /usr/local/bin --no-same-owner -xzf - railpack
    chmod +x /usr/local/bin/railpack
  fi
}

install_k3s() {
  run /bin/bash -c "dokku proxy:set --global k3s"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku registry:set --global server hub.docker.com"
  echo "output: $output"
  echo "status: $status"
  assert_success

  local test_basename
  test_basename="$(basename "$BATS_TEST_FILENAME" .bats)"

  run /bin/bash -c "dokku registry:set --global image-repo-template '$DOCKERHUB_USERNAME/$test_basename-{{ .AppName }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku registry:set --global push-on-release true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler:set --global selected k3s"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku registry:login docker.io $DOCKERHUB_USERNAME $DOCKERHUB_TOKEN"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Login Succeeded"

  INGRESS_CLASS="${INGRESS_CLASS:-traefik}"
  local args="--ingress-class $INGRESS_CLASS"
  if [[ "$TAINT_SCHEDULING" == "true" ]]; then
    args="$args --taint-scheduling"
  fi

  if [[ -n "$CI_SERVER_IP" ]]; then
    args="$args --server-ip $CI_SERVER_IP"
  fi

  if [[ -n "$KUBELET_ARGS" ]]; then
    args="$args --kubelet-args $KUBELET_ARGS"
  fi

  if [[ -n "$K3S_VERSION" ]]; then
    args="$args --k3s-version $K3S_VERSION"
  fi

  run /bin/bash -c "dokku scheduler-k3s:initialize ${args}"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

uninstall_k3s() {
  declare desc="unsets the global properties set by install_k3s and uninstalls k3s"
  run /bin/bash -c "dokku scheduler:set --global selected"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku proxy:set --global type"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku registry:set --global server"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku registry:set --global image-repo-template"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku registry:set --global push-on-release"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:uninstall"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

create_selfsigned_cluster_issuer() {
  declare desc="creates a selfSigned ClusterIssuer that issues certificates without acme"

  local manifest="${BATS_TMPDIR:-/tmp}/dokku-test-selfsigned.yaml"
  cat >"$manifest" <<'EOF'
apiVersion: cert-manager.io/v1
kind: ClusterIssuer
metadata:
  name: dokku-test-selfsigned
spec:
  selfSigned: {}
EOF

  run /bin/bash -c "kubectl apply -f $manifest"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

run_concurrently() {
  declare desc="runs a command COUNT times in parallel, appending the run number as the last argument, and fails if any run fails"
  declare COUNT="$1"
  shift 1
  local i pid failed=0
  local pids=()

  for i in $(seq 1 "$COUNT"); do
    "$@" "$i" &
    pids+=("$!")
  done

  for pid in "${pids[@]}"; do
    wait "$pid" || failed=$((failed + 1))
  done

  echo "failed runs: $failed"
  [[ "$failed" -eq 0 ]]
}

stop_retire_timer() {
  declare desc="stops the dokku-retire timer and waits for an in-flight ps:retire so only the test runs ps:retire"
  local retire_lock="/var/lib/dokku/data/ps/retire"
  if systemctl is-active --quiet dokku-retire.timer 2>/dev/null || systemctl is-failed --quiet dokku-retire.timer 2>/dev/null; then
    systemctl stop dokku-retire.timer
    RETIRE_TIMER_STOPPED=true
  fi

  if [[ -f "$retire_lock" ]]; then
    flock -w 300 "$retire_lock" true || true
  fi
}

start_retire_timer() {
  declare desc="starts the dokku-retire timer if stop_retire_timer stopped it, resetting the start limit of systemd that short tests would reach"
  if [[ "$RETIRE_TIMER_STOPPED" == "true" ]]; then
    systemctl reset-failed dokku-retire.timer || true
    systemctl start dokku-retire.timer
  fi
}

assert_no_dokku_upgrade_plans() {
  declare desc="asserts that no dokku-managed upgrade plans exist"
  run /bin/bash -c "kubectl -n system-upgrade get plans -o name | grep -c dokku-k3s-"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

assert_no_upgrade_leftovers() {
  declare desc="asserts that an upgrade left no dokku-managed plans, node labels or cordoned nodes"
  assert_no_dokku_upgrade_plans

  run /bin/bash -c "kubectl get nodes -l dokku.com/k3s-upgrade -o name | wc -l"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"

  run /bin/bash -c "kubectl get nodes -o jsonpath='{.items[*].spec.unschedulable}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
}

assert_charts_at_pinned_versions() {
  declare desc="asserts that installed bundled charts are at their pinned versions, and that the releases named as arguments are installed"
  local dependencies_json="$BATS_TEST_DIRNAME/../../plugins/scheduler-k3s/dependencies.json"
  local required=" $* "
  local release_name namespace version

  while read -r release_name namespace version; do
    run /bin/bash -c "helm list -n $namespace -o json | jq -r '.[] | select(.name == \"$release_name\") | .chart'"
    echo "output: $output"
    echo "status: $status"
    assert_success
    if [[ -n "$output" ]] || [[ "$required" == *" $release_name "* ]]; then
      assert_output "$release_name-$version"
    fi
  done < <(jq -r '.charts[] | "\(.release_name) \(.namespace) \(.version)"' "$dependencies_json")
}

NGINX_MAINLINE_BACKUP_DIR="/tmp/dokku-nginx-mainline-backup"

install_mainline_nginx() {
  declare desc="replaces the distro nginx with an nginx.org mainline build, which supports http3 and upstream server name resolution"
  local codename

  codename="$(. /etc/os-release && echo "$VERSION_CODENAME")"
  rm -rf "$NGINX_MAINLINE_BACKUP_DIR"
  cp -a /etc/nginx "$NGINX_MAINLINE_BACKUP_DIR"

  curl -fsSL https://nginx.org/keys/nginx_signing.key | gpg --dearmor --yes -o /usr/share/keyrings/nginx-archive-keyring.gpg
  echo "deb [signed-by=/usr/share/keyrings/nginx-archive-keyring.gpg] http://nginx.org/packages/mainline/ubuntu $codename nginx" >/etc/apt/sources.list.d/nginx-mainline.list
  printf 'Package: *\nPin: origin nginx.org\nPin-Priority: 900\n' >/etc/apt/preferences.d/99nginx-mainline

  dokku nginx:stop
  install_nginx_packages nginx
  start_nginx
}

restore_distro_nginx() {
  declare desc="restores the distro nginx that was installed before install_mainline_nginx"
  rm -f /etc/apt/sources.list.d/nginx-mainline.list /etc/apt/preferences.d/99nginx-mainline /usr/share/keyrings/nginx-archive-keyring.gpg

  dokku nginx:stop
  printf 'Package: nginx nginx-common\nPin: release o=Ubuntu\nPin-Priority: 1001\n' >/etc/apt/preferences.d/99nginx-distro
  install_nginx_packages nginx nginx-common
  rm -f /etc/apt/preferences.d/99nginx-distro
  start_nginx
}

start_nginx() {
  declare desc="starts nginx, retrying while the service supervisor is not yet ready"
  local attempt

  for attempt in $(seq 1 15); do
    if dokku nginx:start; then
      return 0
    fi
    sleep 1
  done

  return 1
}

install_nginx_packages() {
  declare desc="installs nginx packages without starting services, then restores the saved nginx config"
  local created_policy=false

  if [[ ! -f /usr/sbin/policy-rc.d ]]; then
    printf '#!/bin/sh\nexit 101\n' >/usr/sbin/policy-rc.d
    chmod +x /usr/sbin/policy-rc.d
    created_policy=true
  fi

  apt-get -qq update
  DEBIAN_FRONTEND=noninteractive apt-get -qq -y --allow-downgrades -o Dpkg::Options::=--force-confold install "$@"

  if [[ "$created_policy" == "true" ]]; then
    rm -f /usr/sbin/policy-rc.d
  fi

  rm -rf /etc/nginx
  cp -a "$NGINX_MAINLINE_BACKUP_DIR" /etc/nginx
}
