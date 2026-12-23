# API definitions

One file per kind, in the format of [definitions](../specs/api/definitions.md).
A file holds the fields, their meaning, defaults, change classes and
references. The rules of each domain are in the [specs](../specs/README.md); no
table there repeats a field.

| Folder | Holds |
| --- | --- |
| `core/` | All 40 kinds, and `common.yaml` with the shapes that several kinds share. No file names a product. |
| `core/interfaces/` | The 17 interfaces: operations, flows, facts and codes of each. `protocol.yaml` has the request and the records of a call, `types.yaml` their shared shapes, `examples/boot.yaml` one whole call. |
| `extensions/<name>/extension.yaml` | The descriptor of one of the 22 extensions. |
| `extensions/<name>/<Interface>/implementation.yaml` | What serves an interface: its features, rights, client tools, limits, and the schema of each `config`. |
| `addons/<name>/addon.yaml` | The 26 add-on descriptors that change. The other 7 stay as they are. |
| `extensions/emulated-baremetal/examples/lab/` | A lab on one machine: an emulated physical host with RHEL. |
| `extensions/vsphere/examples/lab/` | Virtual machines from a template on vSphere. |
| `examples/` | Nine examples: from one service (`standalone`) to two data centers (`metro-dr`). `existing-host` uses a machine that others provide. Each has its recorded plan. |

A folder below `extensions/` moves to `extensions/<name>/` in the repository
together with the code of that product ([migration](../specs/migration.md)).

## Changes to the current API

Field paths start below `spec`. A field that is not listed keeps its path and
meaning. No field was dropped.

### Every kind

| Before | Now |
| --- | --- |
| Four API groups | One: `bootwright.io/v1alpha1` |
| The product is in the name of the kind, in a member such as `libvirt`, or in the name of an add-on | `extension`: the name of the product support |
| `managed` or `external` around the fields | The fields are directly below `spec`. Bootwright runs the thing with its `extension`. With `managed: false`, others do. |
| Product fields between the others | `config`, whose schema the extension supplies |

### One by one

| Kind | Before | Now |
| --- | --- | --- |
| `Environment` | `defaults` of `OpenShiftCluster`, `MachineInstallProfile` | `defaults` of `KubernetesCluster`, `MachineOS`. New: `approval`, which is `operator` or `independent` |
| `KubernetesCluster` | `OpenShiftCluster` | `extension: openshift`. New: a cluster that others run, with `managed: false` and `kubeconfigRef` |
| | `release.version`, `release.channel` | `version`, `config.channel` |
| | `install.endpoints`, `install.nodeSSH`, `install.ntp`, `install.egressProfileRef`, `install.registries.sources` | `endpoints`, `ssh`, `ntp`, `egressProfileRef`, `registries` |
| | `install.agent.redfishVirtualMedia.artifactServer` | `artifactServer` |
| | `install.additionalTrustBundleRefs`, `install.additionalTrustBundlePolicy` | `trustBundleRefs`, `config.trustBundlePolicy` |
| | `networking.machineNetworkRefs`, `.clusterNetwork`, `.serviceNetwork` | `networks.machineRefs`, `.pods`, `.services` |
| | `install.platform`, `install.pullSecretRef`, `kubelet`, `networking.ovnKubernetesConfig` | the same names below `config` |
| | the endpoint source `installer` | `cluster` |
| `StorageCluster` | `CephCluster` | `extension: ceph` or `ibm-ceph` |
| | `topology.hosts`, `topology.stretch.dataSiteRefs`, `.tiebreakerMachineRef` | `nodes`, `stretch.siteRefs`, `stretch.arbiterMachineRef` |
| | `networking.publicNetworkRefs`, `.clusterNetworkRefs` | `networks.publicRefs`, `.privateRefs` |
| | `sources.images`, `access.ssh`, `access.dashboard.adminRef`, `security.fips` | `registry`, `ssh`, `adminRef`, `security.fips.enabled` |
| | `vendor.license`, `vendor.callHome` | `config.license`, `config.callHome`, only of `ibm-ceph` |
| | `release`, `orchestration.services`, `sources.packageRepository`, `security.cephx` and the rest | below `config` |
| `StoragePool`, `FileSystem`, `ObjectGateway`, `ObjectUser`, `Bucket` | `CephPool`, `CephFilesystem`, `CephObjectGateway`, `CephObjectUser`, `CephObjectBucket` | The fields that every product has. The rest is in `config` |
| | the pool roles `rbd`, `cephfsMetadata`, `cephfsData`, `rgw` | `block`, `fileMetadata`, `file`, `object` |
| | the Secret of an object user had `generate` | it has none: the product makes the keys (SECRETS-97) |
| `StorageResource` | the eight other Ceph kinds | `type`: `client`, `nfsExport`, `nvmeofSubsystem`, `placementPolicy`, `rbdImage`, `replication`, `smbResource` or `subvolume`. Their fields are in `config` |
| `MachineOS` | `MachineInstallProfile` | `extension: rhel` |
| | `os.version`, `customizations.*` | `version`; `localization`, `packages`, `services` and `security` directly |
| | an install image and `Entitlement` as objects of their own | `image`; `config.subscription` |
| | `vsphereClone.template`, `vsphereClone.require*` | `template.name`, `config.template.require*` |
| `Machine` | `os.install.profileRef` | `os.install.osRef` |
| `MachineProvider` | one of `baremetal`, `libvirt`, `vsphere`, `kubevirt` | `extension: redfish`, `libvirt`, `vsphere` or `kubevirt` |
| | `<product>.networkAttachments[]`, `.machineProfiles[]`, `.defaults` | `networkAttachments[]`, `machineProfiles[]`, `defaults` |
| | `bridge`, `portgroup`, `hostNetwork` of an attachment | `config` of the attachment |
| | `kubevirt.kubeconfigRef` | a `KubernetesCluster` with `kubeconfigRef`, named by `config.hostClusterRef` |
| `BareMetalHost` | `bmc.virtualMedia` | `config.virtualMedia` |
| `Network` | `libvirt` | `providerRef`; `config` for the rest. Without `providerRef` a Network only describes. `extension` is there for a later network product |
| `LoadBalancer` | — | `extension` and `machineRefs[]`: Bootwright runs it, on one Machine or on several that share its addresses. Its `frontends[]` lead to Machines, or to plain `addresses[]` |
| `ArtifactServer`, `DNSServer`, `NTPServer`, `Proxy`, `Registry` | `managed.image*` | `extension`, and `config.image*`. New for an `ArtifactServer`: `url`, for a server that others run |
| `GitServer`, `GitOpsEngine` | the product came from the add-on | `extension` |
| `Fleet` | a review file names who imports a member | `importOwner` |
| `Addon` | `flow[].approve[]` | `flow[].gates[]`: `name`, `extension`, `config` |
| | `ansible.vendorScript` | a gate of the extension `data-foundation` |
| | `ansible.hosts.cephadmLabel` | `ansible.hosts.memberLabel` |
| | a package name with a meaning in code | `role` |
| | — | New: `target.extension`, `ansible.provesStop`, `ansible.converges`, `inputs.objects[].exclusive`, `confirmations` |
| `Extension`, `KindDefinition`, `InterfaceDefinition`, `Implementation`, `Conformance` | — | New: how product support is described, and what its tests run |

### Add-ons

26 add-ons have a new version, because their target is now a
`KubernetesCluster` or a `StorageCluster`, or because their gates changed. The
[table of add-ons](../specs/addons/README.md) names the target of each.
`git-content` and `network-policies` take every `KubernetesCluster`, because
nothing in them belongs to OpenShift.

## Adding a product

A vendor whose hardware controllers differ only in how they start from a
medium is one small folder: the descriptor `extension.yaml`, a `README.md`, a
playbook `boot.yaml`, and this file:

```yaml
# extensions/<vendor>/MachineProvider/implementation.yaml
apiVersion: bootwright.io/v1alpha1
kind: Implementation
metadata:
  name: MachineProvider

spec:
  interfaceVersion: 1

  extends:
    extension: redfish

    operations:
      - boot

  machines: physical
  mediaBy: url

  features:
    - firmware
    - restartController
    - trustMedia

  stateVersion: 1

  rights:
    - name: network
```

`boot.yaml` is beside it. After `bootwright extension add --from-dir <folder>`,
an input file says `extension: <vendor>`. No build of Bootwright is needed.

## How it was checked

- Each definition is valid JSON Schema 2020-12 and fits the native definition of
  its own kind. Each field has a description and a change class.
- Each field that a spec names exists here.
- The 33 add-on descriptors and all 14 examples validate: `cloud-platform`, the
  ten in `examples/`, the labs for emulated physical hosts and vSphere, and the
  pair of load balancers.
- For the five examples whose plan the tests of the repository record
  (`cloud-platform`, `blank-vm`, `libvirt-lab`, `metro-dr`, `standalone`), the
  definitions alone give the same steps and needs, apart from the lines
  `# renamed:`, `# added:` and `# removed:` in the recorded plans. The plans of
  the other nine come from the definitions themselves, so they only show later
  changes.
- The checks find each fault that `test-checks.py` plants. They still pass when
  the folder of any one extension comes from another place.
- A small runner makes real calls of the protocol to a test extension: to a
  program, and to Ansible playbooks with a module of the extension. Each call
  gets only the rights that it states (`check-protocol.py`).

No code of Bootwright reads the definitions yet.
