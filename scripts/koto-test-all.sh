#!/usr/bin/env bash
# koto-test-all.sh v2 — strict full-system test for your Linux/KVM host.
# Usage:  ./scripts/koto-test-all.sh [path-to-koto-binary]
# Env:    KOTO_TEST_PULL=1 (default) pull alpine + nginx
#         KOTO_TEST_BUILDER_PULL=1 (default) pull node/php/python packer bases
#         KOTO_TEST_KEEP=1 keep test VMs/images; KOTO_TEST_TIMEOUT=180 per test
# Output: koto-test-report.txt + PASS/FAIL/SKIP summary table at end.
# Strict: core workflow failures show FAIL. Continues on failure.
set -u
KOTO="${1:-$(command -v koto || echo ./bin/koto)}"
REPORT="${KOTO_TEST_REPORT:-koto-test-report.txt}"
TIMEOUT="${KOTO_TEST_TIMEOUT:-180}"
SUFFIX="$$"
VM="koto-test-vm-$SUFFIX"; VM2="koto-test-compose-$SUFFIX"; VM3="koto-test-run-$SUFFIX"
VOL="koto-test-vol-$SUFFIX"; NET="koto-test-net-$SUFFIX"
WORK="$(mktemp -d /tmp/koto-test.XXXXXX)"
PASS=0; FAIL=0; SKIP=0; FAILED=(); RESULTS=()
: > "$REPORT"
log() { echo "$*" | tee -a "$REPORT"; }
section() { log ""; log "######## $* ########"; }
cleanup() {
  if [ "${KOTO_TEST_KEEP:-0}" != "1" ]; then
    "$KOTO" vm rm -f "$VM" "$VM2" "$VM3" >>"$REPORT" 2>&1 || true
    "$KOTO" volume rm -f "$VOL" >>"$REPORT" 2>&1 || true
    "$KOTO" network rm -f "$NET" >>"$REPORT" 2>&1 || true
  fi
  rm -rf "$WORK"
}
trap cleanup EXIT
# run NAME EXPECT(ok|fail) [--timeout SECS] CMD...
run() {
  local name="$1" expect="$2"; shift 2
  local t="$TIMEOUT"
  if [ "${1:-}" = "--timeout" ]; then t="$2"; shift 2; fi
  log ""; log "=== TEST $name (timeout ${t}s): $*"
  # timeout(1) cannot exec bash functions (wait_running/exec_retry):
  # run those in-process; they have their own internal deadlines.
  local rc
  if declare -F "$1" >/dev/null; then
    "$@" >>"$REPORT" 2>&1; rc=$?
  else
    timeout "$t" "$@" >>"$REPORT" 2>&1; rc=$?
  fi
  log "--- exit=$rc (expect $expect)"
  if { [ "$expect" = ok ] && [ $rc -eq 0 ]; } || { [ "$expect" = fail ] && [ $rc -ne 0 ]; }; then
    PASS=$((PASS+1)); RESULTS+=("PASS  $name"); log "PASS $name"
  else
    FAIL=$((FAIL+1)); FAILED+=("$name"); RESULTS+=("FAIL  $name (exit=$rc)"); log "FAIL $name"
  fi
}
skip() { SKIP=$((SKIP+1)); RESULTS+=("SKIP  $1"); log ""; log "SKIP $1: $2"; }
wait_running() {
  local name="$1" i
  for i in $(seq 1 60); do
    if "$KOTO" inspect "$name" 2>/dev/null | grep -q '"State": "running"'; then
      log "vm $name running after ${i}s"; return 0
    fi
    sleep 1
  done
  log "vm $name NOT running after 60s"; "$KOTO" inspect "$name" >>"$REPORT" 2>&1 || true
  "$KOTO" logs "$name" >>"$REPORT" 2>&1 || true
  return 1
}
exec_retry() {
  local name="$1"; shift; local i
  for i in $(seq 1 30); do
    if timeout 15 "$KOTO" exec "$name" "$@" >>"$REPORT" 2>&1; then
      log "exec ok on $name (try $i)"; return 0
    fi
    sleep 2
  done
  log "exec FAILED on $name after 30 tries"; return 1
}
log "koto test-all v2 $(date -Is) host=$(hostname) kernel=$(uname -r) koto=$KOTO"
[ -e /dev/kvm ] && log "/dev/kvm: present" || log "/dev/kvm: MISSING (VM tests will fail/skip)"
id >>"$REPORT" 2>&1

section "CLI surface"
run help ok "$KOTO" --help
run help-build ok "$KOTO" build --help
run version ok "$KOTO" version
run version-json ok "$KOTO" version --json
run doctor ok "$KOTO" doctor
run doctor-json ok "$KOTO" doctor --json
run node-detail ok "$KOTO" node detail
run node-json ok "$KOTO" node detail --json
run info ok "$KOTO" info
run bad-command fail "$KOTO" no-such-command-xyz
run bad-flag fail "$KOTO" build --no-such-flag
run builder-removed fail "$KOTO" build --builder railpack "$WORK"

section "Images: pull / list / inspect / df"
if [ "${KOTO_TEST_PULL:-1}" = "1" ]; then
  run pull-alpine ok --timeout 300 "$KOTO" pull alpine:3.20
  run pull-nginx ok --timeout 300 "$KOTO" pull nginx:alpine
else skip pull "KOTO_TEST_PULL=0"; fi
run images ok "$KOTO" images
run images-json ok "$KOTO" images --json
run system-df ok "$KOTO" system df
run image-inspect ok "$KOTO" inspect alpine:3.20

section "Packer: JS / PHP / Python (own packer only)"
mkdir -p "$WORK/js" "$WORK/php/public" "$WORK/py"
cat >"$WORK/js/package.json" <<'EOF'
{"name":"t","scripts":{"start":"node index.js"}}
EOF
echo 'console.log("js ok"); setInterval(()=>{},1000)' >"$WORK/js/index.js"
cat >"$WORK/php/composer.json" <<'EOF'
{"name":"t/t","require":{}}
EOF
echo '<?php echo "php ok";' >"$WORK/php/public/index.php"
echo '' >"$WORK/py/requirements.txt"
echo 'print("py ok")' >"$WORK/py/main.py"
if [ "${KOTO_TEST_BUILDER_PULL:-1}" = "1" ]; then
  run pull-node-base ok --timeout 600 "$KOTO" pull node:22-alpine
  run pull-php-base ok --timeout 600 "$KOTO" pull php:8.3-cli-alpine
  run pull-python-base ok --timeout 600 "$KOTO" pull python:3.12-alpine
  PACKER_EXPECT=ok
else PACKER_EXPECT=fail; log "packer bases not pulled: packer builds expected to fail actionably"; fi
run packer-js $PACKER_EXPECT --timeout 600 "$KOTO" build --builder packer -t "koto-test-js-$SUFFIX:latest" "$WORK/js"
run packer-php $PACKER_EXPECT --timeout 600 "$KOTO" build --builder packer -t "koto-test-php-$SUFFIX:latest" "$WORK/php"
run packer-python $PACKER_EXPECT --timeout 600 "$KOTO" build --builder packer -t "koto-test-py-$SUFFIX:latest" "$WORK/py"
run packer-plan-invalid fail "$KOTO" build --plan "$WORK/js/package.json" "$WORK/js"
run dockerfile-unsupported fail sh -c "mkdir -p $WORK/df && printf 'FROM alpine\n' > $WORK/df/Dockerfile && '$KOTO' build $WORK/df"

section "koto.yml native build"
mkdir -p "$WORK/yml"
cat >"$WORK/yml/koto.yml" <<'EOF'
name: koto-test-yml
tag: latest
from: alpine:3.20
format: squashfs
cmd: ["/bin/sh","-c","echo yml-ok; sleep 3600"]
EOF
run build-koto-yml ok --timeout 300 "$KOTO" build -f "$WORK/yml/koto.yml" "$WORK/yml"

section "VM lifecycle (KVM)"
if [ -e /dev/kvm ]; then
  run vm-create ok "$KOTO" vm create --name "$VM" alpine:3.20
  run vm-start ok --timeout 120 "$KOTO" start "$VM"
  run vm-wait-running ok wait_running "$VM"
  run vm-run-nginx ok --timeout 120 "$KOTO" run -d --name "$VM3" -p 18080:80 nginx:alpine
  run vm-run-wait ok wait_running "$VM3"
  run ps ok "$KOTO" ps
  run ps-json ok "$KOTO" ps --json
  run vm-exec ok exec_retry "$VM" /bin/sh -c 'echo exec-ok; uname -a'
  run vm-logs ok "$KOTO" logs "$VM"
  run vm-port ok "$KOTO" port "$VM3"
  run http-port-check ok --timeout 120 sh -c 'for i in $(seq 1 30); do curl -fsS -m 3 http://127.0.0.1:18080/ && exit 0; sleep 2; done; echo "curl 127.0.0.1:18080 failed, diagnostics:"; ss -tlnp 2>/dev/null | grep -E "18080|:80 " || true; sudo nft list ruleset 2>/dev/null | grep -B2 -A2 18080 || nft list ruleset 2>/dev/null | grep -B2 -A2 18080 || true; cat /proc/sys/net/ipv4/conf/kotobr0/route_localnet 2>/dev/null || true; echo "--- nginx VM logs tail ---"; '"$KOTO"' logs '"$VM3"' 2>&1 | tail -40; echo "--- guest net ---"; '"$KOTO"' exec '"$VM3"' /bin/sh -c "ip addr; ip route; ss -tlnp 2>/dev/null || netstat -tlnp 2>/dev/null || cat /proc/net/tcp; ps aux 2>/dev/null || ps" 2>&1 | tail -40; exit 1'
  run http-guest-ip ok --timeout 60 sh -c "ip=\$(\"$KOTO\" inspect \"$VM3\" | grep -o '\"GuestIP\": \"[^\"]*\"' | head -1 | cut -d'\"' -f4); echo guest=\$ip; out=\$(curl -fsS -m 5 http://\$ip/) || exit 1; printf '%s\n' \"\$out\" | head -3"
  run vm-stats ok "$KOTO" stats "$VM"
  run vm-inspect ok "$KOTO" inspect "$VM"
  run vm-machine-config ok "$KOTO" vm machine-config show "$VM"
  run vm-metrics ok "$KOTO" vm metrics "$VM"
  run metrics-json ok "$KOTO" vm metrics "$VM" --json
  run snapshot-create ok --timeout 300 "$KOTO" snapshot create "$VM" --label "snap-$SUFFIX"
  run snapshot-ls ok "$KOTO" snapshot ls
  run vm-stop ok --timeout 120 "$KOTO" stop "$VM"
  run snapshot-restore ok --timeout 300 "$KOTO" snapshot restore "$VM" --label "snap-$SUFFIX"
  run vm-wait-after-restore ok wait_running "$VM"
  run vm-exec-after-restore ok exec_retry "$VM" /bin/sh -c 'echo restore-ok'
  run vm-restart ok --timeout 180 "$KOTO" vm restart "$VM"
  run vm-wait-after-restart ok wait_running "$VM"
  run vm-exec-after-restart ok exec_retry "$VM" /bin/sh -c 'echo back-ok'
  run vm-rm ok "$KOTO" vm rm -f "$VM"
  run vm-run-rm ok "$KOTO" vm rm -f "$VM3"
else
  skip vm-lifecycle "no /dev/kvm"
fi

section "Volume / network"
run volume-create ok "$KOTO" volume create "$VOL"
run volume-ls ok "$KOTO" volume ls
run volume-inspect ok "$KOTO" volume inspect "$VOL"
run volume-rm ok "$KOTO" volume rm -f "$VOL"
run network-create ok "$KOTO" network create "$NET" --subnet 10.99.0.0/24
run network-ls ok "$KOTO" network ls
run network-inspect ok "$KOTO" network inspect "$NET"
run network-rm ok "$KOTO" network rm -f "$NET"

section "Compose"
mkdir -p "$WORK/compose"
cat >"$WORK/compose/compose.yml" <<EOF
services:
  web:
    image: alpine:3.20
    container_name: $VM2
    command: ["/bin/sh","-c","echo compose-ok; sleep 3600"]
EOF
if [ -e /dev/kvm ]; then
  run compose-up ok --timeout 180 "$KOTO" compose -f "$WORK/compose/compose.yml" up -d
  run compose-wait ok wait_running "$VM2"
  run compose-ps ok "$KOTO" compose -f "$WORK/compose/compose.yml" ps
  run compose-logs ok "$KOTO" compose -f "$WORK/compose/compose.yml" logs
  run compose-down ok --timeout 120 "$KOTO" compose -f "$WORK/compose/compose.yml" down
else skip compose "no /dev/kvm"; fi

section "Registry (optional)"
run registry-ls ok "$KOTO" registry ls
if curl -fsS -m 3 http://localhost:5000/v2/ >/dev/null 2>&1; then
  run registry-search ok "$KOTO" registry search alpine
else
  skip registry-search "koto-registry not running on localhost:5000"
fi

section "SUMMARY"
printf '%s\n' "${RESULTS[@]}" | tee -a "$REPORT"
log ""
log "PASS=$PASS FAIL=$FAIL SKIP=$SKIP"
if [ ${#FAILED[@]} -gt 0 ]; then log "FAILED TESTS: ${FAILED[*]}"; fi
log "Full report: $REPORT"
[ "$FAIL" -eq 0 ]
