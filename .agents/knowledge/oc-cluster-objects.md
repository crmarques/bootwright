# An object is not proven ours, or a delete removes the wrong one

What `oc` and the Kubernetes API do when Bootwright creates, proves, waits on and
deletes a cluster object. The code is
[`cluster_objects_native.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/cluster_objects_native.py);
the rules are the [package steps and checks](../../specs/gitops/packages.md#checks-and-approve)
and [ownership proof](../../specs/gitops/packages.md#ownership-proof).

## Proving "ours"

- Only a recorded `uid` proves an object is the one Bootwright created. Take the
  `uid` and `resourceVersion` from a real, non-dry-run response. A dry-run uid
  "will likely be different".
- `metadata.managedFields` carries a free-string `manager` with no authenticated
  user, and anyone who may patch the object can reset it (a non-apply write of one
  empty entry does). A manager entry proves only that some write used the name.
  Labels and annotations are forgeable too. The stronger conjunction is the uid, a
  creation time not earlier than the recorded one, the marker, and `operation:
  Apply` for the manager.
- A server-side apply over an existing object updates it. A `POST` create over an
  existing object returns 409 `AlreadyExists`, the reliable "it was already there"
  signal.
- An update (`PUT` and non-apply patches) never conflicts. An operator that updates
  a field becomes its owner, and the next apply of another value returns 409.
  Client-side apply stores the whole object in `last-applied-configuration`, so a
  large CRD fails with `Too long` at the 256 KiB annotation cap.
- An apply of a custom resource before its CRD is served fails client-side:
  `resource mapping not found ... ensure CRDs are installed first`. A dry run fails
  the same way. `kubectl` caches discovery for six hours, but a mapping miss
  rediscovers live. Right after `Established`, the three API servers can lag, so
  retry that exact error a bounded number of times.

## Deleting with a precondition

- `DeleteOptions.preconditions` carries `uid` and `resourceVersion`. A mismatch
  returns 409 `Precondition failed: UID in precondition ...`. `oc delete` has no
  flag for it. A plain `oc delete <kind> <name>` can remove an object that replaced
  the one a receipt names.
- `oc delete --raw <path> -f -` sends standard input as the DELETE body. `kubectl`'s
  `rawhttp` does this in release 4.18 and later. `--raw` refuses `--output`, a URL
  file and more than one file, and needs a URL path, not a kind: read the plural from
  the served discovery document (`oc get --raw /api/v1`, `/apis/<group>/<version>`).
  Read `NotFound` and `Conflict` by the `Error from server (<Reason>)` line, never by
  message. A release whose vendored `kubectl` lacks this path must refuse the online
  removal rather than delete without the precondition
  ([`cluster_objects_native.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/cluster_objects_native.py),
  `delete` with `DeleteOptions`).
- The wait inside `kubectl delete` is uid-aware. A standalone `kubectl wait
  --for=delete` and `state: absent` waits match by name only.
- A terminating namespace publishes its reason in `status.conditions`, and an
  unavailable aggregated APIService keeps it terminating. Reporting needs no
  finalizer removal. Deleting an operator leaves its CRDs and custom resources.

## Placing a label or a taint

Node role labels (`node-role.kubernetes.io/`) and taints cannot be written by a
kubelet (NodeRestriction), so an administrator writes them through the API.
`NodeSpec.Taints` is an atomic list, so a server-side apply that sets it owns the
whole list, and an apply creates the node object when it is absent. A pinned JSON
patch is used instead: its `test` operations pin the uid and the label map and fail
the whole patch on a difference
([`containercluster_node_placement.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/containercluster_node_placement.py)).
With compute nodes present the default router is placed by the `worker` label and
tolerates no infra taint, so tainting every compute node `NoSchedule` leaves ingress
unschedulable. Infra nodes install through the worker pool and keep that label.

## Waits and stale conditions

- `oc wait --for=condition` ignores a condition whose `observedGeneration` is behind
  `metadata.generation`, and trusts a condition when the object reports none (an OLM
  CSV and many custom resources). `--for=jsonpath` never checks it. A kind without
  `observedGeneration` has one stale-proof reading: a status field that embeds a
  spec-derived value, such as `installedCSV` equal to the subscribed CSV.
- It exits 1 at once on NotFound unless `--for=create`, defaults to 30 seconds, and
  `oc` 4.20 to 4.22 cannot repeat `--for`.
- A `kubernetes.core` wait on a Job is satisfied by `Failed=True`, so a failed Job
  reads as done.
- A status condition can freeze while its operator keeps working: a StorageCluster
  `Available=False` stayed unevaluated for hours while other conditions heartbeated
  ([PACKAGES-S13](../../specs/gitops/packages.md#packages-s13-a-stale-condition)).
- The API server rejects a request body over 3 MiB. Errors print on stderr and exit
  1, and warnings print there too on success, so read standard output for objects.
