#!/usr/bin/env bats

load test_helper

REINSTALL_PLUGIN="reinstall-check"
REINSTALL_REPO="/tmp/reinstall-check.git"
REINSTALL_ARCHIVE="/tmp/reinstall-check.tar.gz"
REINSTALL_OUTSIDE="/var/lib/dokku/data/reinstall-check-outside"

setup() {
  global_setup
  cleanup_reinstall_check
  create_plugin_repo
  create_plugin_archive "$REINSTALL_PLUGIN"
}

teardown() {
  cleanup_reinstall_check
  global_teardown
}

@test "(backup:import) only reports recorded plugins by default" {
  run /bin/bash -c "dokku backup:import --force $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "re-run backup:import with --install-plugins"
  assert_output_contains "$REINSTALL_PLUGIN ($REINSTALL_REPO at master)"
  [[ ! -e "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN" ]]
}

@test "(backup:import) --install-plugins --force lists and installs recorded plugins" {
  run /bin/bash -c "dokku backup:import --force --install-plugins $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "The following plugins will be installed"
  assert_output_contains "$REINSTALL_PLUGIN ($REINSTALL_REPO at master)"
  [[ -e "/var/lib/dokku/plugins/enabled/$REINSTALL_PLUGIN" ]]
}

@test "(backup:import) --install-plugins installs nothing when the confirmation does not match" {
  run /bin/bash -c "echo 'not-the-name' | script -qec 'dokku backup:import --install-plugins $REINSTALL_ARCHIVE' /dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "$REINSTALL_PLUGIN ($REINSTALL_REPO at master)"
  assert_output_contains "confirmation did not match"
  [[ ! -e "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN" ]]
}

@test "(backup:import) --install-plugins installs recorded plugins once confirmed" {
  run /bin/bash -c "echo '$(basename "$REINSTALL_ARCHIVE")' | script -qec 'dokku backup:import --install-plugins $REINSTALL_ARCHIVE' /dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "$REINSTALL_PLUGIN ($REINSTALL_REPO at master)"
  [[ -e "/var/lib/dokku/plugins/enabled/$REINSTALL_PLUGIN" ]]
}

@test "(backup:import) --install-plugins without a terminal requires --force" {
  run /bin/bash -c "dokku backup:import --install-plugins $REINSTALL_ARCHIVE </dev/null 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "re-run with --force to install them: $REINSTALL_PLUGIN"
  [[ ! -e "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN" ]]
}

@test "(backup:import) --install-plugins skips a plugin that is already installed" {
  sudo -u dokku -H git clone -q "$REINSTALL_REPO" "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN"

  run /bin/bash -c "dokku backup:import --force --install-plugins $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "The following plugins will be installed" 0
  assert_output_contains "different source" 0

  sudo -u dokku -H git -C "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN" remote set-url origin https://example.com/other.git

  run /bin/bash -c "dokku backup:import --force --install-plugins $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "The following plugins will be installed" 0
  assert_output_contains "Plugin $REINSTALL_PLUGIN is already installed from a different source"
}

@test "(backup:import) --install-plugins refuses an invalid plugin name" {
  create_plugin_archive "../../data/reinstall-check-outside"

  run /bin/bash -c "dokku backup:import --force --install-plugins $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Skipping a plugin with an invalid name"
  [[ ! -e "$REINSTALL_OUTSIDE" ]]
}

create_plugin_repo() {
  local src="/tmp/reinstall-check-src"
  mkdir -p "$src"
  printf '[plugin]\ndescription = "test plugin"\nversion = "0.1.0"\n[plugin.config]\n' >"$src/plugin.toml"
  (cd "$src" && git init -q -b master && git config user.email test@example.com && git config user.name test && git add . && git commit -qm init)
  git clone -q --bare "$src" "$REINSTALL_REPO"
  chown -R dokku:dokku "$REINSTALL_REPO"
}

create_plugin_archive() {
  local name="$1" dir="/tmp/reinstall-check-archive"
  rm -rf "$dir"
  mkdir -p "$dir/global/data/plugin"
  printf '{"schema_version":1,"backup_version":"dokku-backup/1"}\n' >"$dir/manifest.json"
  printf '%s\t%s\tmaster\n' "$name" "$REINSTALL_REPO" >"$dir/global/data/plugin/plugins.txt"
  tar -czf "$REINSTALL_ARCHIVE" -C "$dir" .
  chmod 644 "$REINSTALL_ARCHIVE"
}

cleanup_reinstall_check() {
  rm -rf "/var/lib/dokku/plugins/enabled/$REINSTALL_PLUGIN" "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN"
  rm -rf "$REINSTALL_OUTSIDE" /tmp/reinstall-check-src /tmp/reinstall-check-archive
  rm -rf "$REINSTALL_REPO" "$REINSTALL_ARCHIVE"
}
