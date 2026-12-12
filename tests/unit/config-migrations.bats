#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
}

teardown() {
  destroy_app
  global_teardown
}

@test "(config) [migrations] install records completed config migrations" {
  run_plugin_script proxy install
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugin_script git install
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugin_script checks install
  echo "output: $output"
  echo "status: $status"
  assert_success

  run "$PLUGIN_CORE_AVAILABLE_PATH/common/prop" migration-ran proxy DOKKU_APP_PROXY_TYPE
  echo "output: $output"
  echo "status: $status"
  assert_success

  run "$PLUGIN_CORE_AVAILABLE_PATH/common/prop" migration-ran git migrate_git_vars_0_12_0
  echo "output: $output"
  echo "status: $status"
  assert_success

  run "$PLUGIN_CORE_AVAILABLE_PATH/common/prop" migration-ran checks migrate_checks_vars_0_6_0
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(config) [migrations] later app config is not migrated to proxy properties" {
  run_plugin_script proxy install
  echo "output: $output"
  echo "status: $status"
  assert_success

  run dokku config:set --no-restart "$TEST_APP" DOKKU_APP_PROXY_TYPE=caddy DOKKU_DISABLE_PROXY=1
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugin_script proxy install
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_not_contains "Migrating deprecated"

  run /bin/bash -c "dokku proxy:report $TEST_APP --proxy-type"
  echo "output: $output"
  echo "status: $status"
  assert_output ""

  run /bin/bash -c "dokku config:get $TEST_APP DOKKU_APP_PROXY_TYPE"
  echo "output: $output"
  echo "status: $status"
  assert_output "caddy"
}

@test "(config) [migrations] later app config is not migrated to git and checks properties" {
  run_plugin_script git install
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugin_script checks install
  echo "output: $output"
  echo "status: $status"
  assert_success

  run dokku config:set --no-restart "$TEST_APP" DOKKU_DEPLOY_BRANCH=attacker DOKKU_CHECKS_ENABLED=0
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugin_script git install
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugin_script checks install
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:report $TEST_APP --git-deploy-branch"
  echo "output: $output"
  echo "status: $status"
  assert_output ""

  run /bin/bash -c "dokku checks:report $TEST_APP --checks-skipped-list"
  echo "output: $output"
  echo "status: $status"
  assert_output "none"
}
