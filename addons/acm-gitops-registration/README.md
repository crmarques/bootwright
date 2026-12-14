# acm-gitops-registration

Register Fleet members with the existing GitOps instance on the active hub.

Before binding, have the ACM administrator bind a dedicated
`clusterSet` to `openshift-gitops`. Verify its membership and each
ManagedCluster's `name` label against the imported IDs. Grant a rotating
`managedServiceAccount` only the access the workflow needs on each
member. Never accept a broader fallback. Keep all keys outside Git.

The registration Placement tolerates both unreachable and unavailable
members. It is separate from each application's single-cluster Placement.
The GitOpsCluster uses the existing engine. Enabling another engine
installer here could conflict with the existing owner.

Check that the live PlacementDecisions select exactly the intended
members and that ACM created only their scoped registration secrets.
Validate token rotation and pull permissions. Before unregistering,
unenroll protected applications, remove their consumers through the
native owner and retire the grants separately.
