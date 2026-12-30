# gitlab

Runs GitLab with its PostgreSQL and Redis, as the Git server of the platform. It delivers
`gitServer`. The unit `GitServer` then makes the projects and logins, with the extension
`gitlab`.

Bind it to one cluster, or to a group of clusters. On a group it runs on the primary, and
the other member can [take it over](#move-it-to-the-other-member) with its volumes.

| Step | Does |
| --- | --- |
| `check` | The program `check-server.py`, before anything is created |
| `credentials` | Ten Secrets in `gitlab-system`, on each member of the group with the same values |
| `instance` | PostgreSQL (50 GiB), Redis (10 GiB) and `GitLab` `gitlab` (50 GiB), applied together, until all run: up to an hour and a half for the first database |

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

## Move it to the other member

**Nobody has done this yet.** It is for a planned move and for the loss of a cluster, until
a product of the vendor does it.

Save now which volume belongs to which claim, right after the build. When the cluster is
lost, nobody else knows it. Keep the file with the `export`:

```sh
for claim in data-postgres-0 data-redis-0 repo-data-gitlab-gitaly-0; do
  oc get pv -o json "$(oc get pvc "$claim" -n gitlab-system -o jsonpath='{.spec.volumeName}')"
done | jq --slurp '{apiVersion: "v1", kind: "List", items: map(del(.status, .metadata.uid,
  .metadata.resourceVersion, .metadata.creationTimestamp, .metadata.managedFields,
  .metadata.finalizers, .spec.claimRef.uid, .spec.claimRef.resourceVersion)
  | .spec.persistentVolumeReclaimPolicy = "Retain")}' > gitlab-volumes.json
```

Then, for the move:

1. **Make sure that the old copy never writes again.** Two copies on one volume destroy it.

   | The old cluster | Do there |
   | --- | --- |
   | is lost | Turn its machines off. Before they start again, take GitLab away as in the next row. |
   | works | Delete the root of the group and its applications from Argo CD: `root-<group>` and one for each file in `clusters/<group>/` of the engine repository. Set `persistentVolumeReclaimPolicy` of the three volumes to `Retain`. Delete `gitlab/gitlab`, `statefulset/postgres` and `statefulset/redis` in `gitlab-system`. Wait until no pod is left, and delete the three claims and then their volumes. |

2. On the new member, create the volumes: `oc create -f gitlab-volumes.json`.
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
5. Name this member in `primaryRef` of the group. Take a lost cluster out of `clusterRefs`
   until it is built again. Then run `bootwright capture` and `bootwright apply`: Argo CD of
   this member takes GitLab over, and all engines read Git again.

All parts start at once and wait for each other. The user names in the pods have fixed
numbers, so the files on the volumes belong to them on every cluster.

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
| `postgres` never gets ready | When its first start was cut, a database is missing. As long as nothing is in it: delete the claim `data-postgres-0` and the pod. |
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
  `repo-data-gitlab-gitaly-0`. The next `apply` goes on with them. When nobody needs the data,
  delete the claims with `oc delete pvc`, or destroy `gitlab-operator` too. When GitLab was
  upgraded before, save `gitlab-rails-secret` first: the input does not give a key that an
  upgrade added.
- The Secrets that the operator made, and the buckets.

## Not proved yet

This package never ran on a cluster, and nothing was ever moved. `Running` proves no login
and no push. The unit `GitServer` proves both.

The images of PostgreSQL 17.6 and Redis 7.4.6 ran in containers with exactly the commands of
this package, as user 999. After a kill, a new container went on with the same volume. As
another user, PostgreSQL did not start on it.
