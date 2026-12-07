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

@test "(scheduler-k3s) [kustomize] deploy fails when the kustomization adds a resource kind that is not allowed" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=nginx install_k3s

  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP inject_role_binding_kustomization_yaml
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "RoleBinding $TEST_APP-extra: adding RoleBinding resources is not allowed"

  run /bin/bash -c "kubectl get rolebinding $TEST_APP-extra"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

@test "(scheduler-k3s) [kustomize] deploy adds an allowed resource to the app namespace" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=nginx install_k3s

  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP inject_config_map_kustomization_yaml
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "kubectl get configmap $TEST_APP-extra -o json | jq -r '.metadata.labels.\"app.kubernetes.io/part-of\"'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$TEST_APP"
}

@test "(scheduler-k3s) [kustomize] deploy fails when the kustomization lists a remote resource" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  INGRESS_CLASS=nginx install_k3s

  run /bin/bash -c "dokku apps:create $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP inject_remote_resource_kustomization_yaml
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "https://github.com/kubernetes-sigs/kustomize//examples/helloWorld?ref=v5.0.0 is not a local path"

  run /bin/bash -c "kubectl get configmap the-map"
  echo "output: $output"
  echo "status: $status"
  assert_failure
}

inject_role_binding_kustomization_yaml() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  mkdir -p "$APP_REPO_DIR/config/kustomize"
  cat <<EOF >"$APP_REPO_DIR/config/kustomize/role-binding.yaml"
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata:
  name: $APP-extra
roleRef:
  apiGroup: rbac.authorization.k8s.io
  kind: ClusterRole
  name: view
subjects:
- kind: ServiceAccount
  name: $APP
EOF
  cat <<EOF >"$APP_REPO_DIR/config/kustomize/kustomization.yaml"
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
- rendered.yaml
- role-binding.yaml
EOF
}

inject_config_map_kustomization_yaml() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  mkdir -p "$APP_REPO_DIR/config/kustomize"
  cat <<EOF >"$APP_REPO_DIR/config/kustomize/config-map.yaml"
apiVersion: v1
kind: ConfigMap
metadata:
  name: $APP-extra
data:
  KEY: value
EOF
  cat <<EOF >"$APP_REPO_DIR/config/kustomize/kustomization.yaml"
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
- rendered.yaml
- config-map.yaml
EOF
}

inject_remote_resource_kustomization_yaml() {
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"
  mkdir -p "$APP_REPO_DIR/config/kustomize"
  cat <<EOF >"$APP_REPO_DIR/config/kustomize/kustomization.yaml"
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
- rendered.yaml
- https://github.com/kubernetes-sigs/kustomize//examples/helloWorld?ref=v5.0.0
EOF
}
