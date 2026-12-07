# Operator Acceptance Ledger

This ledger records operator-run gates: journeys run by hand on a real host,
which no in-tree test can perform. [Milestones](../specs/milestones.md#completion-and-verification)
owns the rule that uses it: an item with an operator gate completes only on a
row here that matches it. The [operator guide](operator-guide.md#record-a-run)
walks a run from a prepared host to a row.

## Row format

| Field | Content |
| --- | --- |
| Date | The day the journey ended, `YYYY-MM-DD`. |
| Build | The `Commit` and `Source` lines `bootwright version` prints. |
| Host OS | Distribution, release and architecture of the controller host. |
| Example | The example directory the journey ran, and any local edits beyond its lab conventions. |
| Commands | The `bootwright` command sequence, in order, as it was run. |
| Outcome | A summary of the final `status` of each operation and every refusal met on the way. |
| Log digest | SHA-256 of each operation's log directory in the private evidence archive, computed as below. |
| Accepted by | The human owner who accepted the row and the item it accepts, or `observation, not acceptance`. |

Each item with an operator gate records an acceptance baseline commit in the
[Gate line](#gate-line) of its section of its
[milestone page](../specs/milestones.md#status). A row matches that item when
its build descends from the baseline and its source stamp is `clean`; any other
row, including one run before the item records a baseline, is an observation. Only the human owner accepts a row; an agent may record an
acceptance the owner states explicitly but cannot supply one
([D165](../specs/milestones/backlog.md#d165)). The public row is a
summary: date, full build commit, command sequence and outcome, plus the
operation-log digest of the private evidence archive. Host and example details,
confidential environment fields, the command history, exact outcomes and the
logs stay in that archive, and a row may name them `Retained locally`; rows
recorded before D165 keep their cells as written. For the log digest, set
`LOGS` to the directory the human result names as `Logs` and run as root:

```sh
find "$LOGS" -type f -print0 | sort -z | xargs -0 sha256sum | sha256sum
```

An E2E case is successful only when its selected variant completes the runbook
from the first step through verification, required drills and cleanup on one
clean build. An unexpected failure or skipped step makes that attempt
unsuccessful; a corrected build requires a new complete run. Deliberate
negative tests count only when their documented expected outcomes are met.

## Shared qualification rules

Every coverage page applies these two rules, links them and states only its
additions.

- **Build-bound evidence.** A row proves its item on its build only. New
  behavior comes under a new item that names the rows it supersedes, and a
  context an earlier build applied is destroyed with that build first when its
  item names that build. When a commit after a recorded [Journey row](#journey-row)'s
  build changes a path of its subject, `make acceptance-report` lists the row
  as stale; the item stays closed, and the owner decides when to repeat the
  run.
- **Evidence, not approval.** A run proves its profile on its release only. A
  release whose native mechanics differ gets its own row for the affected
  profile and a registered specialization; no row or specialization approves
  or refuses a release.

## Acceptance track

Each item that [awaits operator acceptance](../specs/milestones.md#completion-and-verification)
ends its `### B<n>` section on its [milestone page](../specs/milestones.md#status) with
one line, written in the commit that moves it there and removed when the item
completes:

```text
**Live acceptance:** environment <environment>; batch <batch>; origin <origin>.
```

`make acceptance-report` reads these lines and the table below, and
`make docs-check` refuses an awaiting item without one.

| Field | Content |
| --- | --- |
| Environment | The lab or hardware the operator gate needs, one of `libvirt-lab`, `kubevirt-lab`, `vsphere-lab`, `provided-host`, `real-bare-metal`, `real-ceph-hardware`, `any-lab`, `controller-host` or `no-live-run`. `provided-host` is a host Bootwright does not install, `controller-host` a disposable controller host with no lab, and `no-live-run` an item the owner accepts without a run. It names a class, never a host or address. |
| Batch | The run that qualifies the item, one of `P1`, `P2`, `P3`, `P4`, `P5`, `P6`, `P7`, `P8`, `P9`, the phase of the [audit 010 plan](../audits/010-lifecycle-coherence/report-fable.md) (section 9) whose live runs take it, or a landing run, `WP3.4`, `WP6.11` or `WP8.68`, which counts as its phase. |
| Origin | `backlog` for an item awaiting acceptance when phase 1 began, which is no item numbered above B1958, else the phase whose packages delivered it, `P<n>`, which is never later than the batch phase. |

A backlog item's batch is the one its triage set: the earliest phase whose
debt batch or packages cover it, and `P9` for an item no phase names. A new
item takes the landing run of its phase, `WP3.4`, `WP6.11` or `WP8.68`, for a
destructive real-hardware gate, and otherwise a named lab batch of its phase.
An item whose operator gate is another item's run takes that item's
environment and batch.

The report keeps two counts, by phase and environment. The **backlog** count
is the items with origin `backlog`, by their batch phase; it falls only when
the owner accepts one. The **new** count is the items with a phase origin, by
that phase; none may be overdue at its phase's exit. An item is **overdue**
when its batch run is before the current phase. The owner sets a numeric
target for the backlog count at each phase entry, as a row of this table, and
the exit count is recorded when the phase ends. The backlog count must fall by
at least the target; two missed targets in a row re-plan the live track. The
current phase is the last row; the report reads the count still owed against
its target. `make acceptance-report EXIT=N` lists the new items whose
batch run is phase N or earlier, which block that phase's exit, apart from
the overdue backlog.

| Phase | Entry backlog | Target | Exit backlog |
| --- | --- | --- | --- |
| 1 | 371 | not set | not recorded |

## Gate line

Each item with an operator gate ends its `### B<n>` section on its
[milestone page](../specs/milestones.md#status) with one Gate line, the last line of the section and after its
`Live acceptance` line:

```text
**Gate:** case <case>; baseline <commit>; subject <path>[, <path>...].
```

| Field | Content |
| --- | --- |
| Case | An e2e case directory name (`e2e/<case>/`) or a profile key: the first word of a row of the [Ceph profile catalog](../specs/ceph-coverage.md#profile-catalog), the [OpenShift acceptance profiles](../specs/openshift-coverage.md#acceptance-profiles) or the [add-on acceptance profiles](../specs/add-on-coverage.md#acceptance-profiles). |
| Baseline | The 40-digit lowercase commit id the run must descend from. `make docs-check` checks its form and never asks git, so a well-formed id that does not resolve passes; `make acceptance-report` lists it. |
| Subject | The repository paths, files or directories, whose change can change what the run proves, separated by `, `. The paths of a gate that changes later are the ones its recorded row is stale against. |

`make docs-check` checks every Gate line present: one per item, the form
above, a case that exists and a subject of relative paths. It requires one on
an item that awaits operator acceptance, whose environment is not `no-live-run`
and whose `Live acceptance` origin is `P5` or a later phase, so the rule dates
from when the item became owed; an earlier item gains one when its delivery
records it.

A sentence of a milestone page that says a run is `owed under` an item, and a
sentence of the delivered and backlog records that says a live run or the
operator is `owed`, or that an item `awaits` a live run, links an item that has
a row, [the ledger](#ledger) or the [Journey row](#journey-row) page, so the
owed run is never untracked. An awaiting item's own section is exempt: its
`Live acceptance` line already tracks the run.

## Journey row

A run that an owner accepts is recorded as a ledger row above and one Journey
row in the table below, which says what the run proved and what later change
can make it stale.

| Field | Content |
| --- | --- |
| Date | The day the journey ended, `YYYY-MM-DD`. |
| Build | `Commit <40-digit id>; Source clean`, the build the run proves. |
| Case | The case or profile key of the item's [Gate line](#gate-line). |
| Profile | The profile key of a coverage page the run qualifies, or `none`. |
| Subject | The paths of the item's Gate line, as accepted. |
| Drills | Each drill of the case's `## Drills` table the run completed, with the read-back it counted on. |
| Facts | Backticked fact names from the case's `## Facts` table, separated by `, `, or `none`. |
| Deviations | The `contractKnownDeviations` keys, in backticks and separated by `, `, open for the bindings the run touched at its build, or `none`. |
| Log digest | As in the [row format](#row-format). |
| Accepted by | As in the [row format](#row-format). |

A case's runbook holds its `## Drills` table, one row for each drill:

| Column | Content |
| --- | --- |
| Drill | The deliberate interruption or fault, as the runbook step names it. |
| Target block | The id of the block the drill lands on, as `bootwright status --output json` prints it under `lifecycle.blocks`. |
| Interruption | What the operator does and when. |
| Read-back | The `lifecycle.blocks` entry the operator reads after it: its `id` is the target block and its `state` is the expected state. |

A drill counts only when its read-back names its target block; a drill whose
read-back does not is an observation.

The section is `None: <reason>.` for a case with no deliberate drill, and ends
with the line `Contract deviations open at this build: <keys>.`, the
`contractKnownDeviations` keys (`<implementation>/<property>`) of the bindings
the case plans, or `none`. `make docs-check` holds the table and the
[case links](../e2e/README.md#cases-and-profiles); a test of `cmd/bootwright`
holds each target block to the case's plans and the keys to
`contractKnownDeviations()`.

A runbook may hold a `## Facts` table with the columns below. Count a fact
when the accepted run shows its observable succeeding. List each counted
fact once. Keep the underlying observation in the private archive.

| Column | Content |
| --- | --- |
| Fact | A lowercase name in backticks with hyphens between words. |
| Implied by | The successful observable that establishes the host fact. |
| Item | The ID of the open or delivered milestone item that owns the fact. |

| Date | Build | Case | Profile | Subject | Drills | Facts | Deviations | Log digest | Accepted by |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |

## Setup fresh-install row

[B555](../specs/milestones/delivered.md#x93--the-owner-run-of-2026-10-14)'s owner gate is one row per host, a
Fedora 44 controller and a RHEL 9 VM, run on a build that contains X90 on a
host with no Bootwright store, prepared as the
[operator guide](operator-guide.md#prepare-a-host) describes. It runs no example, so its log digest covers
setup's outputs (`/var/log/bootwright/controller`) and the controller stage's
operation. Copy this template into the ledger and replace every `<...>`:

```text
| <YYYY-MM-DD> | Commit <sha>; Source clean | <Fedora 44 or RHEL 9.x> amd64, <dnf4 or dnf5> | none: setup fresh install (B555); controller stage of <context> | setup --dry-run; setup --yes (fresh); setup --yes (ready); setup --yes on <same-lock build commit>; apply --context <context> --stage controller; controller check | fresh setup <s> wall, <s> of it dnf (from the setup output), target 60 s without dnf; ready <s>, target 2 s, "Nothing to do."; same-lock build <s>, target 2 s, "Nothing to do."; wheel cache <bytes>/<files> and runtime <bytes>/<files>, target 60 MB and 3,000 files; controller stage <s> with nothing missing; controller check <ready or not>; dnf preview captured <yes/no>, core-package note <yes/no>; Redfish TLS to <BMC> under DEFAULT <ok/refused> and FUTURE <ok/refused>; refusals: <none or each one> | <sha256> | observation, not acceptance |
```

Measure the bytes with
`sudo du -sb /var/lib/bootwright/controller/install/cache/wheels /var/lib/bootwright/controller/install/runtimes`
and count each directory's files with `sudo find <directory> -type f`. Switch
the crypto policy with `sudo update-crypto-policies --set FUTURE`, and back
with `--set DEFAULT`, around the Redfish check.

## Ceph matrix row

[B484](../specs/milestones/m2.md#b484)'s owner gate is one row per profile of
the [profile catalog](../specs/ceph-coverage.md#profile-catalog), each on a
clean build that descends from B484's acceptance baseline. The run applies
the profile's example input (P5's through the e2e
[`lab-3-nodes-ceph-host-variants`](../e2e/lab-3-nodes-ceph-host-variants/runbook.md)
case) and takes the
[measured budget](../specs/ceph-coverage.md#measured-budget) readings. Copy this
template into the ledger and replace
every `<...>`:

```text
| <YYYY-MM-DD> | Commit <sha>; Source clean | Retained locally | examples/ceph-clusters/<profile directory> (<profile ID>) with the lab conventions only | Retained locally | <profile ID> matrix qualification: <the families, failover, interruption, replay, changed intent and removal the row accepts> | Retained locally | observation, not acceptance |
```

The locally retained evidence records the host, the command sequence, each
family's result, every refusal met, the log digests and these measured budget
fields: `Guests`, `Declared vCPU`, `Declared RAM GiB`, `Declared disk GiB`,
`MemAvailable at (a)/(b)/(c)`, `Minimum MemAvailable during clusters stage`,
`Allocated vs apparent disk bytes`, `Per-guest balloon RSS`, `Daemons by type`,
`Clusters-stage wall time` and `OOM kills`; the public `Outcome` names the
accepted qualification. Count `OOM kills` as the `Out of memory` lines in each
guest's journal over the run, read through `cluster exec` or the console. A
nonzero count fails the row.

## Physical qualification row

[B78](../specs/milestones/m1.md#b78) and [B70](../specs/milestones/m1.md#b70)
use the [physical host arms](../specs/managed-os.md#physical-host-qualification).
[B485](../specs/milestones/m2.md#b485) repeats each applicable Ceph profile on
that qualified host foundation. Each item first registers its acceptance
baseline on its milestone page. Copy this template for an actual run:

```text
| <YYYY-MM-DD> | Commit <sha>; Source clean | Retained locally | <tracked example and qualification arm/profile ID> | Retained locally | <B78 host arms, B70 erase cases or B485 profile and accepted families; each pass, refusal and unrun case> | Retained locally | observation, not acceptance |
```

The private archive retains the exact OS/media/firmware coordinate tuple,
effective-intent and plan digests, commands, per-case outcomes and operation-log
digests. B70 evidence includes every target's identity and capacity, worker and
request identity, interruption point, complete overwrite/readback receipt,
durable controller acknowledgement and final media/claim state. Retention is
recorded separately. A disk mismatch, lost receipt or unresolved operation
remains a refusal or incomplete case.

B485 additionally records each profile's host/service/device counts, memory and
storage capacity, measured wall time, client data checks, availability and
recovery. Use the Ceph matrix's applicable budget fields, recording physical
capacity and measured memory in place of guest balloon measurements. Keep the
actual hardware inventory, topology, endpoints and credentials in the private
archive. The public row carries the accepted scope and private archive digest.
A physical qualification row can include these fact names in its scope when
the corresponding observable succeeds.

| Fact | Implied by | Item |
| --- | --- | --- |
| `delivered-ssh-host-key` | The installed host accepts a pinned SSH connection using the delivered host key. | [B73](../specs/milestones/m1.md#b73) |
| `bmc-p256-certificate` | The physical BMC fetches the installation media over the verified private listener using its P-256 serving certificate. | [B305](../specs/milestones/m1.md#b305) |

## Ledger

**B615 retrospective baseline:** X99 records B615's implementation baseline
`fa4b87d0f0fa028bb910c1e071d6cd08bc1dd5a2` when closing the completed journey
under the owner's acceptance in conversation. The baseline implementation
preceded the run; its designation on the milestone page is retrospective.
The B615 row is an explicit exception to advance baseline registration above;
its clean builds still descend from that implementation. Future operator
gates retain the advance-registration requirement.

**B1363/B1365 retrospective baselines:** The owner explicitly approved using
the retained run to close these two items on 2026-11-13, including the late
registration of B1363's `b7de953cc5457f0c2f1c93f8e6739cfdac318aa8` and B1365's
`878a10c15cdb700b77a369a2a4424f8040ec65be` baselines. Both implementations
preceded the clean build. This exception applies only to this bounded
acceptance; future gates retain advance registration. The owner also accepted
disk forecast warnings as a test limitation; their failed strict verification
remains recorded, and the warnings were not fixed or suppressed.

**B877 retrospective baseline:** The owner explicitly approved closing B877 on
2026-11-16 with the owner's own Satellite run, including the late registration
of baseline `82da548dc1e7e4f1cff5d050dd682a797fc2e96e`, the newest commit in
the clean build's history that changes the registration worker, module or role
task. The implementation preceded the build. This exception applies only to
this acceptance; future gates retain advance registration.

| Date | Build | Host OS | Example | Commands | Outcome | Log digest | Accepted by |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 2026-09-17 | unrecorded; predates `c42ea10` and every later change | unrecorded | `examples/machines/lab-rhel` | `apply` of `rhel-01`, sequence unrecorded | The installation block completed in 1h10m7s: about ten minutes installing and the identity poll's full hour budget ([knowledge](../.agents/knowledge/installation-completion-proof.md)) | unrecorded | observation, not acceptance |
| 2026-10-05 | Commit 35de8f40c393637a4f64bae0933a8e7c84699dde; Source clean | Retained locally | `examples/machines/lab-rhel` | Retained locally | B49 and B72 accepted; B49's running-disk read remains unqualified ([B277](../specs/milestones/delivered.md#x93--the-owner-run-of-2026-10-14)) | Retained locally | Owner: B49 and B72, accepted on 2026-10-05 ([D58](../specs/milestones/backlog.md#d58)) |
| 2026-10-15 | Commit 80f18c9374a471436ad3d12fc1e7fee1fe48dd3b; Source clean | Retained locally | Retained locally | Retained locally | Required apply/replay, live-resource destroy refusal, stopped-resource teardown, restart recovery, clock and disk checks, JSON privilege cases, interruption and continuation accepted. Exact outcomes and refusal evidence retained locally. | Retained locally | Owner: B19, B20, B270, B276, B277 and B339, accepted on 2026-10-15 (D154) |
| 2026-10-14 | Commit 80f18c9374a471436ad3d12fc1e7fee1fe48dd3b; Source clean | Retained locally | Retained locally | Retained locally | D154 accepts runtime verification, fresh/ready/same-lock setup, measured timing/cache budgets, controller readiness and crypto-policy checks. Exact measurements and package-preview exceptions retained locally. | Retained locally | Owner: B549 and B555, accepted on 2026-10-15 (D154) |
| 2026-10-15 | Commit 80f18c9374a471436ad3d12fc1e7fee1fe48dd3b; Source clean | Retained locally | Retained locally | Retained locally | D154 accepts fresh/ready/same-lock setup, measured timing/cache budgets, controller readiness, interrupted apply and continuation. Exact measurements, package preview and applicability notes retained locally. | Retained locally | Owner: B555 and B339, accepted on 2026-10-15 (D154) |
| 2026-10-15 | Commit 80f18c9374a471436ad3d12fc1e7fee1fe48dd3b; Source clean | Retained locally | Retained locally | Retained locally | Concurrent infrastructure and same-profile installations, shared publication, replay and teardown passed. After host restart the managed network was inactive and guest starts refused (B608); observed-state reporting omitted this (B610). Exact outcomes retained locally. | Retained locally | observation, not acceptance |
| 2026-10-16 | Commit fcff2f58f397cc29517e082dd6f6f636a8ef912c; Source clean | Retained locally | Retained locally | Retained locally | B476 console evidence through teardown and purge; dashboard fingerprint comparison, successful login and expected host/OSD inventory confirmed by owner attestation. Exact outcomes and image digest retained locally. Post-destroy inspection deviation tracked and corrected as B613/X94; no live rerun of that correction claimed. | Retained locally | Owner: B476, accepted on 2026-10-16 ([D155](../specs/milestones/backlog.md#d155)) |
| 2026-10-16 | Commit 591af9616446596a77a599cd6303970a85131694; Source clean | Retained locally | Retained locally | Retained locally | B466 and B608: fresh apply, controller host restart, automatic network and managed-service recovery, explicit guest startup and connectivity, stopped-resource teardown, absence checks, verified evidence archive and context purge passed. Earlier concurrency, shared-publication and replay evidence carried forward. Exact outcomes and all operation-log digests retained locally. | Retained locally | Owner: B466 and B608, accepted on 2026-10-16 ([D156](../specs/milestones/backlog.md#d156)) |
| 2026-10-17 | Commits aa7f4557efc582e134e47457d0aabb5e1369843a (negative selection), 082ae7cfa29c1d07e69bc338ace0dcd3a0b9219e (apply), 288165004c6ed4cb6ca95031a744ea17708e768d (continuation and retirement); Source clean | Retained locally | Retained locally | Retained locally | B615's separate native invalid-selection refusal and authored-artifact journey accepted through readiness, RBD data and client checks, dashboard certificate/login, explicit targeted recovery, stopped-host teardown, owned absence, verified private archives, purge and retained-media verification. B476's earlier acceptance remains separate. No fresh unattended core-v6 run or all-version qualification is claimed. Exact outcomes retained locally. | Retained locally | Owner: B615 and M2b, accepted on 2026-10-17 ([X99](../specs/milestones/delivered.md#x99--operator-selected-ceph-artifacts-and-m2b-completion)) |
| 2026-10-31 | Commit 20b0f0ec28700a6ae4912f38f787c401634a1793; Source clean | Retained locally | Retained locally | Retained locally | B77: encrypted-root installation, TPM2 reboot unlock and positive/negative recovery proofs passed. B876: declared-release installation, release pin, successful owned update transaction and fresh repository checks passed. B978/B979: complete lifecycle and encrypted-installer network qualification passed through expected rollback/refusal, fresh corrected installation, reboot, normal removal and verified private evidence. B75's guest arm and B76's normal hosted-registration/removal arm passed; controller-FIPS and manual-removal gates remain open. Wider network-case acceptance is not claimed. Exact outcomes retained locally. | Expected negative apply: `40c88b19b45d55857c55816c68cb577037e7a5bd010bd6fd805033dd46e0b24f`; failed-install removal: `09e87c4b2fd9242a9cda09def7719c2b695f67e7a3641ae80b8d1f2ba699dcdf`; corrected apply: `dc6c1b1188c8f876fb55461d868319437aeb34b0855d2d74eeb32bcdb18ee744`; normal removal: `d4c3f996dcfa99307924c8e08fe4200647a646e88d75862f881ed785cdf9a02d` | Owner: B77, B876, B978 and B979; bounded B75 guest and B76 normal-registration arms, accepted under [D213](../specs/milestones/backlog.md#d213), recorded in [X246](../specs/milestones/delivered.md#x246--bounded-managed-os-operator-acceptance) |
| 2026-11-01 | Eleven successive continuation builds, from 014fceaefc6bddc08e3890756587051570fc3f17 to 2ffbc4c7ade8919da555328c60a605d30a6d0873, each Source clean; the final build ran the closing apply, verification, drills and destroy, and its product code is that of 2be9f2ef6 before main's progress-row change | Retained locally | `e2e/lab-3-nodes-ceph`, IBM Storage Ceph 9.9.1.2 with native-default CephX, TPM2-encrypted RHSM guests and every service | Retained locally | Apply completed 49/49 after continuations on corrected builds. Core, block, file, object and NFS checks passed; SMB writes were denied by share ownership ([B1031](../specs/milestones/m2.md#b1031)) and only the `ceph`, `ceph-exporter` and `node-exporter` Prometheus targets scraped ([B1030](../specs/milestones/delivered.md#x289--owner-acceptance-of-the-three-node-ceph-run-of-2026-11-03)). MDS, RGW and ingress failover, a one-host outage with unattended TPM2 unlock and recovery, and replay passed. Destroy completed 49/49, then the verified private archive, purge and host cleanup. Corrected builds within the run make it no successful case run. | Apply: `eb17afdfc00e0c210a8f5185c43aaa88c9a81773816677b9e2d1b07f454a842c`; destroy: `573683e5521267aa9aae3348c3fd68389b0a25d3f2bb41e11aaaa73caa35efdb`; six earlier operations retained locally | observation, not acceptance |
| 2026-11-02 | Commits 31e9da4d1363ddc3bb547055f4044394caeee147 (apply), b6a9345ad0a2d6b201b0bb8e5d6c382eb5a5ddf0 (continuation, settle, verification, `diff --observe`) and 30bab91d033f54448ee237026ddc1433e434ab77 (`diff --observe`, destroy); Source stamps retained locally | Retained locally | `e2e/lab-3-nodes-ceph`, IBM Storage Ceph 9.9.1.2, RHEL 9.8 guests on libvirt | Retained locally | One apply (`op-b7c9fcd9ee06d58a9e311d4779914ccf`) stopped at 37/52 with the monitoring block unknown (`native-observation-changed`, [B1052](../specs/milestones/delivered.md#x289--owner-acceptance-of-the-three-node-ceph-run-of-2026-11-03)); on the corrected build the same operation resolved the unfinished effect and finished 52/52 with no destroy, up to four Ceph blocks of one cluster running together after the fix. Host preparation named its steps and per-batch image pulls on all three hosts. The guests' firewalls were realized with no manual step. The settle apply had nothing to do; health, block, file, object, NFS, management gateway and Prometheus checks passed, SMB writes were denied ([B1031](../specs/milestones/m2.md#b1031), open). `diff --observe` read 52 blocks and none unknown, then read no differences on the last build. Destroy (`op-b392038cef8eb5aa5ae2eca276c0a8b0`) completed with the guests stopped first, no libvirt resource left, the evidence archive verified and the context purged. No network interruption occurred, so no transport-loss retry ([B1036](../specs/milestones/delivered.md#x444--owner-acceptance-of-validated-operator-gates), [B1037](../specs/milestones/m2.md#b1037), [B1044](../specs/milestones/delivered.md#x444--owner-acceptance-of-validated-operator-gates), [B1046](../specs/milestones/m2.md#b1046), [B1047](../specs/milestones/m2.md#b1047)) was exercised. Corrected builds within the run make it no successful case run. | Retained locally | observation, not acceptance |
| 2026-11-03 | Commit ad7502548dd4ae16d1bc945bada6fdc9f96628c7 (apply, its same-build continuation, destroy) and 356ac9ec6ff50b51af34fab8a5ba46068c18d9e9 (install, settle apply, `diff --observe`); Source clean | Retained locally | `e2e/lab-3-nodes-ceph`, IBM Storage Ceph 9.9.1.2, RHEL 9.8 guests on libvirt | Retained locally | The controller capacity check refused the first apply until memory was freed. The apply (`op-773ca0f277474c6096006e02f59410c3`) then stopped with the cluster block unknown (`native-observation-unproved` while cephadm was still deploying, [B1057](../specs/milestones/delivered.md#x289--owner-acceptance-of-the-three-node-ceph-run-of-2026-11-03)); applying again on the same build continued that operation to 52/52 with no destroy. On the B1057 build the install was unchanged, the settle apply had nothing to do and `diff --observe` read 52 blocks, none unknown, with no differences. No verification or drill results were reported. Destroy (`op-100d40caa8f272df3b98d0a155f84c5f`) completed 52/52 with the guests stopped first, no libvirt resource left, the evidence archive verified and the context purged. No network interruption occurred, so no transport-loss retry was exercised. The unexpected refusal makes it no successful case run. | Apply: `dd2380af63aa0ee1e21e41739edceb89249b921259e3c814eaa723ceb1ee93e3`; destroy: `43d32ae2af8927abe2145fcce84945b9a3b9d89cfdd0a67dc188cad49c529b38` | observation, not acceptance |
| 2026-11-03 | Commit 974f6595e1af73a61a1b42dcb84d972110b8203e; Source clean | Retained locally | `e2e/lab-3-nodes-ceph`, IBM Storage Ceph 9.9.1.2, RHEL guests on libvirt | `apply --stage clusters` interrupted once with Ctrl-C; `status`; `apply --stage clusters`; `status` | Interruption drill of the first clusters-stage apply (`op-07c47a180497b632f7d4ac726861de59`): one Ctrl-C while the `ssd-hosts` policy, the `cephfs-data` and `cephfs-metadata` pools and the cluster settings ran stopped the apply with `runtime.interrupted` and left those four blocks unknown, with `status` naming each one and its remedy. The next apply on the same build and input continued the same operation: each block's first attempt was recorded `canceled`, its resolution read `no-effect` for the policy and both pools and `partial` for the settings, and one second attempt completed each, so nothing was created twice; completed blocks were not rerun and the apply finished 52/52 with handoff ready. The interrupted pools are the filesystem's; the filesystem block was still pending. The same run's `preflight storage-cluster` left `host.firewall` unknown on every guest (B1065, whose fix awaits the owner's live test), and an earlier attempt on this build was stopped by the controller capacity check before any guest existed and purged without an archive, so the run is no successful case run; this row accepts the drill only. | Apply: `ac9d1b53ceac8488b95502beeef4b555cd3dc9d846bdb94d33a6f613ae5afff4` | Owner: B492's interrupted-creation arm, accepted in conversation on 2026-11-03 |
| 2026-11-03 | Commit d29e1796bd0f4c5616f173c41a4b3c1aba07a3e4; Source clean by the owner's attestation (the run's binary was removed with its worktree before its `version` output was captured) | Retained locally | `e2e/lab-3-nodes-ceph`, IBM Storage Ceph 9.9.1.2 (20.2.1-405.el9cp), RHEL guests on libvirt, every service group except NVMe-oF, native-default CephX | `apply` (controller, infrastructure-services and substrates, machines, clusters; the clusters stage interrupted once with Ctrl-C and continued on the same operation); settle `apply`; `diff --observe`; the runbook's verification and drills; `diff --observe`; `machine stop`; `destroy` | The successful case run, under the owner's acceptance of the deviations below. The apply (`op-3ef8a3d77a8c5d532caf9440d6c8ad3a`) finished 52/52 with the handoff ready; the settle apply had nothing to do and `diff --observe` read 52 blocks, none unknown and no differences, after verification and after the drills. Core, block, file, object, NFS and observability checks passed and the guests' firewall services were realized with no manual step; MDS failover (rank 0 in 4 s), a one-host outage of `rhel-03` with recovery, replay, and object and ingress failover passed. Destroy (`op-d6a20f8d8715a184610f735496a6c860`) refused `lifecycle.live` while the guests ran, then completed 52/52 after `machine stop`, with no domain or network left, the evidence archive verified and the context purged. Deviations accepted by the owner: (1) the interruption's Ctrl-C landed on the monitoring and `nfs.shares` services, the `rbd-canary` client and the `s3-canary` user, not a pool or filesystem block as the runbook asks, and nothing was done twice; (2) the first object and ingress failover attempts proved nothing because the runbook does not wait for `ceph orch daemon stop`, whose RGW stop podman killed after its 10 s timeout, leaving the daemon in error until `orch daemon start`, and both drills passed on a repeat with waits ([B1066](../specs/milestones/m2.md#b1066)); (3) SMB writes were refused with `NT_STATUS_ACCESS_DENIED` ([B1031](../specs/milestones/m2.md#b1031), open); (4) B626's same-apply license-call continuation is shown only indirectly, the cluster block completing in one attempt with no refusal; (5) the `version` and `preflight storage-cluster` outputs were not retained, so B1065 rests on the owner's earlier live test of its fix and the owner's attestation. | Apply: `ace37be29a07bbcef362e8979ffea46052fb7edd766466deb8a6c80163345ccb`; destroy: `04f98c5a40a94003d063147e3a672a6b141f0829a0ebb81a87f60216c677de26` | Owner: B1006–B1012, B1014, B1019, B1022–B1030, B1038–B1043, B1049, B1052, B1055–B1057, B1065 and B596; B626's 9.9.1.2 release row; B492's MDS-failover arm, accepted in conversation on 2026-11-03, recorded in [X289](../specs/milestones/delivered.md#x289--owner-acceptance-of-the-three-node-ceph-run-of-2026-11-03) |
| 2026-11-03 | Commit 6143169544a33f716ab21828c0e94ca62c70b051; Source clean | Retained locally | The owner's untracked VLAN variant of `e2e/lab-5-nodes-ceph-stretch` (`lab-5-nodes-ceph-stretch-vlans`: tagged public and cluster VLANs over two sites, a routed tiebreaker segment, one RGW virtual IP per site and a shared management virtual IP), IBM Storage Ceph 9.9.1.2 (20.2.1-405.el9cp), RHEL 9.8 guests on libvirt | `install`; `init`; `secret generate`; `secret set`; `apply --stage controller`; `preflight controller`; `apply --stage infrastructure-services,substrates`; `apply --stage machines`; `plan`; `preflight storage-cluster`; `apply --stage clusters`; `status`; `diff --observe`; `cluster info`; verification and drills through `cluster exec`, `machine exec`, `machine stop` and `machine start`; `diff --observe`; `destroy`; `machine stop`; `destroy`; `context delete --purge` | The apply (`op-5661deb4fda4dacb24e8e9f3a3ccf2d1`) finished 45/45 with no refusal and the handoff ready; `preflight storage-cluster` read 37 passed, none unknown; `diff --observe` read 45 blocks, none unknown, no differences. Verification passed every item's exit evidence: both addresses of each host resolved, podman installed by host preparation, stretch mode enabled with tiebreaker `arbiter-01`, every OSD in its short-name host bucket under equal site weights, all eleven pools including `.rgw.root` at 4/2 on the stretch rule, 321 PGs `active+clean`, the `client.admin` rule on `label:_admin` with `/etc/ceph` populated on ceph-03, and both RGW virtual IPs and the management virtual IP answering. Drills: a dc1 host's power cut moved its VIP and the manager; losing dc1 kept quorum and every PG active in degraded stretch mode, administered from ceph-03 and recovered; cutting dc3 dropped only the tiebreaker from quorum. Destroy (`op-6ea4a51b130317e769929e873423ab44`) refused `lifecycle.live` while the guests ran, then completed 45/45 after `machine stop`, with no domain or unit left, the evidence archive verified and the context purged. Recorded with the acceptance: (1) the first VIP-failover and dc1-loss drills read too early and passed on repeats with waits, and the first dc3 cut never applied (`fwd` is reserved in nftables) and passed corrected; (2) after the dc1-loss drill the dc1 RGW VIP stayed down about 16 minutes with `HEALTH_OK` while `cluster info` reported the endpoint ready, because cephadm starts disabled keepalived units only after its next host check, and the owner's `ceph cephadm check-host` and 60 s `mgr/cephadm/host_check_interval` experiments, restored afterwards, ran outside Bootwright; (3) cephadm's empty full-name host buckets inflate Ceph's "hosts down" count; (4) one transient OSD down and up before the second dc1-loss drill. | Apply: `112e619e95327ab59177c09d1886f29cf353819209ba2ee59199ff5ec6c21cde`; destroy: `fe24293cb0031c5dda857f777c5617d14be7c578ea65a64062310612a956bdb5` | Owner: B1058, B1061, B1064, B1067, B1068 and B1070–B1074, and B1059 under a retrospective baseline (an exception as B615's), accepted in conversation on 2026-11-03, recorded in [X290](../specs/milestones/delivered.md#x290--owner-acceptance-of-the-vlan-stretch-run-of-2026-11-03) |
| 2026-11-04 | Commit 51582fd8836cc47957932142ebfa52abeba0a810; Source clean | Fedora 44 amd64 (bootstrap controller and libvirt host); RHEL 9.8 amd64 in FIPS mode (FIPS controller guest) | `e2e/lab-sno-fips-controller` with `openshift.version=4.22.21`, `controller.memoryMiB=4096` and `security.tpm2=false` | Bootstrap: `init`; `secret generate`; `apply --stage controller`; `preflight controller`; `apply --stage infrastructure-services`; `apply`; `machine exec`; `machine rsh`. FIPS controller: `install`; `preflight controller`; `init`; `secret set`; `secret generate`; `apply --stage controller`; `apply --stage infrastructure-services,substrates`; `preflight container-cluster`; `plan`; `apply`, interrupted twice with Ctrl-C and continued; `status`; `cluster info`; `diff --observe`; settle `apply`; `cluster kubeconfig`; the BMC certificate drill; `diff --observe`; `destroy`; `machine stop`; `destroy`; `context delete --purge`. Bootstrap: `machine stop`; `destroy`; `context delete --purge` | The apply (`op-1869564e74fe3cbfed971784a329b4b6`) finished 7/7 with the handoff ready: the FIPS-capable installer and `oc` 4.22.21 published and run on the FIPS controller, remote capacity on the laptop observed and passed, the image built (4 m 13 s), and the node's emulated BMC on the laptop fetched it verified. OpenShift 4.22.21 Available with every operator Available; the node reads `fips_enabled` 1 and policy `FIPS`. The image-build Ctrl-C (5 s) rebuilt on the next apply; the bootstrap-wait Ctrl-C (10 m 50 s) resumed and completed (31 m 34 s). The certificate drill refused an unrelated certificate (`CERTIFICATE_VERIFY_FAILED`), verified the server's own (404 from the empty root) and left the device as the eject did. `diff --observe` clean before and after; settle apply had nothing to do. Destroy (`op-485c574980195b6a53437e6f405116a7`) refused `lifecycle.live` while `sno-01` ran, then completed; the bootstrap destroy completed, root SSH, sshd and the firewall were restored. The resolver step was repeated after an operator path error; `sr0` still showed the image's label in the node after eject (libvirt not read); TPM2 encryption was not exercised. An earlier attempt on 4.21.15 spanned builds and ended with the host's out-of-memory killer taking `sno-01`; it accepts nothing. | Not retained: both contexts were purged without an evidence archive | Owner: B743, B1093, B1100, B1101 and, on this single-node row, B722, accepted in conversation on 2026-11-04, recorded in [X294](../specs/milestones/delivered.md#x294--a-fips-cluster-built-from-a-controller-off-its-libvirt-host) |
| 2026-11-05 | Commits fc6109303 (apply, which registered `op-c51a64e74acf247e47a39b605d747d07`), 894d724d5, 7ee19d447 and a813c3dec (its continuations; a813c3dec also verification, the drill and both destroys), rebased as e97ebd2f8, c912ff373, 1a8cbd6d7 and 3e08c7507; Source stamps not captured | Fedora 44 amd64 (bootstrap controller and libvirt host); RHEL 9.8 amd64 in FIPS mode (FIPS controller guest) | `e2e/lab-sno-fips-controller` default input: OpenShift 4.22.21, `security.tpm2=true`, `environments.enabled=true` (VLANs 10 and 20 on a host trunk) | As the 2026-11-04 row through `apply`, without its Ctrl-C drills; three continuations of the same `apply` after installing each fix build; `status`; `diff --observe`; settle `apply`; the TPM2 reboot; the environment workloads and probe matrix with `oc`; the BMC certificate drill; `diff --observe`; `destroy`; `machine stop`; `destroy`; `context delete --purge`. Bootstrap: `machine stop`; `destroy`; `context delete --purge` | Installed in 52 m 57 s; `fips_enabled` 1; the root LUKS2 bound to the TPM2 unlocked unattended on twelve boots. The add-ons failed on B1120, then B1121, then B1122; each fixed build continued the operation, and the last completed MetalLB (2 m 0 s), NMState (1 m 33 s) and the secondary networks (16 s). Each environment's router took its own pool's address (`192.0.2.200`, `203.0.113.200`). The first matrix let each environment read the other's app through the other router (the ingress operator's `router-<name>` policy admits any source); with the case's egress policies, 22 of 22 pod probes and every host probe answered as expected. The certificate drill gave X294's answers; `diff --observe` clean before and after; both destroys completed after `lifecycle.live` refused the running node. No interruption drill ran. | Not retained: both contexts were purged without an evidence archive | Owner: B1123, B1120, B1121, B1122 and, on this row, B720, B726, B729, B889, B755 and B757, accepted in conversation on 2026-11-05, recorded in [X302](../specs/milestones/delivered.md#x302--two-isolated-environments-on-one-node) |
| 2026-11-08 | Commit 0a6f6ead9cb54682ab5fa2a50a62cf6585d0479a; Source clean (`install` ran on 0a3624605, same dependency bundle) | Fedora 44 amd64 | `e2e/lab-5-nodes-ceph-networks`, IBM Storage Ceph 9.9.2.0 (20.2.2-349.el10cp), RHEL 9.8 guests on libvirt, managed Networks `ceph-public` and `app-users` with `ceph-cluster` VLAN 120 tagged | `apply` by stage (controller; infrastructure-services and substrates; machines; clusters); `preflight controller`; `preflight storage-cluster`; `diff --observe`; the runbook's sample-server, client, canary and segregation checks; `destroy` with `machine stop`; evidence; `context delete --purge` | The case's first run, complete with cleanup, on one build. The apply (`op-94ff0a3881f7c0e0dba20daf39f927d0`) finished 45/45 with no refusal and the handoff ready; Bootwright defined both libvirt networks from the managed Networks and destroy removed them with their bridges. `diff --observe` read 45 blocks, none unknown and no differences. The cluster was `HEALTH_OK`; every MON and OSD public and front-heartbeat address lay in 198.51.100.0/26 and every OSD cluster and back-heartbeat address in 203.0.113.0/26. `app-01` attached RBD and CephFS with the kernel clients under the release's native keys and S3 through the ingress VIP, all from its Ceph public address; `client-01`'s container passed the round trip (44/44) twice and the canaries survived an `app-01` power cycle. Seven cross-network probes were refused, and libvirt's `guest_input` reject counters rose by exactly their packets (4 into `virbr-ceph`, 3 into `virbr-user`); the bridge captures showed replication only on VLAN 120, client traffic untagged on the public network and nothing but the client's HTTP on the user network. Deviations and findings: (1) `preflight storage-cluster` after the machines stage reported `capacity.disk` failed by 6.6 GB, the package tree and installer media the apply wrote outside the guest budget, and the clusters stage ran ungated as specified ([B1213](../specs/milestones/delivered.md#x444--owner-acceptance-of-validated-operator-gates)); (2) managed DNS answers each Ceph host's name with its cluster-VLAN address too, which only the Ceph hosts reach; (3) haproxy, RGW and the dashboard listen on every host address, the cluster VLAN's included; (4) a guest's probe of the cluster VLAN left through the host's NAT rather than being refused; (5) the shell was restarted once between stages and the next apply continued the same operation. No interruption drill is part of this case. | Apply: `4aedf8a72122db4c160081d438f5a37fcbbbee9771bef311aa3e2b17ff2663f1`; destroy: `121ac204eaf159c5ab1f43447cae0febd11824456f64a74f4955e58a7a700c59` | observation, not acceptance |
| 2026-11-10 | Commits 2e85d57f8d2b0354d7d724c92d9efd868b84f3f3 (controller, services and the first substrates attempt, which registered `op-d91bc0ea7b1ad3c009922d6786905724`), c725a9c94f23f72bb9f977db2a57ee37c7ad4782 (the substrates continuation) and 3908cad0594e2d1407b0d331fccea53660abdf4c (machines, clusters, workload, drills and destroy), each Source clean; the last two were unmerged fix builds | Fedora 44 amd64 | `e2e/lab-6-nodes-ceph-network-matrix` as of its hand-built operator trunk (before X395, [B1281](../specs/milestones/delivered.md#x444--owner-acceptance-of-validated-operator-gates)), IBM Storage Ceph 9.9.2.0, RHEL 9.8 guests on libvirt | `validate`; `init`; `secret generate`/`set`/`check`; `plan` with the 802.3ad refusal; `apply` by stage (controller; infrastructure-services and substrates; machines; clusters); `preflight` controller and clusters; `diff --observe`; the runbook's workload, segregation, capture and drill checks; `destroy`; evidence; `context delete --purge` | The substrates block ended unknown because the provider host action did not publish the VLAN refusal unit ([B1291](../specs/milestones/delivered.md#x444--owner-acceptance-of-validated-operator-gates)); the package tree refused the artifact server's own 0755 content root ([B1293](../specs/milestones/delivered.md#x444--owner-acceptance-of-validated-operator-gates)); on fix builds the same operation continued to 48/48 with no destroy. Every install shape, the final network, the 802.3ad refusal, both bond failovers, MTU drift, the route cut to the routed arbiter, a six-guest reboot, B1215's refused guest-only subnet with nothing on the uplink, the client round trip (44/44 three times) and canaries across a power cycle passed; every MON and OSD address lay on its declared network and every capture count was as required; the seed MON loss kept `diff --observe` answering. The transport-loss drill fired twice and every listener fetch retried and passed (B1044, B1036). Not run: the two Ctrl-C interruption drills (B74, B326), the file copy acceptance (B1189) and the cut-off drill. Runbook corrections and the hand pool's `pg_num` are [B1310](../specs/milestones/delivered.md#x444--owner-acceptance-of-validated-operator-gates); `diff --observe` took 2.5 to 6.5 minutes ([B1312](../specs/milestones/m1.md#b1312)). Destroy completed with nothing of the context left, the evidence archive verified and the context purged. Corrected builds and missed drills make it no successful case run. | Apply: `6bf4427eabad3161a83571abc43f681cc100055d969ebd851453809712727de0`; destroy: `d686cee7d5b0c6809b34af81c470daa9f90d5a73156d073e253cb128d002547a` | observation, not acceptance |
| 2026-11-12 | Commit 3385cc1a5c844eba5b0e9d3da004c563251dafbd; Source clean | Retained locally | Retained locally | `validate`; `init`; `secret generate`/`set`/`check`; `plan`; staged `apply` and continuation; `preflight`; `status`; `logs --follow`/`--raw`; `diff --observe`; `machine exec`/`cp`/`restart`/`stop`; `cluster exec`; `destroy`; `update`; corrected `apply`; verification and `context delete --purge`. Exact sequence retained locally. | Owner accepts the validated item gates and bounded open-item evidence in [X444](../specs/milestones/delivered.md#x444--owner-acceptance-of-validated-operator-gates). Failed attempts, manual recovery and missing evidence remain recorded privately; unproved conditions stay open. This is bounded item acceptance, not successful whole-case qualification. Removal, archive verification, purge and cleanup completed. | Primary apply: `5278c02f0a27c844c533c0a6cb91e693b33c09759cfad46514e5413211a26a36`; primary removal: `754291db8cf28f18aaadfc5e228c5f32a77f9805127f24d611850795dc8f9c83`; negative apply: `24574fa8184cd7df570c3adbdfe87612017b7d34cdfc28b19bc4bb17893a5959`; negative removal: `b2d3e75c92d66a18350e4380477cfd6ebc356cd76b47cd104b6a4ce68253ccff`; corrected apply: `2938e1dc05030541b705b74630ee1511d363da6fd02927ef4659e548f543f5b5`; final removal: `e5abdadd170aead439e0d249f39b6c235158986acf17aec7aec68d9a0cbdebfa` | Owner: the completed items and bounded native arms listed in X444, explicitly accepted in conversation on 2026-11-12 under [D165](../specs/milestones/backlog.md#d165). |
| 2026-11-13 | Commit 878a10c15cdb700b77a369a2a4424f8040ec65be; Source clean | Retained locally | Retained locally | Retained locally | B1363: a fresh single apply completed and dashboard Prometheus and Alertmanager requests through the management gateway succeeded. B1365: the earlier running-cluster repair and fresh deployment proved the qualified corrections loaded and all active scrape targets healthy. Completed apply and destroy evidence is sealed locally. Strict verification failed only on disk forecast warnings, accepted as a test limitation without fixing or suppressing them. No context purge or whole-case, B479 or B484 qualification is claimed. | Retained locally | Owner: B1363 and B1365, explicitly approved in conversation on 2026-11-13 with the retrospective baseline-registration exception above; bounded gates recorded in [X445](../specs/milestones/delivered.md#x445--dashboard-client-certificate-for-the-management-gateway) and [X447](../specs/milestones/delivered.md#x447--qualified-plaintext-monitoring-targets). |
| 2026-11-16 | Commit 51dc2daca5671ad800eb81a86b3fa101d5b56fb9; Source clean | Retained locally | Retained locally | Retained locally | B877: a Machine registered with a Satellite through its activation key and declared CA bundle and received its subscription repositories; its `withinRelease` update installed from the Satellite's content; the explicit content view and lifecycle environment selection gate passed; destroy removed the registration. Exact inputs, outcomes and logs are retained locally. No separate Capsule, physical-host or whole-case qualification is claimed. | Retained locally | Owner: B877, explicitly accepted in conversation on 2026-11-16 with the retrospective baseline-registration exception above; recorded in [X194](../specs/milestones/delivered.md#x194--satellite-and-capsule-registration). |
