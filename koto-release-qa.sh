#!/usr/bin/env bash

set -u

ROOT="$(pwd)"
QA_ID="$(date +%Y%m%d-%H%M%S)"
PREFIX="koto-qa-${QA_ID}"
SRC="${PREFIX}-snapshot"
RESTORED="${PREFIX}-imported"
VOL="${PREFIX}-volume"
IMAGE="alpine:3.20"
LABEL="release-qa"
REPORT="${ROOT}/koto-qa-${QA_ID}.txt"
LOGDIR="${ROOT}/koto-qa-logs-${QA_ID}"
ARCHIVE="${ROOT}/${PREFIX}.tar"
BACKUP="${ROOT}/${PREFIX}.gz"

PASS=0
FAIL=0
SKIP=0

mkdir -p "$LOGDIR"

KOTO="sudo koto"

log() {
    echo "$*" | tee -a "$REPORT"
}

pass() {
    PASS=$((PASS + 1))
    log "[PASS] $1"
}

fail() {
    FAIL=$((FAIL + 1))
    log "[FAIL] $1"
}

skip() {
    SKIP=$((SKIP + 1))
    log "[SKIP] $1"
}

run_test() {
    local name="$1"
    shift

    log ""
    log "========== $name =========="

    if "$@" > "$LOGDIR/${name//[^a-zA-Z0-9_-]/_}.log" 2>&1; then
        pass "$name"
    else
        fail "$name"
        cat "$LOGDIR/${name//[^a-zA-Z0-9_-]/_}.log" >> "$REPORT"
    fi
}

qa_exec() {
    sudo koto exec "$@"
}

qa_start() {
    sudo koto start "$@"
}

qa_stop() {
    sudo koto stop "$@" || true
}

qa_remove() {
    sudo koto rm -f "$@" >/dev/null 2>&1 || true
}

wait_guest() {
    local name="$1"
    local count=0

    while [ "$count" -lt 40 ]; do
        if sudo koto exec "$name" /bin/sh -c 'echo KOTO_GUEST_READY' 2>/dev/null \
            | grep -q KOTO_GUEST_READY; then
            return 0
        fi

        sleep 2
        count=$((count + 1))
    done

    return 1
}

cleanup() {
    log ""
    log "========== CLEANUP =========="

    for name in "${VM_NAMES[@]:-}"; do
        qa_stop "$name"
        qa_remove "$name"
    done

    sudo koto volume detach "$VOL" "$SRC" >/dev/null 2>&1 || true
    sudo koto volume rm "$VOL" >/dev/null 2>&1 || true

    log "QA VM and volume cleanup completed."
    log "Snapshot records and test archives are retained for inspection."
}

VM_NAMES=("$SRC" "$RESTORED")

trap cleanup EXIT

log "KOTO RELEASE QUALIFICATION"
log "Date: $(date -Is)"
log "Host: $(hostname)"
log "Kernel: $(uname -r)"
log "Koto repository: $ROOT"
log "QA prefix: $PREFIX"
log "Report: $REPORT"

# --------------------------------------------------
# 1. BUILD
# --------------------------------------------------

log ""
log "========== BUILD =========="

if make koto-full > "$LOGDIR/build.log" 2>&1; then
    pass "Build Koto"
else
    fail "Build Koto"
    cat "$LOGDIR/build.log" >> "$REPORT"
    log "Build failed. Runtime tests cannot continue."
    exit 1
fi

if sudo install -m 0755 bin/koto /usr/local/bin/koto &&
   sudo install -m 0755 bin/koto-init /usr/local/bin/koto-init; then
    pass "Install Koto binaries"
else
    fail "Install Koto binaries"
    exit 1
fi

run_test "Koto version" sudo koto version
run_test "Firecracker version" firecracker --version
run_test "Host doctor" sudo koto doctor

# --------------------------------------------------
# 2. IMAGE
# --------------------------------------------------

run_test "Alpine image inspect" sudo koto image inspect "$IMAGE"
run_test "Alpine image verify" sudo koto image verify "$IMAGE"
run_test "Alpine image history" sudo koto image history "$IMAGE"

# --------------------------------------------------
# 3. REAL VM BOOT AND GUEST EXEC
# --------------------------------------------------

log ""
log "========== REAL VM =========="

if sudo koto run -d \
    --name "$SRC" \
    --cpus 1 \
    --memory 256 \
    "$IMAGE" \
    /bin/sh -c 'sleep 3600' \
    > "$LOGDIR/vm-create.log" 2>&1; then
    pass "Create real Firecracker VM"
else
    fail "Create real Firecracker VM"
    cat "$LOGDIR/vm-create.log" >> "$REPORT"
    exit 1
fi

if wait_guest "$SRC"; then
    pass "Guest readiness"
else
    fail "Guest readiness"
    exit 1
fi

run_test "Guest command execution" \
    qa_exec "$SRC" /bin/sh -c 'echo KOTO_EXEC_PASS'

run_test "Guest environment" \
    qa_exec "$SRC" /bin/sh -c 'uname -a'

run_test "Guest filesystem write" \
    qa_exec "$SRC" /bin/sh -c 'echo KOTO_WRITE_PASS > /tmp/koto-qa-write && cat /tmp/koto-qa-write'

# --------------------------------------------------
# 4. REAL SNAPSHOT
# --------------------------------------------------

log ""
log "========== SNAPSHOT TEST =========="

if qa_exec "$SRC" /bin/sh -c \
    'echo KOTO_SNAPSHOT_MEMORY_PASS > /tmp/koto-snapshot-marker'; then
    pass "Write snapshot memory marker"
else
    fail "Write snapshot memory marker"
fi

if sudo koto snapshot create "$SRC" --label "$LABEL" \
    > "$LOGDIR/snapshot-create.log" 2>&1; then
    pass "Create real Firecracker snapshot"
else
    fail "Create real Firecracker snapshot"
    cat "$LOGDIR/snapshot-create.log" >> "$REPORT"
fi

run_test "List snapshots" sudo koto snapshot ls "$SRC"

if sudo koto snapshot ls "$SRC" > "$LOGDIR/snapshot-list.log" 2>&1; then
    pass "Snapshot listing"
else
    fail "Snapshot listing"
fi

# Stop original VM before restore.
qa_stop "$SRC"

if sudo koto snapshot restore "$SRC" --label "$LABEL" \
    > "$LOGDIR/snapshot-restore.log" 2>&1; then
    pass "Restore real Firecracker snapshot"
else
    fail "Restore real Firecracker snapshot"
    cat "$LOGDIR/snapshot-restore.log" >> "$REPORT"
fi

if wait_guest "$SRC"; then
    pass "Restored guest readiness"

    if qa_exec "$SRC" /bin/sh -c \
        'grep -q KOTO_SNAPSHOT_MEMORY_PASS /tmp/koto-snapshot-marker'; then
        pass "Verify restored guest memory marker"
    else
        fail "Verify restored guest memory marker"
    fi
else
    fail "Restored guest readiness"
fi

# --------------------------------------------------
# 5. VM LIFECYCLE
# --------------------------------------------------

log ""
log "========== VM LIFECYCLE =========="

qa_stop "$SRC"

if qa_start "$SRC" > "$LOGDIR/vm-start.log" 2>&1; then
    pass "Start VM"
else
    fail "Start VM"
fi

if wait_guest "$SRC"; then
    pass "Guest after start"
else
    fail "Guest after start"
fi

if sudo koto restart "$SRC" > "$LOGDIR/vm-restart.log" 2>&1; then
    pass "Restart VM"
else
    fail "Restart VM"
fi

if wait_guest "$SRC"; then
    pass "Guest after restart"
else
    fail "Guest after restart"
fi

# --------------------------------------------------
# 6. REAL VOLUME PERSISTENCE
# --------------------------------------------------

log ""
log "========== VOLUME PERSISTENCE =========="

qa_stop "$SRC"

if sudo koto volume create --size 64m "$VOL" \
    > "$LOGDIR/volume-create.log" 2>&1; then
    pass "Create ext4 volume"
else
    fail "Create ext4 volume"
fi

if sudo koto volume attach "$VOL" "$SRC" --mount /data \
    > "$LOGDIR/volume-attach.log" 2>&1; then
    pass "Attach volume to stopped VM"
else
    fail "Attach volume to stopped VM"
fi

if qa_start "$SRC" > "$LOGDIR/volume-vm-start.log" 2>&1 &&
   wait_guest "$SRC"; then
    pass "Boot VM with attached volume"
else
    fail "Boot VM with attached volume"
fi

if qa_exec "$SRC" /bin/sh -c \
    'echo KOTO_VOLUME_PERSIST_PASS > /data/koto-qa-marker'; then
    pass "Write persistent volume marker"
else
    fail "Write persistent volume marker"
fi

qa_stop "$SRC"

if qa_start "$SRC" > "$LOGDIR/volume-vm-restart.log" 2>&1 &&
   wait_guest "$SRC"; then
    if qa_exec "$SRC" /bin/sh -c \
        'grep -q KOTO_VOLUME_PERSIST_PASS /data/koto-qa-marker'; then
        pass "Verify volume data after VM restart"
    else
        fail "Verify volume data after VM restart"
    fi
else
    fail "Restart VM with volume"
fi

run_test "Volume inspect" sudo koto volume inspect "$VOL"
run_test "Volume filesystem check" sudo koto volume check "$VOL"

# --------------------------------------------------
# 7. VOLUME BACKUP
# --------------------------------------------------

qa_stop "$SRC"

if sudo koto volume backup "$VOL" -o "$BACKUP" \
    > "$LOGDIR/volume-backup.log" 2>&1; then
    pass "Volume backup"
else
    fail "Volume backup"
fi

if [ -s "$BACKUP" ]; then
    pass "Volume backup archive exists"
else
    fail "Volume backup archive exists"
fi

# Restore is not run against the original volume.
# It can overwrite data. Keep this as a separate controlled test.
skip "Volume backup restore (requires isolated destination)"

# --------------------------------------------------
# 8. VOLUME CLONE AND RESIZE
# --------------------------------------------------

CLONE="${PREFIX}-clone"

if sudo koto volume clone "$VOL" "$CLONE" \
    > "$LOGDIR/volume-clone.log" 2>&1; then
    pass "Clone volume"
    sudo koto volume inspect "$CLONE" \
        > "$LOGDIR/volume-clone-inspect.log" 2>&1 || true
else
    fail "Clone volume"
fi

if sudo koto volume resize "$VOL" --size 128m \
    > "$LOGDIR/volume-resize.log" 2>&1; then
    pass "Grow ext4 volume"
else
    fail "Grow ext4 volume"
fi

sudo koto volume rm "$CLONE" >/dev/null 2>&1 || true

# --------------------------------------------------
# 9. VM EXPORT AND IMPORT
# --------------------------------------------------

log ""
log "========== VM EXPORT / IMPORT =========="

qa_stop "$SRC"

if sudo koto vm export "$SRC" -o "$ARCHIVE" \
    > "$LOGDIR/vm-export.log" 2>&1; then
    pass "Export VM"
else
    fail "Export VM"
fi

if [ -s "$ARCHIVE" ]; then
    pass "VM export archive exists"
else
    fail "VM export archive exists"
fi

if sudo koto vm import "$ARCHIVE" --name "$RESTORED" \
    > "$LOGDIR/vm-import.log" 2>&1; then
    pass "Import VM"
else
    fail "Import VM"
fi

if qa_start "$RESTORED" > "$LOGDIR/imported-vm-start.log" 2>&1 &&
   wait_guest "$RESTORED"; then
    pass "Boot imported VM"
else
    fail "Boot imported VM"
fi

run_test "Execute command in imported VM" \
    qa_exec "$RESTORED" /bin/sh -c 'echo KOTO_IMPORT_PASS'

qa_stop "$RESTORED"

# --------------------------------------------------
# 10. CONCURRENCY
# --------------------------------------------------

log ""
log "========== FIVE VM CONCURRENCY =========="

CONCURRENT=()

for i in 1 2 3 4 5; do
    NAME="${PREFIX}-concurrent-${i}"
    CONCURRENT+=("$NAME")
    VM_NAMES+=("$NAME")

    if sudo koto run -d \
        --name "$NAME" \
        --cpus 1 \
        --memory 128 \
        "$IMAGE" \
        /bin/sh -c 'sleep 3600' \
        > "$LOGDIR/concurrent-${i}.log" 2>&1; then
        pass "Create concurrent VM $i"
    else
        fail "Create concurrent VM $i"
    fi
done

ALL_READY=1

for NAME in "${CONCURRENT[@]}"; do
    if wait_guest "$NAME"; then
        log "[PASS] Concurrent guest ready: $NAME"
    else
        log "[FAIL] Concurrent guest ready: $NAME"
        ALL_READY=0
    fi
done

if [ "$ALL_READY" -eq 1 ]; then
    pass "Five concurrent Firecracker guests"
else
    fail "Five concurrent Firecracker guests"
fi

for NAME in "${CONCURRENT[@]}"; do
    qa_stop "$NAME"
    qa_remove "$NAME"
done

# --------------------------------------------------
# 11. NETWORK AND SECURITY
# --------------------------------------------------

log ""
log "========== NETWORK AND SECURITY =========="

# Host doctor verifies the host setup, not guest isolation.
run_test "Host network prerequisites" sudo koto doctor

skip "Guest outbound connectivity (requires configured external target)"
skip "Guest DNS resolution (requires configured DNS target)"
skip "Guest-to-guest isolation"
skip "Host localhost isolation"
skip "Host LAN access from a second device"
skip "Port forwarding under concurrent load"
skip "Network failure recovery"

# --------------------------------------------------
# 12. ADVANCED FIRECRACKER FEATURES
# --------------------------------------------------

log ""
log "========== ADVANCED FEATURES =========="

skip "Jailer runtime integration"
skip "Cgroup CPU and memory enforcement"
skip "Seccomp behavior verification"
skip "Balloon memory runtime verification"
skip "Memory hotplug runtime verification"
skip "Entropy device runtime verification"
skip "MMDS runtime verification"
skip "PMEM runtime verification"
skip "Device passthrough runtime verification"
skip "Enclave runtime verification"
skip "Diff snapshot verification"
skip "Snapshot export/import"
skip "Snapshot recovery after interrupted operation"
skip "VM recovery after Firecracker process failure"

# --------------------------------------------------
# 13. SOURCE TESTS
# --------------------------------------------------

log ""
log "========== GO SOURCE TESTS =========="

if go test -count=1 ./... > "$LOGDIR/go-test.log" 2>&1; then
    pass "Complete Go test suite"
else
    fail "Complete Go test suite"
    cat "$LOGDIR/go-test.log" >> "$REPORT"
fi

# --------------------------------------------------
# 14. FINAL REPORT
# --------------------------------------------------

log ""
log "========================================"
log "KOTO RELEASE QUALIFICATION SUMMARY"
log "========================================"
log "PASS: $PASS"
log "FAIL: $FAIL"
log "SKIP: $SKIP"
log "TOTAL: $((PASS + FAIL + SKIP))"
log ""
log "Report: $REPORT"
log "Logs:   $LOGDIR"

if [ "$FAIL" -eq 0 ]; then
    log "RESULT: NO EXECUTED TEST FAILED"
else
    log "RESULT: QUALIFICATION FAILURES FOUND"
fi

