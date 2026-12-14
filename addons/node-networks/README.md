# node-networks

Configure OVN bridge mappings and dedicated uplinks using NMState.

Select nodes with nodeSelector or deliberately omit it for all hosts.
Use Host on a bond carrying tagged segments. Untagged with an interface
requires an unused uplink. Omit interface for an existing bridge.
Publish multiple Access networks on a trunk using one physicalNetworkName.
Never enslave a live machine or storage interface. Inspect each enactment
and out-of-band access before expanding a canary. Serialize overlapping
policies. Deletion leaves node state behind. Explicitly retire mappings
and ports only after draining every consumer.
