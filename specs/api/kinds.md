# Kinds

- **Area:** none
- **Owns:** The index of the kinds, and a recommended layout of `blueprint`
- **Related:** [objects](objects.md), [definitions](definitions.md),
  [environment](environment.md)

## Model

These are all kinds that exist. Each describes one type of thing in generic
words. An [extension](../core/extensions.md) adds no kind: it says how one
product fulfils these, and what the product has beside them goes into `config`.
`bootwright extension list --for <Kind>` shows what a controller has for a kind.

Every definition is one file under [apis/core](../../apis/README.md): fields,
defaults, change classes and references.

### Input files

The column "Extension" says where an object gets its extension
([OBJECTS-34](objects.md)):

- **required**: the object names it, and there is no such object without one.
- **optional**: Bootwright makes or runs the thing with that extension, or
  others do, and the object describes what exists. The field `managed` says
  which (OBJECTS-35). A `Network` has no such field: it is managed when it has a
  `providerRef` or an `extension`.
- **from** another object: it takes that of the object that it names.
- **no**: Bootwright does this itself, or the object only describes something.

| Kind | Purpose | Extension | Step | Contract |
| --- | --- | --- | --- | --- |
| **The environment** | | | | |
| `Environment` | Name, domains, sites, defaults and build tools. | no | no | [environment](environment.md) |
| `Secret` | A secret by type and parts, and how its value is generated. Never a value. | no | yes | [secrets](../trust/secrets.md) |
| **Machines** | | | | |
| `MachineProvider` | Where machines come from, and how Bootwright reaches it. | required | when it creates or emulates machines | [providers](../infra/providers.md) |
| `BareMetalHost` | A physical host and the address of its hardware controller. | from its provider | no | [machines](../infra/machines.md) |
| `Machine` | One machine: its hardware, disks, networks, site and who installs its operating system. | from its provider, and from its `MachineOS` | yes | [machines](../infra/machines.md) |
| `MachineOS` | An operating system: its image and how it is installed. | required | its image | [os](../infra/os.md) |
| **Networks** | | | | |
| `Network` | A network: subnets, gateways, VLAN, MTU capability and sites. | optional, or from its provider | yes | [networks](../infra/networks.md) |
| `MachineNetworkConfig` | How the interfaces of a machine attach to networks, with routes and DNS servers. | no | no | [networks](../infra/networks.md) |
| `EgressProfile` | A proxy endpoint and bypass policy for clients. | no | no | [services](../infra/services.md) |
| **Services** | | | | |
| `ArtifactServer` | Gives files, such as installation media, to machines. | optional | when managed | [services](../infra/services.md) |
| `DNSServer` | Answers names for machines and clusters. | optional | when managed | [services](../infra/services.md) |
| `NTPServer` | Gives the time. | optional | when managed | [services](../infra/services.md) |
| `Proxy` | An HTTP and HTTPS proxy. | optional | when managed | [services](../infra/services.md) |
| `Registry` | A container image registry or mirror. | optional | when managed | [services](../infra/services.md) |
| `LoadBalancer` | The load balancer in front of cluster endpoints. | optional | when managed | [services](../infra/services.md) |
| `OIDCProvider` | An external identity provider. | no | no | [services](../infra/services.md) |
| `LDAPServer` | An external directory server. | no | no | [services](../infra/services.md) |
| **Clusters** | | | | |
| `KubernetesCluster` | A Kubernetes cluster: one that Bootwright builds, or one that exists. | optional | when managed | [clusters](../infra/clusters.md) |
| `StorageCluster` | A storage cluster that Bootwright builds. | required | yes | [clusters](../infra/clusters.md) |
| **Storage** | | | | |
| `StoragePool`, `FileSystem` | One pool, or one shared file system, of a storage cluster. | from its cluster | yes | the extension |
| `ObjectGateway`, `ObjectUser`, `Bucket` | S3: a gateway, a user of it, and a bucket. | from its cluster | yes | the extension |
| `StorageResource` | Any other resource, of a `type` that only the product of the cluster has. | from its cluster | yes | the extension |
| **Git and content** | | | | |
| `GitServer` | The Git server that holds the published repositories. | optional | yes | [git](../gitops/git.md) |
| `GitRepository` | One repository on a Git server. | from its server | yes | [git](../gitops/git.md) |
| `GitOpsEngine` | The engine on a set of clusters. | required | per target | [engine](../gitops/engine.md) |
| `GitOpsBinding` | What one repository may deliver to which clusters. | from its engine | per target | [engine](../gitops/engine.md) |
| `AddonBinding` | An add-on version, its targets, its inputs and its delivery owner. | no | per target | [bindings](../gitops/bindings.md) |
| `Fleet` | A set of clusters with their active and passive hubs. | no | yes | [fleet](../gitops/fleet.md) |

The column "Step" says when an object is a step of its own (PLAN-79).

### Other places

| Kind | Purpose | `location` | Contract |
| --- | --- | --- | --- |
| `Extension` | Descriptor of an extension. | `package` | [definitions](definitions.md) |
| `Implementation` | One implementation of an interface. | `package` | [definitions](definitions.md) |
| `Conformance` | What the conformance suite of an extension runs. | `package` | [harness](../harness.md) |
| `KindDefinition` | One kind. | `core` | [definitions](definitions.md) |
| `InterfaceDefinition` | One interface of the core. | `core` | [interfaces](../core/interfaces.md) |
| `Addon` | Descriptor of an add-on: target, inputs, steps, capabilities. | `package` | [packages](../gitops/packages.md) |
| `AddonContent` | The `metadata.yaml` of an add-on folder in a GitOps repository. | `layer` | [git](../gitops/git.md) |
| `ReleasePath` | The route of a rebuilt cluster to the release in Git: `replay.yaml`. | `layer` | [versions](../gitops/versions.md) |
| `SessionAccessPolicy` | Which local accounts may open sessions to which machines and clusters. | `controller` | [access](../trust/access.md) |

### Recommended layout of `blueprint`

Bootwright takes the kind from the document, not from the path. So the layout
is free. The [example platform](../../apis/examples/cloud-platform/README.md) uses this
one:

```
environment.yaml
secrets/<topic>.yaml
infra/providers/<name>.yaml
infra/hosts/<provider>/<name>.yaml
infra/networks/<name>.yaml
infra/network-configs/<name>.yaml
infra/os/<name>.yaml
infra/services/<kind>-<name>.yaml       ArtifactServer, DNSServer, ...
infra/machines/<name>.yaml              a Machine that serves no cluster
infra/machines/<cluster>/machine-NN.yaml
clusters/<cluster>/cluster.yaml         a KubernetesCluster or a StorageCluster
clusters/<cluster>/<kind>/<name>.yaml   objects that belong to that cluster
addon-bindings/<name>.yaml
git/servers/<name>.yaml
git/repositories/<name>.yaml
gitops/engines/<name>.yaml
gitops/bindings/<name>.yaml
fleets/<name>.yaml
runbook/                                written by Bootwright, never read as input
```

A file is named after its object. The exceptions are `cluster.yaml`,
`machine-NN.yaml`, and the files of services, because one name may serve
several kinds.
