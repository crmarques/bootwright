# Changes of a Ceph cluster: scenarios

Rules: [changes of a Ceph cluster](changes.md).

### PACKAGES-S6 Empty daemon inventory

Proves: PACKAGES-14, CEPH-155.

- Given a Ceph hop with a verified cluster id
- When the inventory of the release image returns no daemon names
- Then the operation blocks before any package or daemon changes

### CEPH-S60 A completed Ceph chain

Proves: CEPH-153, CEPH-156, VERSIONS-21, VERSIONS-19, VERSIONS-20,
VERSIONS-22.

- Given two `ceph-upgrade` bindings, A to B and B to C, verified on one FSID
- When the operator runs `bootwright apply` on C
- Then no upgrade runs
- Given instead a replacement cluster that was installed at A
- Then both hops run before its pools start
- Given instead that the FSID changes during a hop
- Then all writes stop

### CEPH-S3 A Ceph host leaves and its Machine stays

Proves: CEPH-57, CEPH-59, CEPH-62, DESTROY-5.

- Given a person removed `ceph-dc1-03` from `spec.nodes` and its
  `osd` service from `spec.config.services` of `ceph-stretch`
- When the operator runs `bootwright destroy --undeclared --kind
  StorageCluster --name ceph-stretch`
- Then Bootwright checks `ok-to-stop`, drains the Ceph host and removes it
  after `safe-to-destroy` passes for its OSDs
- And the Machine `ceph-dc1-03` stays installed

### CEPH-S4 The tiebreaker cannot leave

Proves: CEPH-60.

- When the operator runs `bootwright destroy --kind Machine --name
  ceph-dc3-arbiter`
- Then the command is refused with `destroy.leave-unsafe` before any change

### CEPH-S5 Removing the cluster with a Ceph host down

Proves: CEPH-65, CEPH-67, CLUSTERS-22.

- Given every host has been verified and no add-on run binds `ceph-stretch`
- When the operator runs `bootwright destroy --kind StorageCluster --name
  ceph-stretch` and types the acceptance id, which covers each OSD disk of the
  cluster
- And `ceph-dc2-02` stops answering after the six other hosts were purged
- Then Bootwright records the removal `unknown` and keeps the evidence for the
  next observation
- And the timeout alone does not prove loss

### CEPH-S61 A disk that is not in the approved inventory

Proves: CEPH-66, CEPH-159, CEPH-160.

- Given an accepted removal of `ceph-stretch`, interrupted after the cephadm
  module was disabled
- And one Ceph host now shows an OSD on a disk with another serial number
- When the operator repeats the command
- Then Bootwright confirms that the module is disabled and stops before it
  purges that host

### CEPH-S62 A bootstrap that never finished is removed

Proves: CEPH-162.

- Given a bootstrap of `ceph-stretch` that stopped after the first monitor,
  and the admitted stop of that attempt
- When the operator runs `bootwright destroy --kind StorageCluster --name
  ceph-stretch` with the acceptance id
- Then Bootwright proves the recorded FSID on each recorded Ceph host and
  removes what the attempt made
- And it does not refuse because the cluster reports no health

### CEPH-S6 A host stops answering before a leave

Proves: CEPH-64.

- Given a Ceph host that times out, with no independent proof of loss
- When the operator requests its removal
- Then Bootwright refuses with `destroy.leave-unsafe` and keeps the host

### CEPH-S10 An OSD that is not safe to destroy

Proves: CEPH-58, CEPH-62.

- Given an OSD of a remaining Ceph host that no `osd` service names, and
  `ceph osd safe-to-destroy` does not pass for it
- When the operator runs `bootwright destroy --undeclared --kind
  StorageCluster --name ceph-stretch`
- Then Bootwright does not run `ceph orch osd rm --replace` for that OSD
- Given a leaving Ceph host whose `ceph osd safe-to-destroy` does not pass
  within the time of the leave step
- When the operator repeats the command
- Then the step fails with `apply.step-failed`, and Bootwright runs no
  `ceph orch host rm` and does not remove the Machine

### CEPH-S23 Adding the dashboard sign-on to a built cluster

Proves: CEPH-95, CEPH-151, CEPH-50, CEPH-51, CEPH-52, CEPH-96.

- Given `ceph-stretch` is `done` with a `mgmt-gateway` service and no
  `spec.config.dashboard.oidc`
- When the operator adds the `oidc` block, sets `enable_auth: true` in the
  `mgmt-gateway` document and runs `bootwright apply`
- Then the plan shows an update of `StorageCluster/ceph-stretch` and of no
  other object
- And Bootwright applies the `mgmt-gateway` service again, deploys
  `oauth2-proxy`, runs `ceph dashboard sso enable oauth2` after both are ready
  and records the sign-on after its readiness proof
- Given instead that the controller stopped after `oauth2-proxy` was deployed
- When the operator runs `bootwright apply` again
- Then Bootwright applies the same sign-on again and records it
- Given instead that the same change also adds a Ceph host
- Then the plan blocks `StorageCluster/ceph-stretch` with
  `apply.immutable-field-changed` and nothing runs on a Ceph host

### CEPH-S24 A change that a built cluster cannot take

Proves: CEPH-52, CEPH-96, CEPH-150.

- Given `ceph-stretch` is `done`
- When the operator changes the labels of a Ceph host, its
  `spec.ssh.user`, a service document or another field of CEPH-96
  and runs `bootwright apply`
- Then the plan blocks `StorageCluster/ceph-stretch` with
  `apply.immutable-field-changed`, names each changed path, and nothing
  runs on a Ceph host
- Given instead that only the order of its hosts, labels or services, or the
  `hostname` of a provided host, changed
- Then the immutable digest of the cluster does not move
- Given instead that the `clientId` of its applied sign-on changed, or the
  sign-on was removed
- Then the plan blocks `StorageCluster/ceph-stretch` with
  `ceph.change-unsupported`, its note names `spec.config.dashboard.oidc`, and
  nothing runs on a Ceph host
- Given instead that only `spec.config.dashboard.oidc.suspended` changed
- Then the plan shows an update that suspends or resumes the sign-on
  (CEPH-S25)
