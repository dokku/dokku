#!/usr/bin/env bats

load test_helper

ARCHIVE_TMP_DIR="${BATS_TMPDIR}/archive-security"

setup() {
  global_setup
  create_app
  mkdir -p "$ARCHIVE_TMP_DIR"
}

teardown() {
  rm -rf "$ARCHIVE_TMP_DIR"
  rm -f /tmp/dokku-archive-security-canary.txt
  dokku git:set --global archive-max-size "" >/dev/null 2>&1 || true
  dokku git:set --global archive-max-files "" >/dev/null 2>&1 || true
  destroy_app
  global_teardown
}

create_absolute_symlink_tar() {
  local OUTPUT="$1" FORMAT="${2:-tar}"
  python3 - "$OUTPUT" "$FORMAT" <<'PY'
import io, sys, tarfile
output, fmt = sys.argv[1], sys.argv[2]
mode = "w:gz" if fmt == "tar.gz" else "w"
with tarfile.open(output, mode) as t:
    link = tarfile.TarInfo("pwn")
    link.type = tarfile.SYMTYPE
    link.linkname = "/tmp"
    t.addfile(link)
    payload = b"canary content\n"
    fi = tarfile.TarInfo("pwn/dokku-archive-security-canary.txt")
    fi.size = len(payload)
    t.addfile(fi, io.BytesIO(payload))
    readme = b"# dummy\n"
    ri = tarfile.TarInfo("README.md")
    ri.size = len(readme)
    t.addfile(ri, io.BytesIO(readme))
PY
}

create_relative_traversal_symlink_tar() {
  local OUTPUT="$1" FORMAT="${2:-tar}"
  python3 - "$OUTPUT" "$FORMAT" <<'PY'
import io, sys, tarfile
output, fmt = sys.argv[1], sys.argv[2]
mode = "w:gz" if fmt == "tar.gz" else "w"
with tarfile.open(output, mode) as t:
    link = tarfile.TarInfo("pwn")
    link.type = tarfile.SYMTYPE
    link.linkname = "../../../../tmp"
    t.addfile(link)
    payload = b"canary content\n"
    fi = tarfile.TarInfo("pwn/dokku-archive-security-canary.txt")
    fi.size = len(payload)
    t.addfile(fi, io.BytesIO(payload))
PY
}

create_absolute_path_tar() {
  local OUTPUT="$1" FORMAT="${2:-tar}"
  python3 - "$OUTPUT" "$FORMAT" <<'PY'
import io, sys, tarfile
output, fmt = sys.argv[1], sys.argv[2]
mode = "w:gz" if fmt == "tar.gz" else "w"
with tarfile.open(output, mode) as t:
    payload = b"absolute path payload\n"
    fi = tarfile.TarInfo("/tmp/dokku-archive-security-canary.txt")
    fi.size = len(payload)
    t.addfile(fi, io.BytesIO(payload))
PY
}

create_traversal_path_tar() {
  local OUTPUT="$1" FORMAT="${2:-tar}" EXTRA_ENTRIES="${3:-0}"
  python3 - "$OUTPUT" "$FORMAT" "$EXTRA_ENTRIES" <<'PY'
import io, sys, tarfile
output, fmt, extra = sys.argv[1], sys.argv[2], int(sys.argv[3])
mode = "w:gz" if fmt == "tar.gz" else "w"
with tarfile.open(output, mode) as t:
    payload = b"traversal payload\n"
    fi = tarfile.TarInfo("../../../tmp/dokku-archive-security-canary.txt")
    fi.size = len(payload)
    t.addfile(fi, io.BytesIO(payload))
    for i in range(extra):
        t.addfile(tarfile.TarInfo("%s/%d" % ("d" * 60, i)))
PY
}

create_safe_multi_file_tar() {
  local OUTPUT="$1"
  python3 - "$OUTPUT" <<'PY'
import io, sys, tarfile
output = sys.argv[1]
with tarfile.open(output, "w") as t:
    for name in ("README.md", "Procfile", "app.py", "requirements.txt"):
        payload = (name + " contents\n").encode()
        ti = tarfile.TarInfo(name)
        ti.size = len(payload)
        t.addfile(ti, io.BytesIO(payload))
PY
}

create_evil_certs_tar() {
  local OUTPUT="$1"
  python3 - "$OUTPUT" <<'PY'
import io, sys, tarfile
output = sys.argv[1]
with tarfile.open(output, "w") as t:
    link = tarfile.TarInfo("pwn")
    link.type = tarfile.SYMTYPE
    link.linkname = "/tmp"
    t.addfile(link)
    payload = b"canary content\n"
    fi = tarfile.TarInfo("pwn/dokku-archive-security-canary.txt")
    fi.size = len(payload)
    t.addfile(fi, io.BytesIO(payload))
    crt = b"-----BEGIN CERTIFICATE-----\nfake\n-----END CERTIFICATE-----\n"
    key = b"-----BEGIN PRIVATE KEY-----\nfake\n-----END PRIVATE KEY-----\n"
    tcrt = tarfile.TarInfo("server.crt")
    tcrt.size = len(crt)
    t.addfile(tcrt, io.BytesIO(crt))
    tkey = tarfile.TarInfo("server.key")
    tkey.size = len(key)
    t.addfile(tkey, io.BytesIO(key))
PY
}

create_entry_beneath_symlink_tar() {
  local OUTPUT="$1"
  python3 - "$OUTPUT" <<'PY'
import io, sys, tarfile
output = sys.argv[1]
with tarfile.open(output, "w") as t:
    sub = tarfile.TarInfo("sub")
    sub.type = tarfile.DIRTYPE
    t.addfile(sub)
    link = tarfile.TarInfo("link")
    link.type = tarfile.SYMTYPE
    link.linkname = "sub"
    t.addfile(link)
    payload = b"beneath a symlink\n"
    fi = tarfile.TarInfo("link/file.txt")
    fi.size = len(payload)
    t.addfile(fi, io.BytesIO(payload))
PY
}

create_duplicate_symlink_dir_tar() {
  local OUTPUT="$1"
  python3 - "$OUTPUT" <<'PY'
import io, sys, tarfile
output = sys.argv[1]
with tarfile.open(output, "w") as t:
    sub = tarfile.TarInfo("sub")
    sub.type = tarfile.DIRTYPE
    t.addfile(sub)
    link = tarfile.TarInfo("linkdir")
    link.type = tarfile.SYMTYPE
    link.linkname = "sub"
    t.addfile(link)
    directory = tarfile.TarInfo("linkdir/")
    directory.type = tarfile.DIRTYPE
    t.addfile(directory)
PY
}

create_hardlink_tar() {
  local OUTPUT="$1" FORMAT="${2:-tar}" TARGET="$3"
  python3 - "$OUTPUT" "$FORMAT" "$TARGET" <<'PY'
import io, sys, tarfile
output, fmt, target = sys.argv[1], sys.argv[2], sys.argv[3]
mode = "w:gz" if fmt == "tar.gz" else "w"
with tarfile.open(output, mode, format=tarfile.USTAR_FORMAT) as t:
    payload = b"web: python3 -m http.server $PORT\n"
    fi = tarfile.TarInfo("myapp/Procfile")
    fi.size = len(payload)
    t.addfile(fi, io.BytesIO(payload))
    link = tarfile.TarInfo("myapp/linked.txt")
    link.type = tarfile.LNKTYPE
    link.linkname = target
    t.addfile(link)
PY
}

create_repeated_separator_tar() {
  local OUTPUT="$1"
  python3 - "$OUTPUT" <<'PY'
import io, sys, tarfile
with tarfile.open(sys.argv[1], "w", format=tarfile.USTAR_FORMAT) as t:
    for name, data in [("myapp/app.json", b"{}\n"), ("myapp//nested/file.txt", b"nested\n")]:
        fi = tarfile.TarInfo(name)
        fi.size = len(data)
        t.addfile(fi, io.BytesIO(data))
PY
}

create_named_entries_tar() {
  local OUTPUT="$1"
  shift
  python3 - "$OUTPUT" "$@" <<'PY'
import io, sys, tarfile
with tarfile.open(sys.argv[1], "w", format=tarfile.USTAR_FORMAT) as t:
    for name in sys.argv[2:]:
        fi = tarfile.TarInfo(name)
        if name.endswith("/"):
            fi.type = tarfile.DIRTYPE
            t.addfile(fi)
        else:
            fi.size = 1
            t.addfile(fi, io.BytesIO(b"x"))
PY
}

@test "(archive-security) git:from-archive rejects tar with absolute symlink target" {
  create_absolute_symlink_tar "$ARCHIVE_TMP_DIR/evil.tar" "tar"
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil.tar | dokku git:from-archive $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "absolute targets"
  [[ ! -f /tmp/dokku-archive-security-canary.txt ]]
}

@test "(archive-security) git:from-archive rejects tar.gz with absolute symlink target" {
  create_absolute_symlink_tar "$ARCHIVE_TMP_DIR/evil.tar.gz" "tar.gz"
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil.tar.gz | dokku git:from-archive --archive-type tar.gz $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "absolute targets"
  [[ ! -f /tmp/dokku-archive-security-canary.txt ]]
}

@test "(archive-security) git:from-archive rejects tar with relative traversal symlink" {
  create_relative_traversal_symlink_tar "$ARCHIVE_TMP_DIR/evil.tar" "tar"
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil.tar | dokku git:from-archive $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "symlinks pointing outside extraction directory"
  [[ ! -f /tmp/dokku-archive-security-canary.txt ]]
}

@test "(archive-security) git:from-archive rejects tar with absolute paths" {
  create_absolute_path_tar "$ARCHIVE_TMP_DIR/evil.tar" "tar"
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil.tar | dokku git:from-archive $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "absolute paths"
  [[ ! -f /tmp/dokku-archive-security-canary.txt ]]
}

@test "(archive-security) git:from-archive rejects tar with parent traversal" {
  create_traversal_path_tar "$ARCHIVE_TMP_DIR/evil.tar" "tar"
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil.tar | dokku git:from-archive $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Archive contains entries with parent directory traversal"
  [[ ! -f /tmp/dokku-archive-security-canary.txt ]]
}

@test "(archive-security) git:from-archive rejects parent traversal followed by many entries" {
  create_traversal_path_tar "$ARCHIVE_TMP_DIR/evil.tar" "tar" 9000
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil.tar | dokku git:from-archive $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Archive contains entries with parent directory traversal"
  [[ ! -f /tmp/dokku-archive-security-canary.txt ]]
}

@test "(archive-security) certs:add rejects tar with absolute symlink target" {
  create_evil_certs_tar "$ARCHIVE_TMP_DIR/evil-certs.tar"
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil-certs.tar | dokku certs:add $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "absolute targets"
  [[ ! -f /tmp/dokku-archive-security-canary.txt ]]
}

@test "(archive-security) certs:add still works with legitimate tarball" {
  run /bin/bash -c "dokku certs:add $TEST_APP < $BATS_TEST_DIRNAME/server_ssl.tar"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(archive-security) git:from-archive rejects tar with entries beneath a relative symlink" {
  create_entry_beneath_symlink_tar "$ARCHIVE_TMP_DIR/evil.tar"
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil.tar | dokku git:from-archive $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Archive contains entries beneath a symlink"
}

@test "(archive-security) git:from-archive rejects tar with duplicate symlink and directory entries" {
  create_duplicate_symlink_dir_tar "$ARCHIVE_TMP_DIR/evil.tar"
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil.tar | dokku git:from-archive $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Archive contains entries beneath a symlink"
}

@test "(archive-security) git:from-archive enforces archive-max-size property" {
  create_safe_multi_file_tar "$ARCHIVE_TMP_DIR/safe.tar"
  run /bin/bash -c "dokku git:set --global archive-max-size 1"
  assert_success

  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/safe.tar | dokku git:from-archive $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Archive exceeds maximum allowed size of 1 bytes"

  run /bin/bash -c "dokku git:set --global archive-max-size"
  assert_success
}

@test "(archive-security) git:from-archive enforces archive-max-files property" {
  create_safe_multi_file_tar "$ARCHIVE_TMP_DIR/safe.tar"
  run /bin/bash -c "dokku git:set --global archive-max-files 1"
  assert_success

  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/safe.tar | dokku git:from-archive $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "exceeds the maximum of 1"

  run /bin/bash -c "dokku git:set --global archive-max-files"
  assert_success
}

@test "(archive-security) git:report exposes archive-max-size and archive-max-files" {
  run /bin/bash -c "dokku git:report --global --git-global-archive-max-size"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku git:report --global --git-computed-archive-max-size"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1073741824"

  run /bin/bash -c "dokku git:report --global --git-global-archive-max-files"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku git:report --global --git-computed-archive-max-files"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "10000"

  run /bin/bash -c "dokku git:set --global archive-max-size 2147483648"
  assert_success
  run /bin/bash -c "dokku git:report --global --git-global-archive-max-size"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "2147483648"

  run /bin/bash -c "dokku git:report --global --git-computed-archive-max-size"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "2147483648"

  run /bin/bash -c "dokku git:set --global archive-max-size"
  assert_success
}

@test "(git:set) archive limits must be integers" {
  run /bin/bash -c "dokku git:set --global archive-max-size 1g"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for archive-max-size: must be an integer"

  run /bin/bash -c "dokku git:set --global archive-max-files 10k"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Invalid value for archive-max-files: must be an integer"

  run /bin/bash -c "dokku git:report --global --git-global-archive-max-size"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku git:report --global --git-global-archive-max-files"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""
}

@test "(archive-security) archive limits ignore stored values that are not integers" {
  run /bin/bash -c "dokku git:set --global archive-max-size 2048 && echo -n 1g | sudo -u dokku tee $DOKKU_LIB_ROOT/config/git/--global/archive-max-size"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:report --global --git-computed-archive-max-size"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1073741824"

  run /bin/bash -c "dokku certs:add $TEST_APP < $BATS_TEST_DIRNAME/server_ssl.tar"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(archive-security) install unsets archive limits that are not integers" {
  run /bin/bash -c "dokku git:set --global archive-max-size 2048 && echo -n 1g | sudo -u dokku tee $DOKKU_LIB_ROOT/config/git/--global/archive-max-size"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:set --global archive-max-files 20000"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku plugin:install --core"
  echo "output: $output"
  echo "status: $status"
  assert_success

  run /bin/bash -c "dokku git:report --global --git-global-archive-max-size"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output ""

  run /bin/bash -c "dokku git:report --global --git-global-archive-max-files"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "20000"
}

@test "(archive-security) git:from-archive rejects tar with absolute hard link target" {
  create_hardlink_tar "$ARCHIVE_TMP_DIR/evil.tar" "tar" "/tmp/dokku-archive-security-canary.txt"
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil.tar | dokku git:from-archive $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Archive contains hard links with absolute targets"
}

@test "(archive-security) git:from-archive rejects tar.gz with traversal hard link target" {
  create_hardlink_tar "$ARCHIVE_TMP_DIR/evil.tar.gz" "tar.gz" "myapp/../../tmp/dokku-archive-security-canary.txt"
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil.tar.gz | dokku git:from-archive --archive-type tar.gz $TEST_APP --"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Archive contains hard links pointing outside extraction directory"
}

@test "(archive-security) certs:add rejects tar with absolute hard link target" {
  create_hardlink_tar "$ARCHIVE_TMP_DIR/evil-certs.tar" "tar" "/tmp/dokku-archive-security-canary.txt"
  run /bin/bash -c "cat $ARCHIVE_TMP_DIR/evil-certs.tar | dokku certs:add $TEST_APP"
  echo "output: $output"
  echo "status: $status"
  assert_failure
  assert_output_contains "Archive contains hard links with absolute targets"
}

@test "(archive-security) tar validation accepts hard links between archive entries" {
  create_hardlink_tar "$ARCHIVE_TMP_DIR/safe.tar" "tar" "myapp/Procfile"
  run /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/common/functions && fn-archive-validate-tar-entries $ARCHIVE_TMP_DIR/safe.tar tar"
  echo "output: $output"
  echo "status: $status"
  assert_success
}

@test "(archive-security) tar extraction keeps entries with repeated separators under the shared folder" {
  create_repeated_separator_tar "$ARCHIVE_TMP_DIR/layout.tar"
  mkdir -p "$ARCHIVE_TMP_DIR/out"
  run /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/common/functions && fn-archive-tar-shared-folder-count $ARCHIVE_TMP_DIR/layout.tar"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"

  run /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/common/functions && fn-archive-extract-tar $ARCHIVE_TMP_DIR/layout.tar $ARCHIVE_TMP_DIR/out tar && fn-archive-descend-lone-directories $ARCHIVE_TMP_DIR/out 1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output_contains "$ARCHIVE_TMP_DIR/out/myapp"
  [[ -f "$ARCHIVE_TMP_DIR/out/myapp/nested/file.txt" ]]
  [[ ! -e /nested ]]
}

@test "(archive-security) tar shared folder count ignores leading dot folders" {
  create_named_entries_tar "$ARCHIVE_TMP_DIR/dot.tar" "./myapp/a.txt" "./myapp/b.txt"
  run /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/common/functions && fn-archive-tar-shared-folder-count $ARCHIVE_TMP_DIR/dot.tar"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "1"

  create_named_entries_tar "$ARCHIVE_TMP_DIR/single.tar" "a/b/c.txt"
  run /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/common/functions && fn-archive-tar-shared-folder-count $ARCHIVE_TMP_DIR/single.tar"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "2"

  create_named_entries_tar "$ARCHIVE_TMP_DIR/flat.tar" "a.txt" "b.txt"
  run /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/common/functions && fn-archive-tar-shared-folder-count $ARCHIVE_TMP_DIR/flat.tar"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "0"
}

@test "(archive-security) lone directory descent stops at folders with several entries and at symlinks" {
  mkdir -p "$ARCHIVE_TMP_DIR/tree/a/b" "$ARCHIVE_TMP_DIR/linked" "$ARCHIVE_TMP_DIR/elsewhere/inner"
  touch "$ARCHIVE_TMP_DIR/tree/a/b/x" "$ARCHIVE_TMP_DIR/tree/a/b/y"
  ln -s "$ARCHIVE_TMP_DIR/elsewhere" "$ARCHIVE_TMP_DIR/linked/link"

  run /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/common/functions && fn-archive-descend-lone-directories $ARCHIVE_TMP_DIR/tree 5"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$ARCHIVE_TMP_DIR/tree/a/b"

  run /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/common/functions && fn-archive-descend-lone-directories $ARCHIVE_TMP_DIR/tree 1"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$ARCHIVE_TMP_DIR/tree/a"

  run /bin/bash -c "export $(dokku_env); source $PLUGIN_CORE_AVAILABLE_PATH/common/functions && fn-archive-descend-lone-directories $ARCHIVE_TMP_DIR/linked 5"
  echo "output: $output"
  echo "status: $status"
  assert_success
  assert_output "$ARCHIVE_TMP_DIR/linked"
}
