#!/usr/bin/env bats

load test_helper

setup() {
  global_setup
  create_app
  IMAGE_NAME="dokku-test/$TEST_APP:latest"
  BUILD_DIR="$(mktemp -d "/tmp/core-post-extract-image.XXXXXX")"
  SOURCE_DIR="$(mktemp -d "/tmp/core-post-extract-image.XXXXXX")"
  chown -R dokku:dokku "$SOURCE_DIR"
}

teardown() {
  rm -rf "${BUILD_DIR:?}" "${SOURCE_DIR:?}"
  destroy_app
  docker image rm "$IMAGE_NAME" || true
  global_teardown
}

@test "(openresty-vhosts) [core-post-extract] include folders are copied from the source image" {
  local DATA_DIR="$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP"
  mkdir -p "$BUILD_DIR/openresty/http-includes/nested" "$BUILD_DIR/openresty/http-location-includes"
  echo "# http-include" >"$BUILD_DIR/openresty/http-includes/http.conf"
  echo "# nested-include" >"$BUILD_DIR/openresty/http-includes/nested/nested.conf"
  ln -s http.conf "$BUILD_DIR/openresty/http-includes/link.conf"
  echo "# location-include" >"$BUILD_DIR/openresty/http-location-includes/location.conf"
  build_source_image

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "find $DATA_DIR -mindepth 2 -path '*/openresty-http-includes.*/*' -printf '%f\n' | sort"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "http.conf"

  run /bin/bash -c "cat $DATA_DIR/openresty-http-includes.*/http.conf"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "# http-include"

  run /bin/bash -c "cat $DATA_DIR/openresty-location-includes.*/location.conf"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "# location-include"

  run /bin/bash -c "find $DATA_DIR -maxdepth 1 -name '*.missing' | wc -l"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"
}

@test "(openresty-vhosts) [core-post-extract] include folders from the source image must not be symlinks" {
  local DATA_DIR="$DOKKU_LIB_ROOT/data/openresty-vhosts/app-$TEST_APP"
  mkdir -p "$BUILD_DIR/openresty/other"
  echo "# other" >"$BUILD_DIR/openresty/other/other.conf"
  ln -s other "$BUILD_DIR/openresty/http-includes"
  build_source_image

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid path specified, must not be a symlink: openresty/http-includes"

  run /bin/bash -c "find $DATA_DIR -maxdepth 1 -type l | wc -l"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"
}

@test "(scheduler-k3s) [core-post-extract] the kustomize folder is copied from the source image" {
  local DATA_DIR="$DOKKU_LIB_ROOT/data/scheduler-k3s/$TEST_APP"
  mkdir -p "$BUILD_DIR/config/kustomize/base"
  echo "resources: [base]" >"$BUILD_DIR/config/kustomize/kustomization.yaml"
  echo "# base" >"$BUILD_DIR/config/kustomize/base/kustomization.yaml"
  ln -s base/kustomization.yaml "$BUILD_DIR/config/kustomize/inside.yaml"
  ln -s /etc/passwd "$BUILD_DIR/config/kustomize/outside.yaml"
  build_source_image

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains 'Removing symlink pointing outside of the source directory: "outside.yaml"'

  run /bin/bash -c "find $DATA_DIR/kustomization.*/ -mindepth 1 -printf '%P\n' | sort"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(printf 'base\nbase/kustomization.yaml\ninside.yaml\nkustomization.yaml')"

  run /bin/bash -c "cat $DATA_DIR/kustomization.*/base/kustomization.yaml"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "# base"
}

@test "(scheduler-k3s) [core-post-extract] the kustomize folder from the source image must not be a symlink" {
  local DATA_DIR="$DOKKU_LIB_ROOT/data/scheduler-k3s/$TEST_APP"
  mkdir -p "$BUILD_DIR/config/other"
  echo "# other" >"$BUILD_DIR/config/other/kustomization.yaml"
  ln -s other "$BUILD_DIR/config/kustomize"
  build_source_image

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid path specified, must not be a symlink: config/kustomize"

  run /bin/bash -c "find $DATA_DIR -maxdepth 1 -type l | wc -l"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"
}

@test "(nginx-vhosts) [core-post-extract] the nginx.conf.sigil.d folder from the source image must not be a symlink" {
  mkdir -p "$BUILD_DIR/other"
  echo "# template" >"$BUILD_DIR/nginx.conf.sigil"
  echo "# other" >"$BUILD_DIR/other/other.conf"
  ln -s other "$BUILD_DIR/nginx.conf.sigil.d"
  build_source_image

  run_plugn_trigger core-post-extract "$TEST_APP" "$SOURCE_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid path specified, must not be a symlink: nginx.conf.sigil.d"

  run /bin/bash -c "find $DOKKU_LIB_ROOT/data/nginx-vhosts/app-$TEST_APP -maxdepth 1 -type l | wc -l"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"
}

@test "(common) copy_dir_from_image copies a folder and warns that it is deprecated" {
  local DESTINATION="$SOURCE_DIR/destination"
  mkdir -p "$BUILD_DIR/folder/nested" "$DESTINATION"
  echo "# file" >"$BUILD_DIR/folder/file.conf"
  echo "# nested" >"$BUILD_DIR/folder/nested/nested.conf"
  chmod 0555 "$BUILD_DIR/folder/nested"
  build_source_image
  chown dokku:dokku "$DESTINATION"

  run /bin/bash -c "sudo -u dokku env $(dokku_env) APP=$TEST_APP DOKKU_PID=$$ DOKKU_GLOBAL_RUN_ARGS=--label=dokku bash -c 'source $PLUGIN_CORE_AVAILABLE_PATH/common/functions && copy_dir_from_image $IMAGE_NAME folder $DESTINATION'"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "Deprecated: please use 'copy_tree_from_image' instead of 'copy_dir_from_image'"

  run /bin/bash -c "cat $DESTINATION/file.conf $DESTINATION/nested/nested.conf"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$(printf '# file\n# nested')"

  run /bin/bash -c "sudo -u dokku rm -rf $DESTINATION"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

build_source_image() {
  declare desc="builds an image with the build directory as its WORKDIR, and sets it as the source image of the app"

  printf 'FROM scratch\nWORKDIR /app\nCOPY . /app/\nCMD ["/bin/true"]\n' >"$BUILD_DIR/Dockerfile"
  run /bin/bash -c "docker image build -t $IMAGE_NAME $BUILD_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "sudo -u dokku env $(dokku_env) $PLUGIN_CORE_AVAILABLE_PATH/common/prop set git $TEST_APP source-image $IMAGE_NAME"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

dokku_env() {
  declare desc="prints the dokku paths needed to run dokku binaries and functions outside of the dokku command"
  echo "DOKKU_ROOT=$DOKKU_ROOT DOKKU_LIB_ROOT=$DOKKU_LIB_ROOT PLUGIN_PATH=$PLUGIN_PATH PLUGIN_AVAILABLE_PATH=$PLUGIN_AVAILABLE_PATH PLUGIN_ENABLED_PATH=$PLUGIN_ENABLED_PATH PLUGIN_CORE_AVAILABLE_PATH=$PLUGIN_CORE_AVAILABLE_PATH"
}
