#!/usr/bin/env bats

load test_helper

OTHER_APP="other-load-image-app"

setup() {
  global_setup
  create_app
  dokku apps:create "$OTHER_APP"
  IMAGE_CONTEXT="$(mktemp -d "/tmp/${DOKKU_DOMAIN}.XXXXX")"
  rmdir "$IMAGE_CONTEXT" && cp -r "${BATS_TEST_DIRNAME}/../../tests/apps/python" "$IMAGE_CONTEXT"
}

teardown() {
  docker image rm "dokku-test/$TEST_APP:latest" "dokku-test/$TEST_APP:v2" "dokku/$OTHER_APP:latest" "extra.example.com/extra/name:1" || true
  rm -rf "$IMAGE_CONTEXT" /tmp/image-tags.tar "/tmp/${DOKKU_DOMAIN}-allowed"
  dokku git:set --global build-dir-allowed-paths || true
  dokku registry:set --global image-repo-template || true
  dokku --force apps:destroy "$OTHER_APP" || true
  destroy_app
  global_teardown
}

@test "(git:load-image) only the selected image is loaded under an app tag" {
  build_test_images

  run /bin/bash -c "docker image tag dokku-test/$TEST_APP:latest dokku/$OTHER_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker image tag dokku-test/$TEST_APP:latest extra.example.com/extra/name:1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker image save -o /tmp/image-tags.tar dokku-test/$TEST_APP:latest dokku/$OTHER_APP:latest extra.example.com/extra/name:1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker image tag dokku-test/$TEST_APP:v2 dokku/$OTHER_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker image inspect --format '{{.Id}}' dokku/$OTHER_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success
  local OTHER_IMAGE_ID="$output"

  run /bin/bash -c "docker image rm dokku-test/$TEST_APP:latest extra.example.com/extra/name:1"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat /tmp/image-tags.tar | dokku git:load-image $TEST_APP dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker image inspect --format '{{.Id}}' dokku/$OTHER_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$OTHER_IMAGE_ID"

  run /bin/bash -c "docker image inspect dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "docker image inspect extra.example.com/extra/name:1"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "dokku git:report $TEST_APP --git-source-image"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_equal "$(echo "$output" | grep -cxE "dokku/$TEST_APP:load-[0-9a-f]{12}")" "1"

  run /bin/bash -c "docker image inspect $output"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(git:load-image) the specified image name is only used to select the image" {
  build_test_images

  run /bin/bash -c "docker image tag dokku-test/$TEST_APP:latest dokku/$OTHER_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker image save -o /tmp/image-tags.tar dokku/$OTHER_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker image rm dokku/$OTHER_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "cat /tmp/image-tags.tar | dokku git:load-image $TEST_APP dokku/$OTHER_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker image inspect dokku/$OTHER_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_failure

  run /bin/bash -c "cat /tmp/image-tags.tar | dokku git:load-image $TEST_APP dokku/missing-image:latest"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Image not found in image archive"
}

@test "(git:from-image) refuses image repositories used by other apps" {
  run /bin/bash -c "dokku git:from-image $TEST_APP dokku/$OTHER_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "belongs to another app"

  run /bin/bash -c "dokku git:from-image $TEST_APP docker.io/dokku/$OTHER_APP@sha256:$(printf '0%.0s' {1..64})"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "belongs to another app"

  run /bin/bash -c "dokku registry:set $OTHER_APP image-repo myorg/$OTHER_APP"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:from-image $TEST_APP myorg/$OTHER_APP:1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "belongs to another app"

  run /bin/bash -c "dokku registry:set $OTHER_APP image-repo"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku registry:set --global image-repo-template 'templated/{{ .AppName }}'"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:from-image $TEST_APP templated/$OTHER_APP:1"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "belongs to another app"
}

@test "(git:from-image) build directory must be in an allowed path" {
  build_test_images
  local ALLOWED_DIR="/tmp/${DOKKU_DOMAIN}-allowed"
  mkdir -p "$ALLOWED_DIR/context"
  echo "allowed" >"$ALLOWED_DIR/context/allowed.txt"
  chown -R dokku:dokku "$ALLOWED_DIR"

  run /bin/bash -c "dokku git:from-image --build-dir $ALLOWED_DIR/context $TEST_APP dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Build directory is not in an allowed path"

  run /bin/bash -c "dokku git:from-image --build-dir /var/lib/dokku/data/git/$OTHER_APP/build-dir $TEST_APP dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Build directory is not in an allowed path"

  run /bin/bash -c "dokku git:set --global build-dir-allowed-paths /home/dokku,$ALLOWED_DIR"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:from-image --build-dir /home/dokku/$OTHER_APP $TEST_APP dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Build directory is not in an allowed path"

  run /bin/bash -c "dokku git:from-image --build-dir $ALLOWED_DIR/context $TEST_APP dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "test -d /var/lib/dokku/data/git/$TEST_APP/build-dir"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(git:from-image) [flags] accepts --flag=value and refuses unknown flags" {
  run /bin/bash -c "dokku git:from-image --build-dir=/nonexistent $TEST_APP dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid build directory specified: /nonexistent"

  run /bin/bash -c "dokku git:from-image --unknown $TEST_APP dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag --unknown"

  run /bin/bash -c "dokku git:from-image $TEST_APP dokku-test/$TEST_APP:latest --build-dir"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --build-dir to have an argument"

  run /bin/bash -c "dokku git:from-image --build-dir '' $TEST_APP dokku/$TEST_APP:load-missing"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Image not found: dokku/$TEST_APP:load-missing"

  run /bin/bash -c "dokku git:from-image dokku-test/$TEST_APP:latest --build-dir=/nonexistent --app $TEST_APP --quiet --trace"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid build directory specified: /nonexistent" -1

  run /bin/bash -c "dokku git:from-image $TEST_APP dokku-test/$TEST_APP:latest --app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --app to have an argument"
}

@test "(git:load-image) [flags] accepts --flag=value and refuses unknown flags" {
  run /bin/bash -c ": | dokku git:load-image --build-dir=/nonexistent $TEST_APP dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid build directory specified: /nonexistent"

  run /bin/bash -c ": | dokku git:load-image --unknown $TEST_APP dokku-test/$TEST_APP:latest"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Unknown flag --unknown"

  run /bin/bash -c ": | dokku git:load-image $TEST_APP dokku-test/$TEST_APP:latest --build-dir"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --build-dir to have an argument"

  run /bin/bash -c ": | dokku git:load-image dokku-test/$TEST_APP:latest --build-dir=/nonexistent --app $TEST_APP --quiet --trace"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid build directory specified: /nonexistent" -1

  run /bin/bash -c ": | dokku git:load-image $TEST_APP dokku-test/$TEST_APP:latest --app"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "expected --app to have an argument"
}

@test "(git:from-image) uses the specified git author" {
  build_test_images

  run /bin/bash -c "dokku git:from-image $TEST_APP dokku-test/$TEST_APP:latest Camila camila@example.com"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "sudo -u dokku git --git-dir=/home/dokku/$TEST_APP log -1 --format='%an <%ae>' master"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "Camila <camila@example.com>"
}

build_test_images() {
  declare desc="builds two distinct test images from the python app"

  run /bin/bash -c "docker image build -t dokku-test/$TEST_APP:latest -f $IMAGE_CONTEXT/alt.Dockerfile $IMAGE_CONTEXT"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "docker image build -t dokku-test/$TEST_APP:v2 --build-arg BUILD_ARG=value -f $IMAGE_CONTEXT/alt.Dockerfile $IMAGE_CONTEXT"
  echo "output: $output"
  echo "status: $status"
  assert_success
}
