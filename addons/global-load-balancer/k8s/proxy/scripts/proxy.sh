#!/bin/sh
set -eu
# Pin the last validated bytes. The master re-execs on USR2 and drains its old workers.
prepare() {
    cp /routes/haproxy.cfg /run/candidate &&
        haproxy -c -q -f /run/candidate &&
        mv /run/candidate /run/live.cfg
}
prepare
master=$$
(
    while sleep 5; do
        if ! cmp -s /routes/haproxy.cfg /run/live.cfg; then
            if prepare; then
                kill -USR2 "$master"
            else
                echo "Invalid configuration, retaining previous HAProxy workers" >&2
            fi
        fi
    done
) &
exec haproxy -W -db -f /run/live.cfg
