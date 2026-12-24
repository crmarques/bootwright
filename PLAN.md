# Order of the implementation

**Status: accepted by the owner on 2026-12-24.**

This file says in which order Bootwright is built on this branch, what proves
each stage, and what comes from `main`. It holds no rule: a rule is in
[specs/](specs/README.md). When a stage ends, mark it here with its commit.

## Principles

1. **A stage ends with a proof**, not with written code. The next one may start
   where the column "Needs" allows it.
2. **The core first, with `fake` alone.** Each mistake in an interface costs one
   repair now, and one per product later.
3. **Then one small product through everything**: install the controller, plan,
   accept, run, interrupt, repeat, remove. chrony is the smallest one.
4. **`main` is closed and only a source.** Nothing that it installed exists
   (DEC-250), so it needs no fixes. Code comes from its commit `4bdc049bf`. The
   commit that brings a piece names the old paths.
5. **A test moves only with a rule of today.** Read the rule, then write
   `Proves:`. A test without a rule becomes a rule, a note, or is dropped, and
   the commit says which.
6. **A development build does only what it can do.** It holds the definitions of
   the kinds, fields and extensions that are finished. The rest is unknown to it
   and refused, never ignored. So no new refusal is needed.

## Stage 0: ready to build

| Step | Result | Proof | State |
| --- | --- | --- | --- |
| 0.1 Checks | Scripts, `fake`, `Makefile`; a landing runs them | `make verify` | done, `1bd38744a` |
| 0.2 Decisions | One key per Machine, engine files for administrators, nothing taken over from `main` | `make check` | done |
| 0.3 Sandbox | The limits of a call hold on a real RHEL controller with SELinux (HARNESS-16) | Its cases, with the results in the knowledge base | **open**: a disposable RHEL virtual machine, where the owner runs what needs `root` |
| 0.4 Corrections of the specs | The list below | A scenario for each | open |

0.3 and 0.4 do not wait for each other. When 0.3 fails, DEC-183 is open again:
stage 2 stops, stage 1 goes on up to the runner.

The corrections, in this order. Each one is a landing of its own.

| # | What is wrong today | Rules |
| --- | --- | --- |
| a | Some rules kept their ID and now say the opposite. Give them new IDs while no code names them. | PLAN-5, APPLY-7, APPLY-27, TRUST-46 |
| b | Records have no schema, "request" has several meanings, and a step has one `state` for a flow of several implementations. With `extends`, two implementations write one state, and no call gets the `stateVersion`. | STATE-28, STATE-83, STATE-91, PLAN-78, INTERFACES-12 |
| c | A failed change can be neither corrected nor taken back. The table of decisions has a row without a way out. `chrony`, `dnsmasq`, `squid`, `nginx` and `distribution` do not say `converges`, so a wrong image name ends in `destroy`. | APPLY-7, APPLY-32, PACKAGES-22 |
| d | One silent or failed thing stops more than what needs it: a machine its healthy cluster, a proxy the login to each host behind it, a new certificate all children of a storage cluster, a site that is away each renewal of a CA and the recovery point. | PLAN-17, PLAN-26, SECRETS-58, SECRETS-63, STATE-23 |
| e | Every fact is an input, so an upgrade of a cluster changes finished steps on it. | PLAN-8, DATAFLOW-3 |
| f | A call does not get what its rules ask for: image digests, the proxies, the `MachineOS` of a member, the machines of the peer of a replication, the repositories that a registry will hold. | PROTOCOL-15, HOST-SERVICES-3, SERVICES-5, CEPH-RESOURCES-48 |
| g | How long a hold lasts, and what a second command does. One length does not fit all: machines of one vCenter or KVM host, and the objects of one storage cluster, go one after the other for a whole step, also to look at them. For the controller of a chassis a hold for one call is too short. Two operators on two regions stop each other at the engine repository and void each other's acceptance. | [apply](specs/lifecycle/apply.md), SAFETY-38, GIT-83, SAFETY-19, SAFETY-35 |
| h | Each change of an interface needs a new number, also before a build speaks it. | INTERFACES-14 |
| i | Undefined: what an extension may import, where its source lies, how a development version is replaced, and against which fake one that `extends` is tested. | EXTENSIONS-8, EXTENSIONS-14, EXTENSIONS-22, EXTENSIONS-23, HARNESS-9 |
| j | A field exists as definition and as Go type. Decide that the definitions are the only validator, and choose the libraries for JSON Schema and CEL. | DEFINITIONS-1, DEFINITIONS-9 |
| k | One publication for each repository: one late or failed cluster keeps all others from the hand-over to Git. The rules speak of the pair, and `check-plan` and each recorded plan have the repository. | GIT-14, GIT-34, GIT-83, ENGINE-31 |
| m | A direct `k8s` step may put no mark on what it applies. After a cut its own objects are `foreign`, and nobody can go on. | ENGINE-20, SAFETY-59, DESTROY-70, RUNBOOK-43 |
| n | A step that only sets values, such as a host name, finds them right already. Without a record that is `foreign`, and blocks for ever. | SAFETY-65, PLAN-26 |
| o | The install of a cluster waits for the add-ons on the machines of its nodes, which wait for the install. `check-plan` does what the rule forbids. | BINDINGS-29 |
| q | `check-apis` is the measure of step 1.2 and accepts what these rules refuse. | BINDINGS-5, BINDINGS-14, ENGINE-6, ENGINE-46, FLEET-19, FLEET-24, PACKAGES-56, DEFINITIONS-5 |

b to g, m and n touch the same specs and go one after the other. k and o change
the recorded plans and go together, before step 1.4 takes these as its proof. The
others can run beside them. The letters l and p are done (DEC-254, DEC-255). m
weighs more since then: what each cluster needs can now be applied directly.

## Stages 1 to 8

| Stage | Result | Needs | Proof that ends it |
| --- | --- | --- | --- |
| **1 Core with `fake`** | The steps of the next table | 0.4 | The suites of HARNESS-10 with `fake`, through the core |
| **2 First product** | `chrony` on the controller, then on an existing host over SSH; controller setup, `machine trust`, `machine enroll`, keyring | 0.3, 1 | `standalone` and a chrony form of `existing-host`, on real hosts: apply, repeat, interrupt, change, destroy |
| **3 Services and runbook** | `dnsmasq`, `haproxy`, `nginx`, `squid`, `distribution`, `mirror-registry`; the runbook writer | 2 | `existing-host`, `pair`, `site-services`; a person follows a runbook to the same state |
| **4 Machines** | `libvirt` and `rhel`, then `redfish` with `emulated-baremetal`, then `vsphere` | 3 (artifact server) | `blank-vm`, `libvirt-lab`, `private-mirror`, both `lab` examples, `machine-park`; one physical host |
| **5 Ceph** | `ceph`, `ibm-ceph`, the storage objects | 4 | The Ceph part of `cloud-platform`: build, grow, renew, lose a host. `storage-pair` for the other storage types |
| **6 Clusters** | `openshift`, then `kubevirt` | 4 | One small cluster from an empty host, then virtual machines on it |
| **7 Add-ons and GitOps** | Add-ons applied directly, then an external Git server with `argocd`, then `gitea` and `gitlab` | 6, for storage 5 | `delivery`, `delivery-transfer`, `git-servers`, `cloud-platform`, `global-load-balancer`, `cluster-shapes` |
| **8 Day two** | Fleet, backup and recovery, maintenance, handover, uninstall; `acm`, `data-foundation` | 7 | `metro-dr`, `three-regions`; restore onto a second controller; a rotation to its end; the last step of a runbook |

Stages 5 and 6 can run at the same time. Backup and restore of a context come
together in stage 8 (DEC-256), and with them the note `state.backup-due`. Until
then nothing brings a context back when its controller is lost: what stands goes
on running, and no other context can take it over.

Some rules also wait for a verified backup, so two proofs end in stage 8. A
rotation stops with the old and the new value active (SECRETS-63, SECRETS-64,
SECRETS-88, SECRETS-103, CEPH-RESOURCES-41): stage 5 proves a renewal up to
there. And `recovery backup`, the last step of a runbook (RUNBOOK-44), cannot run
yet.

### Stage 1 in detail

| Step | Result | Needs | Proof |
| --- | --- | --- | --- |
| 1.1 | Go module, pure and host libraries, checks "Imports", "Core alone" | | The moved tests |
| 1.2 | Registry, definitions, admission: `validate`, `extension add` | 1.1 | The same verdict as `check-apis` on each example and each planted fault |
| 1.3 | Runner and box | 1.1 | The cases of `check-protocol` through the Go runner |
| 1.4 | Planner: `apply --dry-run` | 1.2 | The recorded plan of every example |
| 1.5 | Context store, records, keyring | 1.1, b | A cut at each write, then a restart |
| 1.6 | Executor and flows: `apply`, `destroy`, `operation resume` | 1.3 to 1.5 | HARNESS-10 with `fake`; the check "Loaded from outside" |

1.2, 1.3 and 1.5 can run at the same time. The commands of the CLI come with the
step that they show.

## What comes from `main`

| Part of `main` | Lines of Go | Way |
| --- | --- | --- |
| `canonicaljson`, `diagnostics`, `diskid`, `parallel`, `yamlformat`, `nativeexec`, `nativefs`, `protected`, `trust`, `renderer` | small | Move almost as they are. |
| `workspace`, `cli`, `controller`, `toolpolicy`, `runner` | about 30,000 | Move with changes: product words out, new records, the box of a call. |
| `api`, `plan`, `engine` | about 17,000 | Write again from the specs, with the old code as source. |
| `providers` | about 29,000 | No place here. Shared orchestration goes to the flows and the executor, the rest to one extension each. The largest part. |
| The Ansible collection | | Modules that run on a host move almost as they are, under the name of their extension. Roles are adapted. One playbook per operation is new. |

## To solve before a stage

Found by the review of 2026-12-23, by comparing the notes of `main` with the
specs, and by the five inputs `site-services`, `machine-park`, `storage-pair`,
`cluster-shapes` and `three-regions` on 2026-12-24. Each one is a change of the specs first. The background is in the
[knowledge base](knowledge_base/README.md).

| Before | Issue |
| --- | --- |
| 1 | Redaction also replaces lent user names such as `admin` inside identities and facts. |
| 1 | A fresh controller refuses `extension add`: `extension` and `addon` are missing in the list of commands that need no context. |
| 1 | PROTOCOL-1 gives a playbook `PYTHONPATH`. Python ignores it when it starts isolated (`-I`), as `main` starts it. |
| 1 | No rule refuses the request keys `__ansible_unsafe`, `__ansible_vault` and `__ansible_type`, which Ansible reads as types (PROTOCOL-2). |
| 2 | CLI-50 checks the proxy values only before `sudo`. The root process keeps them without a check (CONTROLLER-41). |
| 2 | No rule says what an interrupt does to a running package transaction on the controller. `main` lets it finish. |
| 2 | `context delete --abandon` does not name the values that only the keyring holds, although it removes them. No rule says that `secret reveal` still works when only the records are damaged. |
| 2 | A time server, and in stage 3 a proxy, on a host of others serves only the declared hosts, and no field names other clients. It never becomes `done`, because the controller is no client either (SERVICES-14, SERVICES-19). |
| 2 | A service with an IPv4 and an IPv6 endpoint listens on IPv4 only. `bindAddress` has to be a list, as in `LoadBalancer` (SERVICES-6, SERVICES-7). |
| 2 | No rule pulls and checks the new image before the old container stops. When the pull fails, the site has no names, time or proxy. |
| 2 | MACHINES-5 forbids to open the firewall of a host of others for a service, and SERVICES-10 asks for it. |
| 2 | `validate` accepts two services of one input on the same address and port, a certificate that lacks an endpoint, and a domain with a dot at its end. |
| 3 | After a change of `type` or `parts` of a Secret that a product fills, its value counts as missing (SECRETS-81). Then a step, or a page, makes a second login beside the old one. |
| 3 | An expired CA cannot be replaced: rollout and expiry block each other. |
| 3 | SERVICES-70 lets nobody publish into an `ArtifactServer` that others run. DEC-172 asks for an extension that uploads over HTTP. |
| 3 | The source of a service's image is a free text. So a service starts beside the registry that holds its image, a circle is not seen, and a new pull login changes each service. One reference to a `Registry` gives order, login and trust (HOST-SERVICES-2, SERVICES-68). |
| 3 | A `Registry` or `ArtifactServer` without a cluster stays empty, and nobody may fill it (SERVICES-50, SERVICES-56, SERVICES-65). |
| 3 | A load balancer that refuses connections while no target answers never becomes `done`, and its cluster waits for it (SERVICES-14, SERVICES-71, SERVICES-73). |
| 3 | Missing fields: the proxy behind a managed proxy, records of the operator in a `DNSServer`, the address of a target of a `LoadBalancer`, and `DNSServer`, `NTPServer` and `Proxy` without a Machine (SERVICES-74). |
| 3 | Where people build with a runbook: `approval: independent` asks nobody (SAFETY-76, SAFETY-78), `context delete` and `secret delete` see no record and go through (STATE-45, SECRETS-56), and the first `apply` asks to take back each thing, although RUNBOOK-S4 says that nothing is to do. |
| 4 | An acknowledged power-on counts as "the installer ran", so the old system can start again. A `retry` on `libvirt` starts the old disk. |
| 4 | A real hardware controller names a medium in another way than the exact URL. The notes of `main` about Redfish are not here yet. |
| 4 | An update can restart the DNS host during an install. `libvirt` has no check of its capacity. A slow erase meets the time limit. |
| 4 | The RHEL install wants a `wwn-` link for the root disk. An NVMe disk, a KubeVirt machine and a vSphere machine with an installer have none (RHEL-8, RHEL-9, OS-17 and VSPHERE-10 against MACHINES-24). |
| 4 | The blank check is the default and reads the whole disk, and its report expires 30 minutes after the boot. A large disk never passes (MACHINES-60, MACHINES-87). |
| 4 | Accepted and found late: encryption with a TPM on a machine without one, and a hypervisor or a service on a system without a package source (OS-43, PROVIDERS-14). No field names the CA of the site's package mirror. |
| 4 | A changed firmware attribute, an added address and a replaced disk are `immutable`: only `destroy` helps, and the advice of `safety.identity-mismatch` leads there (OBJECTS-31, PLAN-27). |
| 4 | Clones of an encrypted template share its key, and by the default of vSphere its TPM (OS-45, OS-57). |
| 4 | `discover` can need a second `apply` that no preview announces (MACHINES-79, MACHINES-81). |
| 4 | The space check counts the media of all machines at once, and one image is downloaded once for each `MachineOS` (STATE-118, PLAN-83). |
| 5 | A built Ceph cluster gets no new host, service or label. A renewed certificate blocks it. There is no upgrade over a major release. An OSD on a healthy disk is never removed. |
| 5 | Some required fields of the storage kinds fit only Ceph: `role`, `defaultDataPoolRef`, `objectGatewayRef`, `ownerRef`. A `StorageCluster` cannot be one of others. |
| 5 | Managers: no rule says that a command is repeated and read back when a new module restarts the manager. The key `mgr/cephadm/host.<name>` is numbered (`;0`), so its read can find nothing. For a lost host, the table "Without Bootwright" does not say that its key is pinned on every manager first (CEPH-77). |
| 5 | Removal: CEPH-66 disables the module `cephadm` only, so a manager that still runs can write files back to a cleaned host. CEPH-67 uses `--zap-osds` also on a tiebreaker of others. |
| 5 | Object gateway: CEPH-RESOURCES-22 accepts a bind password with a space at its start or end, and the gateway removes it. By the notes, each dashboard user who can read `hosts` can read this password and the STS key, not only administrators. |
| 5 | IBM: the acceptance of the licence also goes to the monitors, and fails without a message when `mon_config_key_max_entry_size` is too small (CEPH-43). By the notes, the packages need no entitlement, only the images do. |
| 5 | Monitoring: no rule repairs the open ports of a manager after a redeploy. `get-credentials` stores `admin`/`admin` when nothing is stored, so an observation must not use it. |
| 5 | No check that the Ceph hosts resolve each other's names. No proof that oauth2-proxy verifies the identity provider. No row for the proxy file of podman among the effects (CEPH-45). |
| 5 | An NVMe-oF service needs its pool, and the pool waits for the cluster that starts the service: it can never be built (CEPH-35, CLUSTERS-24). |
| 5 | The token of a `replication` crosses to the other cluster without a declared place or a renewal (CEPH-RESOURCES-70, INTERFACES-4). |
| 5 | For a failed disk, `changes.md`, CEPH-96 and MAINTENANCE-24 contradict each other. By its text, CEPH-159 stops the removal of a cluster with a separate database device. |
| 5 | SMB objects need an order that the plan cannot derive (CEPH-RESOURCES-47, PLAN-22). |
| 5 | Accepted without a word: pool mirroring of an image without `journaling` copies nothing (CEPH-RESOURCES-34), and hosts are counted without their device class (CEPH-RESOURCES-6). An NFS export of a subvolume needs a path that only Ceph knows (CEPH-RESOURCES-28). |
| 5 | Fewer copies in a pool are no sensitive effect (CEPH-69, SAFETY-25). |
| 5 | `ceph` requires the package `cephadm-ansible`, which the repository of the project does not have. `snmp-gateway` cannot work. No field sets the placement groups without autoscaling, or object lock. The key of a `client` cannot be renewed (CEPH-RESOURCES-26). |
| 6 | Evidence for a virtual worker that joins. The limit of an output against the state of the installer. |
| 6 | `oc adm node-image create` makes the image of a new node in a pod of the cluster, which may check no certificate of a registry. OPENSHIFT-130 does not cover it. |
| 6 | OPENSHIFT-70 chooses `baremetal` for several KubeVirt guests. Nobody has tried it, and the notes expect `none` or `external`. |
| 6 | When the owner of a cluster gives its API another certificate, the kubeconfig in the keyring no longer verifies it (OPENSHIFT-19). No field takes the new CA. |
| 6 | A renewed CA or registry login has no way into a running cluster, so the renewal never ends (SECRETS-58, OPENSHIFT-81). |
| 6 | A rebuild and an upgrade look for a release in the private registry before Bootwright copies it there (OPENSHIFT-114, OPENSHIFT-136, COMPATIBILITY-26 against OPENSHIFT-S74). |
| 6 | A runbook for a rebuild with Git ahead of the input installs the input release. No page then goes through the route before the engine sets the release of Git (VERSIONS-28). |
| 6 | Nothing finds a load balancer without a port that the cluster needs. `services.md` says that CLUSTERS-5 does. |
| 6 | No field gives an install over a small link more time (OPENSHIFT-62). |
| 7 | The interface of the engine lacks its namespace, a way to hold a root and the name of a child. It asks for what only Argo CD has: `rendered`, and a choice of `selfHeal` and `serverSideApply` (COMPATIBILITY-48). |
| 7 | An external Git server needs proofs that nobody can give. |
| 7 | The confirmation `administrators-only` has no end, although people change. Who else can write a published `blueprint` is not shown. An added writer is seen only at the next plan. |
| 7 | An `sshKeyPair` of a Machine can still be given to an add-on as an input. |
| 7 | One version per add-on folder upgrades all clusters at once. A new version that needs a Secret first cannot be ordered. |
| 7 | 28 of the 188 fields of the add-on descriptor are used by no add-on, and 20 by one. |
| 7 | No rule says that the local account `admin` of Argo CD is off. |
| 7 | The specs of `gitlab`, `gitea` and the load balancer point to a `README.md` of their add-ons that is not here yet. |
| 7 | Nothing gives a disconnected cluster its operator catalogs. Seven add-ons, the engine too, take only the name of one that exists (OPENSHIFT-116, DEC-89). |
| 7 | Accepted and cannot work: a repository on a Git server that the engine does not trust, a physical network that no node has, and a network inside the pod range. Two inputs of the type `list` have no described form. |
| 7 | With an external Git server, each cluster and repository costs one `GitOpsBinding` and one Secret (ENGINE-24). Defaults exist only for the whole environment, and `gitOps.repositoryRef` has no override: 38% of the lines of `three-regions` repeat others. |
| 7 | `rhel-ssh-sources` covers port 22 only, also where SSH has another one (OS-65). |
| 7 | No spec defines the "independent recovery material" that the removal of a managed Git server verifies (DESTROY-34). If it is a backup, stage 8 proves that removal. |
| 8 | After a restore, may `secret set` run while the freeze lasts? SECRETS-104 asks for it, and STATE-73 refuses every "new lifecycle effect", which no file defines. |
| 8 | Can every backup become active again? The selected commits come only from a full `apply` that ended. A platform built with scoped commands, or by people with a runbook, may never leave the freeze (STATE-63). |
| 8 | Two controllers that restore one archive may both write. A silent cluster keeps the freeze. `forget` leaves the owner mark. A restored virtual machine stays foreign. |
| 8 | After a restore, an expired Git login cannot be replaced: SECRETS-59 allows only `git repair-access`, which the freeze refuses (STATE-101). |
| 8 | `destroy --all` after the restore of an old backup does not name what is newer and has the mark of this context (DESTROY-38). |
| 8 | Another context on the new controller could claim a restored machine first: no rule claims it at the restore. |
| 8 | No scenario names STATE-51, STATE-52, STATE-54, STATE-58, STATE-59 or STATE-78: a wrong passphrase, a changed archive, `--replace`. |
| 8 | A backup of the hub carries the objects of its engine to the passive hub. |
| 8 | The approval of the engine's Subscription does not check that the hub operator created it after the hub (PACKAGES-12, VERSIONS-15). |
| 8 | With `allowedSources` and a `mgmt-gateway`, port 9283 of the managers is closed to a cluster with external Data Foundation, which then ends in `Error`. No rule gives NooBaa the CA of the object gateway. |
| 8 | When the site of the active hub is lost, no rule moves the managed Git server to another cluster, and the freeze covers the other regions too (GIT-77, APPLY-19, STATE-64, STATE-73). |
| 8 | The first delivery to a `Fleet` needs its passive hub and its imported members, and the plan has no need for them. Later one silent member stops it for all (FLEET-21, FLEET-22). |
| 8 | An add-on for Argo CD is accepted on clusters with another engine. `importOwner` is required only in prose, and no shipped fleet has it. |

## Runbooks

A product may move before the runbook writer exists. EXTENSIONS-26 counts from
the first release, and stage 3 brings the writer (the owner, 2026-12-24).
