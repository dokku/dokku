#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
  SOURCE_DIR="$(mktemp -d "/tmp/app-templates.XXXXXX")"
  mkdir -p "$SOURCE_DIR/config" "$SOURCE_DIR/nginx.conf.sigil.d/nested"
  echo "/app-path app-content" >"$SOURCE_DIR/config/checks"
  echo "# included-file" >"$SOURCE_DIR/nginx.conf.sigil.d/nested/included.conf"
  ln -s config/checks "$SOURCE_DIR/link"
  ln -s nested/included.conf "$SOURCE_DIR/nginx.conf.sigil.d/link"
  chown -R dokku:dokku "$SOURCE_DIR"
}

teardown() {
  rm -rf "${SOURCE_DIR:?}"
  destroy_app
  docker image rm "dokku-test/$TEST_APP:latest" || true
  global_teardown
}

@test "(core-post-extract) CHECKS templates can use files from the app" {
  seed_file CHECKS '{{ file "config/checks" }}'

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat $DOKKU_LIB_ROOT/data/scheduler-docker-local/$TEST_APP/CHECKS.*"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "/app-path app-content"
}

@test "(core-post-extract) nginx.conf.sigil templates can use files from the app" {
  seed_file nginx.conf.sigil '{{ include "nested/included.conf" }}'

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Pre-validating custom nginx.conf.sigil"
}

@test "(core-post-extract) templates are validated" {
  local file
  for file in CHECKS nginx.conf.sigil; do
    assert_template_fails "$file" '{{ httpget "http://127.0.0.1" }}' 'function "httpget" not defined'
    assert_template_fails "$file" '{{ file "link" }}' "symlinks are not allowed: link"
    assert_template_fails "$file" '{{ file "../file" }}' "path is outside of the root directory: ../file"
    assert_template_fails "$file" '{{ file "/file" }}' "path must be relative to the root directory: /file"
  done
}

@test "(core-post-extract) the nginx.conf.sigil.d folder must not be a symlink" {
  seed_file nginx.conf.sigil "# template"
  rm -rf "$SOURCE_DIR/nginx.conf.sigil.d"
  ln -s config "$SOURCE_DIR/nginx.conf.sigil.d"

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "must not be a symlink: nginx.conf.sigil.d"
}

@test "(nginx-vhosts) files used by nginx.conf.sigil are kept after a deploy" {
  local TMP=$(mktemp -d "/tmp/${DOKKU_DOMAIN}.XXXXX")
  trap 'popd &>/dev/null || true; rm -rf "$TMP"' INT TERM
  export CUSTOM_TMP="$TMP"

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP nginx_template_with_include
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_included_files 1

  run /bin/bash -c "dokku proxy:build-config $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_included_files 1

  pushd "$TMP"
  run /bin/bash -c "git rm -r nginx.conf.sigil.d && git commit -m 'Remove files' && git push target master:master"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_included_files 0
  popd
  rm -rf "$TMP"
}

@test "(nginx-vhosts) files used by nginx.conf.sigil are read from an image" {
  local TMP=$(mktemp -d "/tmp/${DOKKU_DOMAIN}.XXXXX")
  trap 'rm -rf "$TMP"' INT TERM
  cp -R "${BATS_TEST_DIRNAME}/../../tests/apps/python/." "$TMP"
  nginx_template_with_include "$TEST_APP" "$TMP"

  run /bin/bash -c "docker image build -t dokku-test/$TEST_APP:latest -f $TMP/alt.Dockerfile $TMP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  rm -rf "$TMP"

  run /bin/bash -c "dokku git:from-image $TEST_APP dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_included_files 1
}

seed_file() {
  declare desc="writes a file owned by the dokku user to the source directory"
  declare FILENAME="$1" CONTENT="$2"
  echo "$CONTENT" >"$SOURCE_DIR/$FILENAME"
  chown dokku:dokku "$SOURCE_DIR/$FILENAME"
}

assert_template_fails() {
  declare desc="asserts that a template fails with the specified message"
  declare FILENAME="$1" CONTENT="$2" MESSAGE="$3"
  seed_file "$FILENAME" "$CONTENT"

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "$MESSAGE"
  rm -f "$SOURCE_DIR/$FILENAME"
}

assert_included_files() {
  declare desc="asserts how many times the included file is in the nginx config of the app"
  declare COUNT="$1"
  run /bin/bash -c "grep -c 'included-file' $DOKKU_ROOT/$TEST_APP/nginx.conf"
  echo "output: $output"
  echo "status: $status"
  assert_output "$COUNT"
}

nginx_template_with_include() {
  declare desc="adds a custom nginx.conf.sigil and a file that it includes"
  declare APP="$1" APP_REPO_DIR="$2"
  custom_nginx_template "$APP" "$APP_REPO_DIR"
  mkdir -p "$APP_REPO_DIR/nginx.conf.sigil.d"
  echo "# included-file" >"$APP_REPO_DIR/nginx.conf.sigil.d/included.conf"
  echo '{{ if exists "included.conf" }}{{ include "included.conf" }}{{ end }}' >>"$APP_REPO_DIR/nginx.conf.sigil"
}
