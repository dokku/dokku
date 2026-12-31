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

@test "(scheduler-k3s) cron settings use the most specific scope" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=nginx install_k3s

  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku resource:limit --memory 200 $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku resource:limit --memory 300 --process-type cron $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku scheduler-k3s:annotations:set $TEST_APP --process-type cron --resource-type pod test.dokku.com/scope cron"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP long_cron_task_callback
  echo "output: $output"
  echo "status: $status"
  assert_success

  run cron_memory_limit
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "300Mi"

  run /bin/bash -c "kubectl get cronjob -o json | jq -r '.items[0].spec.jobTemplate.spec.template.metadata.annotations.\"test.dokku.com/scope\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "cron"

  cron_id="$(dokku cron:list $TEST_APP --format json | jq -r '.[0].id')"
  [[ "${#cron_id}" -gt 255 ]]

  run /bin/bash -c "dokku resource:limit --memory 400 --process-type $cron_id $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku ps:restart $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run cron_memory_limit
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "400Mi"
}

cron_memory_limit() {
  declare desc="prints the memory limit of the only cronjob"
  kubectl get cronjob -o jsonpath='{.items[*].spec.jobTemplate.spec.template.spec.containers[0].resources.limits.memory}'
}

long_cron_task_callback() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  local argument
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  argument="$(printf 'x%.0s' {1..184})"
  cat >"$APP_REPO_DIR/app.json" <<EOF
{
  "cron": [
    {
      "command": "python3 task.py $argument",
      "schedule": "5 5 5 5 5"
    }
  ]
}
EOF
}
