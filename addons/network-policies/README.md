# network-policies

Apply native primary and secondary network policies.

Pass the native policy `spec`. A MultiNetworkPolicy selects one local NAD
through `network`. Verify CNI and release support and enable multi-network
policy enforcement first. For OVN networks without IPAM use IP blocks
for peers instead of pod selectors. Test both authorized and denied traffic.
Policy synchronization alone does not attest enforcement.
