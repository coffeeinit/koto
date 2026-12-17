#!/usr/bin/env bash
#
# Koto Release Qualification Runner
# Safe first-pass automation. Run one group at a time.
#
# Usage:
#   chmod +x koto-release-test.sh
#   ./koto-release-test.sh image
#   ./koto-release-test.sh preflight
#   ./koto-release-test.sh all
#
# Optional:
#   KOTO_BIN=/usr/local/bin/koto
#   KOTO_IMAGE=alpine:3.20
#   REPORT_DIR="$HOME/koto-test-reports"
#
# Notes:
# - The image group uses a unique temporary tag and removes only that tag.
# - It does not delete existing images, VMs, volumes, or networks.
# - Other groups currently run safe discovery/preflight checks only. Their
#   mutating tests need the exact installed CLI syntax before automation.

set -uo pipefail

GROUP="${1:-image}"
KOTO_BIN="${KOTO_BIN:-$(command -v koto 2>/dev/null || true)}"
KOTO_IMAGE="${KOTO_IMAGE:-alpine:3.20}"
REPORT_DIR="${REPORT_DIR:-$PWD}"
STAMP="$(date +%Y%m%d-%H%M%S)"
HOST="$(hostname 2>/dev/null || echo unknown)"
REPORT="${REPORT_DIR%/}/koto-${GROUP}-test-${STAMP}.txt"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/koto-qa.XXXXXX")"

PASS=0
FAIL=0
SKIP=0
TOTAL=0
TEMP_TAG="koto-qa-${STAMP}:latest"
SAVE_FILE="$WORK/roundtrip.tar"

mkdir -p "$REPORT_DIR" || {
    echo "Cannot create report directory: $REPORT_DIR" >&2
    exit 2
}

cleanup() {
    if [[ -n "${KOTO_BIN:-}" && -x "$KOTO_BIN" ]]; then
        # Remove only the unique tag created by this run.
        sudo "$KOTO_BIN" rmi -f "$TEMP_TAG" >/dev/null 2>&1 || true
    fi
    rm -rf "$WORK"
}
trap cleanup EXIT

{
    echo "KOTO RELEASE QUALIFICATION REPORT"
    echo "Date: $(date -Is)"
    echo "Host: $HOST"
    echo "Kernel: $(uname -srmo 2>/dev/null || true)"
    echo "Group: $GROUP"
    echo "Koto binary: ${KOTO_BIN:-NOT FOUND}"
    echo "Base image: $KOTO_IMAGE"
    echo "Report: $REPORT"
    echo "============================================================"
    echo
} | tee "$REPORT"

log() {
    printf '%s\n' "$*" | tee -a "$REPORT"
}

run_test() {
    local id="$1"
    local description="$2"
    shift 2
    local output="$WORK/${id}.log"
    TOTAL=$((TOTAL + 1))

    log "TEST: $id — $description"
    log "CMD: $*"

    if "$@" >"$output" 2>&1; then
        PASS=$((PASS + 1))
        log "RESULT: PASS"
    else
        local rc=$?
        FAIL=$((FAIL + 1))
        log "RESULT: FAIL (exit $rc)"
    fi

    if [[ -s "$output" ]]; then
        sed 's/^/  /' "$output" | tee -a "$REPORT"
    fi
    log ""
}

run_shell_test() {
    local id="$1"
    local description="$2"
    local command_text="$3"
    local output="$WORK/${id}.log"
    TOTAL=$((TOTAL + 1))

    log "TEST: $id — $description"
    log "CMD: $command_text"

    if bash -c "$command_text" >"$output" 2>&1; then
        PASS=$((PASS + 1))
        log "RESULT: PASS"
    else
        local rc=$?
        FAIL=$((FAIL + 1))
        log "RESULT: FAIL (exit $rc)"
    fi

    if [[ -s "$output" ]]; then
        sed 's/^/  /' "$output" | tee -a "$REPORT"
    fi
    log ""
}

skip_test() {
    local id="$1"
    local description="$2"
    TOTAL=$((TOTAL + 1))
    SKIP=$((SKIP + 1))
    log "TEST: $id — $description"
    log "RESULT: SKIP — not automated in this safe first-pass runner"
    log ""
}

need_binary() {
    if [[ -z "$KOTO_BIN" || ! -x "$KOTO_BIN" ]]; then
        log "FATAL: koto binary not found or not executable."
        log "Set KOTO_BIN=/path/to/koto and run again."
        exit 2
    fi
}

need_sudo() {
    if ! sudo -v; then
        log "FATAL: sudo authentication failed."
        exit 2
    fi
}

image_group() {
    log "GROUP: IMAGE MANAGEMENT"
    need_binary
    need_sudo

    run_test IMG-001 "Koto version" sudo "$KOTO_BIN" version
    run_test IMG-002 "List local images" sudo "$KOTO_BIN" images
    run_test IMG-003 "Image command help" sudo "$KOTO_BIN" image --help
    run_test IMG-004 "Inspect base image" sudo "$KOTO_BIN" inspect "$KOTO_IMAGE"
    run_test IMG-005 "Read image history" sudo "$KOTO_BIN" image history "$KOTO_IMAGE"

    # Confirm the base image is present before running a tag/save/load test.
    if ! sudo "$KOTO_BIN" inspect "$KOTO_IMAGE" >"$WORK/base-inspect.log" 2>&1; then
        skip_test IMG-006 "Save/load round-trip (base image unavailable)"
        return
    fi

    run_test IMG-006 "Create unique temporary image tag" \
        sudo "$KOTO_BIN" tag "$KOTO_IMAGE" "$TEMP_TAG"

    if ! sudo "$KOTO_BIN" inspect "$TEMP_TAG" >"$WORK/temp-tag.log" 2>&1; then
        skip_test IMG-007 "Verify temporary tag (tag command did not create it)"
        skip_test IMG-008 "Save temporary image (tag unavailable)"
        skip_test IMG-009 "Remove temporary tag and load archive (tag unavailable)"
        return
    fi

    run_test IMG-007 "Inspect temporary tag" \
        sudo "$KOTO_BIN" inspect "$TEMP_TAG"

    run_test IMG-008 "Save temporary image archive" \
        sudo "$KOTO_BIN" save "$TEMP_TAG" -o "$SAVE_FILE"

    if [[ -s "$SAVE_FILE" ]]; then
        run_shell_test IMG-009 "Verify saved archive is non-empty" \
            "test -s '$SAVE_FILE' && tar -tf '$SAVE_FILE' >/dev/null"
    else
        skip_test IMG-009 "Validate saved archive (archive was not created)"
    fi

    # Remove only the unique temporary tag, then reload the archive.
    run_test IMG-010 "Remove temporary tag before reload" \
        sudo "$KOTO_BIN" rmi -f "$TEMP_TAG"

    if [[ -s "$SAVE_FILE" ]]; then
        run_test IMG-011 "Load saved image archive" \
            sudo "$KOTO_BIN" load "$SAVE_FILE"
        run_test IMG-012 "Inspect restored temporary tag" \
            sudo "$KOTO_BIN" inspect "$TEMP_TAG"
    else
        skip_test IMG-011 "Load saved image archive (no archive)"
        skip_test IMG-012 "Inspect restored image (no archive)"
    fi

    # Cleanup trap removes TEMP_TAG only. Existing base image is untouched.
    run_test IMG-013 "Re-list images after round-trip" sudo "$KOTO_BIN" images

    skip_test IMG-014 "OCI layer metadata and ordering"
    skip_test IMG-015 "Whiteout and opaque-whiteout correctness"
    skip_test IMG-016 "File-level image diff (currently size-only)"
    skip_test IMG-017 "Corrupt archive rejection"
    skip_test IMG-018 "Interrupted pull recovery"
    skip_test IMG-019 "Image pruning safety"
}

preflight_group() {
    log "GROUP: HOST AND BUILD PREFLIGHT"

    run_shell_test SYS-001 "Linux host" "test \"$(uname -s)\" = Linux"
    run_shell_test SYS-002 "KVM device exists" "test -c /dev/kvm"
    run_shell_test SYS-003 "KVM access" "test -r /dev/kvm -a -w /dev/kvm"
    run_shell_test SYS-004 "Firecracker is installed" \
        "command -v firecracker >/dev/null 2>&1"
    run_shell_test SYS-005 "Go is installed" "command -v go >/dev/null 2>&1"

    if command -v firecracker >/dev/null 2>&1; then
        run_test SYS-006 "Firecracker version" firecracker --version
    else
        skip_test SYS-006 "Firecracker version"
    fi

    if command -v go >/dev/null 2>&1 && [[ -f go.mod ]]; then
        run_test QA-001 "Go vet (run from Koto repository)" go vet ./...
        run_test QA-002 "Go unit tests (run from Koto repository)" go test ./...
    else
        skip_test QA-001 "Go vet (not in repository or Go unavailable)"
        skip_test QA-002 "Go unit tests (not in repository or Go unavailable)"
    fi
}

discovery_group() {
    log "GROUP: CLI CAPABILITY DISCOVERY"
    need_binary
    need_sudo

    run_test CLI-001 "Global help" sudo "$KOTO_BIN" --help
    run_test CLI-002 "VM help" sudo "$KOTO_BIN" vm --help
    run_test CLI-003 "Volume help" sudo "$KOTO_BIN" volume --help
    run_test CLI-004 "Network help" sudo "$KOTO_BIN" network --help
    run_test CLI-005 "Image help" sudo "$KOTO_BIN" image --help
    run_test CLI-006 "List VMs" sudo "$KOTO_BIN" ps -a
    run_test CLI-007 "List images" sudo "$KOTO_BIN" images
    run_test CLI-008 "List volumes" sudo "$KOTO_BIN" volume ls
    run_test CLI-009 "List networks" sudo "$KOTO_BIN" network ls
}

volume_group() {
    log "GROUP: VOLUME MANAGEMENT"
    need_binary
    need_sudo

    # Read-only checks only. No existing volume is changed or removed.
    run_test VOL-001 "Volume help" sudo "$KOTO_BIN" volume --help
    run_test VOL-002 "List volumes" sudo "$KOTO_BIN" volume ls
    skip_test VOL-003 "Create a uniquely named disposable volume"
    skip_test VOL-004 "Inspect volume metadata"
    skip_test VOL-005 "Attach volume to disposable VM"
    skip_test VOL-006 "Write/read persistent data"
    skip_test VOL-007 "Detach and reattach volume"
    skip_test VOL-008 "Volume backup and restore"
    skip_test VOL-009 "Volume clone and resize"
    skip_test VOL-010 "Active-volume removal protection"
}

vm_group() {
    log "GROUP: VM LIFECYCLE"
    need_binary
    need_sudo

    run_test VM-001 "VM help" sudo "$KOTO_BIN" vm --help
    run_test VM-002 "List all VMs" sudo "$KOTO_BIN" ps -a
    skip_test VM-003 "Create disposable test VM"
    skip_test VM-004 "Start/stop/restart test VM"
    skip_test VM-005 "Pause/resume test VM"
    skip_test VM-006 "Inspect and verify guest state"
    skip_test VM-007 "Remove disposable test VM"
    skip_test VM-008 "Crash and reboot recovery"
}

network_group() {
    log "GROUP: NETWORKING"
    need_binary
    need_sudo

    run_test NET-001 "Network help" sudo "$KOTO_BIN" network --help
    run_test NET-002 "List networks" sudo "$KOTO_BIN" network ls
    skip_test NET-003 "Create and remove isolated test network"
    skip_test NET-004 "Guest outbound and DNS connectivity"
    skip_test NET-005 "VM-to-VM isolation"
    skip_test NET-006 "TCP and UDP port forwarding"
    skip_test NET-007 "Second-device LAN access"
    skip_test NET-008 "Firewall policy validation"
}

agent_group() {
    log "GROUP: GUEST AGENT AND VSOCK"
    need_binary
    need_sudo

    run_test AGENT-001 "VM inventory before agent tests" sudo "$KOTO_BIN" ps -a
    skip_test AGENT-002 "Guest agent ping"
    skip_test AGENT-003 "Guest command execution"
    skip_test AGENT-004 "Host-to-guest copy"
    skip_test AGENT-005 "Guest-to-host copy"
    skip_test AGENT-006 "Guest statistics"
    skip_test AGENT-007 "RPC timeout and malformed payload"
}

stress_group() {
    log "GROUP: CONCURRENCY AND STRESS"
    need_binary
    need_sudo

    run_test STRESS-001 "Current VM inventory" sudo "$KOTO_BIN" ps -a
    skip_test STRESS-002 "Ten concurrent VM boots"
    skip_test STRESS-003 "Ten unique IP and TAP assignments"
    skip_test STRESS-004 "Concurrent start/stop/restart"
    skip_test STRESS-005 "Concurrent image pulls"
    skip_test STRESS-006 "Concurrent volume creation"
    skip_test STRESS-007 "Post-stress process/interface cleanup"
}

case "$GROUP" in
    preflight)  preflight_group ;;
    discover)   discovery_group ;;
    image)      image_group ;;
    volume)     volume_group ;;
    vm)         vm_group ;;
    network)    network_group ;;
    agent)      agent_group ;;
    stress)     stress_group ;;
    all)
        preflight_group
        discovery_group
        image_group
        volume_group
        vm_group
        network_group
        agent_group
        stress_group
        ;;
    *)
        echo "Usage: $0 {preflight|discover|image|volume|vm|network|agent|stress|all}" >&2
        exit 2
        ;;
esac

{
    echo "============================================================"
    echo "FINAL SUMMARY"
    echo "PASS: $PASS"
    echo "FAIL: $FAIL"
    echo "SKIP: $SKIP"
    echo "TOTAL: $TOTAL"
    if (( FAIL == 0 )); then
        echo "GROUP RESULT: PASS (no executed test failed; skipped tests remain unverified)"
    else
        echo "GROUP RESULT: FAIL"
    fi
    echo "Report file: $REPORT"
    echo "============================================================"
} | tee -a "$REPORT"

echo
echo "Report saved to: $REPORT"
exit "$(( FAIL > 0 ? 1 : 0 ))"
