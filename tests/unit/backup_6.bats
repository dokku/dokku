#!/usr/bin/env bats

load test_helper

REINSTALL_PLUGIN="reinstall-check"
REINSTALL_REPO="/tmp/reinstall-check.git"
REINSTALL_ARCHIVE="/tmp/reinstall-check.tar.gz"
REINSTALL_SERVICE="/var/lib/dokku/services/fake/reinstall-check"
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
  assert_output_contains "$REINSTALL_PLUGIN ($REINSTALL_REPO at branch master)"
  [[ ! -e "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN" ]]
}

@test "(backup:import) --install-plugins --force lists and installs recorded plugins" {
  run /bin/bash -c "dokku backup:import --force --install-plugins $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "The following plugins will be installed"
  assert_output_contains "$REINSTALL_PLUGIN ($REINSTALL_REPO at branch master)"
  [[ -e "/var/lib/dokku/plugins/enabled/$REINSTALL_PLUGIN" ]]
}

@test "(backup:import) --install-plugins installs nothing when the confirmation does not match" {
  run /bin/bash -c "echo 'not-the-name' | script -qec 'dokku backup:import --install-plugins $REINSTALL_ARCHIVE' /dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "$REINSTALL_PLUGIN ($REINSTALL_REPO at branch master)"
  assert_output_contains "confirmation did not match"
  [[ ! -e "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN" ]]
}

@test "(backup:import) --install-plugins installs recorded plugins once confirmed" {
  run /bin/bash -c "echo '$(basename "$REINSTALL_ARCHIVE")' | script -qec 'dokku backup:import --install-plugins $REINSTALL_ARCHIVE' /dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_output_contains "$REINSTALL_PLUGIN ($REINSTALL_REPO at branch master)"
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

@test "(backup:import) --install-plugins installs several plugins at their recorded committish" {
  local pinned
  pinned="$(git -C /tmp/reinstall-check-src rev-parse HEAD)"
  git -C /tmp/reinstall-check-src commit -q --allow-empty -m newer
  publish_plugin_repo
  create_archive "$REINSTALL_PLUGIN" "$REINSTALL_REPO" "0000000000000000000000000000000000000001" \
    "$REINSTALL_PLUGIN-1" "$REINSTALL_REPO" "$pinned" \
    "$REINSTALL_PLUGIN-2" "$REINSTALL_REPO" "$pinned"

  run /bin/bash -c "dokku backup:import --force --install-plugins $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unable to install plugin $REINSTALL_PLUGIN" -1
  [[ ! -e "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN" ]]
  [[ ! -e "/var/lib/dokku/plugins/enabled/$REINSTALL_PLUGIN" ]]

  local name
  for name in "$REINSTALL_PLUGIN-1" "$REINSTALL_PLUGIN-2"; do
    [[ -e "/var/lib/dokku/plugins/enabled/$name" ]]
    run sudo -u dokku -H git -C "/var/lib/dokku/plugins/available/$name" rev-parse HEAD
    echo "output: $output"
    assert_output "$pinned"
    [[ -f "/var/lib/dokku/plugins/available/$name/plugin.toml" ]]
  done
}

@test "(backup:import) refuses remotes and versions that disguise the plugin list" {
  create_archive "$REINSTALL_PLUGIN" $'https://ex\320\260mple.com/plugin.git' master \
    "$REINSTALL_PLUGIN-1" "https://example.com/plugin.git at master)" master

  run /bin/bash -c "dokku backup:import --force --install-plugins $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Cannot reinstall plugin $REINSTALL_PLUGIN: invalid remote recorded in backup"
  assert_output_contains "Cannot reinstall plugin $REINSTALL_PLUGIN-1: invalid remote recorded in backup"
  assert_output_contains "The following plugins will be installed" 0

  REINSTALL_MANIFEST='{"schema_version":1,"backup_version":"dokku-backup/1","dokku_version":"1\u001b[8m"}' create_plugin_archive "$REINSTALL_PLUGIN"
  run /bin/bash -c "dokku backup:import --force $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains 'backup was created with dokku "1\x1b[8m"'
  assert_output_contains $'\033[8m' 0
}

@test "(backup:import) reports a service whose plugin is not installed as failed" {
  create_service_archive

  run /bin/bash -c "dokku backup:import --force $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unable to restore fake:reinstall-check: no installed plugin provides fake services"
  assert_output_contains "backup import completed with errors for: fake:reinstall-check"
}

@test "(backup:import) keeps an existing service that was not in the confirmation prompt" {
  cp "$BATS_TEST_DIRNAME"/../fake-datastore/* /tmp/reinstall-check-src/
  git -C /tmp/reinstall-check-src add .
  git -C /tmp/reinstall-check-src commit -qm datastore
  publish_plugin_repo
  create_service_archive
  install -d -o dokku -g dokku /var/lib/dokku/services /var/lib/dokku/services/fake "$REINSTALL_SERVICE"
  echo "live" | sudo -u dokku tee "$REINSTALL_SERVICE/data" >/dev/null

  run /bin/bash -c "echo '$(basename "$REINSTALL_ARCHIVE")' | script -qec 'dokku backup:import --install-plugins $REINSTALL_ARCHIVE' /dev/null"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unable to restore fake:reinstall-check"
  [[ -e "/var/lib/dokku/plugins/enabled/$REINSTALL_PLUGIN" ]]

  run cat "$REINSTALL_SERVICE/data"
  echo "output: $output"
  assert_output "live"
}

@test "(backup:import) --install-plugins refuses anything but the recorded commit or branch" {
  local pinned
  pinned="$(git -C /tmp/reinstall-check-src rev-parse HEAD)"
  git -C /tmp/reinstall-check-src checkout -q -b "${pinned:0:12}"
  git -C /tmp/reinstall-check-src commit -q --allow-empty -m newer
  git -C /tmp/reinstall-check-src update-ref "refs/heads/$pinned" HEAD
  git -C /tmp/reinstall-check-src symbolic-ref HEAD "refs/heads/$pinned"
  git -C /tmp/reinstall-check-src tag master HEAD
  publish_plugin_repo
  create_archive "$REINSTALL_PLUGIN" "$REINSTALL_REPO" "$pinned" \
    "$REINSTALL_PLUGIN-1" "$REINSTALL_REPO" master \
    "$REINSTALL_PLUGIN-2" "$REINSTALL_REPO" plugin.toml \
    "$REINSTALL_PLUGIN-3" "https://example.com/plugin.tar.gz" "$pinned"

  run /bin/bash -c "dokku backup:import --force --install-plugins $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "$REINSTALL_PLUGIN ($REINSTALL_REPO at commit $pinned)"
  assert_output_contains "Cannot reinstall plugin $REINSTALL_PLUGIN-3: only git remotes can be installed from a backup"
  [[ ! -e "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN-2" ]]
  [[ ! -e "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN-3" ]]

  local name
  for name in "$REINSTALL_PLUGIN" "$REINSTALL_PLUGIN-1"; do
    [[ -e "/var/lib/dokku/plugins/enabled/$name" ]]
    run sudo -u dokku -H git -C "/var/lib/dokku/plugins/available/$name" rev-parse HEAD
    echo "output: $output"
    assert_output "$pinned"
    [[ -f "/var/lib/dokku/plugins/available/$name/plugin.toml" ]]
  done
}

@test "(backup:import) --install-plugins leaves an existing enabled entry unchanged" {
  sudo -u dokku ln -s "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN" "/var/lib/dokku/plugins/enabled/$REINSTALL_PLUGIN"

  run /bin/bash -c "dokku backup:import --force --install-plugins $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "enabled/$REINSTALL_PLUGIN already exists"
  [[ -L "/var/lib/dokku/plugins/enabled/$REINSTALL_PLUGIN" ]]
  [[ ! -e "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN" ]]
}

@test "(backup:import) refuses to continue when existing services cannot be listed" {
  local plugin_dir="/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN-1"
  create_service_archive
  sudo -u dokku cp -r /tmp/reinstall-check-src "$plugin_dir"
  printf '#!/usr/bin/env bash\nexit 3\n' | sudo -u dokku tee "$plugin_dir/service-list" >/dev/null
  sudo -u dokku chmod +x "$plugin_dir/service-list"
  sudo -u dokku ln -s "$plugin_dir" "/var/lib/dokku/plugins/enabled/$REINSTALL_PLUGIN-1"

  run /bin/bash -c "dokku backup:import $REINSTALL_ARCHIVE </dev/null 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "unable to check whether service fake:reinstall-check exists"

  run /bin/bash -c "dokku backup:import --force $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "backup import completed with errors for: fake:reinstall-check"
}

@test "(backup:import) skips apps that cannot be created and restores the rest" {
  local app="/home/dokku/reinstall_check"
  sudo -u dokku mkdir -p "$app"
  sudo -u dokku touch "$app/kept"
  REINSTALL_MANIFEST='{"schema_version":1,"backup_version":"dokku-backup/1","apps":{"":{},"lost+found":{},"reinstall_check":{},"reinstall-check-app":{}}}' create_plugin_archive "$REINSTALL_PLUGIN"

  run /bin/bash -c "dokku backup:import --force $REINSTALL_ARCHIVE 2>&1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains 'backup import completed with errors for: "", "lost+found", "reinstall_check"'
  [[ -f "$app/kept" ]]
  [[ -d /home/dokku/reinstall-check-app ]]
}

@test "(backup:import) stops and cleans up when interrupted" {
  local hook="/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN-1" import_pid
  sudo -u dokku cp -r /tmp/reinstall-check-src "$hook"
  sudo -u dokku tee "$hook/pre-backup-import" >/dev/null <<'EOF'
#!/usr/bin/env bash
touch /tmp/reinstall-check-started
for _ in {1..200}; do
  [[ -f /tmp/reinstall-check-release ]] && exit 0
  sleep 0.1
done
EOF
  sudo -u dokku chmod +x "$hook/pre-backup-import"
  sudo -u dokku ln -s "$hook" "/var/lib/dokku/plugins/enabled/$REINSTALL_PLUGIN-1"
  REINSTALL_MANIFEST='{"schema_version":1,"backup_version":"dokku-backup/1","apps":{"reinstall-check-app":{}}}' create_plugin_archive "$REINSTALL_PLUGIN"

  dokku backup:import --force "$REINSTALL_ARCHIVE" >/tmp/reinstall-check.log 2>&1 3>&- &
  import_pid=$!
  timeout 30 bash -c 'until [[ -f /tmp/reinstall-check-started ]]; do sleep 0.1; done'
  pkill -TERM -f "backup/subcommands/import"
  touch /tmp/reinstall-check-release

  status=0
  wait "$import_pid" || status=$?
  echo "status: $status"
  assert_failure
  run cat /tmp/reinstall-check.log
  echo "output: $output"
  assert_output_contains "import interrupted"
  [[ ! -d /home/dokku/reinstall-check-app ]]
  run compgen -G "/tmp/.dokku-backup-import-*"
  echo "output: $output"
  assert_failure
}

@test "(plugin:install) --committish does not change a plugin that is already enabled" {
  local pinned
  chown -R root:root "$REINSTALL_REPO"
  run /bin/bash -c "dokku plugin:install file://$REINSTALL_REPO --name $REINSTALL_PLUGIN"
  echo "output: $output"
  echo "status: $status"
  assert_success
  pinned="$(sudo -u dokku -H git -C "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN" -c safe.directory='*' rev-parse HEAD)"

  git -C /tmp/reinstall-check-src commit -q --allow-empty -m newer
  git -C /tmp/reinstall-check-src branch newer
  publish_plugin_repo
  chown -R root:root "$REINSTALL_REPO"

  run /bin/bash -c "dokku plugin:install file://$REINSTALL_REPO --name $REINSTALL_PLUGIN --committish newer"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Plugin already enabled"

  run sudo -u dokku -H git -C "/var/lib/dokku/plugins/available/$REINSTALL_PLUGIN" -c safe.directory='*' rev-parse HEAD
  echo "output: $output"
  assert_output "$pinned"
}

create_plugin_repo() {
  local src="/tmp/reinstall-check-src"
  mkdir -p "$src"
  printf '[plugin]\ndescription = "test plugin"\nversion = "0.1.0"\n[plugin.config]\n' >"$src/plugin.toml"
  (cd "$src" && git init -q -b master && git config user.email test@example.com && git config user.name test && git add . && git commit -qm init)
  publish_plugin_repo
}

publish_plugin_repo() {
  rm -rf "$REINSTALL_REPO"
  git clone -q --bare /tmp/reinstall-check-src "$REINSTALL_REPO"
  chown -R dokku:dokku "$REINSTALL_REPO"
}

create_plugin_archive() {
  create_archive "$1" "$REINSTALL_REPO" master
}

create_service_archive() {
  local scope="/tmp/reinstall-check-archive/services/fake/reinstall-check/data"
  REINSTALL_MANIFEST='{"schema_version":1,"backup_version":"dokku-backup/1","services":{"fake/reinstall-check":{}}}'
  create_plugin_archive "$REINSTALL_PLUGIN"
  mkdir -p "$scope"
  echo "restored" >"$scope/data"
  tar -czf "$REINSTALL_ARCHIVE" -C /tmp/reinstall-check-archive .
}

create_archive() {
  local dir="/tmp/reinstall-check-archive"
  local manifest="${REINSTALL_MANIFEST:-}"
  [[ -n "$manifest" ]] || manifest='{"schema_version":1,"backup_version":"dokku-backup/1"}'
  rm -rf "$dir"
  mkdir -p "$dir/global/data/plugin"
  printf '%s\n' "$manifest" >"$dir/manifest.json"
  printf '%s\t%s\t%s\n' "$@" >"$dir/global/data/plugin/plugins.txt"
  tar -czf "$REINSTALL_ARCHIVE" -C "$dir" .
  chmod 644 "$REINSTALL_ARCHIVE"
}

cleanup_reinstall_check() {
  local name
  for name in "$REINSTALL_PLUGIN" "$REINSTALL_PLUGIN-1" "$REINSTALL_PLUGIN-2" "$REINSTALL_PLUGIN-3"; do
    rm -rf "/var/lib/dokku/plugins/enabled/$name" "/var/lib/dokku/plugins/available/$name"
  done
  rm -rf "$REINSTALL_SERVICE"
  rm -rf /home/dokku/reinstall_check /tmp/reinstall-check.log /tmp/reinstall-check-started /tmp/reinstall-check-release
  [[ ! -d /home/dokku/reinstall-check-app ]] || dokku --force apps:destroy reinstall-check-app
  rm -rf "$REINSTALL_OUTSIDE" /tmp/reinstall-check-src /tmp/reinstall-check-archive
  rm -rf "$REINSTALL_REPO" "$REINSTALL_ARCHIVE"
}
