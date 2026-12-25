# Operating without Bootwright

- **Rules:** HANDOVER-11, HANDOVER-12, HANDOVER-13, HANDOVER-14
- **Source:** the guide of the older code line, brought in line with the specs. Nobody
  rehearsed it.

After the [hand-over](../../specs/lifecycle/handover.md) a change of a cluster is a
commit in its repository. Everything else is changed with the tools of the vendor. A
successful `apply` does not prove that people can do both. So rehearse it once, with the
controller switched off, before you need it.

Write down for each system: who owns it, its version, the date of the rehearsal and the
next date of a renewal. Keep this list private.

## What still depends on the controller

- The report of `apply` names it: services that run on the controller, values that only
  the keyring holds, and certificates that nobody renews. `bootwright status` shows the
  dates.
- Save the values that only the keyring holds, with
  `bootwright secret reveal --name <name> --part <part>`. Put them into the secret store
  of the team. Without them nobody gets back in: the kubeconfig of each cluster, the key
  of the machines, the key of the disk encryption, the password of `root` in GitLab.
- `bootwright export --to <file>` saves the context. Keep the file and its passphrase
  apart, both away from the platform.
- The `README.md` of each extension and add-on has a table "Without Bootwright": start,
  renew, upgrade, restore. For example
  [OpenShift](../../extensions/openshift/README.md#without-bootwright), [Argo
  CD](../../extensions/argocd/README.md#without-bootwright) and
  [GitLab](../../extensions/gitlab/README.md#without-bootwright).

## What people need

1. An own way in for administrators, tried from another workstation: an identity
   provider on each cluster, users in GitLab, a login on the hosts and on the hardware
   controllers. The kubeconfig of the installer stays as the last way in.
2. Somebody who reviews and merges changes. Who may push to the engine repository
   administers every cluster.
3. Somebody who approves the install plan when an operator gets a new version.
4. A backup of what Git does not hold: the state of each cluster, application data,
   GitLab with its Secrets, the Ceph configuration.
5. A plan for the certificates that nobody renews.

Leave everything in place. Do not run `destroy`, do not uninstall an operator, and do
not delete an Application or an owner mark to "clean up".

## Rehearse

| System | Look with | Then prove |
| --- | --- | --- |
| OpenShift | `oc get clusterversion,clusteroperators,nodes`, `oc auth can-i '*' '*' --all-namespaces` | The own administrator and the last way in both work. |
| Operators | `oc get subscriptions.operators.coreos.com,installplans.operators.coreos.com -A` | A named person knows how to approve a plan. |
| Argo CD | `oc get applications.argoproj.io,appprojects.argoproj.io -A` | A small commit arrives on the cluster, and its revert too. |
| Git server | Its web page | A merge works, a forced push is refused, and the engines can only read. |
| Ceph | `ceph -s`, `ceph orch host ls`, `ceph orch ls` | `ceph mgr fail` gives another active manager. A small change of a placement works, and back. |
| Hosts | `systemctl --failed`, the hardware controller | One host restarts, and its network, disks and services come back. |

Then restore once, into a separate place: a backup of GitLab
([vendor](https://docs.gitlab.com/charts/backup-restore/restore/)) and of one cluster. A
clone of the repositories is no backup of the server: it has no users, no merge requests
and no tokens. The restore must work while GitLab is down.

[Renewing the Git login of an engine](renew-git-reader.md) is worth its own try.

## When Bootwright is used again

- A change that people made does not go away: `apply` changes no finished object.
  `bootwright capture` compares the platform with the input files and brings them up to
  date.
- What `capture` lists as not checked, a person compares.
- On a new controller, start from the last export.
