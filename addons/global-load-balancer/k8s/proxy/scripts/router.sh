#!/bin/sh
set -eu
file="/election/vr-$NODE_NAME"

# Start in FAULT. Only a healthy local listener can enter an election.
# The probe is PID 1 so losing it also stops the VRRP process.
state=1
echo "$state" > /run/proxy-health
keepalived --config-test --use-file="$file"
keepalived --dont-fork --vrrp_pid=/run/keepalived_vrrp.pid --log-console --vrrp --use-file="$file" &
router=$!
trap 'kill -TERM "$router" 2>/dev/null || true; wait "$router" || true; exit 0' TERM INT
count=0
while kill -0 "$router" 2>/dev/null; do
    if /usr/bin/curl -fs --noproxy 127.0.0.1 --max-time 1 http://127.0.0.1:8404/live >/dev/null; then
        next=0
    else
        next=1
    fi
    if [ "$next" = "$state" ]; then
        count=0
    else
        count=$((count + 1))
        if [ "$count" -ge 3 ]; then
            state=$next
            echo "$state" > /run/proxy-health
            count=0
        fi
    fi
    sleep 2
done
wait "$router"
exit 1
