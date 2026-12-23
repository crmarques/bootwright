# An agent install waits for an hour, never starts or ends one node short

What `openshift-install agent wait-for` waits on, when the installation starts
and what stalls it. The limits Bootwright derives are
[OPENSHIFT-62](../../specs/base/openshift.md#the-install) and the unknown-outcome
rules are [OPENSHIFT-30 to OPENSHIFT-33](../../specs/base/openshift.md#an-install-with-an-unknown-outcome).
Facts come from the installer and assisted-service sources, read at main, and
are no version rule. The code is
[`containercluster_install_wait.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/containercluster_install_wait.py).

## The wait windows

- `wait-for bootstrap-complete` has a compiled 60-minute window polled every 2
  seconds. `install-complete` repeats it, then waits for ClusterVersion (40
  minutes) and 30 minutes of operator stability. The installer has no timeout
  flags.
- A bootstrap that does not finish ends with `bootstrap process timed out: context
  deadline exceeded` and exit code 5. A host validation that never passes shows
  as repeated warnings, then that same timeout, not as an early failure.
- Exit codes: 3 install config, 4 infrastructure, 5 bootstrap, 6 install,
  7 operator stability, 8 interrupt.
- Both waits are stateless and re-runnable against the original asset directory,
  so an interrupted wait repeats.
- Host and cluster problems are logged as warnings. Only `cancelled` and a cluster
  ready for more than a minute abort early. `error` and
  `installing-pending-user-action` log once and the wait continues. `Cannot access
  Rendezvous Host` appears after two minutes with neither API reachable.

## When the installation starts

- It starts only when the count of `known` hosts equals masters plus arbiters plus
  workers, with a `!=` comparison every 10 seconds. More booted hosts than
  replicas never match, and one node that never registers keeps the wait at
  `Waiting for all hosts to be ready: N hosts expected`.
- An omitted `compute` section means three expected workers.
- Workers that never join leave the ingress unavailable and the cluster
  incomplete.

## Stranded hosts

- A host in `error` stops the installation. Recovery excludes the rendezvous host's
  final pivot, so it keeps the bootstrap control plane and bootstrap can complete
  one node short. The usual trigger is a "Joined" stage past one hour from slow
  release-payload pulls. The per-stage host timers are writing image 30 minutes,
  rebooting 40, configuring 60, joined 60 and waiting for the control plane 60.
- Clusters with no dependency between them install together (no installation holds
  a global key). A slow host may strand in "Joined"; the default OperatorHub
  catalogs may also pull index images from the internet during the final wait, so
  it is not automatically a release-pull problem.

## Certificate requests and tokens

- During installation the assisted-installer controller approves every pending CSR
  every 30 seconds until all hosts join. Nothing approves later CSRs, which is why
  a worker join approves its own ([OPENSHIFT-40](../../specs/base/openshift.md#adding-a-worker)).
- Install-flow agent ISO tokens do not expire. The day-2 `oc adm node-image` flow
  mints tokens valid 48 hours in `openshift-config/agent-auth-token`, refreshed in
  the last 24 hours, which invalidates earlier node images.

## Diagnosing a failed wait

Assisted-service host records model a one-element cluster with a `hosts` array:
`requested_hostname`, JSON text in `inventory` whose `hostname` can differ, `status`,
`status_info` and JSON text in `validations_info`, whose categories list entries
with `id` and `status` (`failure` selects what a diagnosis reports). Empty or
malformed validation text leaves the host's status visible. These shapes are
modeled, not captured from a live service. A fake that echoes what the consumer
expects hides a mismatch, so compare any new fixture with a captured response.
