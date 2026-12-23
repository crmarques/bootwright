# Operating without Bootwright

A successful apply verifies the selected work. Permanent handover also
requires people who can administer, renew and recover every retained service
without Bootwright. Rehearse the following checks with controller access
disabled. Record the owner, verified version, date, evidence location and
next renewal for each system in the operator's protected inventory. Keep
private values out of the report.

## Preserve the platform

1. Finish or resolve any installation, transfer, rotation, upgrade or
   recovery in progress. Record the active cluster identities, Ceph FSID,
   Git project IDs, protected branches, reconciled commits and service owners.
   A staged revision or a pending approval is unfinished work.
2. Give the operations team independent, tested administration and emergency
   access to the hosts, infrastructure providers, clusters, Git, identity
   service, registry, storage and backup systems. Transfer signing and
   encryption keys, trust chains and renewal authority through the team's
   secret manager. Test a fresh login from a separate workstation.
3. Move any required approval or validation from Bootwright into native
   access controls, reviewed merge requests and independently runnable CI.
   Protect the watched Application paths and deployment credentials.
   Identify who approves OLM InstallPlans and release transitions.
4. Freeze Bootwright writers and disable the relevant controller sync timers
   for the exercise. Keep DNS, time, proxy, mirrors, artifact hosting, CA,
   load balancers and backup jobs available. Relocate and retest any of
   these on the controller host before retiring the host.
5. Leave native resources in place. Do not run destroy, uninstall operators,
   delete Applications, remove management namespaces or purge files by name.
   An ownership annotation is passive. A mounted key, systemd unit, volume,
   trust bundle or firewall rule may still be essential.

## Prove native operations

Use independent credentials in a rehearsal environment. Check the selected
context and target identity before each change. These are read-only
starting points.

| System | Inspection | Evidence required |
| --- | --- | --- |
| OpenShift | `oc whoami`, `oc auth can-i '*' '*' --all-namespaces`, `oc get clusterversion,clusteroperators`, `oc adm upgrade` | Verify the intended administrator and emergency access. Check operator health and the update path. Follow the [OpenShift access procedure](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/observability/authentication_and_authorization/using-rbac) for the installed release before retiring bootstrap access. |
| Operators | `oc get subscriptions.operators.coreos.com,installplans.operators.coreos.com -A` | Verify who can review and approve a manual plan, including updates to the GitOps operator. Apply only a tested supported transition. |
| Argo CD | `oc get applications.argoproj.io,appprojects.argoproj.io -A` | Test SSO and project boundaries. Verify each root and child follows its intended branch. Merge and revert a benign layer edit without Bootwright. Check both revisions, health and live effects. Verify denied writes stay denied. |
| Ceph | `ceph fsid`, `ceph -s`, `ceph orch host ls`, `ceph orch ls --export` | Protect exported service specs as sensitive. Verify independent administrative access, manager failover, a host check and storage I/O. Test a native placement change and reversal. |
| Direct resources and hosts | Review native operator resources, services, boot units, storage and routing with their owners. | Reboot a redundant host under maintenance controls. Check networking, storage and service recovery. Perform one approved native change outside a reconciled layer. |

For Ceph, preserve the cluster SSH account and key even if the same account
also accepts a controller login. Retire only the controller's authorization.
The [cephadm SSH configuration](https://docs.ceph.com/en/latest/cephadm/host-management/)
selects pinned OpenSSH routes. Inspect `ceph cephadm get-ssh-config` and
the read-only manager mount at `/run/bootwright-ceph-ssh`. Before adding a
host or replacing its key, independently verify the key, prepare the
authorized account and update the pinned hosts and SSH configuration on
every eligible manager. Use `ceph cephadm set-ssh-config` for the cluster
configuration. Test failover and refusal of unknown destinations. Never
disable host verification to add a host.

## Renew Git access

Assign independent group owners and maintainers. Test a protected merge
and a denied force push through policy checks. Keep the engine read-only.
For either managed package, inspect the reader's **metadata only**.
Substitute the actual namespace and repository name.

```sh
oc -n "$namespace" get secret "bootwright-$repository" \
  -o 'go-template={{index .metadata.annotations "bootwright.io/git-reader-id"}} {{index .metadata.annotations "bootwright.io/git-reader-expires-at"}}{{"\n"}}'
```

1. Cross-check identity, scope and renewal date at the Git service. For an external Git service use its credential inventory.
2. For GitLab, create a separate [project deploy token](https://docs.gitlab.com/api/deploy_tokens/)
   with only `read_repository` for this engine and project. For
   [Gitea](addons/gitea/README.md), create a restricted collaborator
   with read access to this repository alone. Store the new value securely. Keep the old grant active during verification.
3. With native secret tooling, replace `username` and `password` together
   on the [Argo CD repository Secret](https://argo-cd.readthedocs.io/en/latest/operator-manual/declarative-setup/).
   Preserve the URL, repository label and TLS verification. Update the ID
   and expiry annotations in the same operation. Never place the password
   in Git, command arguments or logs. For CA rollover, distribute overlapping
   trust to the repo servers before switching certificates.
4. Force a repository refresh and verify a new protected commit reaches the
   intended cluster. Check isolation from other projects. Revoke the old
   grant by ID and verify a second fresh fetch. Repeat for every reader.
   Retire controller grants separately once no client needs them.

## Recover and sign off

Restore into isolation from independent backups. Include the platform's
native cluster state, persistent application data, Git history, Git service
secrets and service data, registry, CA and external dependencies. Follow
the [GitLab](https://docs.gitlab.com/charts/backup-restore/restore/) or
[Gitea](https://docs.gitea.com/administration/backup-and-restore/) restore
procedure for the chosen version. Prove that restoring Git does not require a working
GitOps route to that same server. Record recovery time and data loss.
A Git clone alone cannot restore the service.

Keep the controller available for rollback until every applicable check
passes. Then retire its remaining access. Preserve an encrypted offline
Bootwright recovery point if future automation is wanted. Native changes
can invalidate that point. Before any return, reconcile desired state with
the live identities, changes and credentials and review a fresh plan.
Never replay stale ownership records against a changed platform.
If reactivating Bootwright, fence the previous writer and obtain a fresh
[controller review](specs/lifecycle/state.md#controller-review) after
local restore, before the recovery preview. Keep the independent
handover exercise separate from this optional controller recovery.

## Qualification limits

- The [OpenShift installation adapter](internal/providers/install.go)
  drives the [Agent-based Installer](https://docs.redhat.com/en/documentation/openshift_container_platform/4.22/pdf/installing_an_on-premise_cluster_with_the_agent-based_installer/OpenShift_Container_Platform-4.22-Installing_an_on-premise_cluster_with_the_Agent-based_Installer-en-US.pdf).
  Verify the actual release, catalog and add-on support matrix. Example
  pins do not establish compatibility.
- The [Ceph bootstrap](ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_bootstrap.py)
  configures SSH after seeding. Qualify this sequence, the manager mount,
  SSH client and license handling on the selected [IBM Storage Ceph build](https://www.ibm.com/docs/en/storage-ceph/9.9.1?topic=cluster-bootstrap-command-options).
  An upstream command alone cannot establish vendor support.
- The [managed GitLab package](addons/gitlab/README.md) uses the
  [namespaced OpenShift manifest](https://docs.gitlab.com/operator/installation/)
  and [REST API](https://docs.gitlab.com/api/group_access_tokens/).
  Verify the release pair, ownership, rotation, workload sizing and
  restore in the intended environment. The example data services use
  single database and Redis volumes. Before retiring the controller,
  verify independent Owner access and revoke its personal token last.
- For [managed Gitea](addons/gitea/README.md), verify independent site
  administration, organization ownership and a restore of the persistent
  volume and application keys. Give the platform team an independent
  protected publishing path before disabling the controller accounts.
  Remove the management API token after confirming access through Git
  and each engine.
