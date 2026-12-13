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
| B1 | [Resume an interrupted effect safely](specs/lifecycle/safety.md#unfinished-work) | Interrupt a live native write with a remote worker still running. Prove the worker stops before retry. Verify installation refuses a substituted disk after allocation on each supported hypervisor. Rehearse loss of the controller during record publication. |
| B2 | [Protect physical disks and installation media](specs/base/machines.md#erase) | On hardware, swap a disk or mounted image after preview. The replacement stays untouched. Removing an [OpenShift cluster](specs/base/openshift.md#removing-a-cluster) preserves node disks. Interrupted Machine erasure or a short read-back keeps the claim until verification succeeds. |
| B3 | [Recover a partial Ceph installation](specs/base/ceph.md#build) | Interrupt before the owner mark, during OSD allocation and during stretch activation and between zone creation and daemon startup. Verify two gateways share one owned root pool and reuse the correct zones. Prove which cluster and disks belong to the attempt. Resume once where safe. Conflicting or incomplete evidence blocks reuse and cleanup. |
| B4 | [Constrain GitOps publication and access](specs/gitops/compatibility.md#before-publication) | Change a shared template, move a checked base or request an unauthorized resource through a child. Recheck every affected target, reject stale or unsafe results and require [fresh consent](specs/gitops/engine.md#the-project-and-the-git-credential) for expanded access. Exercise a generated identity collision and show that neither of two engines can read another project or `blueprint`. |
| B5 | [Rotate shared credentials without locking out consumers](specs/trust/secrets.md#rotation) | Interrupt a live rotation with two consumers. Keep both grants until every reader proves access and an independent copy holds the new version. Repair expired read and write access with an offline engine. Verify CA overlap, exact revocation and leak-free recovery. |
| B6 | [Retire a storage consumer without losing shared data](specs/lifecycle/destroy.md#retiring-an-add-on-run) | Exercise retain, detach and remove on a running cluster, interrupt withdrawal, then rebuild. Verify the chosen disposition persists. An active or unverified consumer blocks destructive cleanup. Only approved, exclusive [Ceph credentials](addons/fdf-external-ceph/README.md) are revoked. |
| B7 | [Restore after controller and Git loss](specs/lifecycle/state.md#disaster-recovery) | Rehearse a partition and confirmed loss separately. Rebuild a blank controller with Git intact, then repeat with both lost using an independent copy including the required [GitLab material](addons/gitlab/README.md#retirement-and-recovery). Advance a branch during recovery. Verify root and child pins, a known data sample and a new Git change after approved release. |
| B8 | [Verify Ceph dashboard sign-on](specs/base/ceph.md#logins-and-sign-on) | Before enabling sign-on and after a gateway update, prove that only authenticated requests with the intended identity and roles reach the dashboard. Test direct backend access. If isolation cannot be verified, stop and preserve an administrator recovery path. |
| B27 | [Prove permanent operator handover](specs/product.md#product-s6-permanent-handover) | Complete the [handover rehearsal](HANDOVER.md) without the controller, including manager failover, independent renewal, a protected change and reversal, maintenance and isolated restore. |

## High

Failure blocks a supported installation, hand-off, upgrade or operational change.

| ID | Outcome and contract | Evidence for closure |
| --- | --- | --- |
| B10 | [Validate the whole blueprint offline](specs/lifecycle/input.md#order-of-checks) | Continue independent delivery checks when unrelated reference or package checks fail. Verify source locations for remaining capability and delivery failures. Compare validation, preview and diff on failures across stages. |
| B11 | [Bootstrap the managed Git server from local inputs](specs/gitops/engine.md#the-bootstrap-set) | Start without GitLab. Refuse an unavailable independent service. Restore it, start the KubeVirt host and prove the first deployment with empty and preloaded layers separately. Verify the [GitLab package](addons/gitlab/README.md#qualification-still-required) against a supported release, publish once and demonstrate an authenticated read from the engine after retry. Exercise the pinned manifest, first Owner enrollment and REST grant renewal on OpenShift. Rehearse [Gitea](addons/gitea/README.md) on OpenShift with a persistent volume, verify restricted reader access through Argo CD and restore the service independently. Verify that native owners can renew access without the controller. |
| B12 | [Resume an OpenShift installation](specs/base/openshift.md#an-install-with-an-unknown-outcome) | Reject an occupied endpoint before boot. Interrupt after first boot and during installer waits. With verified state, finish on the original cluster and verify all nodes. With ambiguous identity, report the affected nodes and block reinstallation. |
| B13 | [Recover virtual machine provisioning](specs/base/providers.md#ownership-proof) | Interrupt libvirt disk creation, KubeVirt volume creation and vSphere media upload on live providers. Verify a single guest after retry. A running task or unrecorded backing volume must block removal. |
| B14 | [Qualify external Ceph storage](specs/gitops/packages.md#playbooks) | Verify the [export script](addons/fdf-external-ceph/README.md#not-verified) against the admitted release. Interrupt before and after saving the export. Missing keys or uncertain ownership block placement. A verified export restores access without recreating users. Test reads and writes on RBD and CephFS. |
| B15 | [Transfer applications to a live root](specs/gitops/engine.md#the-hand-off) | Verify the initial InstallPlan for an [operator-created Subscription](.agents/knowledge/acm-subscription.md). Block mismatches and unreadable evidence. Interrupt each writer transition, retry and add a binding under the same root. Verify UID continuity and rendered identity after a direct install. Confirm child readiness and a Git-only update with Bootwright offline. |
| B16 | [Rehearse disconnected installation and upgrade](specs/base/services.md#mirrors) | Connect the isolated managed Registry writer to the release mirror flow and deny public access to consumers. A missing mirrored release or missing Git signatures blocks [replay](specs/gitops/versions.md#replay) before installation. Restore the missing material. Verify each transition through the native updater and skip completed transitions on retry. |
| B17 | [Resume a Ceph upgrade on the intended cluster](specs/gitops/versions.md#ceph-and-machine-upgrades) | Interrupt a hop, change the daemon roster and try again. Incomplete inventory blocks progress. A matching active upgrade is observed to completion. A later apply skips completed hops on that FSID and verifies dependent storage access. |
| B18 | [Qualify Ceph installation with FIPS enabled](specs/base/ceph.md#registry-licence-and-call-home) | Use the selected vendor build on a FIPS-enabled host. Verify package checks and native licence acceptance, including read-back after retry. Record the working build with FIPS and signature checks enabled. A vendor blocker keeps the item open. |
| B19 | [Prove site recovery with one active writer](specs/gitops/fleet.md#site-recovery) | Rehearse site loss and return with Git-managed IBM Fusion Data Foundation and ACM Metro-DR resources, a tested hub restore and a surviving Git endpoint. Verify actual host and site spread, quorum, fencing, member access, Git availability and data consistency. Where [RBD replication](specs/base/ceph-resources.md#replication) is declared, verify the surviving peer and resynchronization. The operator controls failover. |
| B20 | [Preserve ownership during service removal](specs/base/services.md#ownership-readiness-and-removal) | On an isolated host, interrupt removal between native steps. Replace a unit or listener and verify the claim stays held. Prove absence of the unit, container, firewall service, sockets and content directory before releasing the claim. |
| B21 | [Add a worker to a running OpenShift cluster](specs/base/openshift.md#adding-a-worker) | On hardware, rehearse private image delivery, ejection and an interrupted join. Verify a competing CSR stays pending and only one node becomes Ready with the expected UUID, address, labels and taints. |
| B25 | [Finish provisioning without remote Git](specs/product.md) | Run the [standalone service](examples/standalone/README.md) on a disposable host without remote Git. Verify one installation, a repeat without writes, an update, blank-controller recovery and another change against the running service. |
| B26 | [Adopt a directly managed operator through external Git](specs/gitops/engine.md#direct-delivery) | Exercise the [delivery example](examples/delivery/README.md). Deny a grant and interrupt adoption. Resume the same transfer, prove direct writes have stopped and verify the engine alone applies the next change. Repeat with [GitHub and GitLab](examples/git-servers/README.md). Leave external projects and service policy intact. |

## Medium

The gap affects diagnosis, maintenance or a bounded configuration with a safe workaround.

| ID | Outcome and contract | Evidence for closure |
| --- | --- | --- |
| B24 | [Verify secondary network changes](specs/gitops/packages.md#the-default-add-ons) | On a supported [Localnet configuration](addons/secondary-networks/README.md#limits), apply a Git change and reboot a node. Verify guest attachment and host reachability. Exercise a missing interface and verify rollback without disrupting the management route. |
| B28 | [Align structured diagnostics with the CLI contract](specs/cli/output.md#output-s3-a-refused-input-file) | Validate an unknown field in a folder and a pinned commit. Check JSON and YAML for a structured `source`, a list of safe `next` commands, consistent class and exit status, and no echoed values. Compare with text output and `explain`. |
| B29 | [Allow independent operations within one context](specs/lifecycle/apply.md) | Give each plan durable pins and holds. Interrupt two disjoint selections, resume each by identity and prove that neither overwrites the other's history. Refuse overlap on any shared prerequisite, credential, publication or physical resource. |
