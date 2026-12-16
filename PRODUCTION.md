# Production failure and change review

**The highest risk is resuming with plausible but stale evidence.** A reachable
API may belong to a replacement cluster. A successful copy may predate a
credential rotation. A Git target may be newer than the release that can
actually accept a replacement worker. In each case, establish which system
currently owns the resource and which revision actually completed.

This review traces the [implementation](PLAN.md), [contracts](specs/README.md)
and [open qualification work](BACKLOG.md). It is a rehearsal plan. No live
failure, recovery time or permitted data loss is assumed. Use only the rows
that apply to a deployment. Some choices, such as the Git provider, are
alternatives.

## What to do first

1. **Before relying on recovery**, assign an owner, maximum outage and
   maximum data loss to each service. Map the dependencies needed to restore
   it without the platform. Retrieve an independent copy and restore a known
   data sample in isolation. Include identity, DNS, trust, Git, secrets,
   image sources, persistent volumes and native databases.
2. **In the first month**, establish the baseline below. Repeat it after
   changes of owner, release, credential or topology. Rehearse a lost reply,
   controller loss and one member replacement separately. Stop if the old
   writer can still act or if a required identity is unknown.
3. **Through the year**, rehearse the loss of a site and of both controller
   and Git, including failback. Before changing a supported version,
   demonstrate clean installation, an interrupted transition and recovery
   with the new binaries. Repeat the [independent handover](HANDOVER.md)
   without Bootwright. Use measured results to revise the recovery targets.

### Baseline and recovery sequence

- Read `status -o json`. Compare `result.desired` by repository with
  `result.applied` by step and `result.recoverable`. A local applied mark
  does not prove every child has converged. Inspect sync time and failure
  time. Compare against the authoritative Git heads and live controller
  observations. Use `git sync` and `git check` where appropriate,
  then review `diff --observe` on an active context before maintenance.
- Record native identities, completed releases, independent backups and
  the last successful application read and write. Review `secret list`
  separately. Schedule renewal externally, including values of unknown
  lifetime. Keep credentials out of Git and reports.
- Capture an encrypted `recovery backup`. Check the gaps before considering
  it recoverable. Keep the passphrase separately.
  Retrieve the earlier copy independently and submit [copy and rehearsal
  evidence](specs/lifecycle/state.md) on a later backup. Compare capture
  time, verification time, rehearsal outcome and gaps for **the same
  point**. A recent local capture can coexist with an old independent copy.
- For controller loss, preserve evidence, fence the old writer and restore
  locally on a clean controller. Inspect `status` for `recoveryRequired`,
  `controller` and `controllerReviewFile`. Have a separate administrator
  supply the [activation-specific review](specs/lifecycle/state.md#controller-review).
  For a drill, isolate all routes to production before using rehearsal mode.
  Preview `recovery activate --point <point-id> --dry-run`. Review the exact effects
  before acceptance. If a check fails, maintain isolation, inspect partial
  effects and obtain fresh evidence. Never clear the recovery freeze by editing records.
- Before releasing clients, compare identities, credentials, protected
  repository revisions, root and child observations, storage consistency
  and application data. Exercise a reversible Git change and measure the
  outage and age of recovered data. Preserve redacted evidence outside
  the failed domain. See [NIST recovery guidance](https://csrc.nist.gov/pubs/sp/800/184/final).

### Managed Git recovery drill

The [cloud example](examples/cloud-platform/README.md) uses a single
GitLab deployment. The add-ons own installation and availability. Keep
repository recovery independent of a running Git service.

| Loss | Source and procedure | Release condition |
| --- | --- | --- |
| Git service only | Fence it, stop writers, compare the last protected publication with the last confirmed fetch, and [export the reviewed history](addons/gitlab/README.md#recovering-repository-history) from the controller. Keep any newer draft separate. | Fetch each selected commit from the rebuilt service as its intended reader. Prove that another layer is denied. |
| Controller and Git | Restore the independently held encrypted archive in isolation. Verify the selected versions, keyring, machine identities and repository commits before restoring dependencies. Keep reconciliation paused. | Compare recovered data with an independent sample and recheck every root and child before releasing one writer. |
| GitLab application data | Recover the database, repositories, object storage, application secrets and grants from compatible vendor backups at one point. If only Git history survives, bring up a clean instance and perform fresh Owner enrollment. | Verify the server, namespace, project IDs and protection rules. Require a separate trust decision for changed IDs. |

A branch bundle covers reachable Git history. It omits other refs, LFS
payloads, issues, access grants, application secrets and service volumes.
Monitor `git sync` and independent backup age against the agreed loss
window. Record the newest recovered commit and the first successful
post-recovery change. A fresh deployment does not schedule vendor backups
or authorize replacement identities automatically.

## Storage and permissions

### An empty destroy plan

`destroy --all` retires recorded owned effects. A BMC action before
installation can reserve hardware without creating an installed resource.
An empty plan with only reservations reports their count. To remove the
context, review the local copies and reservations first.

```sh
bootwright context delete --name lab --dry-run
```

After saving anything needed for recovery, run the same command with
`--accept <id>` in place of `--dry-run`. Use the ID from that review.
`--yes` alone cannot authorize losing the local Git copies, keyring and
operation history. Deletion releases the reviewed reservations of that
context only. A changed reservation requires another review. An installation
claim without matching retirement work requires investigation. Preserve the
ledger and compare operation history with live ownership. Never remove the
ledger or a context directory by hand.

### Controller paths

The [controller](specs/base/controller.md) owns two root-only directories
with mode `0700` and a `.bootwright` ownership marker. The store is
`/var/lib/bootwright`. The log directory is `/var/log/bootwright`.
Run `bootwright controller check` for the host and current context.
Repeat with `--context <name>` for other contexts.

| Relative to the store | Contents and lifetime |
| --- | --- |
| `installation.json`, `runtime-*/` | Build receipt and verified Python and Ansible runtime. Refresh with controller installation after changing the binary. |
| `catalog/addons/`, `catalog/artifacts/` | Shared packages, identity metadata, approved archives and extracted media. Context deletion leaves the catalog intact. |
| `clients/<artifact>/<version>/<digest>/` | Rebuildable client cache. Executables have mode `0500` and must match the approved bytes. |
| `claims.json` | Shared hardware reservations and installation claims. An absent ledger is normal before first use. |
| `selected-*`, `sync/` | Per-account selection and private environment files for registered Git timers. Selection includes the context identity to prevent silent reuse. |
| `policies/`, `protection/` | Delegated session policies and Git publication barriers. Both are independent of restored context contents. |
| `contexts/<name>/` | Context ID, stable locks, host trust, reader metadata, current records, pending transaction, recovery receipts and history. |
| `contexts/<name>/blueprint.git/`, `contexts/<name>/layers/*.git/` | Bare Git copies, local changes, pins and synchronization state. Preserve unpublished work before deletion. |
| `contexts/<name>/keyring`, `key-*`, `reveals.log` | Authenticated encrypted values, local encryption keys and the access audit. A copy of this whole directory can disclose secrets. |
| `contexts/<name>/operations/` | Operation snapshots and per-operation event logs. Keep these together with records for replay and diagnosis. |

Other controller paths depend on the workflow.

| Path | Purpose and access |
| --- | --- |
| `/var/log/bootwright/operations.jsonl` | Controller audit including installation and session events. Preserve an independent copy before uninstall. |
| `/etc/bootwright/tools.json`, `/etc/bootwright/trust/rpm/` | Optional tool policy and RPM trust material supplied by the administrator. Protect the entire path against unprivileged writes. |
| `/etc/bootwright/` evidence directories | Hardware and services use `inventory/`, `services/`, `stopped/`, `joins/` and `replacements/`. Lifecycle and Git reviews use `authorities/`, `closures/`, `engine-upgrades/`, `fleets/`, `releases/`, `repairs/`, `retirements/`, `reviews/` and `rotations/`. Recovery uses `recoveries/` and `reconstruction/`. Keep sensitive evidence root-only and renew it as required by its contract. |
| `/etc/systemd/system/` | Sync service and timer templates with interval drop-ins. Unit files use `0644`, drop-in directories `0755`. Keep credentials out of units. |
| `/usr/local/bin/bootwright` | Example installation location chosen by the operator. Root owns the binary and protects its parents against unprivileged writes. |
| `/run/bootwright-controller.lock` | Host installation lock. Do not remove it to resolve contention. |
| `/dev/shm/bootwright-*/` | Private short-lived credential files, Git access and client sessions. Check tmpfs capacity and swap protection. |
| `/tmp/bootwright-*/` and the process temporary directory | Private job files, inventories, tool probes, extraction, rendering, imports and recovery scratch. Check for abandoned sensitive files after an abrupt stop. |
| Operator-selected paths | Input and credential files, exported Git trees, bundles, backups and revealed values remain under operator control. Keep private files at `0600` and containing directories at `0700`. A Git bundle is unencrypted. |

### Paths on service and target hosts

These paths may exist on the controller when it also hosts a service.
Check each host separately. Preserve vendor-managed data according to
the product's backup procedure.

| Path | Purpose |
| --- | --- |
| `/var/lib/bootwright-hosted/<context>/` | Private `services/`, `machines/` and `clusters/` areas for service content, installation media and cluster work. The managed directory chain requires root ownership and `0700`. |
| `/var/lib/bootwright-staging/runs/` | Private per-run automation scratch under a root-owned `0700` parent. |
| `/var/lib/bootwright/` on managed hosts | Roles can use `media/`, `host-settings/`, `host-packages/`, `ceph/`, `ceph-host/`, `ceph-packages/` and the `template-bootstrap` marker. Update runs can also leave receipts under `/var/lib/`. |
| `/var/lib/libvirt/images/bootwright/` | Managed virtual machine images on a libvirt host. Treat disks as live data. |
| `/etc/bootwright/` on targets | OS and network identity, registration, update and routing records and optional Ceph LDAP material. OS integrations also use SSH, sudo, subscription and package configuration directories. |
| `/run/bootwright*`, `/run/systemd/system/`, installer `/tmp/bootwright-*` | Transient setup, discovery, network, maintenance and erasure files. Keep temporary keys and installer inputs private. |

### Audit and recovery boundaries

Before uninstalling a controller that also performs other roles, inventory
the entire store. Uninstall removes the marked store and log trees after
its checks. Keep unrelated backups outside both trees.

Inspect host metadata locally without printing file contents. Optional
paths only appear once used. Protect the results as inventory.

```sh
sudo stat -c '%U %G %a %h %F %n' /var/lib/bootwright /var/log/bootwright
sudo namei -l /var/lib/bootwright/claims.json
sudo namei -l /var/log/bootwright/operations.jsonl
sudo getfacl -p /var/lib/bootwright /var/log/bootwright
sudo ls -Zd /var/lib/bootwright /var/log/bootwright
```

The separation of persistent state, logs, policy and transient locks follows
the [Linux filesystem hierarchy](https://uapi-group.org/specifications/specs/linux_file_system_hierarchy/).
The rebuildable client cache could move to `/var/cache` if independent
eviction is needed. Keeping it inside the protected store today shares the
installation and verification boundary. Exclude it from recovery planning.
Keep host policy separate from generated data. Never treat a time-limited
review in `/etc` as enduring authorization.

- Check root ownership, mode, link count and ancestor permissions. The CLI
  validates the hardware ledger and controller log if present. It also
  checks private files such as keys, records and event logs when opening
  them. These files must be regular, single-link and `0600`. Never apply
  recursive permission changes across runtimes, repositories and media.
- Verify ACLs, SELinux labels, mount protections, free space, inodes and log
  retention on each host. The readiness check does not attest to all files
  or host policy. Review [remaining evidence checks](BACKLOG.md) before
  relying on automated approval.
- Encrypt the controller volume and swap. Root access or theft of the
  entire unencrypted store exposes both the keyring and its key. Keep
  [encrypted recovery archives](specs/lifecycle/state.md#backup-and-restore)
  off-host and protect the passphrase separately. Retain logs, policies,
  large artifacts and vendor backups independently. Rehearse restoration
  before removing the only local copy.

## Findings and design choices

| Priority | Failure mechanism | Change and limit |
| --- | --- | --- |
| Critical | The same archive could authorize two controllers after a partition. | [Bind recovery](internal/providers/controller_review.go) to one activation, host, owner and point with an expiring administrator review. A fresh activation defeats replay of the old approval. Actual fencing and clock integrity remain external. |
| Critical | Loss of current records could resemble an empty installation. | [Compare records](internal/workspace/records.go) to the selected operation snapshot. Stop on missing or inconsistent evidence. Protect an independent copy against coordinated rollback of both files. |
| Critical | A second change could invalidate replacement evidence between preparation and verification. | [Hold competing changes](internal/cli/replace.go) while maintenance is pending. [Verify membership](internal/providers/replacement.go), completed release, daemon retirement and stable disk identifiers before accepting the result. Native maintenance remains attended. |
| Critical | An unfinished local operation or ambiguous service backup could look recoverable. | [Preserve gaps](internal/workspace/survivors.go) even for local services. [Reject ambiguous evidence](internal/workspace/evidence.go). Distinguish retrieval, successful rehearsal and service data recovery. |
| High | A partial secret edit could silently discard expiry. | Preserve the existing deadline for retained parts unless explicitly supplied. Show known, approaching, expired and unknown lifetime separately from availability. Validate actual grants with each consumer. |
| High | Cached Git state could be mistaken for live deployment. | [Expose local heads](internal/workspace/status.go), ancestry, last sync, compatible revisions, step outcomes and copy evidence separately. Retain offline inspection during outages. Fresh observation still requires an explicit check. |

[Backup observation](internal/providers/backup.go) closes another gap.
Earlier backups could rely on cached publication receipts alone. With a
complete local point, the backup now reads the published heads on each
side of the root and child checks. It records `gitOpsCheckedAt` only on
success. A different or unreachable head, missing application, failed
sync or changed identity leaves an explicit gap. A point with gaps can
preserve evidence but cannot authorize recovery.

## Rehearsal matrix

**M** means include in the first month's operating checks. **Y** means
include in longer-term change and disaster exercises. Either event can
occur on day one. Each row describes the expected boundary and a test
or action for the responsible operator. A hold is a safe stop. A native
procedure requires the service owner. B numbers refer to open [live
qualification or implementation gaps](BACKLOG.md).

### Controller, records and backups

See [state](specs/lifecycle/state.md), [safety](specs/lifecycle/safety.md)
and the [controller](specs/base/controller.md).

| ID | Event | Bootwright boundary | Operator check or response |
| --- | --- | --- | --- |
| M01 | Concurrent applies | Local operation lock arbitrates the context. | Confirm one writer. Check other controllers independently. |
| M02 | Terminal dies during a remote write | An incomplete operation can survive a released lock. | Read the operation log and prove the remote worker stopped before retry. B1. |
| M03 | Full disk during record publication | A torn current record and matching operation file can disagree. Reads refuse inconsistent pairs. | Preserve both files. Compare with the independent copy and remote effects before recovery. |
| M04 | Current record disappears, history remains | Opening as empty and saving a fresh state are refused. | Recover on a clean host. Never initialize over owned resources. |
| M05 | Local-only service interrupted | An unfinished operation is a recovery gap even without a cluster. | Reconcile native state and capture a new completed point. B25. |
| M06 | Two backups name the same service in one manifest | Ambiguous references fail validation. | Select one consistent native recovery set per service and test it. |
| M07 | Credential changed after the last copy | A prior copy may still exist but cannot prove the new keyring. | Retrieve and verify a new copy before withdrawing the old grant. |
| M08 | Backup fails or cannot be decrypted | An output failure cannot advance the successful local point. | Test independent retrieval and passphrase access on a clean host. Retain the previous copy. |
| M09 | Controller fails while Git survives | Restore holds changes pending review and verification. | Match all surviving IDs and commits. Preserve newer drafts separately. B7. |
| M10 | Network partition resembles controller loss | A timeout cannot transfer ownership. A restored context requires isolation evidence. | Establish fencing through a separate channel. Test that both writers cannot act. |
| Y11 | Archive replayed on another host or activation | The original controller review fails the binding check. | Review the new destination independently. Verify the original remains fenced. |
| Y12 | Review expires during recovery | A changed or expired review blocks the next checked boundary. | Inspect any completed writes and preview again with new evidence. |
| Y13 | Controller and managed Git both lost | Separate history approval allows creation of missing managed branches under lease. | Restore service identities and data first. Keep reconciliation held and verify each branch. B7. |
| Y14 | Git alone survives without keys or receipts | Git reconstruction cannot prove ownership or recover secret values. | Re-establish independent grants and native evidence before any adoption. |
| Y15 | Histories and packages outgrow the 32 MiB archive | The local archive has a size limit. | Measure growth before upgrades. Keep tested external copies. Escalate capacity before the limit, preserving history. |
| Y16 | All data copies or all decryption keys lost | A blueprint can describe infrastructure but cannot reconstruct data. | Declare data loss through incident management. Authorize any clean rebuild separately. |

### Machines, operating systems, networks and services

Use the [replacement procedure](specs/lifecycle/maintenance.md),
[provider contracts](specs/base/providers.md), [network rules](specs/base/networks.md)
and [service ownership rules](specs/base/services.md).

| ID | Event | Bootwright boundary | Operator check or response |
| --- | --- | --- | --- |
| M17 | Failed bare-metal boot disk | Reinstallation and membership repair have different ownership checks. | Prove the physical target and the fate of the other disks before preparing new media. B2. |
| M18 | BMC address reassigned or TLS identity changes | The address alone cannot identify a machine. | Verify the chassis and trust out of band before a power or media operation. |
| M19 | Installation media replaced after preview | Ejection needs evidence of the mounted image. | Leave foreign media untouched. Recheck the target on hardware. B2. |
| M20 | Host key changes following OS repair | Stored SSH pins may no longer match. | Confirm new identity independently, then review trust changes before reconnecting. |
| M21 | DNS, NTP or proxy fails | Transport and time errors leave remote outcomes uncertain. | Restore the dependency, verify clock and name resolution from each site and inspect effects. |
| M22 | IP conflict, VLAN mismatch or smaller MTU | Admitted network declarations cannot verify switches or end-to-end paths. | Test management, storage, API and workload traffic independently before rollout. |
| M23 | Power loss during VM creation | A guest, disk or provider task may have survived. | Reconcile provider IDs and backing storage. Refuse cleanup of uncertain allocations. B13. |
| M24 | KubeVirt VM missing but PVC attached | An active consumer can block removal. | Identify the holder and compare the VM and disk UIDs before reuse. |
| Y25 | vCenter replaced or libvirt storage relocated | An unchanged guest name does not establish provenance. | Compare provider and volume identities. Treat uncertain moves as migration. B13. |
| Y26 | OS or firmware refresh changes device enumeration | A device path can now point to another disk. | Recheck serial, WWN, boot order, storage mappings and driver support. |
| Y27 | OS update changes package or kernel compatibility | Initial installation pins cannot authorize arbitrary upgrades. | Rehearse a canary with workload and reboot checks before proceeding host by host. |
| Y28 | Add secondary networks or adjust tuning | Rendered configuration alone cannot prove reachability. | Stage NMState, network attachments and tuning on a subset with independent console access. B24. |
| Y29 | Local mirror disk fills or upstream tag changes | Cached names cannot prove required payload content. | Verify every required digest and available space from an isolated consumer. B16. |
| Y30 | A service port or unit changes owner during retirement | Ownership must be re-established before cleanup. | Preserve foreign listeners and confirm surviving clients. Rehearse interruption. B20. |

### OpenShift, Ceph and persistent workloads

For an install at X, a completed upgrade to Y and a desired Z, **repair at
verified Y**. Preserve X for reconstruction and defer Z. Use [attended
replacement](specs/lifecycle/maintenance.md) for one supported
change. Prepare the successor and its credentials before starting the maintenance freeze.
The operator performs the vendor procedure between preparation and
verification. Bootwright does not evacuate workloads or erase failed disks
through `maintenance replace`.

| ID | Event | Bootwright boundary | Operator check or response |
| --- | --- | --- | --- |
| M31 | Installer interrupted after first boot | A wait failure cannot authorize another installation. | Verify original cluster identity and all node states before resuming. B12. |
| M32 | Worker fails after an upgrade | Replacement checks the surviving cluster and completed release. | Verify evacuation or fencing, spare capacity, new Node UID, pool convergence and workload recovery. |
| M33 | Retired worker returns under a new name | Unexpected membership or retained old identity prevents acceptance. | Quarantine it and verify the exact roster again. |
| M34 | Single control-plane member lost | Membership verification cannot restore etcd quorum. | Check quorum and follow the installed release's [etcd procedure](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html-single/etcd/index). Verify the surviving API and voters. |
| M35 | Second failure during maintenance | Pending replacement holds competing changes. Multi-member recovery is outside the single change. | Stop. Recompute quorum, placement, capacity and data safety with the service owner. |
| M36 | Ceph data disk fails after upgrade | Single-device review compares old and new IDs. Dropping an existing WWN is refused. | Check FSID, release, OSD mapping, recovery and client I/O. |
| M37 | Shared DB or WAL device fails | A single data-disk change cannot describe the affected OSDs. | Inventory all dependent OSDs and use native multi-device recovery. |
| M38 | Ceph host fails but OSDs survive | Loss of a host cannot authorize a fresh bootstrap. | Preserve disks and keys. Recover the host's roles and verify daemon placement. |
| M39 | Old daemon still runs after host replacement | A stale old-host daemon blocks acceptance. | Verify service placement, unique identities and health after native retirement. |
| M40 | Partial Ceph bootstrap or gateway setup | Unknown ownership prevents safe reuse. | Verify FSID, monitor map, OSDs, pools and gateway zones before resuming. B3. |
| M41 | Lost external storage export | A missing private key complicates reuse of an existing principal. | Verify exclusive ownership and restore the export through protected channels. Test RBD and CephFS. B14. |
| M42 | Shared storage consumer removed | Retain, detach and removal have different effects. | Identify remaining clients and preserve their credentials and volumes. B6. |
| Y43 | Add physical OpenShift workers | Separate join evidence protects existing membership. | Verify the node image, only the intended CSR and one Ready node per request. B21. |
| Y44 | Expand encrypted or virtual worker pools | These join paths remain blocked. | Use a separately qualified vendor procedure. Reconcile resulting ownership before future automation. |
| Y45 | Provided tiebreaker becomes a managed host | A separate machine and a reviewed monitor transfer preserve the old OS. | Keep the two data sites stable and verify the new third-site monitor, quorum and stretch health. See [stretch topology](https://docs.ceph.com/en/latest/rados/operations/stretch-mode/). |
| Y46 | Site disappears while a tiebreaker is unavailable | Bootwright has no quorum override. | Establish which side can write. Use native recovery before any membership change. |
| Y47 | Storage approaches capacity during rebalance | Desired topology cannot certify available recovery headroom. | Measure capacity by failure domain and pause disruptive work until healthy. |
| Y48 | Ceph object credentials or replication peers change | Declared resources cannot prove peer synchronization or revocation. | Exercise signed reads and writes, verify lag and preserve unrelated tenants. See [resource limits](PLAN.md). |
| Y49 | etcd quorum lost after patching | Single-member verification cannot repair this. | Use a snapshot matching the exact z-stream per [OpenShift restore guidance](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/html-single/etcd/index). Check application storage separately. |
| Y50 | VM workloads return after a storage outage | A healthy host cluster cannot establish guest data consistency. | Check volumes, single attachment, guest boot and application-level reads and writes. |

### Git, delivery, fleets and site continuity

See [Git](specs/gitops/git.md), [engine transfer](specs/gitops/engine.md),
[compatibility](specs/gitops/compatibility.md) and [site recovery](specs/gitops/fleet.md#site-recovery).

| ID | Event | Bootwright boundary | Operator check or response |
| --- | --- | --- | --- |
| M51 | Git unreachable after handoff | Local heads remain inspectable. No new server state can be inferred. | Check the running workloads and restore the original route. Verify root and children independently. |
| M52 | Push reply lost | An intended revision may already be published. | Read the server head before retry. A third revision requires reconciliation. |
| M53 | Two operators edit the same branch | A stale base invalidates a reviewed push. | Fetch and resolve both histories through review. Avoid force as a routine repair. |
| M54 | Shared template changes multiple targets | Compatibility evidence depends on the checked revision set. | Render every affected target. Recheck after any checked dependency moves. B4. |
| M55 | Root reports success while a child is stuck | Recorded parent progress cannot prove a current child revision. | Check child health, destination and applied commit before claiming success. |
| M56 | Direct install interrupted during handoff | A partial transfer leaves ownership uncertain. | Verify writer, UID and rendered object continuity before resuming. B15, B26. |
| M57 | Emergency live patch conflicts with Git | [Argo CD self-healing](https://argo-cd.readthedocs.io/en/stable/user-guide/auto_sync/) can undo live edits. | Coordinate reconciliation, record the fix in Git and review the resulting diff before resuming. |
| M58 | Managed GitLab dependency outage | Repository history alone cannot recover PostgreSQL, object data or service secrets. | Recover dependencies in isolation with the [matching version and edition](https://docs.gitlab.com/administration/backup_restore/restore_gitlab/). Verify project IDs and reader access. B11. |
| M59 | Managed Gitea loses its persistent volume | Bootstrap cannot reconstruct service state from manifests. | Restore a consistent database, repositories, configuration and keys. Verify protected branches and engine reads. B11. |
| M60 | External GitHub or GitLab access revoked | Bootwright cannot restore the external service. | Reverify the project and issuer. Repair access without publishing, then verify separate readers and writers. |
| Y61 | Vendor changes Git API or protection behavior | Adapter qualification is provider-specific. | Retest least privilege, leases, lost replies, rotation and recovery before accepting the upgrade. |
| Y62 | Move Git to another provider | A stable logical reference cannot transfer repository identity or grants. | Freeze writes, verify complete history, protections and new reader scope. Cut over one writer and test rollback. |
| Y63 | Active hub lost | Passive designation provides no backup or automatic promotion. | Restore management state with the vendor, verify member access and ensure Git is reachable. B19. |
| Y64 | Site lost with active workloads | Storage and management controllers own Metro-DR. | Verify fencing and replication before the approved transition. Test application data in the surviving site. B19. |
| Y65 | Old site rejoins after failover | A returning endpoint may have stale data and active reconcilers. | Keep old writers isolated through resynchronization. Prove single ownership before planned failback. |
| Y66 | Member labels or placement selectors change | Bootwright leaves import and member labels to the native owner. | Compare the selected destination set against inventory before and after the Git change. |
| Y67 | Operator permanently discontinues Bootwright | Native operation depends on completed handoff and independent access. | Disable the controller during renewal, upgrade, a Git reversal and isolated recovery. B27. |

### Security, supply chain and product evolution

Use [access](specs/trust/access.md), [trust](specs/trust/trust.md),
[secrets](specs/trust/secrets.md), [package](specs/gitops/packages.md)
and [release](specs/gitops/versions.md) contracts.

| ID | Event | Bootwright boundary | Operator check or response |
| --- | --- | --- | --- |
| M68 | Password changes but another part remains | A partial update preserves the earlier expiry unless overridden. | Check the retained part and issuer deadline before extending validity. |
| M69 | Certificate approaches expiration | `secret list` flags the 30-day window for recorded expiries. | Monitor the live chain and renew before the shortest dependency expires. Unknown lifetime needs separate tracking. |
| M70 | Rotation interrupted with a reader offline | Local changes alone cannot establish successful delivery. | Verify both readers and the independent copy before routine revocation. B5. |
| M71 | Token disclosed or administrator departs | A valid stored value may already be compromised. | Prioritize incident containment and revoke affected access through the issuer. Use independent access to repair clients and audit grants. |
| M72 | Controller compromise | Local records, approvals and accessible secrets may all be untrustworthy. | Isolate it, preserve evidence, revoke exposed grants and recover on a clean host from independently verified material. |
| M73 | Unauthorized Git change passes syntax validation | Rendering cannot establish approval or intent. | Suspend affected routes, check independent audit history and restore a reviewed revision. Verify child access. B4. |
| M74 | LDAP or OIDC outage or group mapping change | Declarative bindings cannot guarantee continued administrator access. | Test independent recovery access and both allowed and denied logins. Check dashboard isolation. B8. |
| M75 | Registry credentials leak across roles | A consumer should never receive the mirror writer grant. | Exercise negative access tests and rotate exposed principals. Inspect registry audit records. |
| M76 | Package substituted or image digest changes | A mismatch invalidates pinned material. | Quarantine the artifact. Rebuild the trusted set from authenticated sources and repeat qualification. |
| Y77 | Ransomware affects online backups and Git | Encryption alone cannot prevent deletion or replacement of copies. | Test independently administered offline retention, clean restore and known data samples. Reissue compromised credentials. |
| Y78 | CA rollover or identity provider migration | The new trust chain can strand existing readers. | Stage overlap, verify every client and retire former trust only after successful migration. B5. |
| Y79 | Helm, Kustomize, virtctl or another client changes | An operation pins its tool selection. | Compare renderer output and target API support. Replan explicitly if a pinned tool is revoked. |
| Y80 | OpenShift update interrupted or path withdrawn | A desired version cannot prove an available upgrade edge. | Inspect ClusterVersion and pools. Verify a supported route, payloads and backups before the next transition. B16. |
| Y81 | Ceph upgrade stalls or daemon roster changes | A running or mixed-version cluster is unsafe for routine replacement. | Verify active native progress, FSID, full inventory and completed digest before retry. B17. |
| Y82 | OLM channel or InstallPlan changes | A new plan cannot inherit approval of the previous CSV. | Verify source, dependencies, CRDs and version before fresh approval. B15. |
| Y83 | Vendor removes an API or changes a CRD schema | Offline rendering can miss live admission or conversion failures. | Test stored objects, conversion, server admission and downgrade limits on a representative cluster. |
| Y84 | Disconnected release lacks an image or signature | A release name cannot establish availability. | Rehearse with public access disabled and verify every transition and installer artifact. B16. |
| Y85 | Revert Git after a database or cluster upgrade | Reverting intent cannot reverse a data migration or completed release. | Use a supported forward fix or restore a coherent native recovery set in isolation. |
| Y86 | Vendor ends support or changes licensing or FIPS requirements | A successful earlier installation cannot qualify a new combination. | Recheck support windows, entitlements, crypto policy and offline rebuild before the deadline. B18. |
| Y87 | Platform expands to more clusters and tenants | More bindings can increase shared-template impact and credential scope. | Compare selected targets, per-engine permissions, runtime and archive size. Roll out in bounded groups. |
| Y88 | Retire a site or entire platform | Deletion must respect retained data, transferred ownership and unknown consumers. | Review [destroy](specs/lifecycle/destroy.md) in dependency order, prove restoration and verify external resources survive. |

## What remains unproved

The [workspace tests](internal/workspace/resilience_test.go),
[controller review tests](internal/providers/controller_review_test.go),
[replacement tests](internal/providers/day2_test.go) and [CLI recovery
tests](internal/cli/recovery_test.go) exercise individual controls. Passing
them does not qualify the entire matrix.

The largest remaining recovery gap is **freshness across services**.
The [backup checks](internal/providers/backup.go) sample the published
routes over an interval. A branch could move and return between reads.
The checks cannot provide an atomic snapshot across Git, cluster state
and application data. Before designating a point for production, compare
the observations against the native backup window and perform a timed
restore. Treat missing observations as unknown.

Prioritize B1–B7, B19 and B27 against the deployed topology. Record the
owner, versions, original and recovered identities, last durable transaction,
elapsed time, observed data loss, remaining gaps and approval for each drill.
An untested fallback remains an open risk.
