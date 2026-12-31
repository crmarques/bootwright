# gitlab

Runs GitLab with its PostgreSQL and Redis, as the Git server of the platform. It delivers
`gitServer`. The unit `GitServer` then makes the projects and logins, with the extension
`gitlab`.

Bind it to one cluster, or to a group of clusters. On a group it runs on the primary, and
the other member can take it over with its volumes: [a hub moves
it](#when-a-hub-moves-it), or a person does [all of it by hand](#move-it-to-the-other-member).

| Step | Does |
| --- | --- |
| `check` | The program `check-server.py`, before anything is created |
| `credentials` | Ten Secrets in `gitlab-system`, on each member of the group with the same values |
| `instance` | PostgreSQL (50 GiB), Redis (10 GiB) and `GitLab` `gitlab` (50 GiB) with the claims of their volumes, applied together, until all run: up to an hour and a half for the first database |

The program checks in seconds what GitLab would show only after an hour. It changes nothing
on a cluster:

1. Each certificate names its server or user, fits its key and is signed by `trustBundle`.
2. `host` leads to `address`. Without this input it leads to the ingress of the cluster on
   which GitLab runs.
3. Each bucket takes one small object, gives it back and deletes it. The bucket of an input
   is `<bucketPrefix>-<input in lower case>`.
4. It gives what GitLab reads: the login of the database, the settings of the buckets, and
   the keys that encrypt the database.

## What must exist before

- On each cluster of the binding: `gitlab-operator`, and `fdf-external-ceph` with a block
  pool that [the members share](../fdf-external-ceph/README.md#one-pool-or-several).
- The buckets of the inputs in the Ceph cluster, all with one `ObjectUser`.
- A DNS record for `host`. On a group, lead it to a load balancer before all members, such
  as `global-load-balancer`, and give its address as `address`. Else somebody has to change
  the record after each move.
- The certificates of the inputs: for `host`, for `postgres.gitlab-system.svc` and
  `redis.gitlab-system.svc`, and a client certificate with the common name `gitlab`. Nothing
  in the cluster renews them.
- A login for `docker.io` in the pull secret, or images from another registry. Take the
  images for Debian: their user has the number 999. Those with `alpine` in the name have
  another one.

## Limits

- Git over HTTPS only. SSH, the container registry, runners, the agent server and
  Prometheus are off.
- Accounts are local. Add a directory or single sign-on in Git (`global.appConfig` in
  the chart).
- One PostgreSQL, one Redis and one Gitaly with all repositories. When their node fails,
  GitLab waits until they run on another one. The images of the first two are the community
  ones: without a support contract.

## The keys of the database

GitLab encrypts tokens, two-factor logins and variables of pipelines in its database. The
keys are in `Secret/gitlab-rails-secret`. Without them, neither a backup nor the volumes are
of use.

- They come from the Secret of the input `encryptionKey`. So the same keys are there again
  after the loss of everything. **Never give this Secret another value**, and keep an
  `export` of the context at another place.
- Every member of the group has them. When one has keys already, they win over the input.
- An upgrade can add a key that no input gives, and only on the member where GitLab runs. So
  copy the Secret to the other one **after each upgrade**, and save it at a place of your own.
  Else GitLab makes another key after a move:

  ```sh
  oc --kubeconfig <where GitLab runs> get secret gitlab-rails-secret -n gitlab-system -o json |
    jq '{data: {"secrets.yml": .data["secrets.yml"]}}' |
    oc --kubeconfig <the other one> patch secret gitlab-rails-secret -n gitlab-system \
      --type merge --patch-file /dev/stdin
  ```

- `check` stops when another member has a key that the primary lacks, or has with another
  value. Save the Secret of both first. When only one of them ran GitLab since the last copy,
  its Secret is the right one: copy it as above. When both did, each has encrypted something,
  and `gitlab-rake gitlab:doctor:secrets` in the pod of the Toolbox shows what the present
  keys cannot read.

All other Secrets of the chart can differ on each cluster. They only join its own parts.

## When a hub moves it

With [metro-dr-placement](../metro-dr-placement/README.md), the hub moves the whole group of
GitLab together with the volumes. One thing is left for a person, in a planned move and after a
loss. Argo CD of the new member reads its files from this GitLab, and that does not run. So
apply the content once from the copy on the controller. It needs no Git server.

Do this right after the command for the move. The loop ends when the hub has brought the
volumes. **Without it, GitLab would start with empty ones.**

```sh
(
  set -euo pipefail
  export KUBECONFIG=<that of the new member>
  for claim in data-postgres-0 data-redis-0 repo-data-gitlab-gitaly-0; do
    oc wait --for create "pvc/$claim" -n gitlab-system --timeout 30m
    oc wait --for jsonpath='{.status.phase}'=Bound "pvc/$claim" \
      -n gitlab-system --timeout 10m
  done
  work=$(mktemp -d)
  cp -r gitops-repos/<repository>/gitlab "$work"
  helm dependency build --skip-refresh "$work/gitlab/clusters/<group>/instance"
  helm template gitlab "$work/gitlab/clusters/<group>/instance" |
    oc apply --server-side --field-manager argocd-controller -f -
)
```

`gitops-repos/` is in the input repository, as `bootwright capture` left it. When the controller
has no `helm`, install that of Bootwright. A computer that only has the pages of `bootwright
runbook` gets one on their first page.

```sh
sudo find /var/lib/bootwright/runtime -name helm \
  -exec install -m 755 {} /usr/local/bin/ \; -quit
```

When `https://<host>` answers, Argo CD reads its files again and takes the content over,
without a restart.

**When it was started too early**, it runs with empty volumes, and the hub stops in the middle
of the move (`WaitForReadiness`). No data is lost yet. On the new member, `oc get pv` shows two
volumes for each claim: the empty one is `Bound`, and the one with the data is `Available`.
Take the content away there, with the last command and `oc delete -f -` in place of `oc apply
…`. The empty claims go with it, and the hub brings the right ones within seconds. Then start
it again as above.

## Move it to the other member

**Only for a group that no hub places. Nobody has done this with the real products yet**, only
against stand-ins ([simulation](../../scripts/simulation/README.md)). It is for a planned move and
for the loss of a cluster. In a group that a hub places, every deletion below would destroy the
protection of the volumes.

Do this right after the build. It saves which volume belongs to which claim: when the cluster
is lost, nobody else knows it. And from then on, a claim that is deleted does not delete the
data in Ceph:

```sh
(
  set -euo pipefail
  volumes=$(oc get pvc data-postgres-0 data-redis-0 repo-data-gitlab-gitaly-0 \
    -n gitlab-system -o jsonpath='{range .items[*]}pv/{.spec.volumeName}{"\n"}{end}')
  oc patch $volumes --type merge \
    -p '{"spec":{"persistentVolumeReclaimPolicy":"Retain"}}'
  oc get $volumes -o json | jq '.items |= map(del(.status, .metadata.uid,
    .metadata.resourceVersion, .metadata.creationTimestamp, .metadata.managedFields,
    .metadata.finalizers, .spec.claimRef.uid, .spec.claimRef.resourceVersion))' \
    > gitlab-volumes.new
  mv gitlab-volumes.new gitlab-volumes.json
  echo 'All three volumes are saved.'
)
```

Without the last line, nothing was saved. Keep `gitlab-volumes.json` with the `export`. Do it
again when a volume was made anew.

Then, for the move:

1. **Make sure that the old copy never writes again.** Two copies on one volume destroy it.

   | The old cluster | Do there |
   | --- | --- |
   | is lost | Turn its machines off through their hardware controllers, also when they look dead. Then block them at the storage, as below: they can start by themselves when their site gets power again. |
   | works | Delete the root of the group and its applications from Argo CD: `root-<group>-<cluster>` and one for each file in `clusters/<group>/` of the engine repository. Then delete all content: `oc delete -n gitlab-system gitlab/gitlab statefulset/postgres statefulset/redis service/postgres service/redis`. When no pod is left, delete the three claims and then their volumes (`oc delete pv`). The policy `Retain` keeps the data. |

   Block each node of a lost cluster by its address in the network of Ceph. In `cephadm shell`
   on a Ceph host:

   ```sh
   ceph osd blocklist range add <address>/32 157680000
   ceph osd blocklist ls
   ```

   The number means five years. Without it, the block ends after an hour. A pod there gets no
   volume now. Everything else on the old cluster can run. [Later](#the-lost-cluster-comes-back),
   take the blocks away.
2. On the new member, create the volumes: `oc create -f gitlab-volumes.json`. The claims of
   the content take them. Without this step, GitLab begins with empty volumes.
3. Apply the content there from the input repository, or from the copy on the controller after
   `bootwright capture`. It needs no Git server:

   ```sh
   work=$(mktemp -d)
   cp -r gitops-repos/<repository>/gitlab "$work"
   helm dependency build --skip-refresh "$work/gitlab/clusters/<group>/instance"
   helm template gitlab "$work/gitlab/clusters/<group>/instance" |
     oc apply --server-side --field-manager argocd-controller -f -
   ```

4. Wait until `oc get gitlab -n gitlab-system` says `Running`, and `https://<host>` answers.
   Without a load balancer, first lead `host` to this cluster.
5. When the old cluster is lost, drop its records:
   `bootwright forget --name Machine/<one>,Machine/<other>`, with all its machines. What stands
   on them goes too, and the record of GitLab stays. Else `apply` stops with `safety.unknown`
   and says "Bring it back". Do not: that starts the second GitLab.
6. Name the new member in `primaryRef` of the group. Then run `bootwright capture` and
   `bootwright apply`: Argo CD of this member takes GitLab over. As long as the input declares
   a cluster that was forgotten, this `apply` also starts its machines and builds it again. As
   long as the site is dead or its nodes are blocked, that part fails, and the rest goes on.

All parts start at once and wait for each other. The users in the pods have fixed numbers, so
the files on the volumes belong to them on every cluster.

### The lost cluster comes back

The old GitLab is still on its disks and starts together with the machines, also when `apply`
starts them. So the blocks of step 1 stay until one of these is done:

- **It is built again.** This is the way after `forget`. Erase the system disks, for example
  through the hardware controller, unless `apply` has already installed the machines anew.
  Then take the blocks away and run `bootwright apply`.
- **It is kept.** Then step 5 is left out, and step 6 waits until this is done: start the
  machines, and clean up as for a cluster that works, in step 1 of the move. Only the volumes
  cannot go yet. When no pod and no claim of GitLab is left, take the blocks away and restart
  each node. Before that, it cannot use a volume. Then delete the three volumes.

`ceph osd blocklist range rm <address>/32` takes a block away. From then on, all other pods with
volumes start too, and virtual machines, such as those of another cluster.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | The operator and Kubernetes keep it running. |
| Log in | `https://<host>` as `root`. The Secret `gitlab-initial-root-password` counts only at the first start. Change the password in GitLab after that. |
| Renew a certificate | Replace the Secret on every member: `gitlab-tls`, `gitlab-postgres-tls`, `gitlab-redis-tls`, or the client certificate in `gitlab-external-postgresql`. For the middle two, then `oc rollout restart statefulset/postgres statefulset/redis -n gitlab-system`. When the authority changes, also `gitlab-trust` and the trust of each engine (`argocd-tls-certs-cm`). |
| Upgrade GitLab | First `gitlab-operator` on every member, then `chartVersion`, in the order of the vendor's upgrade path. Never skip a required stop. Make a backup before. |
| Upgrade the database | A new patch version is a new image tag in Git. A new major version of PostgreSQL needs `pg_dump` and a restore, or `pg_upgrade`: a new image alone does not start with old data. |
| Backup | `oc exec -n gitlab-system deploy/gitlab-toolbox -- backup-utility`. It writes the database and the repositories to the bucket `<bucketPrefix>-backups`. No schedule exists: add one in Git. Redis has only queues and caches. |
| Restore | The same version and the same `gitlab-rails-secret`, then `backup-utility --restore -t <time>` |
| The migrations job failed | The operator does not repeat it. `oc delete job -n gitlab-system -l app=migrations`, and it makes a new one. |

This server holds the repositories that also manage itself. So the engine never takes a
change back here, whatever `selfHeal` of the repository says. When GitLab does not start,
repair it with `oc`, not through Git: the engines keep the last state that they know.

Vendor: [GitLab Operator](https://docs.gitlab.com/operator/), [external
services](https://docs.gitlab.com/charts/advanced/), [backup and
restore](https://docs.gitlab.com/charts/backup-restore/), [upgrade
path](https://docs.gitlab.com/update/upgrade_paths/),
[PostgreSQL](https://www.postgresql.org/docs/17/), [Redis](https://redis.io/docs/latest/).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. `destroy` first lists each
repository that differs from `gitops-repos/`. It deletes GitLab, its database and all its
Secrets, also on the other members. These stay:

- The three volumes, in the claims `data-postgres-0`, `data-redis-0` and
  `repo-data-gitlab-gitaly-0`. `destroy` names them at its end, and the next `apply` goes on
  with them. When GitLab was upgraded before, save `gitlab-rails-secret` first: the input does
  not give a key that an upgrade added.
- The Secrets that the operator made, and the buckets.

`destroy` of `gitlab-operator` deletes the namespace and the claims too. When the volumes have
the policy `Retain`, as after [saving them](#move-it-to-the-other-member), the data stays in
Ceph, and only `gitlab-volumes.json` still finds it. When nobody needs it, set the policy of
the three volumes to `Delete` before the claims go.

## Not proved yet

This package never ran on a cluster, and no GitLab was ever moved. `Running` proves no login
and no push. The unit `GitServer` proves both.

In a lab, a hub moved small stand-ins for it while Git was off, and a person started them as
[above](#when-a-hub-moves-it), but with `kubectl kustomize` in place of `helm`. No write was
lost, and the same pods went on when Git was back. The start that comes too early, and the way
back, were seen there too.

The images of PostgreSQL 17.6 and Redis 7.4.6 ran in containers with exactly the commands of
this package, as user 999. The first start of PostgreSQL was killed after each of its steps:
the next one began again and ended with the whole database. After a kill later on, a new
container went on with the same volume. As another user, PostgreSQL did not start on it.

In another lab, Ceph refused what a node with a blocked address wrote, also what was on its way
before (`write result -108`). Nobody has cleaned up a lost cluster behind such a block.
