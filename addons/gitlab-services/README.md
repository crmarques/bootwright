# GitLab data services

This package is a candidate for the [managed Git bootstrap](../../specs/gitops/git.md).
It runs on the GitLab target. It requires the Data Foundation block storage
class and a separate Ceph bucket for each object category, backup and restore.
The declared buckets and their owner are infrastructure dependencies.

The namespace precedes credential placement. PostgreSQL and Redis each use a
single retained volume. The PostgreSQL initialization script creates the GitLab
role, database and [required extensions](https://docs.gitlab.com/install/requirements/).
PostgreSQL requires the client certificate and password. Redis accepts TLS
and a password. The GitLab package installs the issuing trust bundle.

The connection playbook produces only private files. Its observer compares
the pinned inputs against all four recorded outputs. Missing evidence after
a previous attempt must block reuse until recovery. Retrying file generation
does not modify servers or data. The service readiness checks do not prove
authentication. Before deploying GitLab, the executor must independently
verify database access, authenticated Redis TLS, and read and write access to
the intended buckets with the actual credentials (GIT-5).

These are single-replica workloads. They require live qualification of the
images, arbitrary UID support, TLS, storage, backups, restoration and rotation.
Changing a Secret alone cannot rotate an existing database password.
Before recovery, fence existing writers and restore database, repository and
bucket data to the same recovery point. Retain the volumes and credentials
until that point is verified.
