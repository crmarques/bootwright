# Kinds

This file lists every kind of the Bootwright API by who writes it. For each kind it gives the purpose and the file that owns it. It also gives the recommended layout of `foundation`. It is a reference. It states no rule and no field: each kind's owner file holds both.

- **Area:** none
- **Owns:** which kinds exist; who writes each kind and where it lives; the owner file of each kind; the recommended layout of `foundation`
- **Related:** [objects](objects.md), [environment](environment.md), [input](../lifecycle/input.md), [packages](../gitops/packages.md), [git](../gitops/git.md), [access](../trust/access.md)

## Scope

- The envelope, names, labels, selectors, references, change classes and the places where objects live: [objects](objects.md).
- The fields of a kind and the rules about it: the owner file in the tables below.
- How Bootwright reads the input files and checks them: [input](../lifecycle/input.md).

## Model

Every kind has one writer and one place where its objects live. [objects](objects.md) defines the places.

| Writer | Place | Kinds |
| --- | --- | --- |
| The operator | `foundation`, as input files | All input kinds listed below. |
| A package author | The catalog, inside a package | `Addon`. |
| Bootwright first, then people | A GitOps repository | `AddonContent`. |
| The release operator | A GitOps repository | `ReleasePath`. |
| The administrator of the controller host | The controller host | `SessionAccessPolicy`. |

### Kinds the operator writes

The operator declares these kinds as input files in `foundation`.

**Environment and secrets**

| Kind | Purpose | Owner file |
| --- | --- | --- |
| `Environment` | The name, sites, domains and shared defaults of the environment. | [environment](environment.md) |
| `Secret` | A secret by type and parts, and how Bootwright generates its value. It never holds a value. | [secrets](../trust/secrets.md) |

**Machines, providers and networks**

| Kind | Purpose | Owner file |
| --- | --- | --- |
| `InfraProvider` | Where machines come from (bare metal, libvirt, vSphere, KubeVirt) and how Bootwright reaches it. | [providers](../base/providers.md) |
| `Machine` | One machine, physical or virtual: provider, hardware identity, disks, site, and who installs its operating system. | [machines](../base/machines.md) |
| `Network` | A network: subnets, gateways, VLAN, MTU capability and sites. | [networks](../base/networks.md) |
| `NetworkConfig` | How the interfaces of a machine attach to networks, with its routes and DNS servers. | [networks](../base/networks.md) |

**Operating system**

| Kind | Purpose | Owner file |
| --- | --- | --- |
| `MachineImage` | The operating system media of an install. | [os](../base/os.md) |
| `MachineInstallProfile` | How an operating system is installed: partitioning, packages, users and registration. | [os](../base/os.md) |
| `Entitlement` | How a RHEL machine registers for content: Red Hat subscription or Satellite. | [os](../base/os.md) |

**Basic services.** Bootwright builds each service, or uses an existing one.

| Kind | Purpose | Owner file |
| --- | --- | --- |
| `Proxy` | An HTTP and HTTPS proxy for the platform. | [services](../base/services.md) |
| `DNSServer` | A DNS server for machines and clusters. | [services](../base/services.md) |
| `NTPServer` | A time server. | [services](../base/services.md) |
| `ArtifactServer` | A server that gives files, such as installation media, to machines. | [services](../base/services.md) |
| `Registry` | A container image registry or mirror. | [services](../base/services.md) |
| `LoadBalancer` | An existing external load balancer that Bootwright uses. | [services](../base/services.md) |
| `OIDCProvider` | An existing identity provider that Ceph sign-on uses. | [services](../base/services.md) |
| `LDAPServer` | An existing LDAP or Active Directory server that Ceph uses. | [services](../base/services.md) |

**Clusters**

| Kind | Purpose | Owner file |
| --- | --- | --- |
| `OpenShiftCluster` | One OpenShift cluster: release, machines, networking and endpoints. | [openshift](../base/openshift.md) |
| `CephCluster` | One Ceph cluster: release image, Ceph hosts, networks, services and stretch mode. | [ceph](../base/ceph.md) |

**Ceph resources.** Each one belongs to one `CephCluster`.

| Kind | Purpose | Owner file |
| --- | --- | --- |
| `CephPlacementPolicy` | A reusable placement and protection rule for pools. | [ceph-resources](../base/ceph-resources.md) |
| `CephPool` | One pool. | [ceph-resources](../base/ceph-resources.md) |
| `CephRBDImage` | One RBD image in a pool. | [ceph-resources](../base/ceph-resources.md) |
| `CephClient` | One Ceph client identity with explicit access. | [ceph-resources](../base/ceph-resources.md) |
| `CephFilesystem` | One CephFS file system. | [ceph-resources](../base/ceph-resources.md) |
| `CephSubvolume` | One subvolume of a file system. | [ceph-resources](../base/ceph-resources.md) |
| `CephObjectGateway` | One object gateway with its realm, zone group and zone. | [ceph-resources](../base/ceph-resources.md) |
| `CephObjectUser` | One user of an object gateway. | [ceph-resources](../base/ceph-resources.md) |
| `CephObjectBucket` | One bucket of an object gateway. | [ceph-resources](../base/ceph-resources.md) |
| `CephNFSExport` | One NFS export. | [ceph-resources](../base/ceph-resources.md) |
| `CephSMBResource` | One SMB resource of the Ceph SMB manager. | [ceph-resources](../base/ceph-resources.md) |
| `CephNVMeoFSubsystem` | One NVMe-oF subsystem. | [ceph-resources](../base/ceph-resources.md) |
| `CephReplication` | One RBD mirroring relation between two Ceph clusters. | [ceph-resources](../base/ceph-resources.md) |

**Add-ons, Git and GitOps**

| Kind | Purpose | Owner file |
| --- | --- | --- |
| `AddonBinding` | An add-on in one version, on a set of targets, with its inputs. | [bindings](../gitops/bindings.md) |
| `GitServer` | The Git server that holds the repositories. Bootwright builds it through a binding. | [git](../gitops/git.md) |
| `GitRepository` | One repository on a Git server. | [git](../gitops/git.md) |
| `GitOpsEngine` | The engines on a set of clusters. | [engine](../gitops/engine.md) |
| `GitOpsBinding` | Which engine applies which repository to which clusters. | [engine](../gitops/engine.md) |
| `Fleet` | A set of clusters with their active and passive hubs. | [fleet](../gitops/fleet.md) |

### Kind a package author writes

| Kind | Purpose | Owner file |
| --- | --- | --- |
| `Addon` | The descriptor of a package: its target kind, inputs, steps, and the capabilities it requires and delivers. The operator adds the package to the catalog. | [packages](../gitops/packages.md) |

### Kind the release operator writes in Git

| Kind | Purpose | Owner |
| --- | --- | --- |
| `ReleasePath` | Explicit upgrade route for a rebuild. | [versions](../gitops/versions.md) |

### Kind Bootwright writes

| Kind | Purpose | Owner file |
| --- | --- | --- |
| `AddonContent` | The `metadata.yaml` of an add-on folder in a GitOps repository. Bootwright writes its first value. After that, Git owns it. | [git](../gitops/git.md) |

### Kind the administrator of the controller host writes

| Kind | Purpose | Owner file |
| --- | --- | --- |
| `SessionAccessPolicy` | Which local accounts of the controller may open sessions to which machines and clusters. It is never in Git. | [access](../trust/access.md) |

### Recommended layout of foundation

Bootwright reads every YAML file in `foundation` and takes the kind from the document, not from the path ([input](../lifecycle/input.md)). So the layout is free. The example platform uses the layout below. Each file holds one object, except that several `Secret` objects may share a file ([objects](objects.md)).

```
environment.yaml
secrets/<topic>.yaml
entitlements/<name>.yaml
infra/providers/<name>.yaml
infra/networks/<name>.yaml
infra/network-configs/<name>.yaml
infra/os/<name>.yaml                          MachineImage, MachineInstallProfile
infra/services/<kind>-<name>.yaml             Proxy, DNSServer, NTPServer, ...
infra/machines/<name>.yaml                    a Machine that serves no cluster
infra/machines/<group>/machine-NN.yaml        <group> is the cluster the machines serve
clusters/<cluster>/cluster.yaml               OpenShiftCluster or CephCluster
clusters/<ceph-cluster>/<kind>/<name>.yaml    Ceph resources
addon-bindings/<name>.yaml
git/servers/<name>.yaml
git/repositories/<name>.yaml
gitops/engines/<name>.yaml
gitops/bindings/<name>.yaml
fleets/<name>.yaml
```

A file is named after its object, with three exceptions:

- `cluster.yaml`, the one cluster of its folder;
- `machine-NN.yaml`, a member Machine numbered within its group;
- `<kind>-<name>.yaml` under `infra/services/`, because one name serves several kinds (`default-01` is a DNS server and a time server).

The folder of a Ceph resource is named after its kind without `Ceph`, in the plural, in lower case with `-` between words: `pools`, `filesystems`, `object-gateways`. The pool `rbd` of `ceph-stretch` is in `clusters/ceph-stretch/pools/rbd.yaml`. The Machine `controller` is in `infra/machines/controller.yaml`.
