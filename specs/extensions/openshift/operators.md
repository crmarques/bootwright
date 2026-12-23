# OLM operators

- **Extension:** `openshift` (rules `OPENSHIFT-n`, `PACKAGES-n`, `VERSIONS-n`)
- **Implements:** `Gate`
- **Owns:** The approval of the first InstallPlan of an operator, and the proof
  of its installed version
- **Related:** gates (`gitops/packages.md`),
  [releases](releases.md), `gitops/compatibility.md`,
  `gitops/engine.md`
- **Background:** `knowledge_base/openshift/operators-and-olm.md`

## Model

The Operator Lifecycle Manager (OLM) installs an operator from a catalog.

| OLM resource | Meaning |
| --- | --- |
| `Subscription` | Selects catalog (`source`, `sourceNamespace`), `channel`, `startingCSV` and `installPlanApproval`. |
| `CatalogSource` | A catalog, from an image. |
| `InstallPlan` | One install or upgrade that waits for `InstallPlan.spec.approved: true`. |
| CSV | `ClusterServiceVersion`: one version of an operator. |

An add-on step selects the gate of this extension with
`flow[].gates[].extension: openshift`. The gate approves the first InstallPlan
of one Subscription. Its `config` names the `namespace` and the
`subscription`, which another operator may have created. `expect` maps
`startingCSV`, `channel`, `catalogSource` or `catalogImage` to a string value
input of the same step.
`reviewedUpgrades: true` is only for the operator of a GitOps engine.

| Who | Decides |
| --- | --- |
| The selected Git tree | Subscription, catalog and starting version at the installation |
| An authorized person or policy | The approval of each later InstallPlan |

After a transfer, the owner of the operator keeps the starting version and the
catalog in Git in step with each approved upgrade, so that a rebuild installs
the same version. The engine's own operator has a
separate owner (`gitops/engine.md`).

### Vendor tools

| Effect | Vendor tool or resource | Vendor document |
| --- | --- | --- |
| Read the Subscription and its InstallPlan | `Subscription`, `InstallPlan`, `ClusterServiceVersion` | [OLM Subscription](https://olm.operatorframework.io/docs/concepts/crds/subscription/) |
| Approve the first install, or an upgrade of the engine's operator | `InstallPlan.spec.approved: true` | [OLM Subscription](https://olm.operatorframework.io/docs/concepts/crds/subscription/), [Administrator tasks for Operators](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/html/operators/administrator-tasks#olm-upgrading-operators) |

## Rules

### Configuration and offline checks

- **OPENSHIFT-116** `expect` MUST give exactly one of `catalogSource`, the name
  of an existing catalog, and `catalogImage`, a full image reference pinned by
  SHA-256 digest. The namespace of the catalog is the one in the Subscription.
  Bootwright checks literal values when it admits the binding, and effective
  values after rendering.
- **VERSIONS-17** An add-on that supplies the `CatalogSource` MUST pin its
  image by SHA-256 digest in the same step folder as the Subscription, as the
  selected gRPC catalog with the image of `catalogImage`. Bootwright MUST NOT
  make a separate inventory of cluster catalogs. See DEC-89.
- **OPENSHIFT-117** `validate` MUST compare the effective Subscriptions,
  channels, catalogs, approval mode and expected CSVs of the rendered content
  with the inputs, overlays and shared templates included (COMPATIBILITY-8).
  It resolves a packaged catalog by name and namespace in that same render,
  and compares its image with the declared digest.
- **OPENSHIFT-118** Where an operator creates the Subscription, `validate` MUST
  check the rendered settings of the parent and the expected identity of the
  Subscription before publication. The live Subscription, its manual policy
  and the matching InstallPlan are required at the execution.

### The first InstallPlan

- **OPENSHIFT-119** The gate MUST read the Subscription, CatalogSource,
  InstallPlan and CSV from the live API of the target cluster, and for a
  `Fleet` from that of the active hub (PACKAGES-4, PACKAGES-9).
- **PACKAGES-12** The gate MUST approve only when every row holds. Missing
  evidence or a mismatch blocks (`packages.approve-mismatch`).

  | What | Requirement |
  | --- | --- |
  | Live Subscription | `installPlanApproval: Manual`, and the catalog name and namespace of the rendered one |
  | Live CatalogSource | The pinned image, when one is pinned |
  | First InstallPlan | The same catalog for the expected CSV |

- **VERSIONS-15** On an installation, a rebuild included, the gate MUST check
  the selected Subscription, catalog, channel and `startingCSV` against the
  first InstallPlan. Another version or an unexpected dependency blocks the
  approval.
- **PACKAGES-11** When the first InstallPlan matches every `expect` value of
  the pinned step folder (for `applyBy: bootwright`, of the binding), and
  PACKAGES-12 and VERSIONS-15 hold, Bootwright MUST approve that exact plan. It
  MUST NOT approve a later one, except as the `gitops/engine.md`
  says for the engine's own add-on run (PACKAGES-61).
- **OPENSHIFT-120** `check` MUST answer as this table says. `approve` sets
  `InstallPlan.spec.approved: true` on exactly the plan of the effect.

  | State | Answer |
  | --- | --- |
  | The Subscription has no InstallPlan yet | `wait` |
  | The first InstallPlan may be approved (PACKAGES-11) | `pass` with the effect "approve this InstallPlan" |
  | The expected CSV is installed, or another one under VERSIONS-25 | `pass` without effect |
  | Evidence is missing or does not match | `stop` |

- **ENGINE-43** With `reviewedUpgrades: true`, in a step of an engine package
  (PACKAGES-61), the gate MUST approve the InstallPlan whose CSV equals the
  `startingCSV` of the new package version, when PACKAGES-12 holds for it, its
  catalog, channel and every other `expect` value match, it brings no
  unexpected dependency, and the operator accepted its effect. The effect is of
  the class `trust` and names the installed and the new CSV, both package
  digests, the UIDs of the Subscription and the InstallPlan, and the digest of
  the resolved plan. Once a child owns the Subscription, the gate MUST only
  observe the installed CSV and the pending plan, and approve nothing.
- **OPENSHIFT-122** An acceptance of ENGINE-43 MUST count for that one
  generation of the InstallPlan only. A changed plan stops the step, and the
  next plan shows the new one. `validate` MUST refuse `reviewedUpgrades` in an
  add-on that does not deliver `gitOpsEngine` (`packages.invalid`).
- **VERSIONS-16** For an operator that Git manages, Bootwright MUST NOT approve
  a later InstallPlan. It reports the difference between the installed CSV and
  the version that Git names (VERSIONS-18, OPENSHIFT-98).

### An installed version past the pinned one

- **VERSIONS-25** Until a transfer to Git, the gate MUST accept an installed
  CSV other than the pinned `startingCSV` only when the Subscription's own
  replacement chain reaches it (OPENSHIFT-121). Otherwise it blocks
  (`packages.approve-mismatch`). After the transfer, Git owns the
  Subscription, its approval mode, channel and `startingCSV`, and OLM may
  collect old InstallPlans. So the observation then accepts an installed CSV
  that reports `Succeeded`, and asks for no chain.
- **OPENSHIFT-121** Bootwright MUST prove the chain from the installed CSV back
  to the pinned one with InstallPlans that survive. It notes each link as
  `CSV (plan)` and approves nothing.

  | Part | Proof |
  | --- | --- |
  | Installed CSV | It reports `Succeeded`, and the CSV that it replaces is the previous one of the chain. |
  | Plan of each link | Its owner references name the UID of the Subscription. It asks for `Manual` approval, is approved, and lists the CSV. |
  | Bundle lookups of the plan | Every one was resolved from `source` and `sourceNamespace` of the Subscription. The lookup whose `identifier` is the CSV names the previous CSV as `replaces`. |
  | Order | The generation of the plans falls along the walk. |
  | Length | The walk reaches the pinned CSV. OLM keeps five InstallPlans per namespace and deletes older ones itself. So at most five upgrades can be proved, and fewer where several operators share the namespace. |

- **OPENSHIFT-132** When the plan of a link is gone, the message MUST name the
  installed CSV, the last CSV that the walk proved, and the way out: after a
  review of the upgrades, the operator sets the input that `expect.startingCSV`
  names to the installed CSV. The gate then passes without an effect
  (OPENSHIFT-120), and a rebuild installs that version. See DEC-237.

An operator that approves its own later plans passes the same proof.

### What to do when the gate stops

`packages.approve-mismatch` is a code of the core. For this gate:

1. Make the Subscription in Git `Manual`, with values equal to those of the
   step, and a `startingCSV` that the catalog offers.
2. For an installed CSV past `startingCSV`, review the upgrades, then set
   `startingCSV` in Git to the installed CSV. Do it soon: OLM deletes the older
   InstallPlans that prove the chain (OPENSHIFT-121).
3. Run `bootwright apply`.

## Kinds

- `Addon`: a step selects the gate in `flow[].gates[]`
- `Gate/implementation.yaml`: the implementation, with the schema of the
  `config` of a gate
