# node-networks

Configure OVN bridge mappings and dedicated uplinks using NMState.

Select nodes with nodeSelector or deliberately omit it for all hosts.
Use Host on a bond carrying tagged segments. Untagged with an interface
requires an unused uplink. Omit interface for an existing bridge.
Publish multiple Access networks on a trunk using one physicalNetworkName.
Never enslave a live machine or storage interface. Inspect each enactment
and out-of-band access before expanding a canary. Serialize overlapping
policies.

## Ownership and removal

After `bridges`, the `policies` step marks each policy of the `bridges`
input with the annotation `bootwright.io/owner` and records in its output
the policy's `uid`, its localnet names, the bridges it creates with their
ports, the nodes of its enactments and its revert. The revert is the policy's
own desired state with every interface it adds and every bridge mapping set
to `state: absent`. It is frozen at that apply: a later Git change to the
policy does not change it. A policy that names an existing bridge without an
interface reverts only its bridge mapping, so that bridge stays.

`destroy --disposition remove` withdraws `bridges` without deleting a policy,
then runs the `undo` of `policies` (PACKAGES-57). The `undo` refuses while a
`ClusterUserDefinedNetwork`, a `NetworkAttachmentDefinition` or a running pod
uses a recorded localnet, or a node reports a port on a recorded bridge that
the policy did not add. It applies the revert, waits for every enactment at
the new generation, and deletes the policy only with its recorded `uid`. An
enactment that fails stops it before any deletion. It never touches a policy
without its annotation or with another `uid`.

`detach` and `retain` run no `undo`: the policies and the node state stay.
Retire the networks that use these localnets first, for example the
`secondary-networks` binding.

## Limits

- Not checked on a live cluster: that `NodeNetworkState` lists the OVN patch
  ports of an active localnet as ports of the bridge, and that the
  enactment reports `status.policyGeneration`.
- A revert that NMState accepts but that fails on a node stops the removal.
  Repair the node, then run `destroy` again; the `undo` resumes from the
  recorded outputs.
