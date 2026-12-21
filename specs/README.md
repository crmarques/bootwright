# Bootwright specifications

- **Area:** none
- **Owns:** contract map and reading conventions

Bootwright bootstraps a platform from the desired state that the operator
declares through its API kinds, and orchestrates its lifecycle. It plans the
steps and drives vendor tools on demand. GitOps is a first-class route and no
requirement: after verified transfer, the engine reconciles Git-owned content
without Bootwright. Start with [what Bootwright does and does not
do](product.md#responsibilities) and the [architecture](architecture.md).

These contracts describe target behavior. Check the [plan](../PLAN.md) for
implementation evidence, the [backlog](../BACKLOG.md) for remaining work and
[decisions](decisions.md) for unresolved assumptions.

## Where to start

- **Provision one component.** Try the [standalone service](../examples/standalone/README.md) and the [selection rules](lifecycle/plan.md).
- **Build a platform.** Start with [the operator journey](product.md),
  [input validation](lifecycle/input.md) and [apply](lifecycle/apply.md).
- **Hand control to GitOps.** Try the [delivery example](../examples/delivery/README.md) and follow the [bindings](gitops/bindings.md),
  [publication](gitops/git.md) and [engine](gitops/engine.md) rules.
- **Change a running installation.** Read [compatibility](gitops/compatibility.md),
  [upgrades](gitops/versions.md) and [retirement](lifecycle/destroy.md).
- **Recover from loss.** Start with [state and backup](lifecycle/state.md),
  then check [ownership](lifecycle/safety.md) and [credentials](trust/secrets.md).

## Map

Each contract has one owner. Follow links to shared definitions.

| File | It answers |
| --- | --- |
| **Principles and terminology** | |
| [README.md](README.md) | Navigation and contract conventions. |
| [product.md](product.md) | Product identity, what Bootwright does and does not do, stages, ownership, the extension contract, principles and the operator journey. |
| [glossary.md](glossary.md) | Operator and design terminology. |
| [architecture.md](architecture.md) | The parts of the product, what runs where, and the rules that keep the design. |
| [decisions.md](decisions.md) | Which choice was made where there were alternatives, what was rejected, and which decisions are open. |
| **Authoring** | |
| [api/objects.md](api/objects.md) | The envelope, names, labels, selectors, target sets, references, strict input, defaults, change classes, where objects live. |
| [api/yaml.md](api/yaml.md) | Block layout, indentation and spacing for all YAML that Bootwright writes or ships. |
| [api/kinds.md](api/kinds.md) | All kinds, who writes each one, which file owns it, and the layout of `blueprint`. |
| [api/environment.md](api/environment.md) | The `Environment` kind: sites, domains, shared defaults, the versions of the build tools. |
| **Infrastructure** | |
| [base/controller.md](base/controller.md) | The controller host: `controller install`, `controller uninstall`, client tools, who may run Bootwright, logs. |
| [base/providers.md](base/providers.md) | `MachineProvider`: bare metal, libvirt, vSphere and KubeVirt, and how each creates and removes machines. |
| [base/machines.md](base/machines.md) | `BareMetalHost` inventory and `Machine` claims, placement, disks, OS selection, discovery, power and erase. |
| [base/networks.md](base/networks.md) | `Network` and `MachineNetworkConfig`: addresses, VLANs, bonds, MTU, DNS, gateway. |
| [base/os.md](base/os.md) | `MachineImage`, `MachineInstallProfile`, `Entitlement`: the RHEL install, registration, update mode. |
| [base/services.md](base/services.md) | Egress profiles, proxy, DNS, NTP, artifacts, registries, mirrors, load balancing and identity services. |
| [base/openshift.md](base/openshift.md) | `OpenShiftCluster`: the install, endpoints, networking, checks before the first boot, a worker, removal. |
| [base/ceph.md](base/ceph.md) | `CephCluster`: bootstrap with cephadm, hosts, networks, services, stretch mode, logins, removal. |
| [base/ceph-resources.md](base/ceph-resources.md) | The Ceph resource kinds: pools, file systems, object gateways, object users, buckets. |
| **Add-ons and GitOps** | |
| [gitops/packages.md](gitops/packages.md) | `Addon` and the package format: steps, inputs, checks, playbooks, the default add-ons. |
| [gitops/bindings.md](gitops/bindings.md) | `AddonBinding`: which add-on, in which version, on which targets, with which inputs. |
| [gitops/git.md](gitops/git.md) | `GitServer`, `GitRepository`, `AddonContent`: copies, publish, sync back, what Bootwright writes to Git. |
| [gitops/engine.md](gitops/engine.md) | `GitOpsEngine`, `GitOpsBinding`: the bootstrap set, Application files, the hand-off. |
| [gitops/versions.md](gitops/versions.md) | OpenShift release selection and `ReleasePath`, OLM operators and Ceph upgrades. |
| [gitops/compatibility.md](gitops/compatibility.md) | Checks before publication and rebuild, the compatible mark and repairs. |
| [gitops/fleet.md](gitops/fleet.md) | `Fleet`: hubs and members, and what Bootwright does not do for them. |
| **Lifecycle** | |
| [lifecycle/input.md](lifecycle/input.md) | How input files become objects, and how `validate` checks them. |
| [lifecycle/plan.md](lifecycle/plan.md) | The step model, requests and records, observation answers, order, `diff`. |
| [lifecycle/apply.md](lifecycle/apply.md) | What one `apply` does, in which order, and how it fails, waits and rebuilds. |
| [lifecycle/destroy.md](lifecycle/destroy.md) | What `destroy` and `forget` remove or drop, in which order, and what they refuse. |
| [lifecycle/maintenance.md](lifecycle/maintenance.md) | Attended member and disk replacement: the `maintenance` commands, the maintenance freeze and the replacement evidence. |
| [lifecycle/rehearsal.md](lifecycle/rehearsal.md) | The lab cases under `labs/`, `labs/render.sh` and what the lab tests prove about each case and switch. |
| [lifecycle/safety.md](lifecycle/safety.md) | Ownership proof, claims, holds, taking back, consent and the acceptance id, the classes of sensitive effects. |
| [lifecycle/state.md](lifecycle/state.md) | What a context holds, `blueprint` and its commits, operations, backup, restore, `status`, `logs`, `get`. |
| **Trust and access** | |
| [trust/trust.md](trust/trust.md) | Declared sources, TLS, the catalog, host identity, who administers what. |
| [trust/secrets.md](trust/secrets.md) | `Secret`: types, parts, the keyring, generation, expiry, rotation, the `secret` commands. |
| [trust/access.md](trust/access.md) | Sessions to machines and clusters, `machine enroll`, `SessionAccessPolicy`. |
| **Command line** | |
| [cli/cli.md](cli/cli.md) | The grammar, global and selection flags, `--yes`, `--accept`, `--dry-run`, `version`, `help`, `completion`, `explain`, `schema`. |
| [cli/output.md](cli/output.md) | Text, JSON and YAML output, exit codes, the diagnostic model and its classes. |
| [cli/commands.md](cli/commands.md) | The command tree: each command with its flags, its mark and its owner file. |

## How to read a contract

- Find the owner by [kind](api/kinds.md), [command](cli/commands.md) or
  [term](glossary.md). The file stem identifies the area. For example,
  [apply](lifecycle/apply.md) owns `APPLY-1`, `APPLY-S2` and
  `apply.step-failed`. Hyphens stay in the name, as in `CEPH-RESOURCES-1`.
  Files marked `Area: none` are indexes or supporting references.
- Numbered rules, field tables and diagnostic rows define the contract.
  A rule can incorporate a named table or procedure. Only capitalized
  MUST, MUST NOT, SHOULD and MAY in rules carry RFC 2119 and RFC 8174
  meanings. Examples illustrate the contract. A scenario's `Proves:`
  line names the rules it exercises. A scenario alone supplies no test
  evidence. `[hardware]` requires verification on physical equipment.
- Every sentence inside a numbered rule binds as part of that rule, with or
  without a capitalized keyword. Prose under `Rules` binds only where a rule
  names its heading, as in "as `Heading name` states". Other prose explains
  or describes a human procedure, so an obligation belongs in a numbered
  rule.
- A new rule states one obligation that one test can prove. A further
  obligation takes its own ID, and a long procedure goes into a named table
  that the rule incorporates.
- A rule followed by `Rests on DEC-n.` depends on a proposed
  [decision](decisions.md) and stays conditional until it is settled.
  `See DEC-n.` points to the rationale of a settled decision.
- Rule and scenario IDs are stable references, independent of reading order.
  IDs are append-only: a new rule takes the file's highest number plus one,
  and an ID is never reused or renumbered. Splitting a rule keeps the old ID
  for the first part.
- A test claims evidence for a rule or scenario with a comment
  `// Proves: AREA-n, AREA-Sn` in Go, or `# Proves: AREA-n` in Python.

## Shared definitions

| Shared definition | Owner |
| --- | --- |
| Change classes, selectors, references, target sets | [api/objects.md](api/objects.md) |
| The step model and the observation answers | [lifecycle/plan.md](lifecycle/plan.md) |
| The classes of sensitive effects and the acceptance id | [lifecycle/safety.md](lifecycle/safety.md) |
| Exit codes and diagnostic classes | [cli/output.md](cli/output.md) |
| The Secret types | [trust/secrets.md](trust/secrets.md) |
