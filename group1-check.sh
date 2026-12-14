#!/usr/bin/env bash
# Group 1 check. Uses a test VM named t1.
VM=t1
IMG=nginx:alpine

# Remove t1 if it exists from an earlier run. rm asks for y/N.
printf 'y\n' | sudo koto rm $VM >/dev/null 2>&1

sudo koto run -d --name $VM --memory 128 $IMG >/dev/null 2>&1

for c in "stop $VM" "start $VM" "restart $VM" "pause $VM" "unpause $VM" \
         "kill $VM" "rename $VM t2" "rename t2 $VM" "wait $VM" "rm $VM" \
         "start nosuchvm"; do
  # Stop after 10 seconds, so wait does not block on a running VM.
  timeout 10 sudo koto $c >/tmp/out 2>&1; rc=$?
  echo "koto $c -> exit $rc: $(head -1 /tmp/out)"
done

koto ps -a
