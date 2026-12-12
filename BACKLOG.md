# Bootwright backlog

Only open work with a material impact belongs here. Choose items by risk
and relevance to the change. The [plan](PLAN.md) describes the full
rehearsal. The [decision log](specs/decisions.md) identifies proposals.
Resolve any proposal an item depends on before relying on it in production.

Keep one outcome per row with its contract and the evidence needed to
close it. Continue the sequence without reusing IDs. Keep the ID if
the priority changes. Record completion evidence with the change and remove the row.
For partial delivery, keep only the remaining gap. Hardware and live service
checks stay open until the relevant rehearsal passes.

## Critical

Failure can destroy data, grant unintended access or prevent recovery.

| ID | Outcome and contract | Evidence for closure |
| --- | --- | --- |
| B1 | [Resume an interrupted effect safely](specs/lifecycle/safety.md#unfinished-work) | Interrupt a native write, lose its reply and leave a remote worker running. Retry blocks until the worker stops and observation resolves the outcome. A completed effect never runs twice. A stale writer cannot overwrite the [record](specs/lifecycle/state.md#records). |
| B2 | [Protect physical disks and installation media](specs/base/machines.md#erase) | On hardware, swap a disk or mounted image after preview. The replacement stays untouched. Removing an [OpenShift cluster](specs/base/openshift.md#removing-a-cluster) preserves node disks. Interrupted Machine erasure or a short read-back keeps the claim until verification succeeds. |
| B3 | [Recover a partial Ceph installation](specs/base/ceph.md#build) | Interrupt before the owner mark, during OSD allocation and during stretch activation. Prove which cluster and disks belong to the attempt. Resume once where safe. Conflicting or incomplete evidence blocks reuse and cleanup. |
| B4 | [Constrain GitOps publication and access](specs/gitops/compatibility.md#before-publication) | Change a shared template, move a checked base or request an unauthorized resource through a child. Recheck every affected target, reject stale or unsafe results and require [fresh consent](specs/gitops/engine.md#the-project-and-the-git-credential) for expanded access. |
| B5 | [Rotate shared credentials without locking out consumers](specs/trust/secrets.md#rotation) | Interrupt a rotation with two consumers. Retry without duplicate issuance. Keep both grants active until every reader proves access and an independent copy holds the new version. Verify retirement of the exact old grant and check for leaks in Git, logs and records. |
| B6 | [Retire a storage consumer without losing shared data](specs/lifecycle/destroy.md#retiring-an-add-on-run) | Exercise retain, detach and remove on a running cluster, interrupt withdrawal, then rebuild. Verify the chosen disposition persists. An active or unverified consumer blocks destructive cleanup. Only approved, exclusive [Ceph credentials](addons/fdf-external-ceph/README.md) are revoked. |
| B7 | [Restore after controller and Git loss](specs/lifecycle/state.md#disaster-recovery) | Rehearse a partition and confirmed loss separately. Restore to a blank controller from an independent copy, including the required [GitLab material](addons/gitlab/README.md#retirement-and-recovery). Advance a branch during recovery. Verify root and child pins, a known data sample and a new Git change after approved release. |
| B8 | [Verify Ceph dashboard sign-on](specs/base/ceph.md#logins-and-sign-on) | Before enabling sign-on and after a gateway update, prove that only authenticated requests with the intended identity and roles reach the dashboard. Test direct backend access. If isolation cannot be verified, stop and preserve an administrator recovery path. |
| B9 | [Enforce delegated session boundaries](specs/trust/access.md#delegated-sessions) | Change a target label in `blueprint` without applying it, reuse a context name with a different ID and mix allowed and denied targets. Each unauthorized request fails before any session opens or credential is lent. Verify that a permitted command still works. |

## High

Failure blocks a supported installation, hand-off, upgrade or operational change.

| ID | Outcome and contract | Evidence for closure |
| --- | --- | --- |
| B10 | [Validate the whole blueprint offline](specs/lifecycle/input.md#order-of-checks) | Resolve defaults, references, selectors, binding inputs, capabilities and order from the input tree and catalog. For identical input, validation and preview report the same input errors for missing providers, incompatible Secret types and cycles. |
| B11 | [Bootstrap the managed Git server from local inputs](specs/gitops/engine.md#the-bootstrap-set) | Start without GitLab. Prove that the hosting cluster and KubeVirt prerequisites can start before the Git server. Verify the [GitLab package](addons/gitlab/README.md#qualification-still-required) against a supported release, publish once and demonstrate an authenticated read from the engine after retry. |
| B12 | [Resume an OpenShift installation](specs/base/openshift.md#an-install-with-an-unknown-outcome) | Reject an occupied endpoint before boot. Interrupt after first boot and during installer waits. With verified state, finish on the original cluster and verify all nodes. With ambiguous identity, report the affected nodes and block reinstallation. |
| B13 | [Recover virtual machine provisioning](specs/base/providers.md#ownership-proof) | Interrupt libvirt disk creation, KubeVirt volume creation and vSphere media upload. Verify each provider separately. Retry creates no duplicate guest. An active task, unknown guest or unrecorded disk blocks unsafe removal. |
| B14 | [Qualify external Ceph storage](specs/gitops/packages.md#playbooks) | Verify the [export script](addons/fdf-external-ceph/README.md#not-verified) against the admitted release. Interrupt before and after saving the export. Missing keys or uncertain ownership block placement. A verified export restores access without recreating users. Test reads and writes on RBD and CephFS. |
| B15 | [Transfer applications to a live root](specs/gitops/engine.md#the-hand-off) | Verify the initial InstallPlan for an [operator-created Subscription](.agents/knowledge/acm-subscription.md). Block mismatches and unreadable evidence. Interrupt activation, retry and add a binding under the same root. Confirm child readiness and a Git-only update with Bootwright offline. |
| B16 | [Rehearse disconnected installation and upgrade](specs/base/services.md#mirrors) | Deny public access to consumers. A missing mirrored release or missing Git signatures blocks [replay](specs/gitops/versions.md#replay) before installation. Restore the missing material. Verify each transition through the native updater and skip completed transitions on retry. |
| B17 | [Resume a Ceph upgrade on the intended cluster](specs/gitops/versions.md#ceph-and-machine-upgrades) | Interrupt a hop, change the daemon roster and try again. Incomplete inventory blocks progress. A matching active upgrade is observed to completion. A later apply skips completed hops on that FSID and verifies dependent storage access. |
| B18 | [Qualify Ceph installation with FIPS enabled](specs/base/ceph.md#registry-licence-and-call-home) | Use the selected vendor build on a FIPS-enabled host. Verify package checks and native licence acceptance, including read-back after retry. Record the working build with FIPS and signature checks enabled. A vendor blocker keeps the item open. |
| B19 | [Prove site recovery with one active writer](specs/gitops/fleet.md#fleet-targets) | Rehearse site loss and return using the chosen vendor procedures. Check quorum, fencing, member access, Git availability and data consistency. Where [RBD replication](specs/base/ceph-resources.md#replication) is declared, verify the surviving peer and resynchronization. The operator controls failover. |
| B20 | [Preserve ownership during service removal](specs/base/services.md#ownership-readiness-and-removal) | Interrupt removal, replace a unit or listener and plant a link to unrelated content. Verify the retry preserves the replacement and link target. Report absence only after checking every owned component. |
| B21 | [Add a worker to a running OpenShift cluster](specs/base/openshift.md#adding-a-worker) | Subject to `DEC-77`, interrupt a join and present a second certificate request with the same node name. Approve only the verified requester and key. Retry yields one ready node with the declared labels and taints. |

## Medium

The gap affects diagnosis, maintenance or a bounded configuration with a safe workaround.

| ID | Outcome and contract | Evidence for closure |
| --- | --- | --- |
| B22 | [Detect drift between fields and the Go API](specs/api/objects.md#fields) | Compare the owning field tables with the [Go types and schema](api/v1alpha1/README.md), including fields absent from examples. Demonstrate failures for a renamed nested field, a changed enum and an incorrect required field. |
| B23 | [Explain stalled checks to the operator](specs/cli/output.md#diagnostic-fields) | Delay a child, deny access to a Subscription and make a storage endpoint unreachable. Text and JSON identify the affected target, check, last safe observation and next action without exposing private values. |
| B24 | [Verify secondary network changes](specs/gitops/packages.md#the-default-add-ons) | On a supported [Localnet configuration](addons/secondary-networks/README.md#limits), apply a Git change and reboot a node. Verify guest attachment and host reachability. Exercise a missing interface and verify rollback without disrupting the management route. |
