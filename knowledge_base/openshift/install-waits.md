# An agent install waits for an hour, never starts or ends one node short

- **Rules:** OPENSHIFT-16, OPENSHIFT-27, OPENSHIFT-28, OPENSHIFT-30, OPENSHIFT-141,
  CLUSTERS-35
- **Source:** read in the sources of the installer and assisted-service (`main`); "seen"
  was seen on real clusters
- **Code on main-v3:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/containercluster_install_wait.py`

## The time limit is only in the command

- `agent wait-for bootstrap-complete` ends after 60 minutes, and no option changes that.
  The nodes go on. Start the same command again in the same folder. Seen: of two
  clusters behind one slow registry, one missed the hour. Nothing was broken.
- `install-complete` waits again up to 60 minutes for the bootstrap, 40 for
  `ClusterVersion` and 30 for stable operators.
- The lines `Cluster operator ...` at the end show the state at that time, not a
  failure.
- Exit codes: 3 install config, 4 infrastructure, 5 bootstrap, 6 install, 7 operators, 8
  interrupted.
- After the end, the API restarts some more times. One single read failed (seen), so
  read again for some minutes.
- A whole install took 60 to 90 minutes in a lab. No times of physical clusters were
  written down.

## It never starts

The install starts only when the number of `known` hosts **equals** the declared
members. One is missing: `Waiting for all hosts to be ready: N hosts expected`, for
ever. One too many: also never.

## It ends one node short

A host that is longer than one hour in "Joined" goes to `error`. The usual cause is a
slow registry. Then the last restart of the first member is left out, and the bootstrap
can "complete" with one member less. Look first for `has hosts in error` and
`updated status from ... to error`: another wait does not help then.

Other limits per host: writing the image 30 minutes, restart 40, configuring 60.

## The medium

- **Do not take the medium away before the install is complete.** The live system reads
  from it. Too early gave `SQUASHFS error` and `Agent Rest API never initialized`
  (seen).
- TCP 8090 on the first member is the API of the installer. An old system on the same
  address also answers on port 22, so prove that each machine is off before the start.
- A firmware that ignores "once" would start the medium again after the install. No code
  line solved this for physical machines.

## Tokens and certificates

- A new `agent create image` makes a new identity, and running members cannot be reached
  any more.
- The tokens in an image of the install do not expire (read). The 24 and 48 hours belong
  to `oc adm node-image create`, for a member that a person adds later. A node with such
  an old image shows `The authentication token has expired`.
- During the install the pending certificate requests are approved every 30 seconds.
  Later nobody does it.

## Where to look

In the host list of the installer: `requested_hostname`, `status`, `status_info`, and
`validations_info`, which is JSON text with an `id` and a `status` for each check.
`failure` is the one to read. The text can be empty. These forms were read in the
sources, not seen in an answer.
