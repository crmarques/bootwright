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
| b | Records have no schema, "request" has several meanings, and a step has one `state` for a flow of several implementations. | STATE-28, STATE-83, STATE-91, PLAN-78 |
| c | A failed change can be neither corrected nor taken back. The table of decisions has a row without a way out. | APPLY-7, APPLY-32, PACKAGES-22 |
| d | One silent machine blocks its healthy cluster and all that needs it. | PLAN-17, PLAN-26 |
| e | Every fact is an input, so an upgrade of a cluster changes finished steps on it. | PLAN-8, DATAFLOW-3 |
| f | A call does not get what its rules ask for: image digests, the proxies, the `MachineOS` of a member. | PROTOCOL-15, HOST-SERVICES-3, SERVICES-5 |
| g | How long a hold lasts, and what a second command does. | [apply](specs/lifecycle/apply.md) |
| h | Each change of an interface needs a new number, also before a build speaks it. | INTERFACES-14 |
| i | Undefined: what an extension may import, where its source lies, how a development version is replaced. | EXTENSIONS-8, EXTENSIONS-14, EXTENSIONS-22 |
| j | A field exists as definition and as Go type. Decide that the definitions are the only validator, and choose the libraries for JSON Schema and CEL. | DEFINITIONS-1, DEFINITIONS-9 |

b to g touch the same specs and go one after the other. a, h, i and j can run
beside them.

## Stages 1 to 8

| Stage | Result | Needs | Proof that ends it |
| --- | --- | --- | --- |
| **1 Core with `fake`** | The steps of the next table | 0.4 | The suites of HARNESS-10 with `fake`, through the core |
| **2 First product** | `chrony` on the controller, then on an existing host over SSH; controller setup, `machine trust`, `machine enroll`, keyring | 0.3, 1 | `standalone` and a chrony form of `existing-host`, on real hosts: apply, repeat, interrupt, change, destroy |
| **3 Services and runbook** | `dnsmasq`, `haproxy`, `nginx`, `squid`, `distribution`, `mirror-registry`; the runbook writer | 2 | `existing-host`, `pair`; a person follows a runbook to the same state |
| **4 Machines** | `libvirt` and `rhel`, then `redfish` with `emulated-baremetal`, then `vsphere` | 3 (artifact server) | `blank-vm`, `libvirt-lab`, `private-mirror`, both `lab` examples; one physical host |
| **5 Ceph** | `ceph`, `ibm-ceph`, the storage objects | 4 | The Ceph part of `cloud-platform`: build, grow, renew, lose a host |
| **6 Clusters** | `openshift`, then `kubevirt` | 4 | One small cluster from an empty host, then virtual machines on it |
| **7 Add-ons and GitOps** | Add-ons applied directly, then an external Git server with `argocd`, then `gitea` and `gitlab` | 6, for storage 5 | `delivery`, `delivery-transfer`, `git-servers`, `cloud-platform`, `global-load-balancer` |
| **8 Day two** | Fleet, recovery, maintenance, handover, uninstall; `acm`, `data-foundation` | 7 | `metro-dr`; restore onto a second controller |

Stages 5 and 6 can run at the same time. Backup of the context comes with stage
2, because a real platform starts there.

### Stage 1 in detail

| Step | Result | Needs | Proof |
| --- | --- | --- | --- |
| 1.1 | Go module, pure and host libraries, checks "Imports", "Core alone" | | The moved tests |
| 1.2 | Registry, definitions, admission: `validate`, `extension add` | 1.1 | The same verdict as `check-apis` on each example and each planted fault |
| 1.3 | Runner and box | 1.1 | The cases of `check-protocol` through the Go runner |
| 1.4 | Planner: `apply --dry-run` | 1.2 | The recorded plan of all 14 examples |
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

Found by the review of 2026-12-23, and by comparing the notes of `main` with the
specs. Each one is a change of the specs first. The background is in the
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
| 2 | After a restore, may `secret set` run while the freeze lasts? SECRETS-104 asks for it, and STATE-73 refuses every "new lifecycle effect", which no file defines. |
| 2 | Can every backup become active again? The selected commits come only from a full `apply` that ended. A platform built with scoped commands, or by people with a runbook, may never leave the freeze (STATE-63). |
| 3 | After a change of `type` or `parts` of a Secret that a product fills, its value counts as missing (SECRETS-81). Then a step, or a page, makes a second login beside the old one. |
| 3 | An expired CA cannot be replaced: rollout and expiry block each other. |
| 3 | SERVICES-70 lets nobody publish into an `ArtifactServer` that others run. DEC-172 asks for an extension that uploads over HTTP. |
| 4 | An acknowledged power-on counts as "the installer ran", so the old system can start again. A `retry` on `libvirt` starts the old disk. |
| 4 | A real hardware controller names a medium in another way than the exact URL. The notes of `main` about Redfish are not here yet. |
| 4 | An update can restart the DNS host during an install. `libvirt` has no check of its capacity. A slow erase meets the time limit. |
| 5 | A built Ceph cluster gets no new host, service or label. A renewed certificate blocks it. There is no upgrade over a major release. An OSD on a healthy disk is never removed. |
| 5 | Some required fields of the storage kinds fit only Ceph. |
| 5 | Managers: no rule says that a command is repeated and read back when a new module restarts the manager. The key `mgr/cephadm/host.<name>` is numbered (`;0`), so its read can find nothing. For a lost host, the table "Without Bootwright" does not say that its key is pinned on every manager first (CEPH-77). |
| 5 | Removal: CEPH-66 disables the module `cephadm` only, so a manager that still runs can write files back to a cleaned host. CEPH-67 uses `--zap-osds` also on a tiebreaker of others. |
| 5 | Object gateway: CEPH-RESOURCES-22 accepts a bind password with a space at its start or end, and the gateway removes it. By the notes, each dashboard user who can read `hosts` can read this password and the STS key, not only administrators. |
| 5 | IBM: the acceptance of the licence also goes to the monitors, and fails without a message when `mon_config_key_max_entry_size` is too small (CEPH-43). By the notes, the packages need no entitlement, only the images do. |
| 5 | Monitoring: no rule repairs the open ports of a manager after a redeploy. `get-credentials` stores `admin`/`admin` when nothing is stored, so an observation must not use it. |
| 5 | No check that the Ceph hosts resolve each other's names. No proof that oauth2-proxy verifies the identity provider. No row for the proxy file of podman among the effects (CEPH-45). |
| 6 | Evidence for a virtual worker that joins. The limit of an output against the state of the installer. DEC-90 is only proposed. |
| 6 | `oc adm node-image create` makes the image of a new node in a pod of the cluster, which may check no certificate of a registry. OPENSHIFT-130 does not cover it. |
| 6 | OPENSHIFT-70 chooses `baremetal` for several KubeVirt guests. Nobody has tried it, and the notes expect `none` or `external`. |
| 6 | When the owner of a cluster gives its API another certificate, the kubeconfig in the keyring no longer verifies it (OPENSHIFT-19). No field takes the new CA. |
| 7 | The interface of the engine lacks its namespace, a way to hold a root and the name of a child. |
| 7 | An external Git server needs proofs that nobody can give. |
| 7 | The confirmation `administrators-only` has no end, although people change. Who else can write a published `blueprint` is not shown. An added writer is seen only at the next plan. |
| 7 | An `sshKeyPair` of a Machine can still be given to an add-on as an input. |
| 7 | One version per add-on folder upgrades all clusters at once. A new version that needs a Secret first cannot be ordered. |
| 7 | 28 of the 188 fields of the add-on descriptor are used by no add-on, and 20 by one. |
| 7 | No rule says that the local account `admin` of Argo CD is off. |
| 7 | The specs of `gitlab`, `gitea` and the load balancer point to a `README.md` of their add-ons that is not here yet. |
| 8 | Two controllers that restore one archive may both write. A silent cluster keeps the freeze. `forget` leaves the owner mark. A restored virtual machine stays foreign. |
| 8 | After a restore, an expired Git login cannot be replaced: SECRETS-59 allows only `git repair-access`, which the freeze refuses (STATE-101). |
| 8 | `destroy --all` after the restore of an old backup does not name what is newer and has the mark of this context (DESTROY-38). |
| 8 | Another context on the new controller could claim a restored machine first: no rule claims it at the restore. |
| 8 | No scenario names STATE-51, STATE-52, STATE-54, STATE-58, STATE-59 or STATE-78: a wrong passphrase, a changed archive, `--replace`. |
| 8 | A backup of the hub carries the objects of its engine to the passive hub. |
| 8 | The approval of the engine's Subscription does not check that the hub operator created it after the hub (PACKAGES-12, VERSIONS-15). |
| 8 | With `allowedSources` and a `mgmt-gateway`, port 9283 of the managers is closed to a cluster with external Data Foundation, which then ends in `Error`. No rule gives NooBaa the CA of the object gateway. |

## Runbooks

A product may move before the runbook writer exists. EXTENSIONS-26 counts from
the first release, and stage 3 brings the writer (the owner, 2026-12-24).

## Open question to the owner

DEC-90, before stage 6: how an OpenShift cluster without an update service gets
the digests and signatures of a release.
