# Handover

- **Area:** `handover` (rules keep their `PRODUCT-n` IDs)
- **Owns:** Which writer owns each result, when ownership moves, and what must
  work without Bootwright
- **Related:** [engine](../gitops/engine.md), [bindings](../gitops/bindings.md),
  [recovery](recovery.md), [safety](safety.md)

## Model

Each result has one owner at a time. Bootwright moves content to the GitOps
engine only after it verified the content at its destination
([engine](../gitops/engine.md)).

| Responsibility | Owner | How a change reaches the platform |
| --- | --- | --- |
| Machines, operating systems, services, clusters and their bindings | The selected `blueprint` commit | The operator reviews a plan and runs Bootwright. |
| Direct Kubernetes content | The pinned package and its binding | Bootwright applies it on demand, until an approved transfer. |
| First GitOps content | The package and its binding, until the first write to Git | Bootwright seeds the repository and prepares the hand-off. |
| Layer values, manifests and child engine files | The selected commits of the layer and of the engine repository | The engine applies merged changes. |
| Vendor upgrades, placement and failover | The vendor's tools and controllers | The operator or a controller uses the vendor interface. |
| Recovery | The operator, who selects a verified recovery point | Bootwright restores infrastructure and GitOps routes. Data owners restore their data. |

Bootwright keeps three things after a transfer, because they grant rights: the
root engine files, the project limits and the read login of the engine. The
engine package itself also stays a Bootwright package (DEC-97).

A goal can be smaller than a whole platform: one service, one cluster, or
clusters with direct content only. Git and an engine are needed only when a
binding asks for them.

## Rules

- **PRODUCT-3** Bootwright MUST deliver each step through the owner that its
  [binding](../gitops/bindings.md) names. It runs direct steps and the engine
  package itself. It runs a step that Git owns only for a prerequisite of the
  managed Git server, or for an explicit release replay
  ([versions](../gitops/versions.md)).
- **PRODUCT-4** After Bootwright has written a value to Git once, it MUST read
  that value from the selected Git content in every later operation, also in a
  rebuild.
- **PRODUCT-5** Bootwright MUST tell a rebuild from the current desired state
  apart from the restoration of a recovery point. Before it starts either
  one, it names the dependencies that are unavailable and the changes that are
  pending.
- **PRODUCT-17** A transfer, to an engine or to people, MUST go through these
  steps in order. Each one ends with its record.

  | Step | What Bootwright does |
  | --- | --- |
  | Name | The plan names the exact things, the writer that has them, the one that gets them, the pinned desired state, the Secrets by name and each right that Bootwright keeps. |
  | Stop | Bootwright ends its own writes to these things. |
  | Verify | It proves that the new owner reads that state and controls those things. |
  | Record | It records the transfer. From then on the new owner writes. |

- **PRODUCT-18** While a transfer is not recorded and the new owner has not
  written, Bootwright MUST keep the right to write. After an interruption it
  observes both sides first. When it cannot tell whether the new owner wrote,
  it holds each write to these things (`safety.unknown-state`). A lost
  connection never gives a transferred thing back.
- **PRODUCT-11** A plan without Git delivery MUST be complete when its own
  effects and needs are verified. It needs no remote Git server and no engine.
  Local history, identity and recovery evidence stay after it ends.
- **PRODUCT-12** The report of an operation MUST say which goals were
  verified, which dependencies others supplied, and which writer owns each
  result. An empty GitOps path proves no delivered workload.
- **PRODUCT-13** A finished platform MUST run without the Bootwright program,
  its context, its keyring and its scheduled jobs. No installed service may
  call Bootwright, or need its code, to restart, reconcile, renew, grow, upgrade
  or restore. Bootwright MUST refuse rendered cluster content that holds a
  Bootwright API object or its CRD. Passive owner marks may stay. A successful
  provisioning alone does not prove this independence.
- **PRODUCT-19** `status`, the plan and the report of an `apply` MUST list
  what the platform still has from this controller, with each object, what
  happens without it and the way to end that. When nothing stops or ends
  without the controller (the first two rows), they say "runs independent of
  this controller". Missing evidence is `unknown`, never "independent".

  | What | Without this controller | How it ends |
  | --- | --- | --- |
  | A managed service, a provider or a machine that runs on the controller | It stops. | Move it to another Machine, or let others run it. |
  | A certificate or login that Bootwright issued and nobody else renews | It works until the shown date. | Give the Secret one of your own authority, or renew it as the extension documents (PRODUCT-20). |
  | A value that only the keyring holds: the key of a Machine, an administrator kubeconfig, the key of a generated authority | The platform runs, but nobody can get in or sign with it. | Save it in your own vault with `secret reveal --output-file`. |
  | Direct content of an add-on, the engine package, and its root file, project limits and read login | It runs. | Move the content to Git. Change the rest in the vendor's way after Bootwright is retired. |
  | What `blueprint` fills into a service or a client: DNS records, targets of a load balancer, mirrored images | It runs. | Change it with an `apply`, or in the service itself after Bootwright is retired. |
  | Recovery points of the context | It runs, without that way back. | Back up each service with the vendor's tools. |

- **PRODUCT-20** The spec of each extension MUST say, for each thing that it
  leaves running, how an operator starts, renews, upgrades and restores it with
  the vendor's own tools ([EXTENSIONS-25](../core/extensions.md)). What cannot
  be done without Bootwright is a defect of the extension.
- **PRODUCT-21** What Bootwright leaves running MUST start again by itself
  when its host starts again or fails over, by a setting of the vendor's
  product: an enabled unit, a network or a virtual machine that starts with
  its host, a run strategy. A thing that the operator or a plan stopped
  through Bootwright stays off. A physical host, also an emulated one, follows
  its own power policy. Where the product decides this for a whole host or
  cluster, the extension says so.
- **PRODUCT-14** Before Bootwright is retired, the operator MUST have
  independent administration, renewal and recovery for every service that
  stays, also for those on the controller host. Bootwright writes are frozen
  first. A native change after that MUST be taken into the desired state and
  the records, or undone, before any further Bootwright write. The checks are in the
  [handover guide](../../knowledge_base/operations/handover.md).
