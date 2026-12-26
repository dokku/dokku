#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  touch /etc/default/dokku
  create_app
  dokku scheduler:set "$TEST_APP" selected null
}

teardown() {
  sed -i '/BUILDX_GIT/d' /etc/default/dokku
  destroy_app
  global_teardown
}

@test "(builder-dockerfile) [source] app source laid out as a git repository" {
  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" add_dockerfile_source_repository_layout
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_source_program_not_run
}

@test "(builder-dockerfile) [source] build-dir laid out as a git repository" {
  run /bin/bash -c "dokku builder:set $TEST_APP build-dir sub"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" add_dockerfile_source_repository_layout_in_sub
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_source_program_not_run
}

@test "(builder-dockerfile) [source] BUILDX_GIT_INFO set in app config" {
  run /bin/bash -c "dokku config:set --no-restart $TEST_APP BUILDX_GIT_INFO=true"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" add_dockerfile_source_repository_layout
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_source_program_not_run
}

@test "(builder-dockerfile) [source] BUILDX_GIT_LABELS set in app config" {
  run /bin/bash -c "dokku config:set --no-restart $TEST_APP BUILDX_GIT_LABELS=full"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" add_dockerfile_source_repository_layout
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_source_program_not_run
}

@test "(builder-dockerfile) [source] BUILDX_GIT_INFO set in /etc/default/dokku" {
  echo "export BUILDX_GIT_INFO=true" >>/etc/default/dokku
  echo "export BUILDX_GIT_LABELS=full" >>/etc/default/dokku

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" add_dockerfile_source_repository_layout
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_source_program_not_run
}

add_dockerfile_source_repository_layout_in_sub() {
  declare desc="lays out the sub directory of an app as a Dockerfile app repository"
  declare APP="$1" DIRECTORY="$2"
  mkdir -p "$DIRECTORY/sub"
  add_dockerfile_source_repository_layout "$APP" "$DIRECTORY/sub"
}
