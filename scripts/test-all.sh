#!/usr/bin/env bash
# koto test-all — one file, almost every koto command, honest SKIP.
#
# Usage:
#   bash scripts/test-all.sh [--quick|--full] [--only SECTION] [--keep]
#   KOTO_BIN=/path/to/koto bash scripts/test-all.sh --full   (sudo for real VM parts)
#
# --quick (default): no root, no KVM, no network pull. Help for EVERY
#   command in docs/COMMANDS.md, version/doctor/diagnose, every example
#   dry-run/validate, read-only ls/inspect surfaces, CRUD that is safe
#   in a throwaway KOTO_HOME. Real boot parts SKIP with reason.
# --full: quick + real build/run/exec/logs/stats/snapshot/restore/
#   firewall allow+block+audit/compose/apply on this host. Needs root,
#   /dev/kvm, firecracker+jailer, kernel, mksquashfs. Missing = SKIP
#   that section, never fake PASS.
# --only SECTION: help|examples|crud|vm|snapshot|firewall|compose|doctor|misc
# Env: KOTO_BIN, KOTO_TEST_LOG (default ./koto-test-all.log),
#      KOTO_TEST_PREFIX (default koto-test-$$), KOTO_TEST_TIMEOUT (s, 120)
#
# Safety: only resources named $PREFIX* are created/removed. Cleanup
# trap removes only those. Idempotent: rerun reuses/removes leftovers
# with the same prefix. Destructive/remote/central/hardware commands
# are help-tested + SKIP-listed with reason, never executed blind.
set -u

MODE=quick; ONLY=""; KEEP=0
while [ $# -gt 0 ]; do
  case "$1" in
    --quick) MODE=quick ;;
    --full) MODE=full ;;
    --only) ONLY="${2:-}"; shift ;;
    --only=*) ONLY="${1#--only=}" ;;
    --keep) KEEP=1 ;;
    -h|--help) sed -n '2,24p' "$0"; exit 0 ;;
    *) echo "unknown arg: $1 (want --quick|--full|--only SECTION|--keep)" >&2; exit 2 ;;
  esac
  shift
done

SD="$(cd "$(dirname "$0")" && pwd)"; if [ -f "$SD/docs/COMMANDS.md" ]; then ROOT="$SD"; else ROOT="$(cd "$SD/.." && pwd)"; fi
cd "$ROOT" || exit 2
KOTO="${KOTO_BIN:-}"
if [ -z "$KOTO" ]; then
  for c in ./koto ./bin/koto "$(command -v koto 2>/dev/null || true)"; do
    [ -n "$c" ] && [ -x "$c" ] && KOTO="$c" && break
  done
fi
[ -n "$KOTO" ] && [ -x "$KOTO" ] || { echo "koto binary not found: build first: go build -o koto ./cmd/koto  (or KOTO_BIN=...)" >&2; exit 2; }
case "$KOTO" in /*) ;; *) KOTO="$ROOT/${KOTO#./}" ;; esac

LOG="${KOTO_TEST_LOG:-$ROOT/koto-test-all.log}"
PREFIX="${KOTO_TEST_PREFIX:-koto-test-$$}"
TIMEOUT="${KOTO_TEST_TIMEOUT:-120}"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/koto-test-all.XXXXXX")"
PASS=0; FAIL=0; SKIP=0; FAILED=(); SKIPPED=()
: > "$LOG"
log() { echo "$*" | tee -a "$LOG"; }
section() { log ""; log "######## $* ########"; }
want() { [ -z "$ONLY" ] || [ "$ONLY" = "$1" ]; }

# run NAME EXPECT(ok|fail|any) CMD...   (output -> log, tail shown on fail)
run() {
  local name="$1" expect="$2"; shift 2
  local out="$WORK/out" rc
  log ""; log "=== $name: $*"
  if command -v timeout >/dev/null 2>&1; then
    timeout "$TIMEOUT" "$@" >"$out" 2>&1; rc=$?
  else
    "$@" >"$out" 2>&1; rc=$?
  fi
  cat "$out" >> "$LOG"
  if { [ "$expect" = ok ] && [ $rc -eq 0 ]; } || { [ "$expect" = fail ] && [ $rc -ne 0 ]; } || [ "$expect" = any ]; then
    PASS=$((PASS+1)); log "PASS $name (exit=$rc)"
  else
    FAIL=$((FAIL+1)); FAILED+=("$name"); log "FAIL $name (exit=$rc expect $expect)"; tail -20 "$out"
  fi
  LAST_OUT="$out"; LAST_RC=$rc
}
skip() { SKIP=$((SKIP+1)); SKIPPED+=("$1: $2"); log "SKIP $1: $2"; }
# grep-check the last run output
check_grep() { # NAME PATTERN
  if grep -Eqi "$2" "$LAST_OUT"; then PASS=$((PASS+1)); log "PASS $1"
  else FAIL=$((FAIL+1)); FAILED+=("$1"); log "FAIL $1 (pattern not found: $2)"; tail -20 "$LAST_OUT"; fi
}

HAVE_KVM=0; [ -e /dev/kvm ] && [ -r /dev/kvm ] && [ -w /dev/kvm ] && HAVE_KVM=1
HAVE_ROOT=0; [ "$(id -u)" = 0 ] && HAVE_ROOT=1
HAVE_FC=0; command -v firecracker >/dev/null 2>&1 && HAVE_FC=1
REAL=0
if [ "$MODE" = full ] && [ $HAVE_KVM = 1 ] && [ $HAVE_ROOT = 1 ] && [ $HAVE_FC = 1 ]; then REAL=1; fi
real_gate() { # SECTION-NAME -> 0 if real parts may run
  if [ $REAL = 1 ]; then return 0; fi
  local why=""
  [ "$MODE" != full ] && why="quick mode (use --full)"
  [ $HAVE_KVM = 0 ] && why="${why:+$why; }no /dev/kvm rw"
  [ $HAVE_ROOT = 0 ] && why="${why:+$why; }not root (sudo)"
  [ $HAVE_FC = 0 ] && why="${why:+$why; }firecracker not on PATH"
  skip "$1-real" "$why"
  return 1
}

cleanup() {
  if [ $KEEP = 0 ]; then
    # Only $PREFIX resources, ever.
    "$KOTO" ps -a --json 2>/dev/null | grep -o "\"[^\"]*$PREFIX[^\"]*\"" | tr -d '"' | sort -u | while read -r vm; do
      case "$vm" in *"$PREFIX"*) "$KOTO" rm -f "$vm" >>"$LOG" 2>&1 || true ;; esac
    done
    "$KOTO" volume rm -f "$PREFIX-vol" >>"$LOG" 2>&1 || true
    "$KOTO" network rm -f "$PREFIX-net" >>"$LOG" 2>&1 || true
    "$KOTO" image rm -f "$PREFIX-img:latest" "$PREFIX-img2:latest" >>"$LOG" 2>&1 || true
  fi
  rm -rf "$WORK"
}
trap cleanup EXIT

log "koto test-all mode=$MODE only=${ONLY:-all} prefix=$PREFIX koto=$KOTO"
log "host=$(hostname) kernel=$(uname -r) kvm=$HAVE_KVM root=$HAVE_ROOT firecracker=$HAVE_FC real=$REAL log=$LOG"

# ---------------------------------------------------------------- help
if want help; then
  section "help/version: every command in docs/COMMANDS.md"
  run version ok "$KOTO" version
  run version-json any "$KOTO" version --json
  run help-root ok "$KOTO" --help
  run bad-command fail "$KOTO" no-such-command-xyz
  TOTAL=0; HELP_OK=0; HELP_FAIL=0
  if [ -f docs/COMMANDS.md ]; then
    while read -r cmd; do
      [ -n "$cmd" ] || continue
      TOTAL=$((TOTAL+1))
      # shellcheck disable=SC2086
      if timeout 10 $KOTO $cmd --help >>"$LOG" 2>&1; then
        HELP_OK=$((HELP_OK+1))
      else
        HELP_FAIL=$((HELP_FAIL+1)); FAILED+=("help:$cmd"); log "FAIL help: koto $cmd --help"
      fi
    done <<EOF
$(sed -n 's/^| `koto \([^`]*\)`.*/\1/p' docs/COMMANDS.md)
EOF
    log "command inventory: total=$TOTAL help-ok=$HELP_OK help-fail=$HELP_FAIL"
    if [ $HELP_FAIL -eq 0 ] && [ $TOTAL -gt 100 ]; then
      PASS=$((PASS+1)); log "PASS help-inventory ($HELP_OK/$TOTAL)"
    else
      FAIL=$((FAIL+1)); log "FAIL help-inventory ($HELP_OK/$TOTAL)"
    fi
  else
    skip help-inventory "docs/COMMANDS.md not found (run from repo)"
  fi
  # Executed-never list: help-covered above, real run needs a reason.
  for c in "agent join (central/remote)" "central (remote server)" \
           "image pull/push (registry network)" "vm passthrough (hardware)" \
           "system prune (destructive)" "host install (destructive)"; do
    skip "exec:$c" "help-tested only; not executed blind"
  done
fi

# -------------------------------------------------------------- doctor
if want doctor; then
  section "doctor/diagnose/info"
  run doctor any "$KOTO" doctor
  check_grep doctor-output "kvm|firewall|ip_forward"
  run doctor-json any "$KOTO" doctor --json
  check_grep doctor-json-shape '"checks"'
  run diagnose any "$KOTO" diagnose
  run diagnose-json any "$KOTO" diagnose --json
  run info any "$KOTO" info
  run node-detail any "$KOTO" node detail
  run host-capacity any "$KOTO" host capacity
fi

# ------------------------------------------------------------ examples
if want examples; then
  section "examples: dry-run/validate every example"
  for d in examples/*/; do
    name="$(basename "$d")"
    if [ -f "$d/firecracker.yml" ]; then
      run "example-$name-apply-dry" any "$KOTO" apply -f "$d/firecracker.yml" --dry-run
    else
      skip "example-$name" "no firecracker.yml"
    fi
    if grep -rq 'cpu_template: C3\|cpu_template: T2' "$d" 2>/dev/null; then
      FAIL=$((FAIL+1)); FAILED+=("example-$name-cpu-template")
      log "FAIL example-$name-cpu-template (host-dependent template in example)"
    fi
  done
  for d in examples/ai-agents/*/; do
    [ -d "$d" ] || continue
    ls "$d" >>"$LOG" 2>&1 || true
  done
  log "ai-agents profiles listed in log (build in --full firewall section)"
  if real_gate examples-build; then
    for ex in ai-agent scratch-static distroless-static simple-python-sandbox; do
      rm -rf "$WORK/ex-$ex"; cp -r "examples/$ex" "$WORK/ex-$ex"
      if [ -d "$WORK/ex-$ex/app-src" ] && [ ! -f "$WORK/ex-$ex/app" ]; then
        (cd "$WORK/ex-$ex" && CGO_ENABLED=0 go build -o app ./app-src) >>"$LOG" 2>&1 || log "WARN compile app-src $ex failed (see log)"
      fi
      run "example-$ex-build" ok "$KOTO" build -f "$WORK/ex-$ex/firecracker-build.yml" -t "$PREFIX-$ex:latest" "$WORK/ex-$ex"
    done
  fi
fi

# ---------------------------------------------------------------- crud
if want crud; then
  section "CRUD image/vm/network/volume (throwaway KOTO_HOME where safe)"
  export KOTO_HOME_QUICK="$WORK/koto-home"; mkdir -p "$KOTO_HOME_QUICK"
  # Read-only surfaces against real state (no mutation).
  run ps ok "$KOTO" ps
  run ps-json ok "$KOTO" ps --json
  run ps-all ok "$KOTO" ps -a
  run images ok "$KOTO" images
  run images-json ok "$KOTO" images --json
  run network-ls ok "$KOTO" network ls
  run network-ls-json any "$KOTO" network ls --json
  run volume-ls ok "$KOTO" volume ls
  run snapshot-ls any "$KOTO" snapshot ls
  run checkpoint-ls any "$KOTO" checkpoint ls
  run system-df any "$KOTO" system df
  run network-audit-json ok "$KOTO" network audit --json
  # Mutating CRUD only in full/root, only $PREFIX names.
  if real_gate crud-mutate; then
    run volume-create ok "$KOTO" volume create "$PREFIX-vol"
    run volume-inspect ok "$KOTO" volume inspect "$PREFIX-vol"
    run network-create ok "$KOTO" network create "$PREFIX-net" --subnet 10.99.0.0/24
    run network-inspect ok "$KOTO" network inspect "$PREFIX-net"
    rm -rf "$WORK/ex-img"; cp -r examples/scratch-static "$WORK/ex-img"
    [ -f "$WORK/ex-img/app" ] || (cd "$WORK/ex-img" && CGO_ENABLED=0 go build -o app ./app-src) >>"$LOG" 2>&1
    run image-build-scratch ok "$KOTO" build -f "$WORK/ex-img/firecracker-build.yml" -t "$PREFIX-img:latest" "$WORK/ex-img"
    run image-inspect ok "$KOTO" image inspect "$PREFIX-img:latest"
    run image-tag ok "$KOTO" image tag "$PREFIX-img:latest" "$PREFIX-img2:latest"
    run image-history any "$KOTO" image history "$PREFIX-img:latest"
    run image-verify any "$KOTO" image verify "$PREFIX-img:latest"
    run image-rm2 ok "$KOTO" image rm -f "$PREFIX-img2:latest"
    run network-rm ok "$KOTO" network rm -f "$PREFIX-net"
    run volume-rm ok "$KOTO" volume rm -f "$PREFIX-vol"
  fi
fi

# ------------------------------------------------------------------ vm
VM=""; SNAP_OK=0
if want vm; then
  section "VM run/exec/logs/ps/inspect/stats/stop/rm"
  if real_gate vm; then
    run vm-build-py ok "$KOTO" build -f examples/simple-python-sandbox/firecracker-build.yml -t "$PREFIX-py:latest" examples/simple-python-sandbox
    # Unique published port, name captured from detached run stdout.
    sed "s/127.0.0.1:[0-9]*:8080/127.0.0.1:18099:8080/" examples/simple-python-sandbox/firecracker.yml > "$WORK/fw.yml"
    run vm-run ok "$KOTO" run -d -f "$WORK/fw.yml"
    VM="$(tail -1 "$LAST_OUT" | tr -d ' \r')"
    log "vm=$VM"
    sleep 3
    run vm-ps ok "$KOTO" ps
    run vm-inspect ok "$KOTO" inspect "$VM"
    check_grep vm-inspect-networking "networking|allowlist"
    run vm-exec ok "$KOTO" exec "$VM" python3 -c "print('exec-ok')"
    check_grep vm-exec-output "exec-ok"
    run vm-logs any "$KOTO" logs "$VM"
    run vm-stats any "$KOTO" stats "$VM"
    run vm-top any "$KOTO" top "$VM"
    run vm-port-ls any "$KOTO" port ls "$VM"
    pub_ok=0; for i in $(seq 1 20); do curl -fsS --max-time 3 http://127.0.0.1:18099/ >"$WORK/pub.out" 2>>"$LOG" && { pub_ok=1; break; }; sleep 1; done
    if [ $pub_ok = 1 ]; then PASS=$((PASS+1)); log "PASS vm-published-http (retry $i)"; else FAIL=$((FAIL+1)); FAILED+=("vm-published-http"); log "FAIL vm-published-http after 20s"; { ss -ltnp 2>/dev/null | grep 18099; "$KOTO" port ls "$VM"; } >>"$LOG" 2>&1; fi
  fi
fi

# ------------------------------------------------------------ snapshot
if want snapshot; then
  section "snapshot create/ls/restore/recover + checkpoint"
  if real_gate snapshot; then
    [ -n "$VM" ] || VM="$("$KOTO" ps --json 2>/dev/null | grep -o 'py-sandbox-[a-z0-9]*' | head -1)"
    if [ -n "$VM" ]; then
      run snapshot-create ok "$KOTO" snapshot create "$VM" --label "$PREFIX-snap" && SNAP_OK=1
      run snapshot-ls2 ok "$KOTO" snapshot ls "$VM"
      run snapshot-inspect ok "$KOTO" snapshot inspect "$VM/$PREFIX-snap"
      run checkpoint-create ok "$KOTO" checkpoint create "$VM" --label "$PREFIX-ckpt"
      run checkpoint-ls2 ok "$KOTO" checkpoint ls "$VM"
      log "snapshot restore/recover runs in misc section (needs stopped VM, after firewall)"
    else
      skip snapshot "no running test VM (run --only vm first / --full)"
    fi
  fi
fi

# ------------------------------------------------------------ firewall
if want firewall; then
  section "firewall allow/block/audit (allowlist 1.1.1.1:443 only)"
  run firewall-audit-before ok "$KOTO" network audit --json
  if real_gate firewall; then
    [ -n "$VM" ] || VM="$("$KOTO" ps --json 2>/dev/null | grep -o 'py-sandbox-[a-z0-9]*' | head -1)"
    if [ -n "$VM" ]; then
      run fw-allowed-1.1.1.1 ok "$KOTO" exec "$VM" python3 -c "import urllib.request,urllib.error;op=urllib.request.build_opener(type('N',(urllib.request.HTTPRedirectHandler,),{'redirect_request':lambda s,*a,**k:None}));code=0
try:
 code=op.open('https://1.1.1.1',timeout=8).status
except urllib.error.HTTPError as e:
 code=e.code
print(code);raise SystemExit(0 if code in (200,301,302) else 1)"
      run fw-blocked-example fail "$KOTO" exec "$VM" python3 -c "import urllib.request;print(urllib.request.urlopen('https://example.com',timeout=5).status)"
      run fw-blocked-metadata fail "$KOTO" exec "$VM" python3 -c "import urllib.request;print(urllib.request.urlopen('http://169.254.169.254/latest/meta-data/',timeout=5).status)"
      run fw-blocked-dns fail "$KOTO" exec "$VM" python3 -c "import socket;print(socket.gethostbyname('evil.com'))"
      sleep 2; run fw-audit-after ok "$KOTO" network audit --json
      check_grep fw-audit-has-deny "deny|DENY"
      run fw-allow-list any "$KOTO" network firewall allow list "$VM" --json
      run fw-doctor-forward any "$KOTO" doctor
      check_grep fw-forward-rule "DOCKER-USER|FORWARD|ip_forward"
    else
      skip firewall-live "no running test VM"
    fi
  fi
fi

# ------------------------------------------------------------- compose
if want compose; then
  section "compose/apply"
  run apply-dry-full any "$KOTO" apply -f examples/full/firecracker.yml --dry-run
  run compose-config any "$KOTO" compose config -f examples/full/firecracker.yml
  run compose-ps any "$KOTO" compose ps -f examples/full/firecracker.yml
  if real_gate compose-up; then
    skip compose-up-full "full shop stack is heavy/stateful; apply manually: sudo koto apply -f examples/full/firecracker.yml && koto ps"
  fi
fi

# ---------------------------------------------------------------- misc
if want misc; then
  section "misc surfaces"
  run completion-bash any "$KOTO" completion bash
  run metrics any "$KOTO" metrics
  run events any "$KOTO" events --help
  run security-check any "$KOTO" security check
  run config-show any "$KOTO" config show
  if [ -n "$VM" ] && [ $REAL = 1 ] && [ "${SNAP_OK:-0}" = 1 ]; then
    run snapshot-stop ok "$KOTO" stop "$VM"; sleep 2
    run snapshot-restore ok "$KOTO" snapshot restore "$VM" --label "$PREFIX-snap"; sleep 3
    run snapshot-recover-exec ok "$KOTO" exec "$VM" python3 -c "print('recover-ok')"
    check_grep snapshot-recover-output "recover-ok"
    run snapshot-rm ok "$KOTO" snapshot rm "$VM" --label "$PREFIX-snap" -f
    run checkpoint-rm ok "$KOTO" snapshot rm "$VM" --label "$PREFIX-ckpt" -f
  fi
  if [ -n "$VM" ] && [ $REAL = 1 ]; then
    run vm-stop any "$KOTO" stop "$VM"
    run vm-rm ok "$KOTO" rm -f "$VM"
  fi
fi

section "SUMMARY"
log "PASS=$PASS FAIL=$FAIL SKIP=$SKIP mode=$MODE log=$LOG"
[ ${#FAILED[@]} -gt 0 ] && log "failed: ${FAILED[*]}"
[ ${#SKIPPED[@]} -gt 0 ] && printf 'skipped: %s\n' "${SKIPPED[@]}" | tee -a "$LOG"
[ $FAIL -eq 0 ]

