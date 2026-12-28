#!/usr/bin/env bats

load test_helper

TEST_APP="rdmtestapp"

setup() {
  uninstall_k3s || true
  global_setup
  dokku nginx:stop
  export KUBECONFIG="/etc/rancher/k3s/k3s.yaml"
}

teardown() {
  global_teardown
  dokku nginx:start
  uninstall_k3s || true
}

@test "(scheduler-k3s) cron tasks use the run phase docker-options" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=nginx install_k3s

  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:add $TEST_APP run '--cap-add=NET_ADMIN'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku docker-options:add $TEST_APP deploy '--cap-add=SYS_TIME'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP cron_task_callback
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "kubectl get cronjob -o json | jq -c '.items[].spec.jobTemplate.spec.template.spec.containers[0].securityContext.capabilities.add'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output '["NET_ADMIN"]'

  run /bin/bash -c "kubectl get deployment $TEST_APP-web -o json | jq -c '.spec.template.spec.containers[0].securityContext.capabilities.add'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output '["SYS_TIME"]'
}

cron_task_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  cat >"$APP_REPO_DIR/app.json" <<EOF
{
  "cron": [
    {
      "command": "python3 task.py some cron task",
      "schedule": "5 5 5 5 5"
    }
  ]
}
EOF
}
