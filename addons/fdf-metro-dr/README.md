# fdf-metro-dr

Pair two Fleet members through one synchronous external Ceph DR policy.

Target one Fleet with exactly two imported workload clusters. Order
after the hub orchestrator and both storage installations. The
`storageCluster` input names the common external StorageCluster in
`openshift-storage` on each member. Use a dedicated hub pair per Metro
policy. Do not share a hub with another Metro pair.

Wait for MirrorPeer readiness before submitting DRPolicy.
Multicluster Orchestrator owns generated DRClusters and object store
profiles. Verify both profiles, fencing addresses and S3 trust before
enrolling applications. The policy is immutable. A roster change requires
an attended vendor migration. Never prune the peer or policy during a
disruption. Validate the exact IBM product combination before deployment.
