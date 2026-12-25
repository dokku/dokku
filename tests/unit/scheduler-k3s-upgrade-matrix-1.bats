#!/usr/bin/env bats

load test_helper

DEPENDENCIES_JSON="$BATS_TEST_DIRNAME/../../plugins/scheduler-k3s/dependencies.json"
GLOBAL_PROPERTY_PATH="/var/lib/dokku/config/scheduler-k3s/--global"
HELM_VALUES_PATH="$BATS_TEST_DIRNAME/../../plugins/scheduler-k3s/templates/helm-config"
MATRIX_JSON="$BATS_TEST_DIRNAME/scheduler-k3s-upgrade-matrix.json"

setup() {
  uninstall_k3s || true
  global_setup
  dokku nginx:stop
  export KUBECONFIG="/etc/rancher/k3s/k3s.yaml"
}

teardown() {
  unset K3S_VERSION INGRESS_CLASS
  dokku scheduler-k3s:set --global letsencrypt-email-stag >/dev/null 2>&1 || true
  rm -f "$GLOBAL_PROPERTY_PATH"/chart-enabled.* "$GLOBAL_PROPERTY_PATH"/chart-pending-hooks.*
  global_teardown
  dokku nginx:start
  uninstall_k3s || true
}

@test "(scheduler-k3s:upgrade) upgrades a v1.32 nginx cluster with outdated charts to the pinned k3s release" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  local entry pinned_version
  entry="$(jq -c '.[] | select(.name == "k3s-1.32-nginx")' "$MATRIX_JSON")"
  [[ -n "$entry" ]]
  pinned_version="$(jq -r '.k3s.version' "$DEPENDENCIES_JSON")"

  K3S_VERSION="$(jq -r '.k3s_version' <<<"$entry")"
  INGRESS_CLASS="$(jq -r '.ingress_class' <<<"$entry")"
  export K3S_VERSION INGRESS_CLASS

  disable_default_charts
  install_k3s
  remove_installed_ingress_nginx
  install_matrix_releases "$entry"
  rm -f "$GLOBAL_PROPERTY_PATH"/chart-enabled.*

  run /bin/bash -c "dokku scheduler-k3s:set --global letsencrypt-email-stag $(jq -r '.letsencrypt_email_stag' <<<"$entry")"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_node_version "$K3S_VERSION"
  assert_matrix_releases "$entry"
  assert_cluster_issuers

  run /bin/bash -c "DOKKU_PRESERVE_ENV=GITHUB_TOKEN dokku scheduler-k3s:upgrade"
  echo "output: $output"
  echo "status: $status"
  assert_success

  assert_node_version "$pinned_version"

  local -a release_names
  mapfile -t release_names < <(jq -r '.releases[].release_name' <<<"$entry")
  assert_charts_at_pinned_versions "${release_names[@]}"
  assert_cluster_issuers

  run /bin/bash -c "helm list -A -a -o json | jq -r '.[] | select(.status != \"deployed\") | .name'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "find '$GLOBAL_PROPERTY_PATH' -name 'chart-pending-hooks.*'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  assert_no_upgrade_leftovers
}

disable_default_charts() {
  declare desc="stops scheduler-k3s:initialize from installing the pinned version of the charts enabled by default"
  local release_name
  for release_name in keda-add-ons-http keda cert-manager vector; do
    run /bin/bash -c "dokku scheduler-k3s:charts:disable $release_name"
    echo "output: $output"
    echo "status: $status"
    assert_success
  done
}

remove_installed_ingress_nginx() {
  declare desc="uninstalls the ingress-nginx release scheduler-k3s:initialize always installs, and waits for its load balancer to be gone"
  run /bin/bash -c "helm uninstall ingress-nginx --namespace ingress-nginx --wait --timeout 300s"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "timeout 300 bash -c 'while kubectl -n ingress-nginx get services -o jsonpath=\"{.items[*].spec.type}\" | grep -q LoadBalancer; do sleep 2; done'"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

install_matrix_releases() {
  declare desc="installs the releases of a matrix entry at their old versions with the values dokku uses"
  declare ENTRY="$1"
  local release release_name namespace version chart_path repo_url
  local -a releases set_args

  mapfile -t releases < <(jq -c '.releases[]' <<<"$ENTRY")
  for release in "${releases[@]}"; do
    release_name="$(jq -r '.release_name' <<<"$release")"
    namespace="$(jq -r '.namespace' <<<"$release")"
    version="$(jq -r '.version' <<<"$release")"
    chart_path="$(jq -r --arg name "$release_name" '.charts[] | select(.release_name == $name) | .chart_path' "$DEPENDENCIES_JSON")"
    repo_url="$(jq -r --arg name "$release_name" '.charts[] | select(.release_name == $name) | .repo_url' "$DEPENDENCIES_JSON")"
    mapfile -t set_args < <(jq -r '.set // {} | to_entries[] | "--set", "\(.key)=\(.value)"' <<<"$release")

    run helm install "$release_name" "$chart_path" \
      --repo "$repo_url" \
      --version "$version" \
      --namespace "$namespace" \
      --create-namespace \
      --values "$HELM_VALUES_PATH/$release_name.yaml" \
      "${set_args[@]}" \
      --wait \
      --timeout 600s
    echo "output: $output"
    echo "status: $status"
    assert_success
  done
}

assert_node_version() {
  declare desc="asserts that the node runs a k3s version"
  declare VERSION="$1"
  run /bin/bash -c "kubectl get nodes -o jsonpath='{.items[*].status.nodeInfo.kubeletVersion}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$VERSION"
}

assert_matrix_releases() {
  declare desc="asserts that the releases of a matrix entry are deployed at their old versions"
  declare ENTRY="$1"
  local release_name namespace version
  while read -r release_name namespace version; do
    run /bin/bash -c "helm list -n $namespace -o json | jq -r '.[] | select(.name == \"$release_name\") | \"\(.chart) \(.status)\"'"
    echo "output: $output"
    echo "status: $status"
    assert_success
    assert_output "$release_name-$version deployed"
  done < <(jq -r '.releases[] | "\(.release_name) \(.namespace) \(.version)"' <<<"$ENTRY")
}

assert_cluster_issuers() {
  declare desc="asserts that the cluster-issuers release and its staging issuer exist"
  run /bin/bash -c "helm list -n cert-manager -o json | jq -r '.[] | select(.name == \"cluster-issuers\") | .status'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "deployed"

  run /bin/bash -c "kubectl get clusterissuer letsencrypt-stag -o name"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "clusterissuer.cert-manager.io/letsencrypt-stag"
}
