#!/bin/sh
set -eu
# net1 is an unnumbered secondary attachment on the peer segment.
# Keep backend and management connections on the primary pod route.
address=$(cat "/election/ip-$NODE_NAME")
# A connected route on net1 would also capture connections to ingress.
# Keep those two destinations on the pod network, including health probes.
if [ -n "${INGRESS_IPS:-}" ]; then
    primary=$(ip -4 route show default dev eth0)
    read -r destination via pod_gateway _ <<EOF
$primary
EOF
    if [ "$destination $via" != "default via" ] || [ -z "$pod_gateway" ]; then
        echo "Expected an IPv4 default gateway on the primary pod interface eth0" >&2
        exit 1
    fi
    for backend in $INGRESS_IPS; do
        ip -4 route replace "$backend/32" via "$pod_gateway" dev eth0
    done
fi

ip link set net1 up
ip address replace "$address/${SUBNET#*/}" dev net1
ip route replace "$SUBNET" dev net1 src "$address" table 120
ip route replace default via "$GATEWAY" dev net1 table 120
if ! ip rule show | grep -Fq "from $SUBNET lookup 120"; then
    ip rule add priority 120 from "$SUBNET" table 120
fi

# VIP-only bridges stay unnumbered until Keepalived wins the election.
while read -r link cidr next_hop table; do
    [ -n "$link" ] || continue
    ip link set "$link" up
    ip route replace "$cidr" dev "$link" scope link table "$table"
    ip route replace default via "$next_hop" dev "$link" table "$table"
    if ! ip rule show | grep -Fq "from $cidr lookup $table"; then
        ip rule add priority "$table" from "$cidr" table "$table"
    fi
done <<EOF
${VIP_NETWORKS:-}
EOF

for backend in ${INGRESS_IPS:-}; do
    if ! ip -4 route get "$backend" | grep -Fq " dev eth0 "; then
        echo "Cannot verify the primary pod route to ingress" >&2
        exit 1
    fi
done
