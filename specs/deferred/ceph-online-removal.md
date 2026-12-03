# Ceph online removal

This page holds the target removal of a Ceph cluster a data client may use
while its hosts survive, which [B491](../milestones/m2.md#b491) revives. It
authorizes nothing: only an item in an active slice does. The live removal,
which retires a cluster with its hosts or takes back one no client used, is
owned by [removal and concurrency](../ceph.md#removal-and-concurrency).

Exports, ingress and dependent services are settled before backing resources;
filesystems and pools are settled before the topology and cluster they use.

The removal has two phases: prove storage clients quiescent and remove owned
services/resources while administrative hosts remain reachable; then prove
Machine quiescence before any Machine or disk destruction; power changes
during removal follow [quiescence before
removal](../state-reconciliation.md#quiescence-before-removal). Dependencies
preserve administrative access until online teardown completes. Read-only
unknown-effect resolution precedes either phase, and a partial teardown keeps
the bindings needed to resume.
