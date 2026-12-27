#!/bin/bash
# Runs keepalived, and lets it hold the shared address only while the balancer beside it
# answers.
#
# This is no `vrrp_script` on purpose. Without the right to change groups, which this pod
# does not have, keepalived starts no script and takes each check as passed.
set -u

health=/run/keepalived/health
echo 1 > "$health"

keepalived --dont-fork --log-console --vrrp --use-file="/config/keepalived-$INDEX.conf" \
  --pid=/run/keepalived/keepalived.pid --vrrp_pid=/run/keepalived/vrrp.pid &
keepalived=$!
trap 'kill "$keepalived"; wait "$keepalived"; exit 0' TERM INT

answers() (
  exec 3<> /dev/tcp/127.0.0.1/8404 || exit 1
  printf 'GET / HTTP/1.0\r\n\r\n' >&3
  read -r -t 2 line <&3 && [[ $line == *' 200 '* ]]
) 2> /dev/null

good=0 bad=0
while kill -0 "$keepalived" 2> /dev/null; do
  if answers; then
    good=$((good + 1)) bad=0
    [ "$good" -ne 3 ] || echo 0 > "$health"
  else
    bad=$((bad + 1)) good=0
    [ "$bad" -ne 2 ] || echo 1 > "$health"
  fi
  sleep 1 &
  wait $!
done
exit 1
