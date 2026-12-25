#!/usr/bin/env bash
# One-script v1 verify: vet + unit + full yml + examples keys. KVM full-test separate.
set +e; cd "$(dirname "$0")/.."; PASS=0; FAIL=0
run(){ echo "== $1"; shift; "$@"; [ $? -eq 0 ] && PASS=$((PASS+1)) || FAIL=$((FAIL+1)); }
run vet go vet ./...
run unit go test -p 1 ./... -count=1
run full-yml go test ./internal/image/ -run TestFullFirecrackerYML -count=1 -v
for f in examples/*/firecracker.yml; do echo "config $f keys=$(grep -cE '^[a-z-]+:' "$f")"; grep -q '/var/koto/vmlinux' "$f" || echo "WARN no /var/koto/vmlinux $f"; done
echo "SUMMARY pass=$PASS fail=$FAIL"
