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

install_documented_sudoers_rule() {
  declare desc="install the sudoers rule from the user management docs"
  grep -m1 '^%dokku ' "$BATS_TEST_DIRNAME/../../docs/deployment/user-management.md" >"$SUDOERS_FILE"
  chmod 0440 "$SUDOERS_FILE"
  visudo -cf "$SUDOERS_FILE"
}
