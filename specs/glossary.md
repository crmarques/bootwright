# Glossary

Each term has one meaning and one owning page. A word marked "qualified" takes
its modifier wherever two of its senses can meet; elsewhere context decides. A new term enters this page with its owner link in the same change.

## Core terms

- **Context**: a named, durable Bootwright workspace holding frozen input,
  secrets and lifecycle state ([contexts](contexts.md)). It is not a Go
  `context.Context` and not a bounded context of the architecture.
- **Context incarnation**: the recorded device and inode of a context's
  directory with its birth time or inode generation
  ([contexts](contexts.md#recorded-directory-identity)). It is no ownership
  marker.
- **Controller**: the host that runs Bootwright, and in desired state the
  Machine that `spec.controller.machineRef` names ([controller](controller.md)).
  Bare "controller" never names anything else.
- **BMC** or **management controller**: a Machine's out-of-band Redfish
  endpoint, physical or emulated ([substrates](substrates.md)).
- **Realized target**: the substrate's [frozen Machine facts](substrates.md#realized-target-fields),
  read by consumers without deriving the arm's facts again.
- **Substrate**, **provider** and **infrastructure service**: a substrate is a
  kind of infrastructure that realizes Machines (`baremetal`, `libvirt`,
  `vsphere`, `kubevirt`); a provider is one declared `InfraProvider` of one
  substrate, so `Infra` in `InfraProvider` means substrate; an infrastructure
  service is a shared service kind, managed or external, such as `Proxy` or
  `DNSServer` ([infrastructure services](infrastructure-services.md)). The
  `infrastructure-services` stage token names the stage of shared services and
  the host preparation they depend on
  ([stages](state-reconciliation.md#stages-and-the-pause-boundary)).
- **Block** and **step**: a block is the plan node, one frozen unit of the
  plan ([state reconciliation](state-reconciliation.md#plan-and-execution)); a
  step is a block as a preview or result presents it, numbered by its place in
  plan order, and `steps` is the public JSON name of that list
  ([output](cli/output.md#lifecycle-and-status-results)). An add-on
  `spec.steps` entry is an add-on step ([add-ons](api/addons.md#steps)), never a
  block.
- **Lifecycle unit**: one context's selected input revision, a complete
  validated Environment selection; the context name is its identity
  ([state reconciliation](state-reconciliation.md#lifecycle-unit)).
- **Throttle**: a name a block may carry, frozen with the plan, that bounds
  how many running blocks name it at once
  ([stages](state-reconciliation.md#stages-and-the-pause-boundary)).
- **Reservation**: a host-wide claim, such as a socket, BMC, media or machine,
  that refuses a conflicting context
  ([host reservations](infrastructure-services.md#host-reservations)).
- **Runtime**: setup publishes the controller runtime a lock and interpreter
  name ([controller](controller.md#the-controller-runtime)).
- **Acceptance**: an operator-run gate recorded in the
  [ledger](../docs/acceptance.md); in-tree gates are tests.
- **Owner**: the repository owner, who alone promotes work, accepts an
  operator-run gate row and answers an owner question
  ([scope rules](milestones.md#scope-rules)). The page that states a
  requirement is its owning page, and an object Bootwright owns is one the
  [lifecycle unit](state-reconciliation.md#lifecycle-unit) records as owned.
- **Operator**: the person who runs lifecycle commands and supplies their
  confirmations and authorizations ([project](project.md)).

## Qualified terms

- **Binding**: always a host binding, Secret binding, add-on binding or
  interface binding. A context binds the controller host it uses
  ([contexts](contexts.md#controller-relationship-and-host-binding)); an
  operation binds the exact secret material it froze
  ([secrets](secrets.md#immutable-binding-and-contexts)); a
  `ClusterAddonBinding` attaches add-ons to a cluster
  ([add-ons](api/addons.md#clusteraddonbinding)). A Machine's
  `network.interfaceMatches` matches an ethernet interface to a NIC, never
  "binds" it, since KubeVirt's interface binding is another thing
  ([machines](api/machines.md#network-configuration)).
- **Preparation**: qualified wherever its senses meet. An *attempt
  preparation* is the bounded record a running attempt publishes before it may
  change the host ([operation records](state-reconciliation.md#operation-records));
  a *preparation* operation is an apply whose plan carries a preparation scope and only the blocks
  it needs, such as disk discovery, which the apply after it follows
  ([selecting apply targets](state-reconciliation.md#selecting-apply-targets));
  *host preparation* is the work a Machine needs before the blocks that depend
  on it ([host preparation relation](state-reconciliation.md#host-preparation-relation)).
- **Registration**: bare, as in "refuses before registration", the lifecycle
  operation's registration, which freezes its plan and records the operation; a
  refusal before it emits no receipt
  ([state reconciliation](state-reconciliation.md#plan-and-execution),
  [CLI](cli.md#lifecycle-behavior)). An installed system's registration with the
  Red Hat subscription service or a Satellite is written *subscription
  registration* wherever the two senses meet
  ([managed OS](managed-os.md#registration)).
- **Interface**, **NIC** and **vNIC**: an interface is an OS netdev, such as an
  NMState `interfaces[]` entry or a `network.addresses[].interface`; a NIC is
  one MAC-bearing port or function, `hardware.nics[]`, hardware or virtual
  ([machines](api/machines.md#os-lifecycle-and-substrate-invariants)); a vNIC
  is the NIC a libvirt, KubeVirt or vSphere guest presents, one per
  `hardware.nics[]` entry in order. A bond member is the
  interface that NMState `link-aggregation.port` lists; a listener port is a
  TCP or UDP service port.
- **Stop**: a declared diagnostic of a Bootwright command, with one code, its
  certainty and its recovery ([stop catalog](cli/stops.md)).
  A worker's reason and detail are not a stop's Cause
  ([adapter-run stops](cli/stops.md#stop-vocabulary)).
- **Segment** and **Network**: a segment is one provider network a NIC is
  cabled to, an `InfraProvider` `segments[]` entry or a managed `Network` of
  that provider, carrying its Networks untagged or tagged with an MTU capacity
  ([machines](api/machines.md#machine-profiles-and-segments)); a `Network` is
  one layer-2 network with its VLAN and subnets ([networks](api/networks.md)).
  "Attachment" names neither.
- **Profile**: a machine profile, install profile
  ([`MachineInstallProfile`](api/machines.md#machineinstallprofile)), add-on
  profile ([`ClusterAddonProfile`](api/addons.md#clusteraddonprofile)) or
  acceptance profile (a row of a coverage page, such as the
  [Ceph profile catalog](ceph-coverage.md#profile-catalog)). Another profile
  is written with its qualifier, such as a trust profile or a runtime profile.
- **Add-on**: what a `ClusterAddonBinding` attaches to a cluster: a built-in
  **package** or an **authored add-on**, never both senses at once
  ([add-ons](add-ons.md)).
- **Package**: always a built-in add-on package, a registry entry compiled into
  the executable ([add-ons](add-ons.md#built-in-packages-and-selection)). An
  operating-system package and an OLM package are written with that
  qualifier.
- **Authored add-on**: a `ClusterAddon` the operator declares, admitted as data
  ([add-ons](add-ons.md#trust-boundary),
  [`ClusterAddon`](api/addons.md#clusteraddon)). It is never an "add-on
  package".
- **Capability**: always an add-on
  capability token (what an [add-on](api/addons.md#clusteraddon) provides or
  requires for ordering), a lifecycle capability (a module of one bounded
  context, [architecture](architecture.md#adding-a-lifecycle-capability)) or,
  in the architecture's dependency rules, a consumer-owned contract: a Go
  interface or function, or an Ansible named capability
  ([architecture](architecture.md#dependency-direction-and-communication)).
- **Implementation**: the registry entry a block freezes, with a versioned
  identity, a content digest and an adapter entry point
  ([architecture](architecture.md#implementations-and-version-variation)). A
  member of a union is an **arm** ([api](api.md#unions)), never an
  implementation. A **variant** is the domain distinction a union's `type`
  names ([unions](api.md#unions)), never a registry entry or a release
  difference.
- **Version specialization**: a record that varies one seam of a component's
  general flow by a release difference, with an id, the seam, one of the
  seam's declared cases and a condition over facts
  ([architecture](architecture.md#implementations-and-version-variation)).
  Its alternatives are cases, never variants.
- **Evidence**: a durable record of what a block or the context observed or
  did. Its kinds are written with their qualifier, such as context mutation
  evidence
  ([state reconciliation](state-reconciliation.md#context-mutation-evidence)),
  block evidence ([transitions](state-reconciliation.md#block-transitions)),
  completion evidence
  ([handoff](state-reconciliation.md#bootstrap-completion-and-gitops-readiness))
  or ownership evidence.
- **Receipt**: an acknowledged durable record that an effect step completed.
  Its kinds are written with their qualifier, such as the lifecycle receipt,
  the four final lines of an operation ([cli](cli.md#lifecycle-receipt)), the
  setup receipt, which names the interpreter setup prepared
  ([controller](controller.md#the-controller-runtime)), or an
  [ownership receipt](add-ons.md#ownership-receipts).
