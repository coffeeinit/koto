#!/usr/bin/env bash
# koto-test-all.sh — run on your Linux/KVM system to test every koto area.
# Usage:  ./scripts/koto-test-all.sh [path-to-koto-binary]
# Env:    KOTO_TEST_PULL=1 (default) pull alpine; KOTO_TEST_BUILDER_PULL=1
#         also pull node/php/python builder bases (large);
#         KOTO_TEST_KEEP=1 keep test VMs/images; KOTO_TEST_TIMEOUT=120
# Output: koto-test-report.txt (all output + exit codes), summary at end.
# Continues on failure. Cleanup of test VMs/volumes/networks on exit.
set -u
KOTO="${1:-$(command -v koto || echo ./bin/koto)}"
REPORT="${KOTO_TEST_REPORT:-koto-test-report.txt}"
TIMEOUT="${KOTO_TEST_TIMEOUT:-120}"
SUFFIX="$$"
VM="koto-test-vm-$SUFFIX"; VM2="koto-test-compose-$SUFFIX"
VOL="koto-test-vol-$SUFFIX"; NET="koto-test-net-$SUFFIX"
WORK="$(mktemp -d /tmp/koto-test.XXXXXX)"
PASS=0; FAIL=0; SKIP=0; FAILED=()
: > "$REPORT"
log() { echo "$*" | tee -a "$REPORT"; }
cleanup() {
  if [ "${KOTO_TEST_KEEP:-0}" != "1" ]; then
    "$KOTO" vm rm -f "$VM" "$VM2" >>"$REPORT" 2>&1 || true
    "$KOTO" volume rm "$VOL" >>"$REPORT" 2>&1 || true
    "$KOTO" network rm "$NET" >>"$REPORT" 2>&1 || true
  fi
  rm -rf "$WORK"
}
trap cleanup EXIT
# run NAME EXPECT(ok|fail|any) CMD...
run() {
  local name="$1" expect="$2"; shift 2
  log ""; log "=== TEST $name: $*"
  timeout "$TIMEOUT" "$@" >>"$REPORT" 2>&1; local rc=$?
  log "--- exit=$rc (expect $expect)"
  if [ "$expect" = any ] || { [ "$expect" = ok ] && [ $rc -eq 0 ]; } || { [ "$expect" = fail ] && [ $rc -ne 0 ]; }; then
    PASS=$((PASS+1)); log "PASS $name"
  else
    FAIL=$((FAIL+1)); FAILED+=("$name"); log "FAIL $name"
  fi
}
skip() { SKIP=$((SKIP+1)); log ""; log "SKIP $1: $2"; }
log "koto test-all $(date -Is) host=$(hostname) kernel=$(uname -r) koto=$KOTO"
[ -e /dev/kvm ] && log "/dev/kvm: present" || log "/dev/kvm: MISSING (VM tests will fail/skip)"
id >>"$REPORT" 2>&1

# --- CLI surface ---
run help ok "$KOTO" --help
run help-build ok "$KOTO" build --help
run version any "$KOTO" version
run version-json any "$KOTO" version --json
run doctor any "$KOTO" doctor
run doctor-json any "$KOTO" doctor --json
run node-detail any "$KOTO" node detail
run node-json any "$KOTO" node detail --json
run info any "$KOTO" info
run bad-command fail "$KOTO" no-such-command-xyz
run bad-flag fail "$KOTO" build --no-such-flag
run builder-removed fail "$KOTO" build --builder railpack "$WORK"

# --- images: pull / list / inspect / df ---
if [ "${KOTO_TEST_PULL:-1}" = "1" ]; then
  run pull-alpine any "$KOTO" pull alpine:3.20
else skip pull-alpine "KOTO_TEST_PULL=0"; fi
run images ok "$KOTO" images
run images-json ok "$KOTO" images --json
run system-df any "$KOTO" system df
run image-inspect any "$KOTO" inspect alpine:3.20

# --- packer fixtures: JS / PHP / Python (own packer only) ---
mkdir -p "$WORK/js" "$WORK/php" "$WORK/py"
cat >"$WORK/js/package.json" <<'EOF'
{"name":"t","scripts":{"start":"node index.js"}}
EOF
echo 'console.log("js ok"); setInterval(()=>{},1000)' >"$WORK/js/index.js"
cat >"$WORK/php/composer.json" <<'EOF'
{"name":"t/t","require":{}}
EOF
mkdir -p "$WORK/php/public"; echo '<?php echo "php ok";' >"$WORK/php/public/index.php"
echo '' >"$WORK/py/requirements.txt"
echo 'print("py ok")' >"$WORK/py/main.py"
if [ "${KOTO_TEST_BUILDER_PULL:-0}" = "1" ]; then
  run pull-node-base any "$KOTO" pull node:22-alpine
  run pull-php-base any "$KOTO" pull php:8.3-cli-alpine
  run pull-python-base any "$KOTO" pull python:3.12-alpine
fi
# Without builder base these fail actionably (recorded, not fatal to script).
run packer-js any "$KOTO" build --builder packer -t "koto-test-js-$SUFFIX:latest" "$WORK/js"
run packer-php any "$KOTO" build --builder packer -t "koto-test-php-$SUFFIX:latest" "$WORK/php"
run packer-python any "$KOTO" build --builder packer -t "koto-test-py-$SUFFIX:latest" "$WORK/py"
run packer-plan-invalid fail "$KOTO" build --plan "$WORK/js/package.json" "$WORK/js"
run dockerfile-unsupported fail sh -c "mkdir -p $WORK/df && printf 'FROM alpine\n' > $WORK/df/Dockerfile && '$KOTO' build $WORK/df"

# --- koto.yml native build ---
mkdir -p "$WORK/yml"
cat >"$WORK/yml/koto.yml" <<'EOF'
name: koto-test-yml
tag: latest
from: alpine:3.20
format: squashfs
cmd: ["/bin/sh","-c","echo yml-ok; sleep 3600"]
EOF
run build-koto-yml any "$KOTO" build -f "$WORK/yml/koto.yml" "$WORK/yml"

# --- VM lifecycle (needs KVM + alpine image) ---
if [ -e /dev/kvm ]; then
  run vm-create any "$KOTO" vm create --name "$VM" alpine:3.20
  run vm-run any "$KOTO" run -d --name "$VM" -p 18080:80 alpine:3.20 /bin/sh -c 'echo hello-from-vm; sleep 3600'
  sleep 3
  run ps any "$KOTO" ps
  run ps-json any "$KOTO" ps --json
  run vm-exec any "$KOTO" exec "$VM" /bin/sh -c 'echo exec-ok; uname -a'
  run vm-logs any "$KOTO" logs "$VM"
  run vm-port any "$KOTO" port "$VM"
  run vm-stats any "$KOTO" stats "$VM"
  run vm-inspect any "$KOTO" inspect "$VM"
  run vm-machine-config any "$KOTO" vm machine-config show "$VM"
  run vm-metrics any "$KOTO" vm metrics "$VM"
  run metrics-json any "$KOTO" vm metrics "$VM" --json
  run snapshot-create any "$KOTO" snapshot create "$VM" "snap-$SUFFIX"
  run snapshot-ls any "$KOTO" snapshot ls
  run vm-stop any "$KOTO" stop "$VM"
  run vm-restart any "$KOTO" vm restart "$VM"
  sleep 2
  run vm-exec-after-restart any "$KOTO" exec "$VM" /bin/sh -c 'echo back-ok'
  run snapshot-restore any "$KOTO" snapshot restore "$VM" "snap-$SUFFIX"
  run vm-rm any "$KOTO" vm rm -f "$VM"
else
  skip vm-lifecycle "no /dev/kvm"
fi

# --- volume / network ---
run volume-create any "$KOTO" volume create "$VOL"
run volume-ls any "$KOTO" volume ls
run volume-inspect any "$KOTO" volume inspect "$VOL"
run network-create any "$KOTO" network create "$NET"
run network-ls any "$KOTO" network ls
run network-inspect any "$KOTO" network inspect "$NET"

# --- compose ---
mkdir -p "$WORK/compose"
cat >"$WORK/compose/compose.yml" <<EOF
services:
  web:
    image: alpine:3.20
    container_name: $VM2
    command: ["/bin/sh","-c","echo compose-ok; sleep 3600"]
EOF
if [ -e /dev/kvm ]; then
  run compose-up any "$KOTO" compose -f "$WORK/compose/compose.yml" up -d
  run compose-ps any "$KOTO" compose -f "$WORK/compose/compose.yml" ps
  run compose-logs any "$KOTO" compose -f "$WORK/compose/compose.yml" logs
  run compose-down any "$KOTO" compose -f "$WORK/compose/compose.yml" down
else skip compose "no /dev/kvm"; fi

# --- registry (local koto-registry if running) ---
run registry-ls any "$KOTO" registry ls
run registry-search any "$KOTO" registry search alpine

log ""; log "================ SUMMARY ================"
log "PASS=$PASS FAIL=$FAIL SKIP=$SKIP"
[ ${#FAILED[@]} -gt 0 ] && log "FAILED: ${FAILED[*]}"
log "Full report: $REPORT"
[ "$FAIL" -eq 0 ]
