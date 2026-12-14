# fdf-dr-protection

Enroll an existing ACM pull-model application in a DR policy.

Use one binding per existing ACM Placement in `openshift-gitops`.
Set `policy` to a validated DRPolicy. Use an explicit nonempty
`pvcLabels` map unique to the workload. Verify all selected PVCs and
the active placement before enrollment. Use `preferredCluster` for the
member currently running this application. Disable regular scheduling
on this single-cluster Placement per the vendor procedure first. Order after the policy binding.
The app owner manages the pull ApplicationSet and Placement separately.

All controls labelled for this package must report Available, PeerReady
and Protected. Also inspect the vendor's ClusterDataProtected evidence
and test the workload. Never request a failover or relocation in this chart.
Pause the child before recovery and review the authoritative state before
resuming. Unenroll with both members online before withdrawal.
