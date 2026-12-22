#!/usr/bin/env bash
# koto-test-all.sh v2 — strict full-system test for your Linux/KVM host.
# Usage:  ./scripts/koto-test-all.sh [path-to-koto-binary]
# Env:    KOTO_TEST_PULL=1 (default) pull alpine + nginx
#         KOTO_TEST_BUILDER_PULL=1 (default) pull node/php/python packer bases
#         KOTO_TEST_KEEP=1 keep test VMs/images; KOTO_TEST_TIMEOUT=180 per test
#         KOTO_TEST_GITHUB=1 (default) build github.com/coffeeinit/tensemi
#         KOTO_TEST_DB=1 (default) PostgreSQL/MariaDB/SQLite persistence matrix
#         KOTO_TEST_LARAVEL=1 build github.com/laravel/laravel via packer
#         KOTO_TEST_FLASK=1 build github.com/render-examples/flask-hello-world
#           (ext4-inside, squashfs-overlay, squashfs+ext4-volume,
#            ext4+ext4-volume; write, restart, rm+recreate verify)
# Output: koto-test-report.txt (per-test output capped, KOTO_TEST_OUTPUT_LINES=60 default, 0=all) + summary.
# Strict: core workflow failures show FAIL. Continues on failure.
set -u
KOTO="${1:-$(command -v koto || echo ./bin/koto)}"
# Absolute path: tests cd into temp dirs (cli-init), relative ./bin/koto breaks.
case "$KOTO" in /*) ;; *) KOTO="$(cd "$(dirname "$KOTO")" && pwd)/$(basename "$KOTO")";; esac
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
  local rc out="$WORK/.test-out"
  if declare -F "$1" >/dev/null; then
    "$@" >"$out" 2>&1; rc=$?
  else
    timeout "$t" "$@" >"$out" 2>&1; rc=$?
  fi
  # Cap per-test output: head+tail, omitted count (logs/events/JSON huge).
  local cap="${KOTO_TEST_OUTPUT_LINES:-60}" lines
  lines=$(wc -l <"$out")
  if [ "$cap" -gt 0 ] && [ "$lines" -gt "$cap" ]; then
    local half=$((cap/2))
    head -n "$half" "$out" >>"$REPORT"
    log "... [$((lines-cap)) lines omitted, KOTO_TEST_OUTPUT_LINES=0 for full] ..."
    tail -n "$half" "$out" >>"$REPORT"
  else
    cat "$out" >>"$REPORT"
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
  "$KOTO" logs --tail 50 "$name" >>"$REPORT" 2>&1 || true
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
run node-metrics ok "$KOTO" node metrics
run node-metrics-json ok sh -c '"$1" node metrics --json | grep -q memory_available_bytes && "$1" metrics host --json | grep -q load1 && "$1" node logs --tail 5 >/dev/null' _ "$KOTO"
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

section "firecracker.yml native build"
mkdir -p "$WORK/yml"
cat >"$WORK/yml/firecracker.yml" <<'EOF'
name: koto-test-yml
tag: latest
from: alpine:3.20
format: squashfs
cmd: ["/bin/sh","-c","echo yml-ok; sleep 3600"]
EOF
run build-koto-yml ok --timeout 300 "$KOTO" build -f "$WORK/yml/firecracker.yml" "$WORK/yml"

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
  run metrics-all-fields ok sh -c '"$1" vm metrics "$2" > /tmp/koto-metrics-human.txt && grep -q "\[api_server\]" /tmp/koto-metrics-human.txt && grep -q "\[block" /tmp/koto-metrics-human.txt && grep -q "\[net" /tmp/koto-metrics-human.txt && grep -q "\[vsock\]" /tmp/koto-metrics-human.txt && grep -q "\[vcpu\]" /tmp/koto-metrics-human.txt && "$1" stats "$2" --json | grep -q firecracker' _ "$KOTO" "$VM"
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
NETSUB="10.$((SUFFIX % 150 + 60)).0.0/24"
run network-create ok "$KOTO" network create "$NET" --subnet "$NETSUB"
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


section "Databases: persistence matrix (PostgreSQL / MariaDB / SQLite)"
# Modes: a) ext4 image, data inside VM root (per-VM copy: survives
# restart, deleted with VM)  b) squashfs image, data in overlay upper
# (survives restart, lost on rm)  c) squashfs + ext4 volume at data
# dir (RECOMMENDED: survives rm/recreate)  d) ext4 image + ext4 volume.
db_ping() { case "$1" in
  postgres) echo "psql -U postgres -tAc 'select 1'";;
  mariadb) echo "mariadb -uroot -pkototest -N -e 'select 1'";;
  sqlite) echo "python3 -c 'import sqlite3; print(1)'";;
esac; }
db_write() { case "$1" in
  postgres) echo "psql -U postgres -v ON_ERROR_STOP=1 -c \"create table if not exists koto_t(v text); delete from koto_t; insert into koto_t values ('$2')\"";;
  mariadb) echo "mariadb -uroot -pkototest -e \"create database if not exists koto; create table if not exists koto.t(v varchar(64)); delete from koto.t; insert into koto.t values ('$2')\"";;
  sqlite) echo "mkdir -p /data && python3 -c \"import sqlite3; c=sqlite3.connect('/data/koto.db'); c.execute('create table if not exists t(v text)'); c.execute('delete from t'); c.execute(\\\"insert into t values ('$2')\\\"); c.commit()\"";;
esac; }
db_read() { case "$1" in
  postgres) echo "psql -U postgres -tAc 'select v from koto_t'";;
  mariadb) echo "mariadb -uroot -pkototest -N -e 'select v from koto.t'";;
  sqlite) echo "python3 -c \"import sqlite3; print(sqlite3.connect('/data/koto.db').execute('select v from t').fetchone()[0])\"";;
esac; }
db_ready() { # db vm - 3 consecutive pings (postgres temp init server race)
  local i ok=0
  for i in $(seq 1 90); do
    if timeout 15 "$KOTO" exec "$2" /bin/sh -c "$(db_ping "$1")" >>"$REPORT" 2>&1; then
      ok=$((ok+1)); [ "$ok" -ge 3 ] && { log "db $1 ready on $2 (try $i)"; return 0; }
    else ok=0; fi
    sleep 2
  done
  log "db $1 NOT ready on $2"; "$KOTO" logs --tail 50 "$2" >>"$REPORT" 2>&1 || true; return 1
}
db_expect() { # db vm token present|absent label
  local out
  out="$(timeout 30 "$KOTO" exec "$2" /bin/sh -c "$(db_read "$1")" 2>>"$REPORT")" || out=""
  log "db read [$5] got: $out (want $4: $3)"
  if [ "$4" = present ]; then [ "$out" = "$3" ]; else [ "$out" != "$3" ]; fi
}
db_case() { # db mode squash_image ext4_image datadir
  local db="$1" mode="$2" img datadir="$5" tok="tok-$db-$mode-$SUFFIX"
  local vm="koto-test-db-$db-$mode-$SUFFIX" vol="koto-test-dbvol-$db-$mode-$SUFFIX"
  case "$mode" in *ext4*) img="$4";; *) img="$3";; esac
  local -a envargs=() cmdargs=() volargs=()
  case "$db" in
    postgres) envargs=(-e POSTGRES_PASSWORD=kototest -e POSTGRES_HOST_AUTH_METHOD=trust -e PGDATA=/var/lib/postgresql/data/pgdata);;
    mariadb) envargs=(-e MARIADB_ROOT_PASSWORD=kototest);;
    sqlite) cmdargs=(/bin/sh -c 'mkdir -p /data && sleep 3600');;
  esac
  if [ "$mode" = squash-volume ] || [ "$mode" = ext4-volume ]; then
    timeout 120 "$KOTO" volume create --size 1g --format ext4 "$vol" >>"$REPORT" 2>&1 || { log "volume create failed $vol"; return 1; }
    volargs=(-v "$vol:$datadir")
  fi
  local recreate=absent
  [ "${#volargs[@]}" -gt 0 ] && recreate=present
  log "db-case $db $mode image=$img datadir=$datadir recreate-expect=$recreate"
  timeout 180 "$KOTO" run -d --name "$vm" --memory 512MiB "${envargs[@]}" "${volargs[@]}" "$img" "${cmdargs[@]}" >>"$REPORT" 2>&1 || return 1
  wait_running "$vm" || return 1
  db_ready "$db" "$vm" || return 1
  local wi; for wi in $(seq 1 15); do timeout 60 "$KOTO" exec "$vm" /bin/sh -c "$(db_write "$db" "$tok")" >>"$REPORT" 2>&1 && break; [ "$wi" = 15 ] && { log "db write failed"; return 1; }; sleep 2; done
  db_expect "$db" "$vm" "$tok" present "after-write" || return 1
  timeout 180 "$KOTO" vm restart "$vm" >>"$REPORT" 2>&1 || return 1
  wait_running "$vm" || return 1
  db_ready "$db" "$vm" || return 1
  db_expect "$db" "$vm" "$tok" present "after-restart" || return 1
  timeout 120 "$KOTO" vm rm -f "$vm" >>"$REPORT" 2>&1 || return 1
  timeout 180 "$KOTO" run -d --name "$vm" --memory 512MiB "${envargs[@]}" "${volargs[@]}" "$img" "${cmdargs[@]}" >>"$REPORT" 2>&1 || return 1
  wait_running "$vm" || return 1
  db_ready "$db" "$vm" || return 1
  db_expect "$db" "$vm" "$tok" "$recreate" "after-rm-recreate" || return 1
  if [ "${KOTO_TEST_KEEP:-0}" != "1" ]; then
    "$KOTO" vm rm -f "$vm" >>"$REPORT" 2>&1 || true
    [ "${#volargs[@]}" -gt 0 ] && { "$KOTO" volume rm -f "$vol" >>"$REPORT" 2>&1 || true; }
  fi
  return 0
}
db_matrix() { # db ref datadir
  local db="$1" ref="$2" datadir="$3" ext4img="koto-test-db-$1-ext4-$SUFFIX:latest"
  run "pull-db-$db" ok --timeout 900 "$KOTO" pull "$ref"
  if ! "$KOTO" inspect "$ref" >>"$REPORT" 2>&1; then
    skip "db-$db-matrix" "pull $ref failed"; return
  fi
  run "convert-db-$db-ext4" ok --timeout 900 "$KOTO" convert "$ref" -t "$ext4img" --format ext4
  if ! "$KOTO" inspect "$ext4img" >>"$REPORT" 2>&1; then
    skip "db-$db-ext4-modes" "convert $ref to ext4 failed"
    run "db-$db-squash-overlay" ok --timeout 900 db_case "$db" squash-overlay "$ref" "$ext4img" "$datadir"
    run "db-$db-squash-volume" ok --timeout 900 db_case "$db" squash-volume "$ref" "$ext4img" "$datadir"
    return
  fi
  local mode
  for mode in ext4-inside squash-overlay squash-volume ext4-volume; do
    run "db-$db-$mode" ok --timeout 900 db_case "$db" "$mode" "$ref" "$ext4img" "$datadir"
  done
}
if [ "${KOTO_TEST_DB:-1}" != "1" ]; then
  skip db-matrix "KOTO_TEST_DB=0"
elif [ ! -e /dev/kvm ]; then
  skip db-matrix "no /dev/kvm"
else
  db_matrix postgres postgres:16-alpine /var/lib/postgresql/data
  db_matrix mariadb mariadb:11 /var/lib/mysql
  db_matrix sqlite python:3.12-alpine /data
fi

section "firecracker.yml: combined build+runtime AND separate build/runner"
mkdir -p "$WORK/combined" "$WORK/separate"
cat >"$WORK/combined/firecracker.yml" <<EOF
name: koto-test-combined-$SUFFIX
tag: latest
from: alpine:3.20
format: squashfs
cmd: ["/bin/sh","-c","echo combined-ok; sleep 3600"]
cpus: 1
memory: 256M
EOF
run yml-combined-build ok --timeout 300 "$KOTO" build -f "$WORK/combined/firecracker.yml" "$WORK/combined"
if [ -e /dev/kvm ]; then
  run yml-combined-run ok --timeout 120 "$KOTO" run -d --name "koto-test-combined-$SUFFIX" -f "$WORK/combined/firecracker.yml"
  run yml-combined-wait ok wait_running "koto-test-combined-$SUFFIX"
  run yml-combined-exec ok exec_retry "koto-test-combined-$SUFFIX" /bin/sh -c 'echo combined-exec-ok'
  run yml-combined-rm ok "$KOTO" vm rm -f "koto-test-combined-$SUFFIX"
else skip yml-combined-run "no /dev/kvm"; fi
cat >"$WORK/separate/build.yml" <<EOF
name: koto-test-separate-$SUFFIX
tag: latest
from: alpine:3.20
format: squashfs
cmd: ["/bin/sh","-c","echo separate-ok; sleep 3600"]
EOF
cat >"$WORK/separate/runner.yml" <<EOF
koto: 1
name: koto-test-sep-$SUFFIX
services:
  app:
    image: koto-test-separate-$SUFFIX:latest
    cpus: 1
    memory: 256M
EOF
run yml-separate-build ok --timeout 300 "$KOTO" build -f "$WORK/separate/build.yml" "$WORK/separate"
run yml-separate-diff ok "$KOTO" diff -f "$WORK/separate/runner.yml"
run yml-separate-apply-dry ok "$KOTO" apply -f "$WORK/separate/runner.yml" --dry-run
if [ -e /dev/kvm ]; then
  run yml-separate-apply ok --timeout 180 "$KOTO" apply -f "$WORK/separate/runner.yml"
  run yml-separate-get ok "$KOTO" get vm
  run yml-separate-delete ok --timeout 120 "$KOTO" delete -f "$WORK/separate/runner.yml" --force
else skip yml-separate-apply "no /dev/kvm"; fi

section "GitHub URL build: coffeeinit/tensemi via packer, run + curl"
# Simple React one-pager (package.json, no firecracker.yml): packer must detect,
# install/build in builder rootfs, image must run and serve HTTP.
if [ "${KOTO_TEST_GITHUB:-1}" != "1" ]; then
  skip github-tensemi "KOTO_TEST_GITHUB=0"
elif [ ! -e /dev/kvm ]; then
  skip github-tensemi "no /dev/kvm"
else
  run github-tensemi-build ok --timeout 1200 "$KOTO" build -t "koto-test-tensemi-$SUFFIX:latest" github.com/coffeeinit/tensemi
  if "$KOTO" inspect "koto-test-tensemi-$SUFFIX:latest" >>"$REPORT" 2>&1; then
    run github-tensemi-run ok --timeout 120 "$KOTO" run -d --name "koto-test-tensemi-$SUFFIX" -p 18081:8080 "koto-test-tensemi-$SUFFIX:latest"
    run github-tensemi-wait ok wait_running "koto-test-tensemi-$SUFFIX"
    # Start port may be 8080 (packer serve) or app-defined; try published
    # port, then guest IP on common ports. Diagnostics on failure.
    run github-tensemi-curl ok --timeout 180 sh -c 'for i in $(seq 1 45); do curl -fsS -m 3 http://127.0.0.1:18081/ && exit 0; sleep 2; done; echo "tensemi curl failed, logs:"; '"$KOTO"' logs '"koto-test-tensemi-$SUFFIX"' 2>&1 | tail -40; '"$KOTO"' exec '"koto-test-tensemi-$SUFFIX"' /bin/sh -c "ss -tlnp 2>/dev/null || netstat -tlnp 2>/dev/null || cat /proc/net/tcp; ps aux 2>/dev/null || ps" 2>&1 | tail -30; exit 1'
    run github-tensemi-rm ok "$KOTO" vm rm -f "koto-test-tensemi-$SUFFIX"
  else
    skip github-tensemi-run "build failed (see github-tensemi-build)"
  fi
fi

section "GitHub packer apps: Laravel (PHP) + Flask (Python), run + curl"
# laravel/laravel: composer.json + artisan + package.json (Vite) — packer
# must pick Laravel, composer install, artisan serve on 8080.
# render-examples/flask-hello-world: app.py (no __main__) +
# requirements.txt (flask+gunicorn) — packer must start gunicorn on 8080.
for app_spec in "laravel KOTO_TEST_LARAVEL github.com/laravel/laravel 18082" \
                "flask KOTO_TEST_FLASK github.com/render-examples/flask-hello-world 18083"; do
  set -- $app_spec; app_name=$1; app_env=$2; app_repo=$3; app_port=$4
  eval "app_enabled=\${$app_env:-1}"
  if [ "${KOTO_TEST_GITHUB:-1}" != "1" ] || [ "$app_enabled" != "1" ]; then
    skip "github-$app_name" "$app_env=0 or KOTO_TEST_GITHUB=0"
  elif [ ! -e /dev/kvm ]; then
    skip "github-$app_name" "no /dev/kvm"
  else
    run "github-$app_name-build" ok --timeout 1800 "$KOTO" build -t "koto-test-$app_name-$SUFFIX:latest" "$app_repo"
    if "$KOTO" inspect "koto-test-$app_name-$SUFFIX:latest" >>"$REPORT" 2>&1; then
      run "github-$app_name-run" ok --timeout 120 "$KOTO" run -d --name "koto-test-$app_name-$SUFFIX" -p "$app_port:8080" "koto-test-$app_name-$SUFFIX:latest"
      run "github-$app_name-wait" ok wait_running "koto-test-$app_name-$SUFFIX"
      run "github-$app_name-curl" ok --timeout 240 sh -c 'for i in $(seq 1 60); do curl -fsS -m 3 http://127.0.0.1:'"$app_port"'/ && exit 0; sleep 2; done; echo "'"$app_name"' curl failed, logs:"; '"$KOTO"' logs '"koto-test-$app_name-$SUFFIX"' 2>&1 | tail -40; '"$KOTO"' exec '"koto-test-$app_name-$SUFFIX"' /bin/sh -c "ss -tlnp 2>/dev/null || netstat -tlnp 2>/dev/null || cat /proc/net/tcp; ps aux 2>/dev/null || ps" 2>&1 | tail -30; exit 1'
      run "github-$app_name-rm" ok "$KOTO" vm rm -f "koto-test-$app_name-$SUFFIX"
    else
      skip "github-$app_name-run" "build failed (see github-$app_name-build)"
    fi
  fi
done

section "CLI coverage: every command actually running (safe subset)"
# Unsafe/interactive/credential commands are SKIPped with reason, never
# faked: uninstall (removes binary), supervisor (internal), attach/
# console (interactive serial), login/logout/push (registry creds),
# system/image prune (deletes user data), profile use (changes default).
skip cli-uninstall "destructive: removes installed binary"
skip cli-supervisor "internal supervisor process entrypoint"
skip cli-attach-console "interactive serial console"
skip cli-login-logout-push "needs registry credentials (push covered when registry runs)"
skip cli-prune "destructive: would delete user images/VMs"
COV="koto-test-cov-$SUFFIX"; COV2="koto-test-cov2-$SUFFIX"
run cli-completion ok sh -c "'$KOTO' completion bash | head -5"
run cli-init ok sh -c "mkdir -p $WORK/init && cd $WORK/init && '$KOTO' init && ls -l"
run cli-upgrade-check ok "$KOTO" upgrade --check
run cli-install-prefix ok sh -c "mkdir -p $WORK/prefix && '$KOTO' install --prefix $WORK/prefix --skip-doctor && ls -l $WORK/prefix"
run cli-host ok "$KOTO" host
run cli-events ok "$KOTO" events
run cli-events-json ok "$KOTO" events --json
run cli-system-status ok "$KOTO" system status
run cli-system-logs ok "$KOTO" system logs
run cli-security-check ok "$KOTO" security check
run cli-security-profile-list ok "$KOTO" security profile list
run cli-jailer-status ok "$KOTO" jailer status
run cli-jailer-verify ok "$KOTO" jailer verify
run cli-cpu-template-list ok "$KOTO" cpu-template list
run cli-cpu-template-show ok "$KOTO" cpu-template show None
run cli-cpu-template-init ok "$KOTO" cpu-template init -o "$WORK/cpu-config.json"
run cli-cpu-template-validate ok "$KOTO" cpu-template validate "$WORK/cpu-config.json"
run cli-kernel-ls ok "$KOTO" kernel ls
run cli-os-ls ok "$KOTO" os ls
run cli-metrics-host ok "$KOTO" metrics host
run cli-preset-create ok "$KOTO" preset create "koto-test-preset-$SUFFIX" --cpus 1 --memory 256 --force
run cli-preset-ls ok "$KOTO" preset ls
run cli-preset-inspect ok "$KOTO" preset inspect "koto-test-preset-$SUFFIX"
run cli-profile-create ok "$KOTO" profile create "koto-test-profile-$SUFFIX" --cpus 1 --memory 256
run cli-profile-ls ok "$KOTO" profile ls
run cli-profile-inspect ok "$KOTO" profile inspect "koto-test-profile-$SUFFIX"
run cli-registry-add ok "$KOTO" registry add "koto-test-reg-$SUFFIX" localhost:5999
run cli-registry-inspect ok "$KOTO" registry inspect "koto-test-reg-$SUFFIX"
run cli-registry-rm ok "$KOTO" registry rm "koto-test-reg-$SUFFIX"
run cli-get-image ok "$KOTO" get image
run cli-get-volume ok "$KOTO" get volume
run cli-get-network ok "$KOTO" get network
run cli-get-kernel ok "$KOTO" get kernel
run cli-get-snapshot ok "$KOTO" get snapshot
run cli-image-tag ok "$KOTO" tag alpine:3.20 "koto-test-tagged-$SUFFIX:latest"
run cli-image-history ok "$KOTO" image history alpine:3.20
run cli-image-verify ok --timeout 120 "$KOTO" image verify alpine:3.20
run cli-image-diff ok "$KOTO" image diff alpine:3.20 "koto-test-tagged-$SUFFIX:latest"
run cli-image-config ok "$KOTO" image config alpine:3.20
run cli-image-size ok "$KOTO" image size alpine:3.20
run cli-image-digest ok "$KOTO" image digest alpine:3.20
run cli-image-instances ok "$KOTO" image instances alpine:3.20
run cli-save ok --timeout 300 "$KOTO" save "koto-test-tagged-$SUFFIX:latest" -o "$WORK/saved.tar"
run cli-rmi ok "$KOTO" rmi -f "koto-test-tagged-$SUFFIX:latest"
run cli-load ok --timeout 300 "$KOTO" load "$WORK/saved.tar"
run cli-rmi-loaded ok "$KOTO" rmi -f "koto-test-tagged-$SUFFIX:latest"
run cli-volume-create2 ok "$KOTO" volume create --size 256M --format ext4 "koto-test-covvol-$SUFFIX"
run cli-volume-clone ok --timeout 120 "$KOTO" volume clone "koto-test-covvol-$SUFFIX" "koto-test-covvol2-$SUFFIX"
run cli-volume-check ok --timeout 120 "$KOTO" volume check "koto-test-covvol-$SUFFIX"
run cli-volume-resize ok --timeout 120 "$KOTO" volume resize "koto-test-covvol-$SUFFIX" --size 512M
run cli-volume-usage ok "$KOTO" volume usage "koto-test-covvol-$SUFFIX"
run cli-volume-backup ok --timeout 120 "$KOTO" volume backup "koto-test-covvol-$SUFFIX" -o "$WORK/vol-backup.gz"
run cli-volume-restore ok --timeout 120 "$KOTO" volume restore "koto-test-covvol3-$SUFFIX" -f "$WORK/vol-backup.gz"
run cli-volume-rm2 ok "$KOTO" volume rm -f "koto-test-covvol-$SUFFIX" "koto-test-covvol2-$SUFFIX" "koto-test-covvol3-$SUFFIX"
run cli-network-policy-ls ok "$KOTO" network policy ls
run cli-network-create2 ok "$KOTO" network create "koto-test-covnet-$SUFFIX" --subnet "10.$((SUFFIX % 40 + 210)).0.0/24"
run cli-network-ip-ls ok "$KOTO" network ip ls "koto-test-covnet-$SUFFIX"
run cli-network-update ok "$KOTO" network update "koto-test-covnet-$SUFFIX" --subnet "10.$((SUFFIX % 40 + 210)).0.0/24"
run cli-network-rm2 ok "$KOTO" network rm -f "koto-test-covnet-$SUFFIX"
run cli-compose-config ok "$KOTO" compose -f "$WORK/compose/compose.yml" config
run cli-snapshot-ls2 ok "$KOTO" snapshot ls
run cli-checkpoint-ls ok "$KOTO" checkpoint ls
if [ -e /dev/kvm ]; then
  run cli-cov-run ok --timeout 120 "$KOTO" run -d --name "$COV" --memory 256MiB --mmds --balloon 64MiB --entropy alpine:3.20 /bin/sh -c 'echo cov-ok; sleep 3600'
  run cli-cov-wait ok wait_running "$COV"
  run cli-top ok "$KOTO" top "$COV"
  run cli-debug ok "$KOTO" debug "$COV" /bin/sh -c 'echo debug-ok'
  run cli-agent-status ok "$KOTO" agent status "$COV"
  run cli-agent-logs ok "$KOTO" agent logs "$COV"
  run cli-vm-ip ok "$KOTO" vm ip "$COV"
  run cli-vm-env ok "$KOTO" vm env ls "$COV"
  run cli-vm-diff ok "$KOTO" vm diff "$COV"
  run cli-vm-health-check-set ok "$KOTO" vm health-check set "$COV" "true"
  run cli-vm-health ok "$KOTO" vm health "$COV"
  echo "cp-payload-$SUFFIX" >"$WORK/cp.txt"
  run cli-cp-in ok "$KOTO" cp "$WORK/cp.txt" "$COV:/tmp/cp.txt"
  run cli-cp-out ok "$KOTO" cp "$COV:/tmp/cp.txt" "$WORK/cp-out.txt"
  run cli-cp-verify ok sh -c "grep -q cp-payload-$SUFFIX $WORK/cp-out.txt"
  run cli-port-ls ok "$KOTO" port ls "$COV"
  run cli-vm-commit ok --timeout 300 "$KOTO" vm commit "$COV" "koto-test-commit-$SUFFIX:latest"
  run cli-pause ok --timeout 60 "$KOTO" pause "$COV"
  run cli-unpause ok --timeout 60 "$KOTO" unpause "$COV"
  run cli-stop ok --timeout 120 "$KOTO" stop "$COV"
  run cli-wait ok --timeout 60 "$KOTO" wait "$COV"
  run cli-vm-export ok --timeout 300 "$KOTO" vm export "$COV" -o "$WORK/cov-vm.tar"
  run cli-rename ok "$KOTO" rename "$COV" "$COV2"
  run cli-update ok "$KOTO" update "$COV2" --cpus 1 --memory 256
  run cli-start ok --timeout 120 "$KOTO" start "$COV2"
  run cli-cov-exec-after-rename ok exec_retry "$COV2" /bin/sh -c 'echo renamed-ok'
  run cli-cov-wait2 ok wait_running "$COV2"
  run cli-restart ok --timeout 180 "$KOTO" restart "$COV2"
  run cli-cov-wait3 ok wait_running "$COV2"
  run cli-kill ok --timeout 60 "$KOTO" kill "$COV2"
  run cli-cov-rm ok "$KOTO" vm rm -f "$COV2"
  run cli-preset-rm ok "$KOTO" preset rm "koto-test-preset-$SUFFIX"
else
  skip cli-vm-coverage "no /dev/kvm"
fi

section "Firecracker swagger live audit (1.19.0, 45 ops)"
# Full table: docs/FIRECRACKER-API-COVERAGE.md. All 45 ops have typed
# client + CLI, proven by internal/fc TestSwagger119AllEndpoints mock
# api.sock test. Here the safe live subset runs against a real VM;
# pre-boot PUTs (boot-source/cpu-config/drives/vsock/...) are exercised
# by every VM start; destructive DELETEs need throwaway devices.
if [ -e /dev/kvm ]; then
  SW="koto-test-swagger-$SUFFIX"
  run swagger-vm-run ok --timeout 120 "$KOTO" run -d --name "$SW" --memory 256MiB --mmds --balloon 64MiB alpine:3.20 /bin/sh -c 'sleep 3600'
  run swagger-vm-wait ok wait_running "$SW"
  run swagger-get-root ok "$KOTO" vm instance-info "$SW"
  run swagger-get-version ok "$KOTO" firecracker version "$SW"
  run swagger-get-vm-config ok "$KOTO" vm config full "$SW"
  run swagger-get-machine-config ok "$KOTO" vm machine-config show "$SW"
  run swagger-get-balloon ok "$KOTO" vm balloon show "$SW"
  run swagger-get-balloon-stats ok "$KOTO" vm balloon stats "$SW"
  run swagger-patch-balloon-stats ok "$KOTO" vm balloon stats "$SW" --interval 5
  run swagger-get-mmds ok "$KOTO" vm mmds show "$SW"
  run swagger-api-raw-root ok "$KOTO" vm api raw "$SW" GET /
  run swagger-api-raw-version ok "$KOTO" vm api raw "$SW" GET /version
  run swagger-action-flush-metrics ok "$KOTO" vm action "$SW" FlushMetrics
  run swagger-metrics-firecracker ok "$KOTO" metrics firecracker "$SW"
  run swagger-patch-vm-pause ok --timeout 60 "$KOTO" pause "$SW"
  run swagger-patch-vm-resume ok --timeout 60 "$KOTO" unpause "$SW"
  run swagger-vm-rm ok "$KOTO" vm rm -f "$SW"
  log "swagger audit: 45/45 ops have CLI (docs/FIRECRACKER-API-COVERAGE.md); live subset above, pre-boot PUTs via VM start, rest mock-tested"
else
  skip swagger-live "no /dev/kvm (mock api.sock test still covers 45/45)"
fi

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
