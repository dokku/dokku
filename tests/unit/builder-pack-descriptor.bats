#!/usr/bin/env bats

load test_helper

setup_file() {
  install_pack
}

setup() {
  global_setup
  create_app
  SOURCE_DIR="$(mktemp -d /tmp/builder-pack-source.XXXXXX)"
  OTHER_BUILDPACK_DIR="$(mktemp -d /tmp/builder-pack-other.XXXXXX)"
  export SOURCE_DIR OTHER_BUILDPACK_DIR
  chmod 0755 "$SOURCE_DIR"
  create_other_buildpack "$OTHER_BUILDPACK_DIR"
}

teardown() {
  rm -rf "${SOURCE_DIR:?}" "${OTHER_BUILDPACK_DIR:?}"
  destroy_app
  global_teardown
}

@test "(builder-pack) [buildpacks] project.toml buildpack locations are checked" {
  write_projecttoml "$SOURCE_DIR" "$OTHER_BUILDPACK_DIR"
  run_plugn_trigger builder-pack-validate-buildpacks "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid buildpack specified in entry 1 of the io.buildpacks.group list in project.toml"
  assert_output_contains "$OTHER_BUILDPACK_DIR" 0

  write_projecttoml "$SOURCE_DIR" "file://$OTHER_BUILDPACK_DIR"
  run_plugn_trigger builder-pack-validate-buildpacks "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "only image, http and https urls are supported"

  write_projecttoml "$SOURCE_DIR" "../$(basename "$OTHER_BUILDPACK_DIR")"
  run_plugn_trigger builder-pack-validate-buildpacks "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "paths must be within the app source"

  mkdir -p "$SOURCE_DIR/cnb"
  cp -R "$OTHER_BUILDPACK_DIR" "$SOURCE_DIR/cnb/1"
  write_projecttoml "$SOURCE_DIR" "./cnb/1"
  run_plugn_trigger builder-pack-validate-buildpacks "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  write_projecttoml "$SOURCE_DIR" "heroku/nodejs"
  run_plugn_trigger builder-pack-validate-buildpacks "$SOURCE_DIR" --buildpack=urn:cnb:builder:heroku/procfile
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(builder-pack) [buildpacks] package.toml dependency locations are checked" {
  mkdir -p "$SOURCE_DIR/bp"
  cat >"$SOURCE_DIR/bp/package.toml" <<EOF
[buildpack]
uri = "."

[[dependencies]]
uri = "$OTHER_BUILDPACK_DIR"
EOF
  chmod -R a+rX "$SOURCE_DIR"

  run_plugn_trigger builder-pack-validate-buildpacks "$SOURCE_DIR" --buildpack=bp
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid buildpack specified in dependency 1 of the package.toml of buildpack value 1"

  write_projecttoml "$SOURCE_DIR" "bp"
  run_plugn_trigger builder-pack-validate-buildpacks "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "dependency 1 of the package.toml of entry 1 of the io.buildpacks.group list in project.toml"

  cat >"$SOURCE_DIR/bp/package.toml" <<EOF
[buildpack]
uri = "."

[[dependencies]]
uri = "https://example.com/buildpack.tgz"
EOF
  run_plugn_trigger builder-pack-validate-buildpacks "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(builder-pack) [buildpacks] project.toml buildpack outside of the app source" {
  run /bin/bash -c "dokku builder:set $TEST_APP selected pack"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run deploy_app python dokku@$DOKKU_DOMAIN:$TEST_APP add_other_projecttoml
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid buildpack specified in entry 1 of the io.buildpacks.group list in project.toml"
  assert_output_contains "other buildpack ran" 0
}

create_other_buildpack() {
  declare desc="creates a buildpack directory beside the app source"
  local BUILDPACK_DIR="$1"

  mkdir -p "$BUILDPACK_DIR/bin"
  cat >"$BUILDPACK_DIR/buildpack.toml" <<'EOF'
api = "0.10"

[buildpack]
id = "dokku-test/other"
version = "0.0.1"

[[targets]]
os = "linux"
EOF
  printf '#!/usr/bin/env bash\nexit 0\n' >"$BUILDPACK_DIR/bin/detect"
  printf '#!/usr/bin/env bash\necho "other buildpack ran"\n' >"$BUILDPACK_DIR/bin/build"
  chmod 0755 "$BUILDPACK_DIR" "$BUILDPACK_DIR/bin" "$BUILDPACK_DIR/bin/detect" "$BUILDPACK_DIR/bin/build"
  chmod 0644 "$BUILDPACK_DIR/buildpack.toml"
}

write_projecttoml() {
  declare desc="writes a project.toml with a single buildpack"
  local DIR="$1" URI="$2"

  cat >"$DIR/project.toml" <<EOF
[_]
schema-version = "0.2"

[[io.buildpacks.group]]
uri = "$URI"
EOF
  chmod -R a+rX "$DIR"
}

add_other_projecttoml() {
  declare desc="adds a project.toml that names a buildpack directory beside the app source"
  local APP="$1"
  local APP_REPO_DIR="$2"
  [[ -z "$APP" ]] && local APP="$TEST_APP"

  write_projecttoml "$APP_REPO_DIR" "$OTHER_BUILDPACK_DIR"
}
