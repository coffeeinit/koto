#!/usr/bin/env bash
# Firewall packet proof: deny default, allow_out only. Needs running VM + guest IP.
# Usage: firewall-packet-test.sh VM_IP [allowed_host:port] [blocked_host:port]
set +e; IP="${1:?guest ip}"; ALLOW="${2:-1.1.1.1:443}"; BLOCK="${3:-8.8.8.8:53}"
echo "== host -> guest ssh (allow_in)"; timeout 3 bash -c "</dev/tcp/$IP/22" && echo PASS || echo "FAIL/closed"
echo "== nft rules"; nft list ruleset 2>/dev/null | grep -i -A3 -B3 koto | head -60
echo "== guest egress check via ssh"; ssh -o ConnectTimeout=3 -o StrictHostKeyChecking=no "root@$IP" \
 "timeout 3 bash -c '</dev/tcp/${ALLOW%:*}/${ALLOW#*:}' && echo allow:PASS || echo allow:FAIL; timeout 3 bash -c '</dev/tcp/${BLOCK%:*}/${BLOCK#*:}' && echo block:FAIL-open || echo block:PASS-denied"
