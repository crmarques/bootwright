# Decisions about kinds, extensions and the protocol

All of them are decided. The status words, the mark † and the word of the owner
are explained in [general](general.md).

## Kinds and extensions

| Id | Decision | Rejected, and why |
| --- | --- | --- |
| DEC-160 | Products are extensions behind core interfaces; the core holds no product word. Replaces DEC-117 (Git server adapters in the build) and the closed provider union. | Compiled drivers behind tables: a build per product. |
| DEC-162 | Extensions and add-ons are two packages with one archive format, catalog and trust rule. † | One format for both: an add-on is content for a target and can live in Git, an extension is code on the controller. |
| DEC-164 | Kinds, and what an extension adds to them, are data: JSON Schema, a few keywords and CEL. † (Since DEC-264 without CEL.) | |
| DEC-207 | All kinds are native and generic. An extension brings none: what only its product has is in `config`. Replaces DEC-165. | Kinds of extensions: each product brings its own words, and a consumer needs the name of an interface to mean all of them. |
| DEC-208 | An object names its extension in one field, `extension`. Objects that belong to another one inherit. `Environment` lists nothing. Replaces DEC-163 and DEC-166 (the owner, 2026-12-23). | A list in `Environment` and a `type` in the object: two places for one choice. A class object between the two, like a storage class: one more name for every service. A choice by Bootwright when only one extension fits: adding a second one would change a platform. |
| DEC-232 | `managed: false` says that others run a thing. It defaults to `true`, and then `extension` is required. An external thing may still name its product (the owner, 2026-12-23). | No `extension` as the sign: a forgotten line looks like a choice, and the product is lost, so an add-on for it does not fit. `external: true`: the same, with a second word for what the specs call managed. `extension: external`: the product is lost too. |
| DEC-209 | Two cluster kinds: `KubernetesCluster` and `StorageCluster`. Replaces DEC-173 (the owner, 2026-12-23). | One kind `Cluster`: half of its fields would never apply. A kind per product: DEC-207. |
| DEC-210 | The storage kinds are generic: `StoragePool`, `FileSystem`, `ObjectGateway`, `ObjectUser` and `Bucket`. Everything else is a `StorageResource` with a `type` of the extension (the owner, 2026-12-23). | A kind for each resource of one product, 13 for the first. |
| DEC-211 | Input files name no version of an extension. A controller has one active version, plan and records show it, and a new one changes nothing that is done (the owner, 2026-12-23). | A version per object or environment: a second place to edit for a fix of the code, and two versions of one tool on one host. |
| DEC-212 | `MachineOS` holds the image, the settings of the install and the subscription (the owner, 2026-12-23). | Three objects that name each other and change together. |
| DEC-213 | An extension that the build does not ship is accepted when it is added, for the whole controller, with its rights. Each plan that uses it names it. With `approval: independent` its first use in a context also needs the second person. An add-on is accepted at its first use in every context. Replaces DEC-169 and DEC-176 (the owner, 2026-12-23). | Asking for the extension again in each context: contexts separate data, not privilege, and the same person would answer twice. Only asking at the first use: `validate` runs before that. |
| DEC-214 | Add-ons live in `addons/`, never in an extension. † | In the folder of an extension: one of them held nothing but add-ons. |
| DEC-215 | One extension is one product. What several share is an extension that they require. † | One extension for six services: one set of rights, versions and product words for all. |
| DEC-216 | A native field that a product cannot carry out is refused, by name. † | Ignoring it, or a note: the platform would differ from its files. |
| DEC-171 | A product's spec lives with its extension. Rule IDs never change on a move. † | |
| DEC-180 | The extension of a `MachineOS` builds the RAM-only system that lists or clears disks. For a host whose cluster installs the system, `hardware.maintenanceOSRef` names that `MachineOS`. † | An operation `erase` in each hardware provider: every vendor writes the same worker again. |
| DEC-185 | The definition of a native kind says when an object has a step. † | A list in the planner: each new kind changes the core. |
| DEC-188 | `image.pointer`, `controllerFIPS`, `release.replays` and `importOwner` stay in the core formats, although one product uses each today. The core needs them before it starts a call, and none names a product. † | Code in the extension: it would have to run to choose or check a download, before its rights can be shown. |
| DEC-199 | An extension can run a `LoadBalancer`, and one software load balancer ships. A load balancer appliance is only described, and so is every network, except a virtual one that a provider makes (the owner, 2026-12-23). The interface `Network` stays, so that a network product can come later without a change of the core. | Extensions for an appliance or a network product now: nobody needs one yet. |
| DEC-251 | An extension may exist only to check something before an add-on goes on, as `acm` and `data-foundation` do (the owner, 2026-12-23). | The check in the core, which then knows the product; or in the add-on, which has no code on the controller. |
| DEC-255 | A cloud can be a source of machines: to start from a medium is an optional feature of a `MachineProvider` (the owner, 2026-12-24). None is planned, and a cluster that installs its members from media cannot use one. | Only sources that take a medium: a cloud later changes the interface of every provider. |
| DEC-201 | Each extension lists its effects with the vendor's tool, and how what stays lives without Bootwright. `Own:` marks an exception. † | A promise in the text. |

## Interfaces and calls

| Id | Decision | Rejected, and why |
| --- | --- | --- |
| DEC-161 | One process per call, with a JSON request and result records (the owner, 2026-12-23). | Go plugins: same compiler and version on both sides. A resident server: CORE-16. WebAssembly: no SSH, no vendor tools. |
| DEC-170 | A step can be a flow of interface operations, each with a recorded result. † | A step per operation: "booted from a medium" cannot be observed later. |
| DEC-177 | A pure call runs without rights, network and secrets. † | Trust its declaration: a preview could then read the keyring or change a product. |
| DEC-178 | Interfaces and the protocol are data files, each interface with its own version. The Go types of the core are checked against them. † | Interfaces only in Go: an author needs the source of the core. One version for all: each change breaks every extension. |
| DEC-181 | No code of a revoked package runs, also not its clean-up. The operator accepts what it leaves as `data-loss`. † | A last `leftovers` or `undo`: that is the code that nobody trusts any more. |
| DEC-182 | The runner enforces the rights that the accepted archive states. Without one, package code only computes (the owner, 2026-12-23). | All package code as root, with a promise: that is no limit. A list of allowed code in `/etc`: Git would no longer say what acts. |
| DEC-183 | `bubblewrap` and one system account limit a call. Accepted on one condition: a proof on a real RHEL controller with SELinux, before the first product moves. When it fails, this decision is open again (the owner, 2026-12-23). | Own code for namespaces: security code to maintain. A container or a service unit per call: an engine or a manager in each of them. |
| DEC-184 | A small real runner calls a small real extension before the core exists. † | Only schemas and one example: nobody sees what cannot be carried out. |
| DEC-186 | Boot media are built on the controller. The report of an installer is read through the machine of the artifact server (the owner, 2026-12-23). | Installer code that works on that machine: it gets a login that has nothing to do with its object. |
| DEC-187 | `observe` lists the parts that an object owns and marks each one that the declaration no longer names. `undo` removes one by its name. † | A keyword on the lists of a definition: it cannot name what the product made beside them. A step per part: every recorded plan changes. |
| DEC-190 | Administration of a cluster is a right of its own, `cluster`. † | `network` and a login file as a fact: the consent would not say it. |
| DEC-191 | A definition says which login changes in place (`x-in-place`). † | A list of products in the core, or a review file for each such login. |
| DEC-192 | The identity of a package is the SHA-256 of its uncompressed `tar` stream. † | That of the compressed file: another version of the tool gives the same content another identity. |
| DEC-193 | `shared/` is an Ansible collection with the name of its extension. † (Replaced by DEC-263: `lib/` with Python files.) | One search path for loose roles and modules: two extensions with a role of the same name would hide each other. |
| DEC-194 | After a cut, each changing call of a flow counts by itself: only one that did not complete, and whose work nobody sees, needs a confirmation. † | One declaration for the whole step: a cluster install and a disk inventory never ask, also with an open request at a hardware controller, and an OS install always asks, also when it only waited. |
| DEC-230 | `into` and `public` of an implementation say that a step fills a declared Secret, and which part of it is no secret (the owner, 2026-12-23). | A value kept under the object: each reader would name another kind of thing. A keyword in the kind: two products of one kind could not differ. |
| DEC-246 | An implementation describes each of its operations as data, in the pure operation `runbook`. The core writes the shell and the Markdown. It belongs to version 1 of the interfaces, which no build speaks yet (the owner, 2026-12-23). | Markdown from the extension: each one quotes in its own way, a secret in a text cannot be found, and no program can follow it as a test. A text in the spec of the extension: it knows no names and no values. |
