#!/bin/bash
# Starts HAProxy, and gives it a new configuration without cutting a connection.
set -u

# The last good files. A bad change never stops a balancer that works.
take() {
  cp /config/haproxy.cfg /run/balancer/next.cfg &&
    cp /trust/ca.crt /run/balancer/next.crt &&
    sed 's|/run/balancer/ca.crt|/run/balancer/next.crt|' /run/balancer/next.cfg > /run/balancer/test.cfg &&
    haproxy -c -q -f /run/balancer/test.cfg &&
    mv /run/balancer/next.crt /run/balancer/ca.crt &&
    mv /run/balancer/next.cfg /run/balancer/haproxy.cfg
}

# What HAProxy knows about each cluster now. Without it, each one counts as good again.
remember() {
  exec 3<>/dev/tcp/127.0.0.1/8405 || return
  echo 'show servers state' >&3
  cat <&3 > /run/balancer/servers
  exec 3>&-
}

same() { [ "$(< "$1")" = "$(< "$2")" ]; }

refuse() {
  [ -e /run/balancer/refused ] || echo 'The new configuration is refused. The last good one stays.' >&2
  : > /run/balancer/refused
}

rm -f /run/balancer/refused
: > /run/balancer/servers
if ! take; then
  refuse
  # After a restart of this container, the last good files are still there.
  [ -s /run/balancer/haproxy.cfg ] || exit 1
fi

master=$$
(
  while sleep 5; do
    if same /config/haproxy.cfg /run/balancer/haproxy.cfg && same /trust/ca.crt /run/balancer/ca.crt; then
      rm -f /run/balancer/refused
    elif remember && take; then
      kill -USR2 "$master"
      rm -f /run/balancer/refused
    else
      refuse
    fi
  done
) &

exec haproxy -W -db -f /run/balancer/haproxy.cfg
