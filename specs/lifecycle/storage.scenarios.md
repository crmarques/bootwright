# Storage: scenarios

Rules: [storage](storage.md).

### STATE-S32 The controller loses its caches

Proves: STATE-115.

- Given a finished `apply`, and an administrator who deletes `tools` and
  `catalog/trees`
- When the operator runs `bootwright apply`
- Then every object is `unchanged`, and what a step needs is there again with
  the same digest

### STATE-S33 Where the files of a context are

Proves: STATE-114, STATE-116, STATE-117, CORE-20.

- Given a context `lab` with a managed `DNSServer` on the controller and an
  add-on step whose id holds a slash
- When an `apply` ends
- Then every new file on the controller is in a place of the tree, or carries
  the owner mark of `lab`
- And the DNS server keeps its files in the `folder` of its request, below the
  hosted root, and not in the store
- And the folder of the step has one name without a slash
- When the operator runs `destroy --all` and `context delete`
- Then neither the store nor the hosted root holds a file of `lab`

### STATE-S34 The disk is almost full

Proves: STATE-118.

- Given 300 MiB free on the file system of the store
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `state.no-space` before any effect, and names the
  file system and what the caches and the logs use
