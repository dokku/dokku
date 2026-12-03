#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
  touch /home/dokku/.ssh/known_hosts
  chown dokku:dokku /home/dokku/.ssh/known_hosts
}

teardown() {
  rm -f /home/dokku/.ssh/id_rsa.pub || true
  destroy_app
  global_teardown
}

@test "(git) git:from-archive [missing]" {
  run /bin/bash -c "dokku git:from-archive $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(git) git:from-archive [invalid archive type]" {
  run /bin/bash -c "dokku git:from-archive --archive-type rar $TEST_APP https://example.com/src.rar"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid archive type specified"
  assert_output_not_contains "Downloading"
}

@test "(git) git:from-archive [invalid archive type trigger]" {
  run /bin/bash -c "dokku plugin:trigger git-from-archive $TEST_APP https://example.com/src.rar rar"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid archive type specified"
  assert_output_not_contains "Downloading"
}

@test "(git) git:from-archive [author]" {
  run /bin/bash -c "tar -C ${BATS_TEST_DIRNAME}/../../tests/apps -cf - python | dokku git:from-archive $TEST_APP -- Camila camila@example.com"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "sudo -u dokku git --git-dir=/home/dokku/$TEST_APP log -1 --format='%an <%ae>' master"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "Camila <camila@example.com>"
}

@test "(git) git:from-archive [tar]" {
  run /bin/bash -c "dokku git:from-archive $TEST_APP https://github.com/dokku/smoke-test-app/releases/download/2.0.0/smoke-test-app.tar"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_http_success "http://${TEST_APP}.${DOKKU_DOMAIN}"
}

@test "(git) git:from-archive [tar.gz]" {
  run /bin/bash -c "dokku git:from-archive --archive-type tar.gz $TEST_APP https://github.com/dokku/smoke-test-app/archive/2.0.0.tar.gz"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_http_success "http://${TEST_APP}.${DOKKU_DOMAIN}"
}

@test "(git) git:from-archive [zip]" {
  run /bin/bash -c "dokku git:from-archive --archive-type zip $TEST_APP https://github.com/dokku/smoke-test-app/archive/2.0.0.zip"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_http_success "http://${TEST_APP}.${DOKKU_DOMAIN}"
}

@test "(git) git:from-archive [stdin-file]" {
  run /bin/bash -c "curl -sL https://github.com/dokku/smoke-test-app/releases/download/2.0.0/smoke-test-app.tar -o /tmp/smoke-test-app.tar"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat /tmp/smoke-test-app.tar | dokku git:from-archive $TEST_APP  --"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_http_success "http://${TEST_APP}.${DOKKU_DOMAIN}"
}

@test "(git) git:from-archive [stdin-curl]" {
  run /bin/bash -c "curl -sL https://github.com/dokku/smoke-test-app/releases/download/2.0.0/smoke-test-app.tar | dokku git:from-archive $TEST_APP  --"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_http_success "http://${TEST_APP}.${DOKKU_DOMAIN}"
}
