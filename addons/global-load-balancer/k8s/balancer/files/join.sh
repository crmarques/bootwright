#!/bin/bash
# Gives this balancer its address in the shared network, and proves that it really is there.
set -eu

mapfile -t addresses < /config/peers
address=${addresses[$INDEX]}

# Only answers from the shared network go back through it. Everything else, also a
# cluster whose address is in this network, stays on the network of the pods.
ip link set net1 up
ip address replace "$address/${SUBNET#*/}" dev net1 noprefixroute
ip route replace "$SUBNET" dev net1 table 120
ip route replace default via "$GATEWAY" dev net1 onlink table 120
for from in "$address" "$ADDRESS"; do
  ip rule del from "$from" table 120 2> /dev/null || true
  ip rule add from "$from" table 120 priority 120
done

# A node without the bridge would get a new, empty one. A balancer there hears nobody
# and takes the address too. So nobody joins before the router of the network answers.
ip route replace "$GATEWAY/32" dev net1 src "$address"
until ip neigh show "$GATEWAY" dev net1 | grep -q lladdr; do
  echo "Waiting for $GATEWAY in the shared network"
  echo > "/dev/udp/$GATEWAY/9" || true
  sleep 2
done
