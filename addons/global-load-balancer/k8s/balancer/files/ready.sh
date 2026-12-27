#!/bin/bash
# A balancer is ready while HAProxy answers and has the newest configuration.
[ ! -e /run/balancer/refused ] || { echo 'The new configuration is refused.'; exit 1; }

exec 3<> /dev/tcp/127.0.0.1/8404 || exit 1
printf 'GET / HTTP/1.0\r\n\r\n' >&3
read -r -t 2 line <&3 && [[ $line == *' 200 '* ]] || { echo 'HAProxy reaches no cluster.'; exit 1; }
