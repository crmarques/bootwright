#!/bin/sh
set -eu
# net1 is a dedicated, unnumbered Multus bridge attachment.
# Keep backend and management connections on the primary pod route.
address=$(cat "/election/ip-$NODE_NAME")
ip link set net1 up
ip address replace "$address/${SUBNET#*/}" dev net1
ip route replace "$SUBNET" dev net1 src "$address" table 120
ip route replace default via "$GATEWAY" dev net1 table 120
if ! ip rule show | grep -Fq "from $SUBNET lookup 120"; then
    ip rule add priority 120 from "$SUBNET" table 120
fi
