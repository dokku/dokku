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

@test "(git) git:from-archive [invalid archive url]" {
  run /bin/bash -c "dokku git:from-archive $TEST_APP ftp://example.com/src.tar"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid archive url specified"
  assert_output_not_contains "Downloading"

  run /bin/bash -c "dokku git:from-archive $TEST_APP -invalid"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid archive url specified"
  assert_output_not_contains "Downloading"
}

@test "(git) git:from-archive [invalid archive url trigger]" {
  run /bin/bash -c "dokku plugin:trigger git-from-archive $TEST_APP ftp://example.com/src.tar tar"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid archive url specified"
  assert_output_not_contains "Downloading"
}

@test "(git:from-archive) [flags] accepts both flag forms in any position" {
  run /bin/bash -c "dokku git:from-archive --archive-type=rar $TEST_APP https://example.com/src.rar"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid archive type specified"
  assert_output_not_contains "Downloading"

  run /bin/bash -c "dokku git:from-archive $TEST_APP https://example.com/src.rar --archive-type=rar"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid archive type specified"
  assert_output_not_contains "Downloading"

  run /bin/bash -c "dokku git:from-archive $TEST_APP https://example.com/src.rar --archive-type rar"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid archive type specified"
  assert_output_not_contains "Downloading"

  run /bin/bash -c "dokku git:from-archive https://example.com/src.rar --archive-type=rar --app $TEST_APP --force --trace"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid archive type specified" -1
}

@test "(git:from-archive) [flags] refuses unknown flags and flags without a value" {
  run /bin/bash -c "dokku git:from-archive --unknown $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag --unknown"

  run /bin/bash -c "dokku git:from-archive $TEST_APP https://example.com/src.tar --archive-type"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --archive-type to have an argument"

  run /bin/bash -c "dokku git:from-archive $TEST_APP https://example.com/src.tar --app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --app to have an argument"
}

@test "(git:sync) [flags] refuses unknown flags and flags without a value" {
  run /bin/bash -c "dokku git:sync --unknown $TEST_APP https://example.com/x.git"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag --unknown"

  run /bin/bash -c "dokku git:sync $TEST_APP https://example.com/x.git --app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --app to have an argument"

  run /bin/bash -c "dokku git:sync $TEST_APP -invalid --trace"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid git remote specified: -invalid" -1
}

@test "(git:sync) invalid remote and ref" {
  run /bin/bash -c "dokku git:sync $TEST_APP -invalid"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid git remote specified"

  run /bin/bash -c "dokku git:sync $TEST_APP https://github.com/dokku/smoke-test-app.git -invalid"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid git ref specified"
}

@test "(git:allow-host) invalid host" {
  run /bin/bash -c "dokku git:allow-host -invalid"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid git host specified"
}

@test "(git:auth) invalid host" {
  run /bin/bash -c "dokku git:auth -invalid username password"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid git host specified"

  run /bin/bash -c "dokku git:auth-status -invalid username password"
  echo "output: $output"
  echo "status: $status"
  assert_equal "$status" 3
  assert_output_contains "Invalid git host specified"
}

@test "(git:auth) password starting with a hyphen" {
  run /bin/bash -c "dokku git:auth hyphen.example.com username -password"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:auth-status hyphen.example.com username -password"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:auth hyphen.example.com"
  echo "output: $output"
  echo "status: $status"
  assert_success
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
