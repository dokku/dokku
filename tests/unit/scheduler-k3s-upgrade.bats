#!/usr/bin/env bats

load test_helper

DEPENDENCIES_JSON="$BATS_TEST_DIRNAME/../../plugins/scheduler-k3s/dependencies.json"

setup() {
  uninstall_k3s || true
  global_setup
  dokku nginx:stop
  export KUBECONFIG="/etc/rancher/k3s/k3s.yaml"
}

teardown() {
  unset K3S_VERSION
  global_teardown
  dokku nginx:start
  uninstall_k3s || true
}

@test "(scheduler-k3s:upgrade) upgrades to the pinned k3s release" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  local pinned_version
  pinned_version="$(jq -r '.k3s.version' "$DEPENDENCIES_JSON")"

  K3S_VERSION="$(previous_minor_release "$pinned_version")"
  echo "start version: $K3S_VERSION"
  [[ -n "$K3S_VERSION" ]]
  export K3S_VERSION

  install_k3s

  run /bin/bash -c "kubectl get nodes -o jsonpath='{.items[*].status.nodeInfo.kubeletVersion}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$K3S_VERSION"

  run /bin/bash -c "DOKKU_PRESERVE_ENV=GITHUB_TOKEN dokku scheduler-k3s:upgrade"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "kubectl get nodes -o jsonpath='{.items[*].status.nodeInfo.kubeletVersion}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$pinned_version"

  local release_name namespace version
  while read -r release_name namespace version; do
    run /bin/bash -c "helm list -n $namespace -o json | jq -r '.[] | select(.name == \"$release_name\") | .chart'"
    echo "output: $output"
    echo "status: $status"
    assert_success
    if [[ -n "$output" ]]; then
      assert_output "$release_name-$version"
    fi
  done < <(jq -r '.charts[] | "\(.release_name) \(.namespace) \(.version)"' "$DEPENDENCIES_JSON")

  run /bin/bash -c "kubectl -n system-upgrade get plans -o name | grep -c dokku-k3s-"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"

  run /bin/bash -c "kubectl get nodes -l dokku.com/k3s-upgrade -o name | wc -l"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"

  run /bin/bash -c "kubectl get nodes -o jsonpath='{.items[*].spec.unschedulable}'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
}

@test "(scheduler-k3s:upgrade) refuses invalid targets" {
  if [[ -z "$DOCKERHUB_USERNAME" ]] || [[ -z "$DOCKERHUB_TOKEN" ]]; then
    skip "skipping due to missing docker.io credentials DOCKERHUB_USERNAME:DOCKERHUB_TOKEN"
  fi

  install_k3s

  local pinned_version pinned_minor
  pinned_version="$(jq -r '.k3s.version' "$DEPENDENCIES_JSON")"
  pinned_minor="$(echo "$pinned_version" | cut -d. -f2)"

  run /bin/bash -c "kubectl apply -f -" <<EOF
apiVersion: upgrade.cattle.io/v1
kind: Plan
metadata:
  name: foreign-plan
  namespace: system-upgrade
spec:
  concurrency: 1
  version: $pinned_version
  serviceAccountName: system-upgrade
  nodeSelector:
    matchLabels:
      dokku.com/no-such-node: "true"
  upgrade:
    image: rancher/k3s-upgrade
EOF
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "DOKKU_PRESERVE_ENV=GITHUB_TOKEN dokku scheduler-k3s:upgrade"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "holds upgrade Plans not managed by dokku (foreign-plan)"
  assert_no_dokku_upgrade_plans

  run /bin/bash -c "kubectl -n system-upgrade delete plan foreign-plan"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "DOKKU_PRESERVE_ENV=GITHUB_TOKEN dokku scheduler-k3s:upgrade --k3s-version v1.$((pinned_minor - 1)).1+k3s1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "k3s cannot be downgraded"
  assert_no_dokku_upgrade_plans

  run /bin/bash -c "DOKKU_PRESERVE_ENV=GITHUB_TOKEN dokku scheduler-k3s:upgrade --k3s-version 1.$pinned_minor.1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid k3s version"
  assert_no_dokku_upgrade_plans

  run /bin/bash -c "DOKKU_PRESERVE_ENV=GITHUB_TOKEN dokku scheduler-k3s:upgrade --k3s-version v1.$pinned_minor.99+k3s1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "does not exist"
  assert_output_contains "rancher/k3s-upgrade"
  assert_no_dokku_upgrade_plans
}

assert_no_dokku_upgrade_plans() {
  declare desc="asserts that no dokku-managed upgrade plans exist"
  run /bin/bash -c "kubectl -n system-upgrade get plans -o name | grep -c dokku-k3s-"
  echo "output: $output"
  echo "status: $status"
  assert_output "0"
}

previous_minor_release() {
  declare desc="prints the newest k3s release of the minor before the given version published in an earlier month, or else no later than its month"
  local pinned_version="$1"
  local pinned_minor previous_minor pinned_month page page_releases newer_count
  local releases="[]"
  local -a auth_header=()
  pinned_minor="$(echo "$pinned_version" | cut -d. -f2)"
  previous_minor="$((pinned_minor - 1))"
  if [[ -n "$GITHUB_TOKEN" ]]; then
    auth_header=(-H "Authorization: Bearer $GITHUB_TOKEN")
  fi

  pinned_month="$(curl -fsSL "${auth_header[@]}" "https://api.github.com/repos/k3s-io/k3s/releases/tags/$pinned_version" | jq -r '.published_at[0:7]')"

  for page in $(seq 1 10); do
    page_releases="$(curl -fsSL "${auth_header[@]}" "https://api.github.com/repos/k3s-io/k3s/releases?per_page=100&page=$page")" || break
    releases="$(jq -s 'add' <(echo "$releases") <(echo "$page_releases"))"
    newer_count="$(echo "$page_releases" | jq --argjson minor "$previous_minor" '[.[] | .tag_name | capture("^v1\\.(?<minor>[0-9]+)\\.") | select((.minor | tonumber) >= $minor)] | length')"
    if [[ "$newer_count" == "0" ]]; then
      break
    fi
  done

  echo "$releases" | jq -r --arg month "$pinned_month" --arg pattern "^v1\\.${previous_minor}\\.[0-9]+\\+k3s[0-9]+$" '
    def newest: sort_by(.tag_name | capture("^v1\\.[0-9]+\\.(?<patch>[0-9]+)\\+k3s(?<respin>[0-9]+)$") | [(.patch | tonumber), (.respin | tonumber)]) | last;
    [.[] | select(.prerelease == false) | select(.tag_name | test($pattern))] as $candidates
    | ([$candidates[] | select(.published_at[0:7] < $month)] | newest) // ([$candidates[] | select(.published_at[0:7] <= $month)] | newest)
    | .tag_name // empty'
}
