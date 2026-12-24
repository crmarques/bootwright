# Operating without Bootwright

- **Rules:** PRODUCT-13, PRODUCT-14, PRODUCT-19, PRODUCT-20
- **Source:** the guide of main, checked against the specs; not rehearsed on
  this design

A successful apply proves the work that it did. It does not prove that people
can administer, renew and recover every service that stays. Rehearse these
checks with the controller's access switched off. For each system record the
owner, the verified version, the date, where the evidence is and the next
renewal, in the operator's protected inventory. Keep private values out of the
report.

## Start from what is reported

- `bootwright status` lists what the platform still has from this controller,
  what happens without it and how to end that (PRODUCT-19). Unknown is not
  independent.
- The spec of each extension has a table `Without Bootwright`: start and stop,
  renew, upgrade, restore. For example
  [OpenShift](../../specs/extensions/openshift/cluster.md#without-bootwright),
  [Ceph](../../specs/extensions/ceph/cluster.md#without-bootwright),
  [Argo CD](../../specs/extensions/argocd/argocd.md#without-bootwright),
  [GitLab](../../specs/extensions/gitlab/gitlab.md#without-bootwright) and
  [Gitea](../../specs/extensions/gitea/gitea.md#without-bootwright).

## Preserve the platform

1. Finish or resolve any installation, transfer, rotation, upgrade or recovery
   in progress. Record the cluster identities, the Ceph FSID, the Git project
   ids, protected branches, reconciled commits and service owners. A staged
   revision or a pending approval is unfinished work.
2. Give the operations team independent, tested administration and emergency
   access to hosts, infrastructure providers, clusters, Git, identity service,
   registry, storage and backup systems. Move signing and encryption keys,
   trust chains and renewal authority through the team's secret manager. Save
   what only the keyring holds with `bootwright secret reveal --output-file`.
   Test a fresh login from a separate workstation.
3. Move any approval or validation that Bootwright gave into native access
   controls, reviewed merge requests and CI that runs on its own. Protect the
   engine repository and the deployment credentials. Name who approves OLM
   InstallPlans and release changes.
4. Stop all Bootwright writes, and for the exercise stop the sync timer of each
   context. Keep DNS, time, proxy, mirrors, artifact hosting, CA, load
   balancers and backup jobs available. Move any of these that runs on the
   controller host, and test it again, before you retire the host.
5. Leave native resources in place. Do not run `destroy`, uninstall operators,
   delete Applications or management namespaces, or purge files by name. An
   owner mark is passive. A mounted key, systemd unit, volume, trust bundle or
   firewall rule may still be essential.

## Prove native operations

Use independent credentials in a rehearsal environment. Check the selected
context and the target's identity before each change. The commands are
read-only starting points.

| System | Inspection | Evidence needed |
| --- | --- | --- |
| OpenShift | `oc whoami`, `oc auth can-i '*' '*' --all-namespaces`, `oc get clusterversion,clusteroperators`, `oc adm upgrade` | The intended administrator and emergency access work, operators are healthy and there is an update path. Follow the [access procedure](https://docs.redhat.com/en/documentation/openshift_container_platform/4.20/observability/authentication_and_authorization/using-rbac) of the installed release before you retire bootstrap access. |
| Operators | `oc get subscriptions.operators.coreos.com,installplans.operators.coreos.com -A` | A named person can review and approve a manual plan, the GitOps operator's updates included. Apply only a tested, supported change. |
| Argo CD | `oc get applications.argoproj.io,appprojects.argoproj.io -A` | SSO and project limits work, and each root and child follows its branch. Merge and revert a harmless layer edit. Check both revisions, health and live effects. Denied writes stay denied. |
| Git server | The server's own UI or API | Independent group owners and maintainers. A protected merge works, a forced push is refused, the engines only read. |
| Ceph | `ceph fsid`, `ceph -s`, `ceph orch host ls`, `ceph orch ls --export` | Administrative access, manager failover, a host check and storage I/O work. Test a native placement change and its reversal. Protect exported service specs as sensitive. |
| Hosts and direct resources | With their owners: operator resources, services, boot units, storage, routing | A redundant host reboots under maintenance controls, and networking, storage and services come back. One approved native change outside a layer works. |

### SSH and Git logins

Two things need their own steps, and a rehearsal of each:
[a Ceph host's SSH trust](ceph-ssh-trust.md) and
[an engine's Git login](renew-git-reader.md).

## Recover and sign off

- Restore into isolation from independent backups: the platform's native
  cluster state, application data, Git history, the Git service's secrets and
  data, registry, CA and external dependencies. Use the vendor's restore:
  [GitLab](https://docs.gitlab.com/charts/backup-restore/restore/),
  [Gitea](https://docs.gitea.com/administration/backup-and-restore/).
- Prove that restoring Git needs no working GitOps route to that same server.
  A Git clone alone cannot restore the service. Record recovery time and data
  loss.
- GitLab: verify independent Owner access, and revoke the controller's Owner
  token last.
- Gitea: verify independent site administration, organization ownership and a
  restore of the persistent volume and application keys. Give the platform team
  its own protected publishing path before you disable the controller's
  accounts. Remove the management API token after access through Git and
  through each engine is confirmed.
- Keep the controller available for rollback until every check passes. Then
  retire its remaining access.

## If Bootwright may come back

- Take an archive with `bootwright recovery backup --output-file <file>`. Keep
  it offline, and its passphrase away from the archive and the platform.
- A native change after the writes were frozen is taken into the desired state
  and the records, or undone, before any Bootwright write (PRODUCT-14). Never
  replay stale ownership records against a changed platform.
- To bring a controller back, fence the former one and follow
  [recovery](../../specs/lifecycle/recovery.md): restore, fencing file,
  preview, activate. Keep this apart from the handover rehearsal.
