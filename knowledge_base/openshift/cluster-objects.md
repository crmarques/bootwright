# An object is not proven ours, or a delete removes the wrong one

- **Rules:** PACKAGES-57, OPENSHIFT-34, OPENSHIFT-36
- **Source:** behaviour of `oc`, `kubectl` and the API recorded with the code on
  main; how each point was found was not written down
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/cluster_objects_native.py`,
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/containercluster_node_placement.py`

## Proving "ours"

- Only a recorded `uid` proves that an object is the one that was created. Take
  `uid` and `resourceVersion` from a real response. A dry-run uid "will likely
  be different".
- `metadata.managedFields` holds a free-string `manager` with no authenticated
  user, and anyone who may patch the object can reset it (a non-apply write of
  one empty entry does). Labels and annotations can be forged too. A stronger
  proof joins the uid, a creation time not before the recorded one, the mark
  and `operation: Apply` for the manager.
- A server-side apply on an existing object updates it. A `POST` on an existing
  object returns 409 `AlreadyExists`, the reliable sign that it was there.
- A `PUT` or a non-apply patch never conflicts. An operator that updates a field
  becomes its owner, and the next apply of another value returns 409.
- Client-side apply stores the whole object in `last-applied-configuration`. A
  large CRD fails with `Too long` at the annotation limit of 256 KiB.
- An apply of a custom resource before its CRD is served fails on the client:
  `resource mapping not found ... ensure CRDs are installed first`. A dry run
  fails the same way. `kubectl` caches discovery for six hours, but a mapping
  miss reads it again. Right after `Established`, the three API servers can
  lag: retry that error a few times.

## Deleting with a precondition

- `DeleteOptions.preconditions` takes `uid` and `resourceVersion`. A mismatch
  returns 409 `Precondition failed: UID in precondition ...`.
- `oc delete <kind> <name>` has no flag for it and can remove an object that
  replaced the recorded one.
- `oc delete --raw <path> -f -` sends standard input as the DELETE body, from
  `kubectl` 4.18 on. `--raw` refuses `--output`, a URL file and more than one
  file. It needs a URL path: read the plural name from discovery
  (`oc get --raw /api/v1`, `/apis/<group>/<version>`).
- Read `NotFound` and `Conflict` from the line `Error from server (<Reason>)`,
  never from the message.
- The wait inside `kubectl delete` compares uids. `kubectl wait --for=delete`
  and `state: absent` waits match by name only.
- A terminating namespace says why in `status.conditions`. An unavailable
  aggregated APIService keeps it terminating. Nobody has to remove a finalizer
  to report it.
- To delete an operator leaves its CRDs and custom resources.

## Placing a label or a taint

- A kubelet cannot write `node-role.kubernetes.io/` labels or taints
  (NodeRestriction). An administrator writes them through the API.
- `NodeSpec.Taints` is an atomic list. A server-side apply that sets it owns the
  whole list, and an apply creates the node object when it is absent. So use a
  JSON patch whose `test` operations pin the uid and the label map.
- With compute nodes present, the default router is placed by the `worker` label
  and tolerates no infra taint. `NoSchedule` on every compute node leaves
  ingress with no place. Infra nodes install through the worker pool and keep
  that label.

## Waits and stale conditions

- `oc wait --for=condition` ignores a condition whose `observedGeneration` is
  behind `metadata.generation`. It trusts a condition that reports none (an OLM
  CSV, many custom resources). `--for=jsonpath` never checks it.
- A kind without `observedGeneration` has one safe reading: a status field that
  holds a value from the spec, such as `installedCSV` equal to the subscribed
  CSV.
- `oc wait` exits 1 at once on NotFound unless `--for=create`, waits 30 seconds
  by default, and in 4.20 to 4.22 cannot repeat `--for`.
- A `kubernetes.core` wait on a Job is satisfied by `Failed=True`, so a failed
  Job reads as done.
- A condition can freeze while its operator works: a Data Foundation
  StorageCluster kept `Available=False` for hours while other conditions moved.
- The API server rejects a request body over 3 MiB.
- `oc` prints errors to stderr and exits 1. Warnings go to stderr on success
  too, so read objects from stdout only.
