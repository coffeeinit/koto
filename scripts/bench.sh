#!/usr/bin/env bash
# Reproducible Koto v1.0.0-beta microVM cold-boot and exec benchmark.
# Usage: sudo ./scripts/bench.sh [IMAGE] [COUNT]

set -Eeuo pipefail

IMAGE="${1:-alpine:3.20}"
COUNT="${2:-5}"
MEM="${MEM:-128}"
CPUS="${CPUS:-1}"
TIMEOUT="${TIMEOUT:-30}"
KEEP="${KEEP:-0}"

if ! command -v koto >/dev/null 2>&1; then
    echo "ERROR: koto binary not found in PATH." >&2
    echo "Build with: make koto-full && sudo make install" >&2
    exit 1
fi

if ! [[ "$COUNT" =~ ^[1-9][0-9]*$ ]]; then
    echo "ERROR: COUNT must be a positive integer." >&2
    exit 1
fi

if ! [[ "$MEM" =~ ^[1-9][0-9]*$ ]] ||
   ! [[ "$CPUS" =~ ^[1-9][0-9]*$ ]]; then
    echo "ERROR: MEM and CPUS must be positive integers." >&2
    exit 1
fi

echo "== Koto v1.0.0-beta microVM Benchmark =="
koto version

echo "Image: $IMAGE"
echo "VMs: $COUNT"
echo "vCPUs: $CPUS"
echo "Memory: ${MEM}MiB"
echo "Timeout: ${TIMEOUT}s"
echo

# Image must be local before measuring VM startup (no registry).
if ! koto image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "image $IMAGE not in local store; build/import it first:" >&2
    echo "  koto build -f firecracker-build.yml -t $IMAGE .  # or: docker save $IMAGE -o image.tar && koto import image.tar" >&2
    exit 1
fi

total_ms=0
success=0
failed=0

for i in $(seq 1 "$COUNT"); do
    vm="koto-bench-$i-$$"

    echo "[$i/$COUNT] Starting $vm"

    t0=$(date +%s%N)

    if ! koto run \
        -d \
        --name "$vm" \
        --cpus "$CPUS" \
        --memory "$MEM" \
        "$IMAGE" \
        /bin/sh -c "sleep 30" >/dev/null; then

        echo "  ERROR: VM creation failed."
        failed=$((failed + 1))
        continue
    fi

    ready=0
    deadline=$((SECONDS + TIMEOUT))

    while (( SECONDS < deadline )); do
        if koto exec "$vm" /bin/true >/dev/null 2>&1; then
            ready=1
            break
        fi

        # Stop waiting if the VM has exited.
        if ! koto ps | grep -Fq "$vm"; then
            break
        fi

        sleep 0.05
    done

    t1=$(date +%s%N)

    if (( ready == 0 )); then
        echo "  FAILED: Guest did not become ready."

        echo "  VM inspection:"
        koto inspect "$vm" || true

        failed=$((failed + 1))

        if [[ "$KEEP" != "1" ]]; then
            koto rm -f "$vm" >/dev/null 2>&1 || true
        fi

        continue
    fi

    ms=$(( (t1 - t0) / 1000000 ))
    total_ms=$((total_ms + ms))
    success=$((success + 1))

    echo "  READY: ${ms} ms"

    # Read the Firecracker process RSS.
    inspect=$(koto inspect "$vm" 2>/dev/null || true)

    fcpid=$(printf '%s' "$inspect" |
        grep -o '"FCPID":[[:space:]]*[0-9]*' |
        head -n1 |
        grep -o '[0-9]*$' || true)

    rss_kb=0

    if [[ -n "$fcpid" ]] && [[ -r "/proc/$fcpid/status" ]]; then
        rss_kb=$(awk '/VmRSS/{print $2}' "/proc/$fcpid/status")
    fi

    echo "  Firecracker RSS: ${rss_kb} KiB"

    if [[ "$KEEP" != "1" ]]; then
        koto rm -f "$vm" >/dev/null 2>&1 || true
    fi

    echo
done

echo "======================================"
echo "Koto Benchmark Results"
echo "======================================"
echo "Successful VMs: $success"
echo "Failed VMs:     $failed"

if (( success > 0 )); then
    avg_ms=$((total_ms / success))
    echo "Average boot + vsock readiness: ${avg_ms} ms"
else
    echo "No successful VM boots."
fi

echo "======================================"

if (( failed > 0 )); then
    exit 1
fi
