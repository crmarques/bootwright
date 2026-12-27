# General decisions

Choices that had real alternatives, with their reason. The rules that follow from
them are in the [specs](../../specs/README.md). A rule names its decision by its
ID, for example `DEC-32`. An ID is never used again.

Each decision has a status. `accepted` is agreed product direction.
`decided` is a design choice, open to change. `proposed` waits for the owner:
the rules assume the recommendation. `later` is postponed. The mark † means
"form proposed": the owner stated the intent, not yet the form. The words "the
owner" with a date mean that the owner accepted it on that day. Decisions
about kinds, extensions and the protocol are in [extensions](extensions.md), and
those about one product in [products](products.md).

## First version

On 2026-12-24 the owner chose a much smaller first version: create once, hand over
once, then read the real state back. The former design stands complete at the Git tag
`full-design-2026-12-24`. A decision below about a feature that the
[plan](../../PLAN.md) lists as "later" is valid again when that feature comes. Until
then, these come first.

| Id | Decision | Rejected, and why |
| --- | --- | --- |
| DEC-257 | A finished object is locked. `apply` refuses when its input changed (the owner, 2026-12-24). A failed or cut one starts from its beginning. | Changes in place: every product needs its own way for every field, and a half made change needs records, holds and a way back. Locking the whole input: one wrong value in a late object would block the correction. |
| DEC-258 | Bootwright installs every add-on itself, on every cluster, and hands all of them to Git once, at the end (the owner, 2026-12-24). It replaces DEC-254. | Two ways to deliver at the same time. The first engine as the installer of later clusters: a second site waits for it. |
| DEC-259 | After the build, storage, systems and hosts change with the tools of their vendor, and clusters through Git. `capture` brings the real values back (the owner, 2026-12-24). | Bootwright changes storage in place: it brings back most of the former rules. |
| DEC-260 | Only the products of the example platform, as shipped extensions (the owner, 2026-12-24). DNS, time, proxy, registry, LDAP and OIDC are run by others and only described. | Loading extensions from outside: it needs rights, a sandbox, signatures and versions of an interface that no real product has tested yet. |
| DEC-261 | A state is a commit of the input repository with a Git tag: `incomplete`, `applied` or `captured`. A commit without a tag is a `draft`. | An own store of states: Git already has history, comparison and copies. |
| DEC-262 | `export` and `import` move a context as one encrypted file, and are all the recovery that the first version has. This is the form of DEC-85 and DEC-256. | Backups of single records and a restore that asks the platform. |
| DEC-263 | An implementation is a Python module that needs only the standard library. There is no Ansible (2026-12-24). | Playbooks: only the preparation of hosts and five add-on steps used Ansible as such. The rest was bookkeeping around small calls. They cost 7.8 MB of wheels for each Python version, a supervisor for processes that leave their session, and escaping of every value. |
| DEC-264 | The core checks definitions and input with its own small validator. There are no rules in CEL. | A CEL library: 12 MB and three large dependencies for 26 rules. JSON Schema can say most of them. |
| DEC-265 | An installer reports through requests to the artifact server, whose access log is read. | An SSH server in the installer, as `main-v3` has it: it very probably never answered. A port of the machine would be open, and its key would be in the medium. |
| DEC-266 | Bootwright never takes a medium of others out of a hardware controller, and never writes a firmware setting. | Taking it out after a question: it can be a repair in progress. Firmware: no write was ever proved on hardware. |
| DEC-267 | A server-side apply uses the field manager of the later engine. | An own name: a field that Git drops later would stay on the object, because its first owner still holds it. |
| DEC-269 | The disk and the running machine prove that Bootwright may write or cut the power: a mark in `/boot`, our medium in the drive in the first 6 hours, or a shutdown from inside through a login that was just proved. An old record never does (2026-12-25). | Trusting the record of a failed try, as first written: a review showed that a machine which others installed in between would be switched off and erased. A forgotten medium without a time limit, and a cluster as proof for each of its former members: a second review showed the same. |
| DEC-268 | A runbook covers the first build from the input files. It is written on demand (from DEC-253). | Pages for each change, kept in step with Git: a finished object does not change any more. |

### Building again after a loss

On 2026-12-27 the owner accepted to repair this first: a platform, or one site of it, can
be built again from the input files and the repositories.

| Id | Decision | Rejected, and why |
| --- | --- | --- |
| DEC-276 | The controller copies the platform repositories every 15 minutes with a timer, and a new build takes them (the owner, 2026-12-27, asked for copies that are kept up to date). It is the one thing of Bootwright that works without a command. | Only with `capture`: the copy is as old as the last time that somebody thought of it. |
| DEC-277 | After a loss the same context builds again: `forget`, `capture`, `apply`. | A command that makes a new context: what survived would belong to somebody else, first of all the artifact server and the disks. |
| DEC-284 | A copy knows which commits the input has. Only a newer one, made by people, needs `capture` before a new build. | The folder must be equal to the copy, as in the first draft: after `destroy`, no value of the input could change any more, although nobody had changed anything in Git. |
| DEC-282 | A removal takes what stands in the named thing, and not what only uses it from outside. | Everything that needs it, as before: the loss of one cluster took the Git server, all repositories and the engines of the surviving clusters with it, 38 of 108 units. |
| DEC-281 | What uses a thing that was built again runs only its programs and logins again. Its content stays, because Git owns it. | Building it again: its data would go. A list of commands for a person: nobody knows it by heart after a disaster. |

### Cluster groups

On 2026-12-27 the owner described the first platform: two physical clusters at two sites
on one stretched storage, an active and a passive hub on top of them, workloads that can
move between the clusters, and all of it built from empty machines. A `ClusterGroup` is
the only new kind for this (the owner, 2026-12-27).

| Id | Decision | Rejected, and why |
| --- | --- | --- |
| DEC-271 | One kind `ClusterGroup` says which clusters can stand in for each other. It has no extension. What joins them comes from add-ons, so each vendor writes his own. | A kind for the hub and one for the pair, each with an interface: the core would know what a hub does, and the first build would wait in a circle. Only labels: nobody checks that the members fit, and nothing has a place of its own when it runs only once. |
| DEC-272 | The hubs are a pair on the clusters that they manage. The active one makes a backup at fixed times, and a person restores it on the passive one when the active one is lost (the owner, 2026-12-27). Bootwright makes the backup, and proves that the passive hub can read it. | One hub at the third site: the owner keeps the pair. A passive hub that reads each backup at once: not needed, and it is one more thing that must stop at the right moment. |
| DEC-273 | `primaryRef` names the member that has what the group has only once. After a move of the hub, a person changes this one line. | A field in each binding: many lines to change. Asking the platform: the input would not say what should exist. A field that moves something: a commit would start a fail-over, and the Git server can be gone at that moment. |
| DEC-283 | The engine has one root for a group, and all workloads of the group are where it is. `apply` proves that this is the primary before it does anything. | Looking for each workload by itself: its Secrets are on every member, and content of the operator has no list of objects. No check: a line that somebody forgot would register every cluster at an empty hub. |
| DEC-274 | A workload runs on one member at a time. Namespaces, Secrets and settings can be on all of them (the owner, 2026-12-27). The products of the vendors place and move it, and the engine reads its content from Git. | A bucket or a registry of ours for moving content: one more thing to fill and to protect. Building it again on another member: a second one beside the data of the first. |
| DEC-275 | A new version of a workload is a commit, and its operator or chart does the upgrade (the owner, 2026-12-27). While the Git server itself moves, a person applies its content once from the copy on the controller. | Publishing each version by hand: a second way beside Git. A second Git server: one more to run and to keep equal. |

## Accepted

| Id | Decision | Rejected, and why |
| --- | --- | --- |
| DEC-1 | Use the vendor's documented tool for every effect. | Own versions of vendor tools. |
| DEC-2 | Provision on demand. GitOps is optional; a transferred child belongs to Git. | A global delivery mode; a second reconciler. |
| DEC-3 | After hand-off Git owns content, first values included. A rebuild uses the selected commits. | Applying the binding's first values again. |
| DEC-4 | `Addon` and `AddonBinding` replace the three `ClusterAddon` kinds. | Both models. |
| DEC-5 | An add-on is a package: descriptor, templates, playbooks. Any package may have playbooks (since DEC-263: small Python programs). | Add-ons in Go; a list of packages that may. |
| DEC-6 | One `Addon` kind serves every target kind. | One kind per target. |
| DEC-7 | A binding selects targets by name or Kubernetes label selector. | Names only. |
| DEC-8 | Objects use the Kubernetes object format. | An own format. |
| DEC-9 | The plan comes from what add-ons require and deliver, plus explicit order. | A fixed order. |
| DEC-10 | The controller keeps a durable copy of a repository. Once published, its protected branch gives new desired state. | History only on the server; an untracked fork. |
| DEC-11 | A managed Git server uses a binding. DEC-100 covers one that others run. | Every deployment needs a Git server. |
| DEC-12 | A repository that exists is used. | Creating it again; overwriting it. |
| DEC-13 | Layout: `<add-on>/metadata.yaml`, `common/<step>/`, `clusters/<cluster>/<step>/`. | A folder per version. |
| DEC-14 | Repositories are layers by purpose. `blueprint` is not a layer. | One repository for all. |
| DEC-15 | Publish prepared additions conditionally after validation. | Blind pushes; a manual merge for every seed. |
| DEC-17 | Each context has a local `blueprint`, published only when declared. Each change needs an operation. | Apply on merge. |
| DEC-18 | Check structure, contract and plan. Repair in Git or in the binding. | A silent rollback. |
| DEC-19 | A cluster starts at the declared release. A release in Git takes its next target from the layer. | An edit of the install version as an upgrade. |
| DEC-21 | Each new installation whose releases differ needs an explicit rebuild route. | Asking also for running clusters. |
| DEC-23 | `git-content` binds one path. A folder is applied only when a binding names it. | Every folder of the right shape. |
| DEC-24 | Names: `Addon`, `Fleet`, `GitOpsEngine`. | `GitOpsServer`. |
| DEC-25 | Bootwright applies what its managed Git server needs before Git exists. | A temporary Git server. |
| DEC-26 | In a Git outage authorized independent work goes on; work that needs new intent waits. | New work from old intent. |
| DEC-27 | Git holds the children. Bootwright manages one root per cluster and repository. | One global hand-off; generated children. |
| DEC-28 | Cluster rights are for platform administrators. Delegation is limited by repository, destination and kind. | Rights inherited through a layer. |
| DEC-29 | The SHA-256 from the catalog identifies a package. | Signatures (see DEC-174). |
| DEC-30 | Trust vendor repositories and what the operator adds. Only a root `controller trust` command approves a digest or signer. | Digests or keys in inputs that a non-root person or Git controls: they would choose what is trusted. |
| DEC-31 | A fleet has one active hub and passive hubs. Its form is DEC-271. | Objects per cluster only. |
| DEC-32 | No old formats before 1.0. No rule for a component version, no built-in keys, no lock that stops independent work. Physical paths are accepted on real hardware only (see DEC-167). Bootwright installs its host packages. What outlives it has a neutral name. MTU is a capability of a network. One object per file, except Secrets. | |
| DEC-71 | Continuation keeps the selected route. Installed releases are observed. | Reading a running cluster as a new install. |
| DEC-81 | Select compatible tools within approved families, pin their bytes per operation, and prove engine rendering before transfer. | One global version; any host tool; pins per package. |
| DEC-82 | (Replaced by DEC-271.) A binding may target a Fleet: the verified active hub. | Waiting for site recovery. |
| DEC-83 | (Replaced by DEC-271.) The operator or content in Git imports members. | An import package; member logins on the hub. |
| DEC-87 | Every Secret part stays out of Git. Each consumer gets only what it needs. | Publishing certificates or user names. |
| DEC-95 | A delegation policy names a context ID, and callers select that context. | Grants for a controller or by context name. |
| DEC-98 | Membership changes are separate from installation. Replacement is explicit. Provided machines stay. | Inferring a swap from missing declarations. |
| DEC-99 | The `MachineOS` sets the first SSH sources; an add-on changes them later. | Access rules only after installation. |
| DEC-118 | Reviewed commits, effective inputs and evidence are reported apart. | Writing Git content at every apply; sync both ways. |
| DEC-119 | Keep the last complete recovery selection apart from scoped operations. | Mixing unrelated heads at backup. |
| DEC-127 | Keep a bounded, root-only, redacted output file per attempt, shown by `logs --raw` only. | Dropping it; raw output in progress. |
| DEC-133 | A package reverts Kubernetes changes with its own `undo` on an `ansible` step that names the `k8s` step in `reverts` (replaced by DEC-263: the program of the step has `remove`). | A general engine undo; a cascade, which leaves node state. |
| DEC-134 | The controller administrator declares signers in `/etc/bootwright/tools.json`, for all contexts. | Keys in Git: its writers would choose trust. Keys per context: catalog and cache are shared. |
| DEC-135 | A signer covers named tool families, origins and one signature layout. | Any key for any tool: one stolen key would vouch for all. |
| DEC-136 | Verify with the host's `gpgv` and a keyring of exactly one key. | A Go OpenPGP library: own cryptography. |
| DEC-137 | A key is added only at a terminal, with its full fingerprint typed. | Trust on first download: a bad site or proxy CA would choose the key. |
| DEC-138 | The build holds no digest or key of vendor content. Approval is a `downloads` digest, a signer, or `catalog artifact add`. | Built-in digests: each security fix would need a build. |
| DEC-248 | Each Machine names the Secret with its own SSH key pair. Several may name one Secret, or hold one key in several (the owner, 2026-12-24). | One key in `Environment` for all: code that gets root on one machine gets it on all, and no key can change alone. |
| DEC-249 | Only administrators write what a GitOps engine reads about itself: roots, children, limits. It has a repository of its own (the owner, 2026-12-24). | A folder beside the applications: a branch is protected as a whole, so whoever merges an application could also make itself administrator. |
| DEC-250 | No compatibility with the code on `main-v3`. Nothing that it installed exists, so no input, record, owner mark or data of it is read, converted or taken back. Code moves, data does not (the owner, 2026-12-24). | Taking platforms back by the marks of `main-v3`: each extension would know two forms. |
| DEC-252 | A Kubernetes cluster that others run is recognized by the UID of its namespace `kube-system` (the owner, 2026-12-23). | Its address or name: both can move to another cluster. |
| DEC-85 | Only a backup brings a context back after its controller is lost (the owner, 2026-12-24). | Making it again from Git and an owner ID known from elsewhere: that gives back a part, without logins, records and proof of ownership. |
| DEC-254 | (Replaced by DEC-258.) Until a managed Git server works for the first time, Bootwright itself applies what any cluster needs to exist, and hands it to Git later (the owner, 2026-12-24). | Only what that server needs: a second site waits for the first one, for about a quarter of the first build. A choice in each binding: one more field, and who forgets it waits. |
| DEC-256 | Backup and restore of a context are built together, in stage 8 (the owner, 2026-12-24). | Backup in stage 2 and restore in stage 8: archives that nothing can read. Both in stage 2: a way back from the first host on, and a larger stage 2. |
| DEC-172 | An `ArtifactServer` that others run can take files too: a first implementation uploads them over HTTP (the owner, 2026-12-24). | Only managed ones: who has a server has to run a second one. |
| DEC-174 | An add-on or extension of another author needs no signature. Its SHA-256 and the consent of DEC-213 are the proof (the owner, 2026-12-24). | A required signature: each author needs a key, and each controller has to trust, renew and revoke it. |

## Decided

| Id | Decision | Rejected, and why |
| --- | --- | --- |
| DEC-36 | An object switches a default off with `null`. | A "none" form per field. |
| DEC-38 | A check names one resource, or all of a kind by label. | Fixed names only: names can come from inputs. |
| DEC-39 | A Machine selects at most one `MachineNetworkConfig`. | A fragment per Machine merged into a template. |
| DEC-40 | Trust the declared source and record content identity. Checksums are optional; image references may be tags. | Mandatory checksums or digests. |
| DEC-41 | The catalog records the SHA-256 and refuses other bytes under one name and version. | A required `--sha256`. |
| DEC-42 | A changed source identity needs a new plan and trust acceptance. | Going on with a warning. |
| DEC-43 | Native and add-on steps share one record model. An ambiguous result is unknown. | Two models; retry after a timeout. |
| DEC-44 | Five observation answers. A foreign thing is never changed. A marked thing without a record needs acceptance. | "No answer" as absent; records rebuilt from marks. |
| DEC-45 | Ownership is the owner mark and the recorded native id. The context id stays out of Git. | Ownership by name. |
| DEC-46 | Each field is `live`, `immutable` or `initial`. | A change route per field; `apply` that destroys. |
| DEC-47 | `destroy` retires explicitly, consumers first. `forget` drops only records. | Implicit cascade; removal on deselection. |
| DEC-48 | One acceptance id binds context, scope, commits, native identities and confirmations. `--yes` never accepts a sensitive effect. | Many tokens; typed names; an id over effects only. |
| DEC-49 | No cluster lists in `Environment`; no `CustomPlaybook` or consumer kind. Packages do both. | Keeping them. |
| DEC-50 | Seven Secret types, optional generation, one encrypted keyring per context. | General Secret distribution. |
| DEC-51 | Encrypted backup and recovery manifest keep inputs, pins, evidence and access. | Git history as recovery. |
| DEC-52 | A diagnostic has a stable area, situation and class. | Vendor text in codes. |
| DEC-53 | One `get` for every kind. No `render`, `sbom`, `history`, `--until`, `--stage`, `--keep-going`. | |
| DEC-54 | A timer refreshes copies. New operations sync first; continuations keep pins; reads never sync. | A daemon. |
| DEC-55 | Bootwright keeps projects, roots and Git logins, and verifies each child. | Trusting the root's sync status. |
| DEC-56 | Holds are per object. A physical machine has one claimant per controller. | One changing command per context. |
| DEC-58 | Power rules are per step. Bootwright powers off only machines that it installed. | Stopping every machine first. |
| DEC-59 | Names: `blueprint`, `cluster-base`, `git-content`, `root-<repository>`. | |
| DEC-62 | Check ancestry and remote head before publication. Divergence needs an import or a reviewed force. | Automatic merges; blind replacement. |
| DEC-64 | Seed a folder once. Edits and retirements survive recovery. | Writing deleted content again. |
| DEC-65 | The rebuild way has no input field. | A standing value: a default that DEC-21 forbids. |
| DEC-66 | The build ships the default add-ons; `controller install` adds them. | Adding each by hand. |
| DEC-67 | A disk is named by serial number or WWN, checked before the first write. | Device paths; a check only before boot. |
| DEC-68 | A session policy selects by name or label. | Names only. |
| DEC-69 | A package playbook reaches only its `hosts` and `localhost` (replaced by DEC-263: a program gets only the logins of its step). | Playbooks with their own inventory. |
| DEC-70 | `apply` goes on with the newest input and shows what changed. Only `operation resume` keeps old commits (the owner, 2026-12-23). | Old commits until an `operation replan`: a corrected file needed a command of its own. |
| DEC-72 | Follow Git's dependencies across targets. Refuse cycles. | Applying every host add-on directly. |
| DEC-73 | Record a disposition for each retired binding and target. | Automatic pruning. |
| DEC-76 | Review package and overlay together; rehearse a cohort before promotion. | Overwriting shared templates. |
| DEC-79 | On a provided Machine only declared things change. A managed service may run there and opens its own ports (the owner, 2026-12-23). | Owning the system; services only on machines that Bootwright installed: no simple use. |
| DEC-86 | Only administrators change `blueprint` and parent routing. | Every contributor as administrator. |
| DEC-88 | `GitOpsEngine` and `GitOpsBinding` are explicit. | Inferring them from add-on runs. |
| DEC-91 | A package name and version never change content, on any controller. | Other bytes on import. |
| DEC-92 | A provided storage member has no data disks. Provided service hosts: DEC-79. | All or no provided hosts. |
| DEC-96 | Prove fencing and one active hub before fleet children move. | A commit as proof of failover. |
| DEC-97 | Bootwright keeps the engine package. An upgrade is an explicit package change with exact approval. | An engine that manages itself; automatic upgrades. |
| DEC-100 | External Git works over HTTPS with existing projects. Bootwright never administers it. | A managed server for every engine. |
| DEC-101 | The root has its own project; `GitOpsBinding` declares child access. | An open child project per layer. |
| DEC-104 | Records and the recovery manifest hold resolved identities. | Hashes kept by hand in `blueprint`. |
| DEC-105 | Check candidate commits before publication, deployed ones after. | Finding faults at sync back. |
| DEC-107 | A scoped apply follows hard needs; `--with-bindings` adds other runs. | Adding consumers silently. |
| DEC-108 | One planner and durable records for one or many sites. | Stateless runs; approval by name. |
| DEC-109 | Direct delivery only where the package permits it. | Direct writes when Git is down. |
| DEC-110 | Renewable credentials are apart from host identity. | Rebuilding on renewal. |
| DEC-111 | Authored and effective schemas are two views. | Rewriting inputs. |
| DEC-112 | `MachineProvider` provisions, `BareMetalHost` is inventory, a Machine claims it. Attachments are generic since DEC-160. | A provider per server; a controller inline on Machine. |
| DEC-113 | `EgressProfile` routes clients. Directory and OIDC clients sit on their consumers. | Global bypasses; shared client identities. |
| DEC-115 | After permanent handover native tools administer all. | Needing the controller for routine work. |
| DEC-120 | A defect exits 70 and outranks an interrupt. | Exit 1: automation would retry a result that may be wrong. |
| DEC-121 | The first run of an unshipped add-on in a context is a `trust` effect that lists its `localhost` plays. | Asking only at `addon add`: it has no context. DEC-213 asks there too. |
| DEC-123 | Missing controller tools come from the scoped plan, with approval (DEC-138). | Downloads during inspection; URLs from inputs. |
| DEC-125 | An OS disk is overwritten only after a live match and approval of that disk. Blank is the default. | A general wipe permission. |
| DEC-141 | A failed attempt with ended processes is observed at once; proved `absent` needs no confirmation. | A root step after every failed playbook. |
| DEC-142 | An error without a code is the defect `cli.defect`. | `input.invalid`: it blames the input. |
| DEC-143 | `context delete --abandon` leaves an unreadable claim ledger as it is and names it. | Refusing: no exit but the old build. |
| DEC-146 | The RAM inventory boot is a plan step under the plan's acceptance. An exact match continues; other reports block. | A separate `machine discover` first: a second approval, outside the graph. |
| DEC-148 | After acceptance, `apply` asks once for every login that a due step may need, then never prompts. | Asking during the run: a hidden prompt. Saving typed logins without `secret set`. |
| DEC-149 | Bootwright proves by boot id and process namespace that a lost local worker stopped. Observation still decides; steps without a remote-safe observer ask for `attempt-stopped`. | A root file each time. A force flag. Process group, marker, lock or cgroup: workers escape, or systemd is needed. |
| DEC-153 | `destroy --all` retires steps with their removed targets, without commit or `undo`. A step that needs a choice is refused by name. | `remove` for all: it commits to Git and excludes runs from the next `apply`. |
| DEC-154 | Admit only classified options and reviewed namespaced kinds. | A blacklist: it guesses what is secret. |
| DEC-155 | An export has the full authored set with `null` values. | Resolved objects: a suppressed proxy could return. |
| DEC-189 | `trustMedia` proves that a physical host verifies the artifact server, before a medium is published. A host that cannot is declared, shown and accepted as an exception. † | A check inside `boot`: the secrets of the medium are on the server by then. |
| DEC-195 | A confirmation in the plan states what only the operator can know (the owner, 2026-12-23). | A root file per fact: nobody checks its writer either. |
| DEC-196 | A fencing file stays, only for a former writer that could still be alive. † | A confirmation: two live writers cannot be undone. |
| DEC-197 | `approval: independent` asks for a second person, per environment (the owner, 2026-12-23). | Always: too heavy for a lab. Never: production loses it. |
| DEC-198 | The engine itself renders a candidate commit, and Bootwright compares. † | A review file that says that both agree. |
| DEC-200 | One log per operation, in its context. Other commands share one activity log per context, and one of the controller. No log has a limit: only `logs delete` removes some, by age, size or number, as the operator chooses (the owner, 2026-12-23). † | No log for a command without an operation. A built-in limit: it deletes what somebody still needs. |
| DEC-202 | Nobody's word makes a disk blank: a program reads it, or `onInstall: overwrite` permits any content (the owner, 2026-12-23). | A confirmation: it looks safer than it is. |
| DEC-203 | `--leave-out` keeps one confirmation out of a plan. † | All or nothing: it asks for a false yes. |
| DEC-204 | Once the former writer is fenced, a recovery freeze does not stop a removal. The maintenance freeze stops only its cluster (the owner, 2026-12-23). | A freeze of everything: no way out when the cluster is lost. |
| DEC-205 | What was turned on starts again with its host, by the vendor's own setting (the owner, 2026-12-23). | As created, off after a host restart: Bootwright would be needed. |
| DEC-240 | The plan has a second way out: a runbook for people, joined by the core in the order of the plan (the owner, 2026-12-23). | An extension that writes text instead of acting: it takes the place of the product, knows only its own objects, and no step after the first one starts, because nothing exists. The record of a real run, or the check mode of a tool: both need the platform. |
| DEC-241 | `Environment.spec.provisioning` says who provisions: `apply`, `runbook` or `both` (the owner, 2026-12-23). | A flag of `apply`: nothing in Git would say it, and two writers could work at once. |
| DEC-242 | The runbook lives in `runbook/` of `blueprint`, in the commit of the input that it describes (the owner, 2026-12-23). | A repository or a branch of its own: input and pages drift apart, and a review sees one of them. Only outside Git: nobody sees what a changed input means. |
| DEC-243 | The pages are generated, and people write only in `notes/` (the owner, 2026-12-23). | Pages that people edit: each new input means a merge by hand, and nobody knows whether a page still fits. |
| DEC-244 | Each changed input adds one change to follow, which is never rewritten, as migrations of a database do (the owner, 2026-12-23). | Only the newest runbook and `git diff`: a difference of two texts does not say how to change or to remove a thing. |
| DEC-247 | What changed is worked out from the runbook of a commit: the head, or the one that `--base` names (the owner, 2026-12-23). | From the folder alone: a new folder hides a change and removes notes, a revert loses a change that people followed, and each merge needs a recipe by hand. |
| DEC-253 | The pages of a runbook hold only variables. One block of the start page sets them: values as they are, secrets as commands that read the keyring (the owner, 2026-12-24). So the commands of a page have to judge the result themselves, and a question without an answer stops them. | Values in each page: a changed address changes many pages, and nobody can use a page for a second platform. A private folder with one file per value, as before: a person fills it by hand, and secrets stay on a disk. A runbook that needs no Bootwright at all: each person would keep the secrets in their own way. |
| DEC-245 | A runbook is whole or refused, and each implementation of the build can write its part (the owner, 2026-12-23). | Pages with gaps: a person finds the gap in the middle of the work. |

## Later

| Id | Topic |
| --- | --- |
| DEC-102 | Stronger limits for package code: a filter for the destinations of a call, and an isolated place for calls with `root`. Package signatures are now DEC-174. |
| DEC-103 | Writing the installed versions into Git on request. |
