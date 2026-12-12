# Bootwright specifications

Start with the [overview](../README.md) and [refactoring plan](../PLAN.md).
Find outstanding work in the [backlog](../BACKLOG.md).
These contracts define the target behavior. The [Go API](../api/v1alpha1/README.md)
implements the document structure. The [example platform](../examples/cloud-platform/README.md)
illustrates the contracts. The runtime and live acceptance are still to come.

- **Area:** none
- **Owns:** the specification map, reading conventions and shared references
- **Related:** [product](product.md), [glossary](glossary.md), [decisions](decisions.md)

## Where to start

- **Build a platform.** Start with [the operator journey](product.md),
  [input validation](lifecycle/input.md) and [apply](lifecycle/apply.md).
- **Hand control to GitOps.** Follow the [bindings](gitops/bindings.md),
  [publication](gitops/git.md) and [engine](gitops/engine.md) rules.
- **Change a running installation.** Read [compatibility](gitops/compatibility.md),
  [upgrades](gitops/versions.md) and [retirement](lifecycle/destroy.md).
- **Recover from loss.** Start with [state and backup](lifecycle/state.md),
  then check [ownership](lifecycle/safety.md) and [credentials](trust/secrets.md).

## Map

Each contract has one owner. Follow links to shared definitions.

| File | It answers |
| --- | --- |
| **I want to know what Bootwright is and what a word means** | |
| [README.md](README.md) | This map, how to read a rule id and a code, and how a coding agent uses the specs. |
| [product.md](product.md) | Product boundaries, ownership, ten principles and the operator journey. |
| [glossary.md](glossary.md) | The meaning of each fixed word, and the words that must not replace it. |
| [architecture.md](architecture.md) | The parts of the product, what runs where, and the rules that keep the design. |
| [decisions.md](decisions.md) | Which choice was made where there were alternatives, what was rejected, and which decisions are open. |
| **I want to know what I can declare** | |
| [api/objects.md](api/objects.md) | The envelope, names, labels, selectors, target sets, references, strict input, defaults, change classes, where objects live. |
| [api/yaml.md](api/yaml.md) | Block layout, indentation and spacing for all YAML that Bootwright writes or ships. |
| [api/kinds.md](api/kinds.md) | All kinds, who writes each one, which file owns it, and the layout of `blueprint`. |
| [api/environment.md](api/environment.md) | The `Environment` kind: sites, domains, shared defaults, the versions of the build tools. |
| **I want to know what Bootwright builds itself** | |
| [base/controller.md](base/controller.md) | The controller host: `install`, `uninstall`, client tools, who may run Bootwright, logs. |
| [base/providers.md](base/providers.md) | `InfraProvider`: bare metal, libvirt, vSphere and KubeVirt, and how each creates and removes machines. |
| [base/machines.md](base/machines.md) | `Machine`: identity, disks, placement, who installs the OS, discovery, power, erase. |
| [base/networks.md](base/networks.md) | `Network` and `NetworkConfig`: addresses, VLANs, bonds, MTU, DNS, gateway. |
| [base/os.md](base/os.md) | `MachineImage`, `MachineInstallProfile`, `Entitlement`: the RHEL install, registration, update mode. |
| [base/services.md](base/services.md) | Proxy, DNS, NTP, artifact server, registry, load balancer, OIDC, LDAP, and mirrors as declared sources. |
| [base/openshift.md](base/openshift.md) | `OpenShiftCluster`: the install, endpoints, networking, checks before the first boot, a worker, removal. |
| [base/ceph.md](base/ceph.md) | `CephCluster`: bootstrap with cephadm, hosts, networks, services, stretch mode, logins, removal. |
| [base/ceph-resources.md](base/ceph-resources.md) | The Ceph resource kinds: pools, file systems, object gateways, object users, buckets. |
| **I want to know how Git delivers the rest of the platform** | |
| [gitops/packages.md](gitops/packages.md) | `Addon` and the package format: steps, inputs, checks, playbooks, the default add-ons. |
| [gitops/bindings.md](gitops/bindings.md) | `AddonBinding`: which add-on, in which version, on which targets, with which inputs. |
| [gitops/git.md](gitops/git.md) | `GitServer`, `GitRepository`, `AddonContent`: copies, publish, sync back, what Bootwright writes to Git. |
| [gitops/engine.md](gitops/engine.md) | `GitOpsEngine`, `GitOpsBinding`: the bootstrap set, Application files, the hand-off. |
| [gitops/versions.md](gitops/versions.md) | OpenShift release selection and `ReleasePath`, OLM operators and Ceph upgrades. |
| [gitops/compatibility.md](gitops/compatibility.md) | Checks before publication and rebuild, the compatible mark and repairs. |
| [gitops/fleet.md](gitops/fleet.md) | `Fleet`: hubs and members, and what Bootwright does not do for them. |
| **I want to know what a lifecycle command does** | |
| [lifecycle/input.md](lifecycle/input.md) | How input files become objects, and how `validate` checks them. |
| [lifecycle/plan.md](lifecycle/plan.md) | The step model, requests and records, observation answers, order, `diff`. |
| [lifecycle/apply.md](lifecycle/apply.md) | What one `apply` does, in which order, and how it fails, waits and rebuilds. |
| [lifecycle/destroy.md](lifecycle/destroy.md) | What `destroy` and `forget` remove or drop, in which order, and what they refuse. |
| [lifecycle/safety.md](lifecycle/safety.md) | Ownership proof, claims, holds, taking back, consent and the acceptance id, the classes of sensitive effects. |
| [lifecycle/state.md](lifecycle/state.md) | What a context holds, `blueprint` and its commits, operations, backup, restore, `status`, `logs`, `get`. |
| **I want to know what is trusted, what is secret and how I reach a machine** | |
| [trust/trust.md](trust/trust.md) | Declared sources, TLS, the catalog, host identity, who administers what. |
| [trust/secrets.md](trust/secrets.md) | `Secret`: types, parts, the keyring, generation, expiry, rotation, the `secret` commands. |
| [trust/access.md](trust/access.md) | Sessions to machines and clusters, `machine enroll`, `SessionAccessPolicy`. |
| **I want to know how to type a command and read its result** | |
| [cli/cli.md](cli/cli.md) | The grammar, global and selection flags, `--yes`, `--accept`, `--dry-run`, `version`, `help`, `completion`, `explain`, `schema`. |
| [cli/output.md](cli/output.md) | Text, JSON and YAML output, exit codes, the diagnostic model and its classes. |
| [cli/commands.md](cli/commands.md) | The command tree: each command with its flags, its mark and its owner file. |

## Five things to know

1. **A rule id.** `APPLY-1` is a rule of the file whose area is `apply`.
   Numbers start at 1. A scenario id such as `APPLY-S2` names the rules it
   proves. The mark `[hardware]` under a rule means that only a test on real
   hardware can prove it.
2. **The keywords.** `MUST`, `MUST NOT`, `SHOULD` and `MAY` follow RFC 2119 and
   RFC 8174. They count only in capitals and only inside a rule. Only rules,
   field tables and diagnostics tables are normative. Model text, examples,
   scenarios and "why" sentences explain.
3. **A change class.** Each field of a kind has one: `live`, `immutable` or
   `initial`. It says what a change of the field does after its object exists.
   [api/objects.md](api/objects.md) defines them.
4. **A decision id.** `DEC-82` is an entry of [decisions.md](decisions.md). A
   rule that follows an open decision carries the line `Rests on DEC-82.` under
   it. Look the entry up before you rely on that rule.
5. **The area of a file is its file name without `.md`.** Rule ids use it in
   capitals, diagnostic codes in lower case. So an id or a code alone names its
   file. A code is `<area>.<situation>`.

| Area | Example diagnostic | File |
| --- | --- | --- |
| `apply` | `apply.step-failed` | [lifecycle/apply.md](lifecycle/apply.md) |
| `engine` | `engine.not-bound` | [gitops/engine.md](gitops/engine.md) |
| `secrets` | `secrets.value-missing` | [trust/secrets.md](trust/secrets.md) |

A hyphen in a file name stays: [base/ceph-resources.md](base/ceph-resources.md)
has rules `CEPH-RESOURCES-n` and codes `ceph-resources.*`. Five files have the
area `none` and hold no rule and no code: this file, [glossary.md](glossary.md),
[decisions.md](decisions.md), [api/kinds.md](api/kinds.md) and
[cli/commands.md](cli/commands.md). [cli/output.md](cli/output.md) defines the
classes of a diagnostic.

## Working with these contracts

Find the owner by area, [kind](api/kinds.md), [command](cli/commands.md)
or [term](glossary.md). Check the relevant scenarios and any open
[decision](decisions.md). If the behavior is unspecified, identify the gap
and resolve it in the owner file before relying on it.

| Shared definition | Owner |
| --- | --- |
| Change classes, selectors, references, target sets | [api/objects.md](api/objects.md) |
| The step model and the observation answers | [lifecycle/plan.md](lifecycle/plan.md) |
| The classes of sensitive effects and the acceptance id | [lifecycle/safety.md](lifecycle/safety.md) |
| Exit codes and diagnostic classes | [cli/output.md](cli/output.md) |
| The Secret types | [trust/secrets.md](trust/secrets.md) |

Cite local rule and scenario IDs in implementation work. Cross-file
references use links to the owner, except for the stable shared rules
`ARCHITECTURE-1`, `OBJECTS-1`, `PLAN-1`, `APPLY-1`, `DESTROY-1`, `SAFETY-1`
through `SAFETY-6`, `TRUST-1`, `TRUST-2`, `SECRETS-1`, `GIT-1` and `ENGINE-1`.
Update an affected contract in the same change as its implementation.
