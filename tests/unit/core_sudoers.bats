#!/usr/bin/env bats

load test_helper

SUDOERS_USER="dokkusudoerstest"
SUDOERS_FILE="/etc/sudoers.d/dokku-sudoers-test"
SUDOERS_MARKER="/tmp/dokku-sudoers-marker"
SUDOERS_STARTUP="/tmp/dokku-sudoers-startup"

setup() {
  global_setup
  create_app
  id -u "$SUDOERS_USER" >/dev/null 2>&1 || useradd -m -G dokku "$SUDOERS_USER"
  install_documented_sudoers_rule
  rm -f "$SUDOERS_MARKER"
  printf 'id -u > %s\n' "$SUDOERS_MARKER" >"$SUDOERS_STARTUP"
  chmod 0644 "$SUDOERS_STARTUP"
}

teardown() {
  rm -f "$SUDOERS_FILE" "$SUDOERS_MARKER" "$SUDOERS_STARTUP"
  userdel -r "$SUDOERS_USER" >/dev/null 2>&1 || true
  destroy_app
  global_teardown
}

@test "(core) [sudoers] the documented rule lets a dokku group member run commands" {
  run /bin/bash -c "su -s /bin/bash $SUDOERS_USER -c 'dokku --quiet apps:list' </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "My Apps"
  assert_output_contains "$TEST_APP"
}

@test "(core) [sudoers] the documented rule does not allow running dokku as root" {
  run /bin/bash -c "su -s /bin/bash $SUDOERS_USER -c 'sudo -n BASH_ENV=$SUDOERS_STARTUP /usr/bin/dokku version' </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run test -f "$SUDOERS_MARKER"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "su -s /bin/bash $SUDOERS_USER -c 'sudo -n /usr/bin/dokku plugin:list' </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(core) [sudoers] plugin rules apply to the dokku user" {
  local nginx_bin healthchecker_bin storage_helper
  nginx_bin="$(sed -nE 's/.*, ([^ ,]+) -t$/\1/p' /etc/sudoers.d/dokku-nginx)"
  healthchecker_bin="$(command -v docker-container-healthchecker)"
  storage_helper="$PLUGIN_AVAILABLE_PATH/storage/bin/chmod-storage-dir"

  run /bin/bash -c "test -n '$nginx_bin'"
  echo "nginx_bin: $nginx_bin"
  assert_success

  run /bin/bash -c "cat /etc/sudoers.d/dokku-nginx /etc/sudoers.d/dokku-storage /etc/sudoers.d/dokku-docker-container-healthchecker | grep -cvE '^dokku '"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"

  run /bin/bash -c "su -s /bin/bash $SUDOERS_USER -c 'sudo -n -l $nginx_bin -t -c /tmp/dokku-sudoers-check.conf' </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "su -s /bin/bash $SUDOERS_USER -c 'sudo -n -l $storage_helper rdmtest 0755' </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "su -s /bin/bash $SUDOERS_USER -c 'sudo -n -l $healthchecker_bin' </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "sudo -u dokku sudo -n -l $nginx_bin -t </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "sudo -u dokku sudo -n -l $nginx_bin -t -c /tmp/dokku-sudoers-check.conf </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "sudo -u dokku sudo -n -l $storage_helper rdmtest 0755 </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "sudo -u dokku sudo -n -l $healthchecker_bin </dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

install_documented_sudoers_rule() {
  declare desc="install the sudoers rule from the user management docs"
  grep -m1 '^%dokku ' "$BATS_TEST_DIRNAME/../../docs/deployment/user-management.md" >"$SUDOERS_FILE"
  chmod 0440 "$SUDOERS_FILE"
  visudo -cf "$SUDOERS_FILE"
}
