#!/bin/sh
set -eu
# Pin the last validated bytes. The master re-execs on USR2 and drains its old workers.
prepare() {
    snapshot=$(readlink -f /routes/..data) &&
        cp /trust/ca-bundle.crt /run/candidate-ca &&
        cp "$snapshot/haproxy.cfg" /run/candidate &&
        cp "$snapshot/initial-state" /run/candidate-state &&
        test -s /run/candidate-state &&
        sed 's|server-state-file /run/initial-state|server-state-file /run/candidate-state|' /run/candidate > /run/check.cfg &&
        haproxy -c -q -f /run/check.cfg &&
        mv /run/candidate-state /run/initial-state &&
        mv /run/candidate-ca /run/live-ca &&
        mv /run/candidate /run/live.cfg
}
prepare
master=$$
(
    while sleep 5; do
        if ! cmp -s /routes/haproxy.cfg /run/live.cfg ||
           ! cmp -s /routes/initial-state /run/initial-state ||
           ! cmp -s /trust/ca-bundle.crt /run/live-ca; then
            if prepare; then
                kill -USR2 "$master"
            else
                echo "Invalid configuration, retaining previous HAProxy workers" >&2
            fi
        fi
    done
) &
exec haproxy -W -db -f /run/live.cfg
