# fdf-dr-hub

Install Fusion Data Foundation Multicluster Orchestrator and its DR Hub dependency.

Use an existing vendor catalog or its verified mirror in
`openshift-marketplace`. Set `catalogSource`, `channel` and `startingCSV`
from that catalog. OLM installs the DR Hub dependency in the global
operator namespace. Leave member operator installation to the vendor.

Install on each participating ACM hub before protection or recovery.
Established CRDs permit configuration. Check both controller deployments,
monitoring and the IBM release matrix live. Never remove the operators
while a peer, policy, restore or protected workload depends on them.
