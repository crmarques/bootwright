# cloud-platform in the new API

This is `examples/cloud-platform` written with the definitions in
[apis](../apis/README.md). Values are documentation values; no file holds a
secret. Of the input and repository files, 88 changed, 2 are gone and 265 are
identical to the originals.

| Folder | Holds |
| --- | --- |
| `input-files/` | What the operator writes: the repository `blueprint`. 135 files, 166 objects. |
| `gitops-repos/` | The five GitOps repositories. Only the add-on version in 8 `metadata.yaml` files changed. |
| `plan.golden` | The plan that the tests of today's repository record for this platform, as it was at commit `4bdc049bf`. The lines `# added:` and `# removed:` at its top are the only differences: the step that lists the disks of each physical node of an OpenShift cluster, and the order of `Secret/gitlab-object-key` and `ObjectUser/gitlab`. |

No input file was added: 80 changed and 2 went into `MachineOS`. The 18
bindings use 16 different add-ons.

## What changed

Every kind is native. An object names its product in one field, `extension`,
and `Environment` lists no products. With `managed: false` it describes
what others run.

| Kind | Change | Files |
| --- | --- | --- |
| `Environment` | `spec.defaults` names the kinds `KubernetesCluster` and `MachineOS`, with their new field paths. | `environment.yaml` |
| `MachineProvider` | `spec.extension` selects the product: `redfish` or `kubevirt`. `networkAttachments`, `machineProfiles` and `defaults` are the same for each product. What only one product has is in `config`. | 4 in `infra/providers/` |
| `MachineInstallProfile`, `MachineImage`, `Entitlement` → `MachineOS` | `extension: rhel`, with `version`, `image` and `artifactServer`. The former customizations are direct fields. The subscription, package source, updates, repositories, SELinux and the options of `dnf` are in `config`. | `infra/os/rhel-ceph-node.yaml`; `infra/os/rhel-boot.yaml` and `entitlements/rhel.yaml` are gone |
| `ArtifactServer` | The server that Bootwright runs has `extension: nginx`. | 1 in `infra/services/` |
| `DNSServer`, `NTPServer`, `Proxy`, `Registry` | The services that others run have `managed: false`, and their fields directly below `spec`. | 7 in `infra/services/` |
| `GitServer`, `GitOpsEngine` | `extension: gitlab` or `argocd`. The former `managed` fields are directly below `spec`. | 2 |
| `CephCluster` → `StorageCluster` | `extension: ibm-ceph`. Hosts are `nodes`, the networks are `publicRefs` and `privateRefs`, the sites are in `stretch`, and what only Ceph has is in `config`. | `clusters/ceph-stretch/cluster.yaml` |
| `CephPool`, `CephFilesystem`, `CephObject*` → `StoragePool`, `FileSystem`, `ObjectGateway`, `ObjectUser`, `Bucket` | Pool roles have new values, such as `block` and `file`. Fields that only Ceph has are in `config`. | 24 in `clusters/ceph-stretch/` |
| `OpenShiftCluster` → `KubernetesCluster` | `extension: openshift`. The `install` block is gone: its fields are direct fields or in `config`. | 4 |
| `Machine` | `os.install.osRef` instead of `profileRef` on 6 hosts of the storage cluster. `rootDisk.onInstall: overwrite` on the 6 physical nodes of the OpenShift clusters. Nobody can say that such a disk is blank without a program that reads it (MACHINES-59). | 12 in `infra/machines/` |
| `AddonBinding` | `targets.kind` is `KubernetesCluster` or `StorageCluster`. The new version of 15 add-ons. | 17 of 18 in `addon-bindings/` |
| `GitOpsBinding` | `destination.kind: KubernetesCluster`. | 5 |
| `Secret` | `gitlab-object-key` has no `generate` any more. Ceph makes both keys of the object user, so the Secret now waits for `ObjectUser/gitlab` and not the other way round (SECRETS-97). | `secrets/git.yaml` |

Not changed: BareMetalHost, Network, MachineNetworkConfig, the other Secrets,
Fleet, GitRepository, EgressProfile, LDAPServer, OIDCProvider and the binding
`ceph-tuning`.

Example, before and after:

```
# before                              # after
spec:                                 spec:
  kubevirt:                             extension: kubevirt
    hostClusterRef: ocp-east
    namespace: virtual-clusters         config:
                                          hostClusterRef: ocp-east
    networkAttachments:                   namespace: virtual-clusters
      - name: machine
        untaggedNetworkRef: east        networkAttachments:
        hostNetwork:                      - name: machine
          kind: ...                         untaggedNetworkRef: east
                                            config:
                                              hostNetwork:
                                                kind: ...
```

## The same change in the template chart

In `bootwright-template-inputs/cloud-platform/templates/`:

| Template | Change |
| --- | --- |
| `environment.yaml` | The kinds below `spec.defaults` and their field paths |
| `infra-provider-ceph.yaml`, `infra-provider-ocp.yaml`, `infra-providers-kubevirt.yaml` | `MachineProvider` with `extension` and `config` |
| `infra-os.yaml`, `infra-images-ocp.yaml`, `entitlements.yaml` | `MachineOS` takes the profile, its image and its subscription |
| `infra-services.yaml` | `extension` of the `ArtifactServer`; `managed: false` and the fields of the services that others run |
| `clusters-ceph.yaml`, `clusters-ceph-storage.yaml`, `fdf-pools.yaml` | `StorageCluster` and the storage kinds |
| `clusters-ocp.yaml`, `clusters-ocp-virtual.yaml` | `KubernetesCluster` with `extension: openshift` |
| `machines-ceph.yaml`, `machines-ocp.yaml` | `os.install.osRef`, `hardware.maintenanceOSRef`, `rootDisk.onInstall: overwrite` for a physical node of a cluster; `bmc.virtualMedia` of a `BareMetalHost` is now `config.virtualMedia` |
| `gitops.yaml` | `GitServer`, `GitOpsEngine`, the storage kinds, target kinds, add-on versions |
| `hub-backup.yaml` | The storage kinds and the target kind |
| `bindings.yaml`, `fleet.yaml` | Target kinds and add-on versions |

The chart already has one problem with today's `main`, also without this
change: `clusters-ceph.yaml` writes `allowed_groups` and `oidc_groups_claim`
for the dashboard sign-on, and the API refuses both since 2026-12-19
(`ceph.invalid`). The new definition keeps that refusal.

## How it was checked

- Each object against the definition of its kind and the `config` schema of its
  extension, each `x-rules` entry, and 470 references with their entries and
  Secret types: no problem.
- The order: the definitions alone give exactly the steps and needs that the
  repository records, with two differences on purpose: the six new steps with
  their needs, and the turned order of `gitlab-object-key`.
- The renders of the template chart are not part of this check.

No Bootwright build reads these files yet. The operation `validate` of each
implementation is not part of the check.
