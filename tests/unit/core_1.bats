#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
  DOCKERFILE="$BATS_TMPDIR/Dockerfile"
}

teardown() {
  rm -rf /home/dokku/$TEST_APP/tls
  destroy_app
  rm -f "$DOCKERFILE"
  global_teardown
}

@test "(core) remove exited containers" {
  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  # make sure we have many exited containers of the same 'type'
  run /bin/bash -c "for cnt in 1 2 3; do dokku run $TEST_APP echo $TEST_APP; done"
  echo "output: $output"
  echo "status: $status"
  assert_success
  run /bin/bash -c "docker ps -a -f 'status=exited' --no-trunc=true | grep \"/exec echo $TEST_APP\""
  echo "output: $output"
  echo "status: $status"
  assert_failure

  RANDOM_RUN_CID="$(docker run -d gliderlabs/herokuish bash)"
  docker ps -a
  run /bin/bash -c "dokku cleanup"
  echo "output: $output"
  echo "status: $status"
  assert_success
  sleep 5 # wait for dokku cleanup to happen in the background

  run /bin/bash -c "docker inspect $RANDOM_RUN_CID"
  echo "output: $output"
  echo "status: $status"
  assert_success
  docker rm $RANDOM_RUN_CID
}

@test "(core) image type detection (herokuish default user)" {
  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku plugin:trigger builder-image-is-herokuish $TEST_APP dokku/$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_output "true"
}

@test "(core) image type detection (herokuish custom user)" {
  run deploy_app
  echo "output: $output"
  echo "status: $status"
  assert_success

  CID=$(<"$DOKKU_ROOT/$TEST_APP/CONTAINER.web.1")
  docker commit --change "ENV USER postgres" "$CID" "dokku/${TEST_APP}:latest"
  run /bin/bash -c "dokku config:set --no-restart $TEST_APP DOKKU_APP_USER=postgres"
  echo "output: $output"
  echo "status: $status"
  assert_success

  source "$PLUGIN_CORE_AVAILABLE_PATH/common/functions"
  source "$PLUGIN_CORE_AVAILABLE_PATH/config/functions"

  run /bin/bash -c "dokku plugin:trigger builder-image-is-herokuish $TEST_APP dokku/$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_output "true"
}

@test "(core) image type detection (dockerfile)" {
  run deploy_app dockerfile
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku plugin:trigger builder-image-is-herokuish $TEST_APP dokku/$TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_output "false"
}

@test "(common) fn-docker-args-split does not expand injected commands" {
  export DOKKU_TEST_PAYLOAD='--label x=$(id)'
  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; fn-docker-args-split \"\$DOKKU_TEST_PAYLOAD\" | tr '\\0' '\\n'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_line 1 'x=$(id)'
  [[ "$output" != *"uid="* ]] || flunk "id command output leaked - value was expanded"

  export DOKKU_TEST_PAYLOAD='--label x=`id`'
  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; fn-docker-args-split \"\$DOKKU_TEST_PAYLOAD\" | tr '\\0' '\\n'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_line 1 'x=`id`'
  [[ "$output" != *"uid="* ]] || flunk "id command output leaked - value was expanded"

  unset DOKKU_TEST_PAYLOAD
}

@test "(common) fn-docker-args-split preserves quoted tokens" {
  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; fn-docker-args-split \"--label 'a b'\" | tr '\\0' '\\n'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_line 0 "--label"
  assert_line 1 "a b"
}

@test "(common) [docker-args] fn-docker-args-filter normalizes supported options" {
  export PLUGIN_CORE_AVAILABLE_PATH
  run /bin/bash -c 'source "$PLUGIN_CORE_AVAILABLE_PATH/common/functions"; fn-docker-args-filter "-l:--label --label:--label -e:--env --env:--env" "--no-cache" --not-supported x --label a=b -e K=V --no-cache "" --unknown=1 --env=X=Y -l=c=d --label= | tr "\0" "\n"'
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(printf '%s\n' '--label=a=b' '--env=K=V' '--no-cache' '--env=X=Y' '--label=c=d' '--label=')"
}

@test "(common) [docker-args] fn-docker-args-filter keeps space-form values as given" {
  export PLUGIN_CORE_AVAILABLE_PATH
  run /bin/bash -c 'source "$PLUGIN_CORE_AVAILABLE_PATH/common/functions"; fn-docker-args-filter "-l:--label --label:--label -e:--env --env:--env" "--no-cache" -- --label -x --env "" --no-cache=true --label | tr "\0" "\n"'
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(printf '%s\n' '--label=-x' '--env=')"
}

@test "(common) [docker-args] fn-docker-args-filter ignores option names that are not plain names" {
  export PLUGIN_CORE_AVAILABLE_PATH
  export DOKKU_TEST_MARKER="$BATS_TEST_TMPDIR/marker"
  export DOKKU_TEST_P1='--x$(touch $DOKKU_TEST_MARKER)=1'
  export DOKKU_TEST_P2='--a[$(touch $DOKKU_TEST_MARKER)]=1'
  run /bin/bash -c 'source "$PLUGIN_CORE_AVAILABLE_PATH/common/functions"; fn-docker-args-filter "-l:--label --label:--label -e:--env --env:--env" "--no-cache" --label a "$DOKKU_TEST_P1" "$DOKKU_TEST_P2" --env=K=V | tr "\0" "\n"'
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(printf '%s\n' '--label=a' '--env=K=V')"
  [[ ! -e "$DOKKU_TEST_MARKER" ]] || flunk "option name was evaluated"
  unset DOKKU_TEST_MARKER DOKKU_TEST_P1 DOKKU_TEST_P2
}

@test "(common) [preserve-env] fn-sudo-preserve-env-flag emits only the requested names" {
  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; fn-sudo-preserve-env-flag DOKKU_TRACE DOKKU_APP_NAME"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "--preserve-env=DOKKU_TRACE,DOKKU_APP_NAME"
}

@test "(common) [preserve-env] fn-sudo-preserve-env-flag omits sudo managed names" {
  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; export DOKKU_TEST_CROSSING=1; fn-sudo-preserve-env-flag | sed 's/^--preserve-env=//' | tr ',' '\\n' | grep -cx DOKKU_TEST_CROSSING"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"

  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; fn-sudo-preserve-env-flag | sed 's/^--preserve-env=//' | tr ',' '\\n' | grep -cxE 'HOME|LOGNAME|MAIL|PATH|SHELL|USER|_|SUDO_.*'"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

@test "(common) [preserve-env] fn-sudo-preserve-env-flag honors DOKKU_PRESERVE_ENV" {
  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; DOKKU_PRESERVE_ENV=ALPHA,BETA fn-sudo-preserve-env-flag DOKKU_TRACE"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "--preserve-env=DOKKU_TRACE,ALPHA,BETA"

  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; DOKKU_PRESERVE_ENV=ALPHA fn-sudo-preserve-env-flag | sed 's/^--preserve-env=//' | tr ',' '\\n' | grep -cx ALPHA"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"
}

@test "(common) [preserve-env] fn-cli-preserved-env-names covers every parse_args export" {
  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; fn-cli-preserved-env-names | tr ' ' '\\n' | grep -cxE 'DOKKU_APP_NAME|DOKKU_APPS_FORCE_DELETE|DOKKU_GLOBAL_FLAGS|DOKKU_PRESERVE_ENV|DOKKU_QUIET_OUTPUT|DOKKU_TRACE|SSH_USER'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "7"
}

@test "(common) [preserve-env] fn-cli-preserved-env-names covers the docker image build variables" {
  # neither is read by the dokku script itself, so the derivation test below does not
  # catch them. both exist only in the environment while the docker image is built
  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; fn-cli-preserved-env-names | tr ' ' '\\n' | grep -cxE 'DOKKU_INIT_SYSTEM|DOKKU_LIB_HOST_ROOT'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "2"
}

@test "(common) [preserve-env] every environment-overridable dokku variable is preserved" {
  # test_helper leaves these unexported, so the single-quoted script below cannot see
  # them without this
  export PLUGIN_CORE_AVAILABLE_PATH
  export DOKKU_SOURCE="${BATS_TEST_DIRNAME}/../../dokku"
  run /bin/bash -c 'source "$PLUGIN_CORE_AVAILABLE_PATH/common/functions"; comm -23 <(grep -oE "[{][A-Z_]+:=" "$DOKKU_SOURCE" | tr -cd "A-Z_\n" | sort -u | grep -vx DOKKU_PID) <(fn-cli-preserved-env-names | tr " " "\n" | sort -u)'
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
  unset DOKKU_SOURCE
}

@test "(common) [preserve-env] parse_args records global flags for replay" {
  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; parse_args --label=a=b run foo env; echo \"\$DOKKU_GLOBAL_FLAGS\""
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "--label=a=b"
}

@test "(common) [preserve-env] parse_args records only the leading global flags" {
  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; parse_args --quiet --label=a=b run foo env --label-file=/tmp/x --label=c=d; echo \"\$DOKKU_GLOBAL_FLAGS\""
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(printf '%s\n' --quiet --label=a=b)"

  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; export DOKKU_GLOBAL_FLAGS=--label-file=/tmp/x; parse_args run foo env; echo \"[\$DOKKU_GLOBAL_FLAGS]\""
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[]"
}

@test "(common) [parse-args] parse_args leaves the arguments of run commands untouched" {
  run parse_args_exports run web ./task --app other --quiet --trace --force
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[|||]"

  run parse_args_exports run ./task --app web
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[|||]"

  run parse_args_exports --app web run ls --app other
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[web|||]"

  run parse_args_exports --quiet run web ls
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[|1||]"

  run parse_args_exports run:detached --ttl-seconds 5 web ls --force
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[|||]"
}

@test "(common) [parse-args] parse_args leaves the arguments of enter, storage:exec and backup commands untouched" {
  run parse_args_exports enter --app x
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[|||]"

  run parse_args_exports storage:exec --app x
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[|||]"

  run parse_args_exports backup:export --app x
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[|||]"

  run parse_args_exports backup:import --app x
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[|||]"
}

@test "(common) [parse-args] parse_args reads global flags anywhere for other commands" {
  run parse_args_exports config:show --app web --quiet
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[web|1||]"

  run parse_args_exports --app run config:show --quiet
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[run|1||]"

  run parse_args_exports config:show run --quiet
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[|1||]"
}

@test "(common) [parse-args] parse_args reads --app=NAME before the command name" {
  run parse_args_exports --app=web config:show --quiet
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[web|1||]"

  run parse_args_exports --app=web run ls --app=other
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[web|||]"

  run parse_args_exports --app=web backup:export
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[web|||]"

  run parse_args_exports config:show --app=web
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[|||]"

  run parse_args_exports --app= config:show
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "[|||]"
}

@test "(common) [lists] remove_val_from_list removes only whole values" {
  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; remove_val_from_list web web,web-admin"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "web-admin"

  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; remove_val_from_list web ,web"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; remove_val_from_list web a,web,b,web"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "a,b"

  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; remove_val_from_list all _all_"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "_all_"

  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; remove_val_from_list '*' a,b"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "a,b"

  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; remove_val_from_list b a:b:c :"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "a:c"

  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; remove_val_from_list web a,,web,b"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "a,b"

  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; remove_val_from_list web '*,web,b'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "*,b"

  run /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; remove_val_from_list b a--b--c --"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "a--c"

  run timeout 30 /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; remove_val_from_list b a- --"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "a-"

  run timeout 30 /bin/bash -c "source '$PLUGIN_CORE_AVAILABLE_PATH/common/functions'; remove_val_from_list 5 \"\$(seq -s, 1 60000)\" | tr , '\n' | wc -l | tr -d ' '"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "59999"
}

@test "(common) [lists] is_val_in_list compares only whole values" {
  run is_val_in_list_results web web,web-admin
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run is_val_in_list_results web web-admin,worker
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run is_val_in_list_results 5000 "80 5000 " " "
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"

  run is_val_in_list_results etc '*,web'
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "false"

  run is_val_in_list_results '*' '*,web'
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "true"
}

@test "(core) cleanup missing app" {
  run /bin/bash -c "dokku cleanup missing-app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "App missing-app does not exist"
}

parse_args_exports() {
  declare desc="prints the variables parse_args exports for the given arguments"

  export PLUGIN_CORE_AVAILABLE_PATH
  /bin/bash -c 'set -eo pipefail; source "$PLUGIN_CORE_AVAILABLE_PATH/common/functions"; unset DOKKU_APP_NAME DOKKU_QUIET_OUTPUT DOKKU_TRACE DOKKU_APPS_FORCE_DELETE; parse_args "$@"; echo "[$DOKKU_APP_NAME|$DOKKU_QUIET_OUTPUT|$DOKKU_TRACE|$DOKKU_APPS_FORCE_DELETE]"' _ "$@"
}

is_val_in_list_results() {
  declare desc="prints whether a value is in a list, from the root directory so that a glob would match its folders"

  export PLUGIN_CORE_AVAILABLE_PATH
  /bin/bash -c 'cd /; source "$PLUGIN_CORE_AVAILABLE_PATH/common/functions"; is_val_in_list "$@"' _ "$@"
}
