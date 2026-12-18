#!/usr/bin/env bash
# CLI surface smoke for koto v1: no KVM/root needed.
# Usage: bash scripts/v1-smoke.sh [path-to-koto]
set -u
KOTO="${1:-bin/koto}"
export KOTO_HOME="$(mktemp -d)/koto-home"
fail=0
check() { # name expected_exit -- args...
  local name="$1" want="$2"; shift 3
  "$KOTO" "$@" >/tmp/koto-smoke.out 2>&1
  local got=$?
  if [ "$got" -ne "$want" ]; then
    echo "FAIL $name: exit $got want $want -- $KOTO $*"; sed -n '1,5p' /tmp/koto-smoke.out; fail=1
  else
    echo "ok   $name (exit $got)"
  fi
}
check version 0 -- version
check help 0 -- --help
for g in vm image network volume snapshot jailer agent system registry kernel port compose; do
  check "help-$g" 0 -- help "$g"
done
"$KOTO" doctor >/tmp/koto-smoke.out 2>&1; d=$?; if [ "$d" -eq 0 ] || [ "$d" -eq 4 ]; then echo "ok   doctor (exit $d)"; else echo "FAIL doctor exit $d"; fail=1; fi
check ps 0 -- ps
check vm-ls 0 -- vm ls
check images 0 -- images
check network-ls 0 -- network ls
check network-dns 0 -- network dns
check volume-ls 0 -- volume ls
check snapshot-ls 0 -- snapshot ls
check unknown-command 2 -- frobnicate
check vm-health-usage 2 -- vm health
check mmds-version-usage 2 -- vm mmds version set ghost v9
check metrics-flush-usage 2 -- vm metrics flush
check firewall-usage 2 -- network firewall add
exit $fail
