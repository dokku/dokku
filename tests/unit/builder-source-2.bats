#!/usr/bin/env bats

load test_helper

setup_file() {
  install_nixpacks
  install_railpack
  touch /etc/default/dokku
  echo "export BUILDKIT_HOST='docker-container://buildkit'" >>/etc/default/dokku
}

teardown_file() {
  sed -i "\#^export BUILDKIT_HOST='docker-container://buildkit'\$#d" /etc/default/dokku
  docker container rm -f -v buildkit || true
}

setup() {
  global_setup
  create_app
  dokku scheduler:set "$TEST_APP" selected null
}

teardown() {
  destroy_app
  global_teardown
}

@test "(builder-nixpacks) [source] app source laid out as a git repository" {
  run /bin/bash -c "dokku builder:set $TEST_APP selected nixpacks"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" add_python_source_repository_layout
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_source_program_not_run
}

@test "(builder-railpack) [source] app source laid out as a git repository" {
  run /bin/bash -c "docker run --rm --privileged -d --name buildkit moby/buildkit:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder:set $TEST_APP selected railpack"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python "dokku@$DOKKU_DOMAIN:$TEST_APP" add_python_source_repository_layout
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_source_program_not_run
}

add_python_source_repository_layout() {
  declare desc="adds a requirements.txt to the python app and lays it out as a repository"
  declare APP="$1" DIRECTORY="$2"
  add_requirements_txt "$APP" "$DIRECTORY"
  add_source_repository_layout "$APP" "$DIRECTORY"
}
