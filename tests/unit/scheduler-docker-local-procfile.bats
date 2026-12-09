#!/usr/bin/env bats

setup() {
  local plugins="$BATS_TEST_DIRNAME/../../plugins"
  export PLUGIN_CORE_AVAILABLE_PATH="$BATS_TEST_TMPDIR/plugins"
  export PLUGIN_AVAILABLE_PATH="$PLUGIN_CORE_AVAILABLE_PATH"
  export DOKKU_LIB_ROOT="$BATS_TEST_TMPDIR"
  export DOCKER_BIN=stub_docker
  export DEPLOY_EVENTS="$BATS_TEST_TMPDIR/deploy-events"
  SCHEDULER_DEPLOY="$plugins/scheduler-docker-local/scheduler-deploy"

  mkdir -p "$PLUGIN_AVAILABLE_PATH"/{common,checks,config,scheduler-docker-local/bin}
  touch "$PLUGIN_AVAILABLE_PATH"/{checks/functions,config/functions}
  printf 'source %q\n' "$plugins/common/functions" >"$PLUGIN_AVAILABLE_PATH/common/functions"
  cat >>"$PLUGIN_AVAILABLE_PATH/common/functions" <<'EOF'
get_deploying_app_image_name() { echo 'dokku/testapp:latest'; }
get_app_container_ids() { echo 'old-web'; }
is_image_cnb_based() { return 1; }
is_image_herokuish_based() { return 1; }
fn-plugin-property-get-default() { return 0; }

plugn() {
  case "$2" in
    ps-current-scale) printf 'web=1\nworker=1\n' ;;
    procfile-get-command)
      if [[ "$4" == "$FAILING_PROCESS" ]]; then
        echo 'procfile lookup failed in test' >&2
        return 1
      fi
      [[ "$4" == "$MISSING_PROCESS" ]] || echo './start'
      ;;
    checks-get-property) echo 0 ;;
    post-deploy) echo 'post-deploy' >>"$DEPLOY_EVENTS" ;;
  esac
}

stub_docker() {
  if [[ "$2" == 'kill' ]]; then
    echo "retire $4" >>"$DEPLOY_EVENTS"
  fi
}

parallel() { bash; }
EOF
  touch "$PLUGIN_AVAILABLE_PATH/common/property-functions"
  ln -s "$plugins/scheduler-docker-local/internal-functions" "$PLUGIN_AVAILABLE_PATH/scheduler-docker-local/internal-functions"
  cat >"$PLUGIN_AVAILABLE_PATH/scheduler-docker-local/bin/scheduler-deploy-process" <<'EOF'
#!/usr/bin/env bash
echo "deploy $5" >>"$DEPLOY_EVENTS"
EOF
  chmod +x "$PLUGIN_AVAILABLE_PATH/scheduler-docker-local/bin/scheduler-deploy-process"
}

@test "(scheduler-docker-local) failed Procfile lookup aborts before replacing containers" {
  local process
  for process in web worker; do
    run env FAILING_PROCESS="$process" bash "$SCHEDULER_DEPLOY" docker-local testapp latest
    [[ "$status" -ne 0 ]] || return 1
    [[ "$output" == *'procfile lookup failed in test'* ]] || return 1
    [[ "$output" == *"Unable to read the Procfile command for $process"* ]] || return 1
    [[ ! -e "$DEPLOY_EVENTS" ]] || return 1
  done
}

@test "(scheduler-docker-local) skips a process absent from the Procfile" {
  run env MISSING_PROCESS=web bash "$SCHEDULER_DEPLOY" docker-local testapp latest
  [[ "$status" -eq 0 ]] || return 1
  [[ "$output" == *'Skipping web as it is missing from the current Procfile'* ]] || return 1
  [[ "$(head -n 1 "$DEPLOY_EVENTS")" == 'deploy worker' ]]
}
