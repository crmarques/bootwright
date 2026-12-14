# user-defined-networks

Publish isolated OVN Layer2 or Layer3 networks to selected namespaces.

Use a dedicated, non-overlapping OVN subnet. Set `hostSubnet` only for
Layer3. For a primary network create new namespaces with
`k8s.ovn.org/primary-user-defined-network` and the selected labels. Never
relabel running workloads into a new primary network. Restrict label
changes and check the generated NADs before enabling workloads. Use a
namespace-scoped UserDefinedNetwork in Git content for single tenant scope.
