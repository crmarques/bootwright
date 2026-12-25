# gitlab-services

Runs the PostgreSQL and Redis that GitLab needs, both with TLS, and proves the buckets.
It delivers `gitlabServices`: addresses and four connection values for the add-on
`gitlab`.

| Step | Does |
| --- | --- |
| `credentials` | Six Secrets in the namespace `gitlab-services` |
| `services` | One StatefulSet with a volume and one Service for each: PostgreSQL (50 GiB) and Redis (10 GiB) |
| `connections` | The program `check-connections.py` |

The program changes nothing on the cluster. It:

1. Opens a connection to each service through the API of the cluster and checks the
   certificate for the real name.
2. PostgreSQL: logs in as `gitlab` with the client certificate, and checks the database
   `gitlabhq_production` and the extensions `amcheck`, `btree_gist` and `pg_trgm`.
3. Redis: proves that it refuses a client without a password and answers one with it.
4. Object storage: writes, reads and deletes one small object in each bucket. The bucket
   of an input is `<bucketPrefix>-<input in lower case>`.
5. Gives `databasePassword`, `redisPassword`, `objectStorageConnection` and
   `backupStorageConfig` in the form that GitLab reads.

## What must exist before

- The add-on `fdf-external-ceph` for the volumes, and the buckets of the inputs in the
  Ceph cluster, all with one `ObjectUser`.
- The Secrets of the inputs. The certificates are for `postgres.gitlab-services.svc` and
  `redis.gitlab-services.svc`, and the client certificate has the common name `gitlab`.
  Their dates are the ones of the input: nothing in the cluster renews them.
- A login for `docker.io` in the pull secret, or images from another registry.

## Limits

One PostgreSQL and one Redis. When their node fails, GitLab waits until they run on
another one. The images are the community ones: without a support contract.

## Without Bootwright

| Task | How |
| --- | --- |
| Start | Kubernetes keeps both running. |
| Renew a certificate | Replace the Secrets `databasetls` and `redistls` in `gitlab-services`, then `oc rollout restart statefulset/postgres statefulset/redis -n gitlab-services`. The client certificate is in the namespace of GitLab. |
| Upgrade | A new patch version is a new image tag in Git. A new major version of PostgreSQL needs `pg_dump` and a restore, or `pg_upgrade`: a new image alone does not start with old data. |
| Backup | The backup of GitLab holds the database. It does not hold Redis, which has only queues and caches. |
| Restore | The content and the Secrets again, then the backup of GitLab |

Vendor: [PostgreSQL](https://www.postgresql.org/docs/17/),
[Redis](https://redis.io/docs/latest/), [GitLab external
services](https://docs.gitlab.com/charts/advanced/).

## Owner mark and removal

The mark is the label `bootwright.io/owner` on each object. The namespace carries
`Prune=false` and `Delete=false`, so Argo CD never deletes it. `destroy` of this add-on
deletes the database with its volume. The buckets belong to the Ceph cluster and stay.

## Not proved yet

This package never ran on a cluster. The community images run as another user on
OpenShift than elsewhere. This needs a first test.
