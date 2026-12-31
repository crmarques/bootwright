# A write to the cluster is refused, a wait ends too early, or a delete hits another object

- **Rules:** ADDONS-28, ADDONS-31, ADDONS-33, ADDONS-34, ADDONS-39, ADDONS-43
- **Source:** behaviour of `oc`, `kubectl` and the API, from the notes of the older code
  lines. How each point was found was not written down. "Seen" was seen on clusters.
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/cluster_objects_native.py`

## Whose object is it

- Only a recorded `uid` proves that an object is the one that was made. Labels,
  annotations and the name of a field manager can be written by anybody who may change
  the object. The uid of a dry run is another one.
- Server-side apply also changes an object that was there before. Only
  `409 AlreadyExists` after a plain create shows that it existed.

## Fields and their owners

- A server-side apply that changes a field of another manager gives `409`. The same
  value makes both of them owners.
- An operator that writes with an update becomes the owner of the field and never gets a
  conflict.
- A field that two managers own **stays** when only one of them drops it ([taking
  content over](../gitops/taking-content-over.md)).
- Client-side apply writes the whole object into an annotation. A large CRD then fails
  with `Too long` (256 KiB).
- `spec.taints` of a node is one list. An apply owns all of it, and it creates a node
  object that does not exist. Use a JSON patch with `test` instead.

## Errors that pass

- `resource mapping not found ... ensure CRDs are installed first`: the kind is not
  served yet. Right after `Established`, the three API servers can still differ.
- `failed calling webhook`: the webhook of cert-manager, MetalLB or NMState needs a
  moment after its Deployment is `Available`.
- `oc` writes warnings to stderr also when it succeeds. Read objects only from stdout.
- The API refuses a request of more than 3 MiB.

## Waiting

- A condition can be old. Compare `observedGeneration` with `metadata.generation`.
  `oc wait --for=condition` does it, `--for=jsonpath` does not, and many kinds have no
  such field.
- For a kind without it, compare a field of `status` with the wanted value, such as
  `installedCSV`.
- `oc wait` ends at once when the object does not exist, unless `--for=create`. With two or
  more that do not exist, that one ends at once too (seen). So wait for one after the other.
- A Job with `Failed=True` has also ended. Look which of the two it is.
- A condition can stand still while the operator works: a `StorageCluster` stayed
  `Available=False` for hours (seen).

## Deleting

- `oc delete <kind> <name>` can hit a new object with the old name.
  `oc delete --raw <path> -f -` with `preconditions.uid` cannot: another object gives
  `409 Precondition failed: UID in precondition ...`. `--raw` needs the path with the
  plural name.
- Read the reason from `Error from server (<Reason>)`, not from the message.
- `kubectl wait --for=delete` compares only the name.
- A namespace that does not go says why in `status.conditions`. Often an aggregated API
  does not answer.

## Labels of infra nodes

- A node cannot write `node-role.kubernetes.io/` labels itself. An administrator does
  it.
- The default router runs on nodes with the label `worker` and tolerates no taint for
  infra nodes. `NoSchedule` on every such node leaves the ingress without a place.
