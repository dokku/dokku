#!/usr/bin/env bats

load test_helper

setup_file() {
  install_pack
}

setup() {
  global_setup
  create_app
}

teardown() {
  destroy_app
  global_teardown
}

@test "(builder-pack) [build-args] normalizes supported options" {
  export PLUGIN_CORE_AVAILABLE_PATH
  run /bin/bash -c 'source "$PLUGIN_CORE_AVAILABLE_PATH/builder-pack/internal-functions"; fn-builder-pack-build-args --not-supported x --buildpack-registry=r -b bp --env=TRACE=true -v /a:/b --clear-cache --publish --pull-policy=never -e K=V | tr "\0" "\n"'
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(printf '%s\n' '--buildpack-registry=r' '--buildpack=bp' '--env=TRACE=true' '--volume=/a:/b' '--clear-cache' '--publish' '--pull-policy=never' '--env=K=V')"
}

@test "(builder-pack) [buildpacks] reads the .buildpacks file" {
  printf '%s\n' '# note' $' \r' 'heroku/nodejs' >"$BATS_TEST_TMPDIR/.buildpacks"
  printf 'heroku/python' >>"$BATS_TEST_TMPDIR/.buildpacks"

  run_builder_pack_function fn-builder-pack-buildpacks "$BATS_TEST_TMPDIR" ""
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output $'heroku/nodejs\nheroku/python'

  run_builder_pack_function fn-builder-pack-buildpacks "$BATS_TEST_TMPDIR" heroku/nodejs@1.2.3
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "heroku/nodejs@1.2.3"

  mkdir -p "$BATS_TEST_TMPDIR/heroku/nodejs"
  run_builder_pack_function fn-builder-pack-buildpacks "$BATS_TEST_TMPDIR" ""
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "The buildpack in line 3 of the .buildpacks file is also a path in the app's source"
  assert_output_contains "urn:cnb:builder:<name>"

  mkdir -p "$BATS_TEST_TMPDIR/urn:cnb:builder:heroku/nodejs"
  run_builder_pack_function fn-builder-pack-buildpacks "$BATS_TEST_TMPDIR" urn:cnb:builder:heroku/nodejs
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "urn:cnb:builder:heroku/nodejs"
}

@test "(builder-pack) [buildpacks] validates each buildpack" {
  local buildpack

  for buildpack in heroku/nodejs@1.2.3 docker://a/b:1 docker://host:5000/a/b@sha256:0a urn:cnb:registry:a/b urn:cnb:builder:a/b@1.2.3 from=builder https://e.com/a.tgz https://e.com/a%2Cb.tgz?c=d HTTP://e.com/a.tgz Https://e.com/a.tgz host:5000/a/b:1; do
    run_builder_pack_function fn-builder-pack-buildpacks "$BATS_TEST_TMPDIR" "$buildpack"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output "$buildpack"
  done

  for buildpack in /x ./x ../x '~/x' file:///x FILE:/x a/../x a,b 'a"b' 'a b' $'a\tb' a/%2e%2e/x a//b a/./b a:/b bp.tgz/ bp.tgz/. urn:cnb:own urn:cnb:builder: docker://a/../b DOCKER://a/b:1 HTTP://e.com/../a.tgz $'https://e.com/a.tgz\u2003' $'https://e.com/\u00e9.tgz' $'HTTPS://e.com/a.tgz\x7f'; do
    run_builder_pack_function fn-builder-pack-buildpacks "$BATS_TEST_TMPDIR" "$buildpack"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "Invalid buildpack specified in BUILDPACK_URL"
    assert_output_contains "$buildpack" 0
  done

  for buildpack in https://github.com/x/y.git HTTPS://github.com/x/y.GIT https://user:token@github.com/x/y.git#v1 git://github.com/x/y.git git@github.com:x/y.git; do
    run_builder_pack_function fn-builder-pack-buildpacks "$BATS_TEST_TMPDIR" "$buildpack"
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "the pack builder cannot use a git repository, use a name such as heroku/nodejs"
    assert_output_contains "github.com" 0
  done

  mkdir -p "$BATS_TEST_TMPDIR/a/b"
  export PLUGIN_CORE_AVAILABLE_PATH BATS_TEST_TMPDIR
  for buildpack in ../x a/b; do
    printf '%s\n' "$buildpack" 'heroku/python' >"$BATS_TEST_TMPDIR/.buildpacks"
    run /bin/bash -c 'source "$PLUGIN_CORE_AVAILABLE_PATH/builder-pack/internal-functions"; BUILDPACKS="$(fn-builder-pack-buildpacks "$BATS_TEST_TMPDIR" "")" || exit 1; echo "$BUILDPACKS"'
    echo "output: $output"
    echo "status: $status"
    assert_failure
    assert_output_contains "in line 1 of the .buildpacks file"
    assert_output_contains "heroku/python" 0
  done
}

@test "(builder-pack) [buildpacks] handles long values" {
  run_builder_pack_long_value 'fn-builder-pack-trim "a$RETURNS" | wc -c'
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "2"

  run_builder_pack_long_value 'fn-builder-pack-buildpacks /tmp "heroku/$LETTERS$RETURNS" | wc -c'
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "250008"

  {
    yes '#' | head -n 100000
    printf 'heroku/nodejs\n'
  } >"$BATS_TEST_TMPDIR/.buildpacks"
  export BATS_TEST_TMPDIR
  run_builder_pack_long_value 'fn-builder-pack-buildpacks "$BATS_TEST_TMPDIR" ""'
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "heroku/nodejs"

  run_builder_pack_long_value 'fn-builder-pack-is-builder-image "builder$LETTERS" || echo "not an image"'
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "not an image"
}

@test "(builder-pack) [install] warns about a builder image in BUILDPACK_URL" {
  local value

  for value in heroku/builder:24 gcr.io/buildpacks/builder; do
    run_builder_pack_function fn-builder-pack-is-builder-image "$value"
    echo "value: $value"
    assert_success
  done

  for value in heroku/nodejs paketobuildpacks/nodejs:1 https://e.com/builder.tgz; do
    run_builder_pack_function fn-builder-pack-is-builder-image "$value"
    echo "value: $value"
    assert_failure
  done

  run /bin/bash -c "dokku builder:set $TEST_APP selected pack"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku config:set --no-restart $TEST_APP BUILDPACK_URL=heroku/builder:24"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run env $(dokku_env) "$PLUGIN_ENABLED_PATH/builder-pack/install"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "dokku config:unset $TEST_APP BUILDPACK_URL"
  assert_output_contains "dokku builder-pack:set $TEST_APP stack <image>"

  run /bin/bash -c "dokku config:set --no-restart $TEST_APP BUILDPACK_URL=heroku/nodejs"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run env $(dokku_env) "$PLUGIN_ENABLED_PATH/builder-pack/install"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "BUILDPACK_URL" 0

  run /bin/bash -c "dokku config:unset --no-restart $TEST_APP BUILDPACK_URL && dokku builder:set $TEST_APP selected"
  echo "output: $output"
  echo "status: $status"
  assert_success

  dokku builder:set --global selected pack
  dokku config:set --global BUILDPACK_URL=heroku/builder:24
  run env $(dokku_env) "$PLUGIN_ENABLED_PATH/builder-pack/install"
  dokku config:unset --global BUILDPACK_URL
  dokku builder:set --global selected
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "BUILDPACK_URL of $TEST_APP looks like a builder image"
  assert_output_contains "dokku config:unset --global BUILDPACK_URL" -1
}

@test "(builder-pack) [install] continues after a config that cannot be read" {
  run run_warn_buildpack_url_with_stubs
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Unable to check BUILDPACK_URL of unreadable"
  assert_output_contains "BUILDPACK_URL of readable looks like a builder image"

  run run_warn_buildpack_url_with_stubs config-migrate-env
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Unable to migrate the config of every app"
  assert_output_contains "BUILDPACK_URL of readable looks like a builder image"

  run run_warn_buildpack_url_with_stubs app-list
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(builder-pack:report) info-flag works before deploy" {
  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-projecttoml-path"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder-pack:set $TEST_APP projecttoml-path project.alt.toml"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-projecttoml-path"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "project.alt.toml"

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-invalid-flag"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid flag passed"
}

@test "(builder-pack:report) --global --builder-pack-global-projecttoml-path" {
  run /bin/bash -c "dokku builder-pack:set --global projecttoml-path project.alt.toml"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder-pack:report --global --builder-pack-global-projecttoml-path"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "project.alt.toml"

  run /bin/bash -c "dokku builder-pack:set --global projecttoml-path"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(builder-pack:report) projecttoml-path raw vs computed vs global" {
  run /bin/bash -c "dokku builder-pack:set --global projecttoml-path"
  assert_success

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-projecttoml-path"
  assert_success
  assert_output_not_exists

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-global-projecttoml-path"
  assert_success
  assert_output_not_exists

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-computed-projecttoml-path"
  assert_success
  assert_output "project.toml"

  run /bin/bash -c "dokku builder-pack:set --global projecttoml-path project.global.toml"
  assert_success

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-global-projecttoml-path"
  assert_success
  assert_output "project.global.toml"

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-computed-projecttoml-path"
  assert_success
  assert_output "project.global.toml"

  run /bin/bash -c "dokku builder-pack:set $TEST_APP projecttoml-path project.app.toml"
  assert_success

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-projecttoml-path"
  assert_success
  assert_output "project.app.toml"

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-global-projecttoml-path"
  assert_success
  assert_output "project.global.toml"

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-computed-projecttoml-path"
  assert_success
  assert_output "project.app.toml"

  run /bin/bash -c "dokku builder-pack:set $TEST_APP projecttoml-path"
  assert_success

  run /bin/bash -c "dokku builder-pack:set --global projecttoml-path"
  assert_success
}

@test "(builder-pack:report) stack raw vs computed vs global" {
  run /bin/bash -c "dokku builder-pack:set --global stack"
  assert_success

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-stack"
  assert_success
  assert_output_not_exists

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-global-stack"
  assert_success
  assert_output_not_exists

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-computed-stack"
  assert_success
  assert_output "heroku/builder:24"

  run /bin/bash -c "dokku builder-pack:set --global stack paketobuildpacks/builder:global"
  assert_success

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-global-stack"
  assert_success
  assert_output "paketobuildpacks/builder:global"

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-computed-stack"
  assert_success
  assert_output "paketobuildpacks/builder:global"

  run /bin/bash -c "dokku builder-pack:set $TEST_APP stack paketobuildpacks/builder:app"
  assert_success

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-stack"
  assert_success
  assert_output "paketobuildpacks/builder:app"

  run /bin/bash -c "dokku builder-pack:report $TEST_APP --builder-pack-computed-stack"
  assert_success
  assert_output "paketobuildpacks/builder:app"

  run /bin/bash -c "cat $DOKKU_LIB_ROOT/config/builder-pack/$TEST_APP/clear-cache"
  assert_success
  assert_output "true"

  run /bin/bash -c "dokku builder-pack:set $TEST_APP stack"
  assert_success

  run /bin/bash -c "dokku builder-pack:set --global stack"
  assert_success
}

@test "(builder-pack:set)" {
  run /bin/bash -c "dokku config:set $TEST_APP SECRET_KEY=fjdkslafjdk"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder:set $TEST_APP selected pack"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder-pack:set $TEST_APP stack heroku/builder:24"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat $DOKKU_LIB_ROOT/config/builder-pack/$TEST_APP/clear-cache"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP add_requirements_txt_cnb
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains 'Building with buildpack 1' 0
  assert_output_contains 'Installing dependencies using pip'

  run /bin/bash -c "test -f $DOKKU_LIB_ROOT/config/builder-pack/$TEST_APP/clear-cache"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku builder-pack:set $TEST_APP projecttoml-path nonexistent.toml"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains 'Building with buildpack 1' 0
  assert_output_contains 'Installing dependencies using pip'

  run /bin/bash -c "dokku builder-pack:set $TEST_APP projecttoml-path project2.toml"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains 'Building with buildpack 1'
  assert_output_contains 'Installing dependencies using pip' 0

  run /bin/bash -c "dokku builder-pack:set $TEST_APP projecttoml-path"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains 'Building with buildpack 1' 0
  assert_output_contains 'Installing dependencies using pip'
}

@test "(builder-pack) run" {
  run /bin/bash -c "dokku config:set $TEST_APP SECRET_KEY=fjdkslafjdk"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder:set $TEST_APP selected pack"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:add $TEST_APP build '--label=com.example.build-test=safe'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku buildpacks:set --replace $TEST_APP heroku/python heroku/procfile"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP add_requirements_txt_cnb
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains 'from cnb stack'
  assert_output_contains 'Building with buildpack 1' 0
  assert_output_contains 'Installing dependencies using pip'

  run /bin/bash -c "dokku run $TEST_APP python3 task.py test"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "['task.py', 'test']"

  run /bin/bash -c "dokku --quiet run $TEST_APP task"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "['task.py', 'test']"

  run /bin/bash -c "dokku run $TEST_APP env"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "SECRET_KEY=fjdkslafjdk"
}

@test "(builder-pack) git:from-image without a Procfile" {
  run /bin/bash -c "dokku git:from-image $TEST_APP dokku/smoke-test-gradle-app:1"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(ps) cnb env vars" {
  run /bin/bash -c "dokku config:set $TEST_APP APP_RESPECTS_ENV_VARS=1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder:set $TEST_APP selected pack"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP add_requirements_txt_cnb
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "curl $(dokku url $TEST_APP)/env"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains '"APP_RESPECTS_ENV_VARS": "1"'
}

@test "(builder-pack) cron:run" {
  run /bin/bash -c "dokku config:set $TEST_APP SECRET_KEY=fjdkslafjdk"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder:set $TEST_APP selected pack"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP cron_run_wrapper
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains 'from cnb stack'
  assert_output_contains 'Building with buildpack 1' 0
  assert_output_contains 'Installing dependencies using pip'

  cron_id="$(dokku cron:list $TEST_APP --format json | jq -r '.[0].id')"
  run /bin/bash -c "echo $cron_id"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_exists

  run /bin/bash -c "dokku cron:run $TEST_APP $cron_id"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "['task.py', 'some', 'cron', 'task']"
}

@test "(builder-pack) cron:run with Procfile reference" {
  run /bin/bash -c "dokku config:set $TEST_APP SECRET_KEY=fjdkslafjdk"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku builder:set $TEST_APP selected pack"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP cron_run_procfile_wrapper
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains 'from cnb stack'
  assert_output_contains 'Building with buildpack 1' 0
  assert_output_contains 'Installing dependencies using pip'

  cron_id="$(dokku cron:list $TEST_APP --format json | jq -r '.[0].id')"
  run /bin/bash -c "echo $cron_id"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_exists

  run /bin/bash -c "dokku --quiet cron:run $TEST_APP $cron_id"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "['task.py', 'test']"
}

@test "(builder-pack) core-post-extract renames the configured project.toml" {
  echo "" >"$BATS_TEST_TMPDIR/project2.toml"

  run /bin/bash -c "dokku builder-pack:set $TEST_APP projecttoml-path project2.toml"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run_plugin_script builder-pack core-post-extract "$TEST_APP" "$BATS_TEST_TMPDIR" HEAD
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "test -f $BATS_TEST_TMPDIR/project.toml"
  assert_success

  run /bin/bash -c "test ! -e $BATS_TEST_TMPDIR/project2.toml"
  assert_success
}

@test "(builder-pack) ps:rebuild --no-cache" {
  run /bin/bash -c "dokku builder:set $TEST_APP selected pack"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP add_requirements_txt_cnb
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:rebuild $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Using cached pip download/wheel cache"
  assert_output_contains "Skipping buildpack layer analysis" 0

  run /bin/bash -c "dokku ps:rebuild --no-cache $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Skipping buildpack layer analysis"
  assert_output_contains "Using cached pip download/wheel cache" 0
}

# Run a function of the builder-pack plugin
# Usage: run_builder_pack_function <function> <args...>
run_builder_pack_function() {
  export PLUGIN_CORE_AVAILABLE_PATH
  run /bin/bash -c 'source "$PLUGIN_CORE_AVAILABLE_PATH/builder-pack/internal-functions"; "$@"' _ "$@"
}

# Run a command that uses functions of the builder-pack plugin and the 250000 characters long $LETTERS and $RETURNS
# Usage: run_builder_pack_long_value <command>
run_builder_pack_long_value() {
  export PLUGIN_CORE_AVAILABLE_PATH
  run timeout 30 /bin/bash -c '
    source "$PLUGIN_CORE_AVAILABLE_PATH/builder-pack/internal-functions"
    LETTERS="$(printf "%250000s" "" | tr " " a)"
    RETURNS="$(printf "%250000s" "" | tr " " "\r")"
    eval "$1"
  ' _ "$1"
}

# Check BUILDPACK_URL of two apps, one of which has a config that cannot be read
# Usage: run_warn_buildpack_url_with_stubs [<trigger that fails>]
run_warn_buildpack_url_with_stubs() {
  export PLUGIN_CORE_AVAILABLE_PATH PLUGIN_AVAILABLE_PATH
  /bin/bash -c '
    source "$PLUGIN_CORE_AVAILABLE_PATH/common/functions"
    source "$PLUGIN_AVAILABLE_PATH/config/functions"
    source "$PLUGIN_CORE_AVAILABLE_PATH/builder-pack/internal-functions"
    set -eo pipefail
    FAILING="$1"
    plugn() {
      [[ "$2" != "$FAILING" ]] || return 1
      [[ "$2" != "app-list" ]] || printf "%s\n" unreadable readable
    }
    fn-plugin-property-get-default() { echo pack; }
    config_sub() {
      [[ "${*: -1}" == "readable" ]] || return 1
      echo "{\"BUILDPACK_URL\":\"heroku/builder:24\"}"
    }
    fn-builder-pack-warn-buildpack-url
  ' _ "$1"
}

cron_run_wrapper() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  APP_REPO_DIR="$(realpath "$APP_REPO_DIR")"

  add_requirements_txt "$APP" "$APP_REPO_DIR"
  ls -lah "$APP_REPO_DIR"
  mv -f "$APP_REPO_DIR/app-cnb-cron.json" "$APP_REPO_DIR/app.json"
}

cron_run_procfile_wrapper() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  APP_REPO_DIR="$(realpath "$APP_REPO_DIR")"

  add_requirements_txt "$APP" "$APP_REPO_DIR"
  ls -lah "$APP_REPO_DIR"
  mv -f "$APP_REPO_DIR/app-cnb-cron-procfile.json" "$APP_REPO_DIR/app.json"
}
