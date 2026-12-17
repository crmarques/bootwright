# The dashboard port is missing after a manager redeploy

`cephadm` computes a manager's deployment ports from the endpoints that
`mgr services` lists at the moment it prepares the deployment. A stored
dashboard certificate does not mean the endpoint is published. A manager
redeployed between those two events lacks the dashboard port, and cephadm
opens exactly the deployment ports in firewalld.

What the dashboard phase does ([`ceph_native_dashboard.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_dashboard.py)):

1. Wait for the dashboard endpoint to publish before scheduling a redeploy.
2. Check every intended manager's refreshed deployment ports before the phase
   completes.
3. Repair a lagging manager at most once per apply, standbys first, after
   recording an intent under the transport and cache holds, so a refused hold
   leaves no intent.
4. For the active manager, run `ceph mgr fail` first and wait for another
   active manager. cephadm refuses to redeploy the active manager, and the
   failover clears the services map. Fail over only when every other missing
   manager has been replaced: a scheduled redeploy runs later on whichever
   manager is then active.

Traps:

- `orch ps --refresh` can return the cached inventory. Require a later
  `last_refresh` on every host with the same container identities before
  asking for a targeted action.
- The host cache is stored in numbered keys (`mgr/cephadm/host.<name>;0`).
  Reading the unnumbered key can answer `ENOENT` while the manager runs. Read by
  prefix.
- A mixture of original and replacement containers is a valid in-between
  state. A wait that needs all originals or all replacements times out.
- A reconfigure re-derives ports from `mgr services` and restarts no Ceph
  daemon. See [monitoring logins and ports](ceph-monitoring-logins-and-ports.md).

A completed cluster is not repaired by a new build alone: an unchanged
completed apply plans nothing. Tests must model certificate storage, endpoint
publication and port capture as separate events. The step belongs to
[CEPH-40](../../specs/base/ceph.md#build) readiness and the
[interrupted bootstrap](../../specs/base/ceph.md#interrupted-bootstrap) rules.
