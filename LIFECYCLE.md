# Lifecycle support

Generated from [planner contracts](internal/plan/lifecycle.go) with `make lifecycle`.
Entries describe conditional implementation paths. See [qualification](QUALIFICATION.md) for evidence.
A consumer entry means the document is evaluated through its owner. External resources stay externally managed.
Removal requires a separate review. Cluster shutdown preserves disks.

| Kind | Create | Observe | Update | Replace | Recover | Remove |
| --- | --- | --- | --- | --- | --- | --- |
| Addon | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| AddonBinding | package | step | package or Git | unsupported | step evidence | verified disposition |
| AddonContent | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| ArtifactServer | managed | native | driver | unsupported | reobserve | managed |
| BareMetalHost | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| CephClient | native | native | unsupported | unsupported | reobserve | with cluster |
| CephCluster | cephadm | native | native release | attended | owned bootstrap | exclusive LVM |
| CephFilesystem | native | native | unsupported | unsupported | reobserve | with cluster |
| CephNFSExport | native | native | unsupported | unsupported | reobserve | with cluster |
| CephNVMeoFSubsystem | native | native | unsupported | unsupported | reobserve | with cluster |
| CephObjectBucket | native | native | scoped settings | unsupported | reobserve | with cluster |
| CephObjectGateway | native | native | credential rotation | unsupported | reobserve | with cluster |
| CephObjectUser | native | native | scoped settings | unsupported | reobserve | with cluster |
| CephPlacementPolicy | native | native | unsupported | unsupported | reobserve | with cluster |
| CephPool | native | native | unsupported | unsupported | reobserve | with cluster |
| CephRBDImage | native | native | growth | unsupported | reobserve | with cluster |
| CephReplication | native | native | unsupported | unsupported | reobserve | verified withdrawal |
| CephSMBResource | native | native | unsupported | unsupported | reobserve | with cluster |
| CephSubvolume | native | native | growth | unsupported | reobserve | with cluster |
| DNSServer | managed | native | driver | unsupported | reobserve | managed |
| EgressProfile | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| Entitlement | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| Environment | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| Fleet | unsupported | declaration | declaration | unsupported | recheck | unsupported |
| GitOpsBinding | scoped | native | protected revision | unsupported | recheck | unsupported |
| GitOpsEngine | unsupported | native | unsupported | unsupported | recheck | unsupported |
| GitRepository | managed | remote | protected publication | unsupported | verified history | unsupported |
| GitServer | managed grants | adapter | credential rotation | unsupported | attended | unsupported |
| LDAPServer | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| LoadBalancer | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| Machine | backend | identity | unsupported | cluster member | verified retry | owned VM, claim or physical OS |
| MachineImage | download | digest | unsupported | unsupported | catalog | unsupported |
| MachineInstallProfile | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| MachineNetworkConfig | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| MachineProvider | libvirt | backend | unsupported | unsupported | recheck | managed libvirt |
| NTPServer | managed | native | driver | unsupported | reobserve | managed |
| Network | libvirt | libvirt or declaration | unsupported | unsupported | recheck | managed libvirt |
| OIDCProvider | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| OpenShiftCluster | agent | native | native release or worker join | attended | checkpoints | verified shutdown |
| Proxy | managed | native | driver | unsupported | reobserve | managed |
| Registry | managed | native | driver | unsupported | reobserve | managed |
| ReleasePath | unsupported | consumer | consumer | unsupported | consumer | unsupported |
| Secret | generated | keyring | rotation | unsupported | keyring | unsupported |
| SessionAccessPolicy | unsupported | consumer | consumer | unsupported | consumer | unsupported |
