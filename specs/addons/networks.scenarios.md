# Cluster networks: scenarios

Rules: [Cluster networks](networks.md).

### PACKAGES-S17 Removing node networks

Proves: PACKAGES-25, PACKAGES-56, PACKAGES-57.

- Given the `node-networks` run on `ocp-east` is done, its `policies` step
  recorded the policy `storage` with its `uid` and revert, and the review of
  DESTROY-50 is in place
- When the operator runs `bootwright destroy --kind AddonBinding --name
  node-networks --target ocp-east --disposition remove`
- Then the plan lists the `undo` of `policies` as a `data-loss` effect, and
  retires `bridges` before `policies`
- And the withdrawal of `bridges` deletes no policy
- And the `undo` refuses while the `ClusterUserDefinedNetwork` of the `storage`
  localnet exists, and names it
- And after that network is retired, the `undo` applies the revert, waits for
  every enactment, and deletes `storage` only with its recorded `uid`
- And an enactment that reports `Failing` stops the `undo` before the delete
- And a policy `storage` that a person recreated, without the annotation or
  with another `uid`, stays

### CLUSTER-ADDONS-S1 Shared fabric

Proves: PACKAGES-48.

- Given two clusters on the same physical network with different reserved
  addresses
- When both are rendered
- Then a reboot, the loss of one bond port and an interrupted policy rollout
  are rehearsed before production is enabled

### CLUSTER-ADDONS-S2 Address pools on a secondary network

Proves: CLUSTER-ADDONS-9, PACKAGES-53, PACKAGES-59, PACKAGES-7.

- Given the `metallb` binding on `ocp-east` with the pool `services` in its
  machine network and the pool `storage` in the Network `storage-east`, limited
  to the interface `br-storage`
- When the operator runs `bootwright validate`
- Then validation accepts both pools
- And it refuses `storage` without `interfaces`, with a range that holds a node
  address, a virtual IP or a range of another pool, in another Network, or for
  `br-ex`
- And it refuses `storage` when the cluster does not declare `routingViaHost`
- And a pool that lists no interface advertises on every interface
