# Glossary

Each term has one meaning and one owning page. A word marked "qualified" takes
its modifier wherever two of its senses can meet; elsewhere context decides. A new term enters this page with its owner link in the same change.

## Core terms

- **Context**: a named, durable Bootwright workspace holding frozen input,
  secrets and lifecycle state ([contexts](contexts.md)). It is not a Go
  `context.Context` and not a bounded context of the architecture.
- **Recorded directory identity**: the recorded device and inode of a context's
  directory with its birth time or inode generation
  ([contexts](contexts.md#recorded-directory-identity)). It is no ownership
  marker; the `incarnation` members of a selection receipt and of a disk-selection
  binding, and the `incarnation` an agent install passes to its automation, hold it.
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
  plan order. Operator text calls the units steps. `steps` is the public JSON name of that list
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
- **Power off**: turn off a Machine. A plan names the Machines that need
  this transition under `Power off before running`.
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
- **Field projection**: a capability's typed spec fragment observed from a
  block's evidence through its `Projector`, which `diff` folds into the real
  side ([readings](state-reconciliation.md#readings-and-their-fold)); never the
  evidence an operation state implies, which is implied evidence.
- **Receipt**: a durable record that something completed, always written with
  its qualifier: the lifecycle receipt, the four final lines of an operation
  ([cli](cli.md#lifecycle-receipt)); the setup receipt, which names the
  interpreter setup prepared
  ([controller](controller.md#the-controller-runtime)); an
  [ownership receipt](add-ons.md#ownership-receipts); a block's evidence,
  which its capability alone decodes
  ([attempt outcomes](state-reconciliation.md#attempt-outcomes)); a removal
  receipt, a destroy attempt's preparation
  ([operation records](state-reconciliation.md#operation-records)); a
  selection receipt, one change of a context's selected revision
  ([contexts](contexts.md#desired-revision-selection-history)); and an
  invocation receipt, one admitted apply command in the apply invocation
  ledger ([operation records](state-reconciliation.md#operation-records)).

## Lifecycle terms

Each lifecycle word below names one concept; the word in backticks is the one
the operator reads in output.

- **Operation**: one registered run of a verb over one frozen plan, an apply
  or a removal (`destroy`), with its records under `operations/<id>`; output
  names it `op-<id>` ([operation records](state-reconciliation.md#operation-records)).
- **Invocation**: one command run of a verb. One operation may take several:
  an apply's continuations each add an invocation receipt to its ledger,
  which `status` counts as `applyInvocations`
  ([traversal and bounds](contexts.md#traversal-and-bounds)).
- **Attempt**: one numbered try of one block's effect, recorded `running`
  before its first side effect and settled with the outcome the table assigns
  ([attempts](state-reconciliation.md#attempts-and-unknown-outcomes)).
- **Resolution**: the read-only observation that moves an `unknown` block,
  started only by repeating the operation's verb
  ([resolution outcomes](state-reconciliation.md#resolution-outcomes)).
- **Preparation**: always qualified. An attempt's preparation, the prepared
  record, is the one bounded object a running attempt publishes before it may
  change the host, its capability's durable authorization to act on it: an
  apply's preparation or a destroy's removal receipt
  ([operation records](state-reconciliation.md#operation-records)). An
  explicit or automatic preparation is the discovery run that plans the
  closure of a Machine's inventory steps before installation
  ([root-disk discovery](managed-os.md#automatic-root-disk-discovery)).
- **Revision**: one immutable snapshot of a context's selected input,
  `rev-<id>` ([contexts](contexts.md#frozen-input-and-provenance)).
- **Lineage**: an apply with every apply that names it as `predecessor`, such
  as an additive or restoring apply; a fresh destroy takes back the whole
  lineage ([removal over a lineage](state-reconciliation.md#removal-over-a-lineage)).
- **Ownership fold**: the one reading, `reconciliation.Fold`, of what a
  context's operations own; every reader of a lineage asks it
  ([step life](state-reconciliation.md#step-life)).
- **Creating apply**: for one step, the apply whose record created the step's
  effect after the last take-back, which the fold names with the block that
  apply froze ([step life](state-reconciliation.md#step-life)).
- **Settle**: a verb settles when durable state already proves its work: it
  reports the completed operation `done` and registers nothing
  ([lifecycle unit](state-reconciliation.md#lifecycle-unit)).
- **Finalize**: record an operation whose blocks are all `done` as `done`,
  then release its reservations and Secret bindings and publish its evidence
  ([lifecycle unit](state-reconciliation.md#lifecycle-unit)).
- **Mutation evidence**: a context's `operation` and `ownership` record. The
  context guard grants `context update` and deletion from it, and it is a
  decision input to finalization, the refusal of evidence no index accounts
  for and a fresh apply's re-proof; it never permits lifecycle work
  ([evidence](state-reconciliation.md#context-mutation-evidence)).
- **Implied evidence**: the mutation evidence an operation's verb and state
  imply, which its context carries once its finalization completed, such as
  `applied` and `retained` for a completed apply
  ([evidence states](state-reconciliation.md#evidence-states)).
- **Pristine**: context mutation evidence that proves the context owns
  nothing, which admits a deletion without `--allow-orphans`
  ([evidence](state-reconciliation.md#context-mutation-evidence)).
- **Supersede** and **replace**: a fresh removal supersedes an apply that has
  not completed, removing every block it started, and replaces a failed
  removal, which is never continued
  ([supersession](state-reconciliation.md#removal-order-and-supersession)); a
  staged destroy `replaces` the staged destroy it widens
  ([staged destroy](state-reconciliation.md#staged-destroy)).
- **Stage**: one of `controller`, `infrastructure-services`, `substrates`,
  `machines`, `clusters` and `add-ons`, which `apply --stage` selects; the four
  from `substrates` up also name a destroy's floor
  ([stages](state-reconciliation.md#stages-and-the-pause-boundary)).
- **Phase**: always qualified. An attempt or resolution record's `phase` says
  how far it went ([operation records](state-reconciliation.md#operation-records));
  a removal phase is one step of the online and pre-stop removal order
  ([quiescence](state-reconciliation.md#quiescence-before-removal)); a stop at
  level `removal-phase` ends one such phase ([stops](cli/stops.md#stop-vocabulary)).
- **Floor**, **scope**, **kept** and **taken back**: the words of a
  [staged destroy](state-reconciliation.md#staged-destroy), which owns their
  meaning; output lists the applies a destroy takes back as `takesBack`.
- **Widening**: a `destroy --from-stage` at a lower floor, or naming more
  clusters, over an unfinished staged destroy, which it replaces; a `destroy`
  without `--from-stage` continues it instead
  ([staged destroy](state-reconciliation.md#staged-destroy)).
- **Trimmed**: the rest of a context after a staged destroy, some stages taken
  back and the rest kept; an apply over it is a restoring apply
  ([restoring apply](state-reconciliation.md#restoring-apply)).
- **Released**: always qualified. An operation releases its reservations and
  Secret bindings when it finalizes ([lifecycle unit](state-reconciliation.md#lifecycle-unit));
  a released Machine is a physical Machine whose own step, which only releases
  its claim on the server, a staged destroy takes back
  ([staged destroy](state-reconciliation.md#staged-destroy)).
- **Relaxation**: an `--authorize erase=<machine>:<method>` token that lowers
  one Machine's declared erase for one destroy
  ([erase relaxation](state-reconciliation.md#erase-relaxation)).
- **Claim**: one host [reservation](#core-terms) entry a context publishes, exclusive or
  shared; a shared claim, such as `media:<filename.iso>`, conflicts with no
  other claim ([host reservations](infrastructure-services.md#host-reservations)).
- **Containment**: a Machine whose power the node Machines of its host
  cluster contain, such as a KubeVirt Machine, is read through them, never
  natively
  ([power](state-reconciliation.md#power-before-a-new-apply-or-destroy)).
- **Host readiness**: Ceph's read-only proof of a host's prepared devices
  before and after OSD creation
  ([Ceph devices](ceph.md#devices-and-destructive-ownership)).
- **Directory birth**: the birth time or inode generation a recorded directory
  identity holds beside device and inode
  ([recorded directory identity](contexts.md#recorded-directory-identity)).
- **ownershipId**: the opaque random context identity of a deferred design,
  not built ([context ownership](deferred/context-ownership.md)).
- **Monitor-map incarnation (Ceph)**: the creation time of a Ceph cluster's
  monitor map, read with `ceph mon dump`, which is the `incarnation` member of
  every `storage-ceph-core-v1` evidence
  ([Ceph evidence](ceph.md#evidence-pools-images-cephfs)). It is Ceph's own
  value, no context or ownership identity.
