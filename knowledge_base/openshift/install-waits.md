# An agent install waits for an hour, never starts or ends one node short

- **Rules:** OPENSHIFT-27, OPENSHIFT-28, OPENSHIFT-30, OPENSHIFT-40,
  OPENSHIFT-62
- **Source:** read in the installer and assisted-service sources (main, no
  version rule)
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/containercluster_install_wait.py`

## The wait windows

- `agent wait-for bootstrap-complete` has a compiled 60-minute window, polled
  every 2 seconds. The installer has no timeout flags.
- `install-complete` repeats that window, then waits for `ClusterVersion`
  (40 minutes) and for 30 minutes of operator stability.
- A bootstrap that does not finish ends with `bootstrap process timed out:
  context deadline exceeded`. A host validation that never passes shows as
  repeated warnings and then this timeout, not as an early failure.
- Exit codes: 3 install config, 4 infrastructure, 5 bootstrap, 6 install,
  7 operator stability, 8 interrupt.
- Both waits keep no state. Run them again on the original asset directory.
- Host and cluster problems are warnings. Only `cancelled`, and a cluster that
  was ready for more than a minute, end the wait early. `error` and
  `installing-pending-user-action` are logged once and the wait goes on.
  `Cannot access Rendezvous Host` appears after two minutes with neither API
  reachable.

## When the installation starts

- It starts only when the number of `known` hosts equals masters plus arbiters
  plus workers, compared with `!=` every 10 seconds. More booted hosts than
  replicas never match.
- One node that never registers keeps the wait at `Waiting for all hosts to be
  ready: N hosts expected`.
- An omitted `compute` section means three expected workers.
- Workers that never join leave the ingress unavailable and the cluster
  incomplete.

## Stranded hosts

- A host in `error` stops the installation. Recovery leaves out the last pivot
  of the rendezvous host, so it keeps the bootstrap control plane. Bootstrap
  can then complete one node short.
- The usual trigger is a host in "Joined" for more than one hour, because
  release payload pulls are slow.
- Host timers per stage: writing image 30 minutes, rebooting 40, configuring
  60, joined 60, waiting for the control plane 60.
- During the final wait the default OperatorHub catalogs can pull index images
  from the internet. So a slow end is not always a release pull problem.

## Certificate requests and tokens

- During the installation the assisted-installer controller approves every
  pending CSR every 30 seconds until all hosts join. Nothing approves later
  CSRs, so who adds a worker approves them.
- Agent ISO tokens of the install flow do not expire.
- `oc adm node-image` mints tokens that are valid for 48 hours, in
  `openshift-config/agent-auth-token`. An image made while more than 24 hours
  are left gets the same token, and so ends with the earlier one. Later the
  tokens are renewed. An earlier image still works until its own token ends: the
  service that checks it runs on the joining node, with the public key from the
  image (`authconfig.go`, `ignition.go` and `assisted-service.env.template` of
  the installer, `main` and `release-4.22`; the check itself was not read, and
  nothing was tried). The end is the claim `exp` of `agentAuthToken`; the
  annotation `expiresAt` is only for people. A node with an expired image says
  `The authentication token has expired` on its console and asks for a new one
  (OPENSHIFT-131, OPENSHIFT-133).

## Where to look after a failed wait

The host records of assisted-service sit in a `hosts` array of the cluster:

- `requested_hostname`, `status`, `status_info`;
- `inventory`: JSON text, whose `hostname` can differ;
- `validations_info`: JSON text with categories of entries, each with `id` and
  `status`. `failure` is the one to read.

The validation text can be empty or broken; `status` stays readable. These
shapes come from the sources, not from a response of a live service.
