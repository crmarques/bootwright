# OpenShift install and nodes: scenarios

Rules: [OpenShift install and nodes](install.md).

### OPENSHIFT-S1 The install of a bare-metal cluster

Proves: OPENSHIFT-1, OPENSHIFT-11, OPENSHIFT-16, OPENSHIFT-22, OPENSHIFT-23,
OPENSHIFT-27, OPENSHIFT-34.

- Given `ocp-east` with three physical nodes, FIPS mode and release 4.22.22
- When the operator runs `bootwright apply` and types the acceptance id
- Then Bootwright builds the image with the installer of 4.22.22, in FIPS mode
- And it stores the administrator kubeconfig before the first boot
- And it proves the DNS names and the free virtual IPs before the boot
- And it records the install `done` only when `ClusterVersion` is `Completed`
  at 4.22.22
- And it then puts the node labels and taints on the nodes

### OPENSHIFT-S3 A virtual IP is already in use

Proves: OPENSHIFT-23.

- Given another host answers on `192.0.2.74`, a virtual IP of `ocp-east`
- When the operator runs `bootwright apply`
- Then `ocp-east` is blocked with `safety.foreign` before any node boots
- And `ocp-west` and the other clusters continue

### OPENSHIFT-S70 An undeclared disk beside an overwrite root

Proves: OPENSHIFT-87.

- Given a node with an overwrite root and a Linux report that shows another
  fixed local disk that no Machine field declares
- When the operator runs `bootwright apply`
- Then Bootwright refuses the install with `machines.disk-ambiguous` and names
  the disk
- And an operating system install of a Machine that is no node, on the same
  hardware, ignores that disk

### OPENSHIFT-S24 A physical cluster larger than one boot round

Proves: OPENSHIFT-62.

- Given clusters of 3, 6 and 12 physical nodes, and a cluster of 6 guests
- When Bootwright plans and runs the install
- Then the boot budget covers 1, 2 and 3 rounds of the physical allowance, and
  the 6 guests need less than the 6 servers
- And a run that borrows a width of 2 for the 6 servers gets 3 rounds and a
  longer limit
- And the step ceiling of the plan is never below the limit of that run

### OPENSHIFT-S28 A single-node cluster on a guest with a data disk

Proves: OPENSHIFT-62, OPENSHIFT-66.

- Given a `clusterInstalled` guest on the controller, whose provider takes
  media as a file and whose profile declares a data disk
- When Bootwright builds the install
- Then the root-device hint of the node is `deviceName: /dev/vda`
- And the image of the node is pushed through the provider, not fetched from an
  artifact server
- And the boot budget takes the allowance of that provider

### OPENSHIFT-S2 The controller stops in the middle of an install

Proves: OPENSHIFT-18, OPENSHIFT-21, OPENSHIFT-30.

- Given an install of `hub-east` whose step is `unknown` after a controller
  restart
- When the operator runs `bootwright apply` again
- Then Bootwright reads the cluster with the stored kubeconfig, and the cluster
  id matches
- And it restores the work folder of the installer from the keyring into a
  temporary folder
- And it waits for completion again, without a new image and without a boot

### OPENSHIFT-S23 The installer rewrote its kubeconfig before an interruption

Proves: OPENSHIFT-30.

- Given an install of `hub-east` that the controller lost after the completion
  wait rewrote `auth/kubeconfig`
- When the operator runs `bootwright apply` again
- Then Bootwright finds the same client certificate, key and API server as in
  the stored kubeconfig
- And it resumes the install
- When the work folder holds a kubeconfig with another client certificate
- Then Bootwright blocks `hub-east` with `safety.unknown-state`

### OPENSHIFT-S22 The installer reports a failed install

Proves: OPENSHIFT-15, OPENSHIFT-28, OPENSHIFT-33, OPENSHIFT-45, OPENSHIFT-91.

- Given an install of `hub-west` whose nodes booted its image
- When `agent wait-for` reports a host in error
- Then Bootwright ejects the image from each node and deletes the published
  image
- And the next `apply` blocks `hub-west` and names the way out of OPENSHIFT-33
- And `destroy --kind KubernetesCluster --name hub-west` then asks for the
  acceptance id and no confirmation of consumers, powers off the nodes after
  it proves the workers stopped, and records the cluster `removed`

### OPENSHIFT-S6 Another cluster answers

Proves: CLUSTERS-14.

- Given `ocp-east` is recorded, and its API answers with another cluster id
- When the operator runs `bootwright apply`
- Then Bootwright reports `ocp-east` as `foreign` and changes nothing on it

### OPENSHIFT-S4 A worker joins a running cluster

Proves: OPENSHIFT-39, OPENSHIFT-40, OPENSHIFT-41, OPENSHIFT-42, OPENSHIFT-54,
OPENSHIFT-123.

- Given a running `hub-east`, and a new node `worker-04` with a declared Machine
- When the operator runs `bootwright apply`
- Then Bootwright adds the node with `oc adm node-image create`
- And it approves only verified requests from that Machine, and leaves an
  unrelated request that claims the same node name pending
- And it puts the declared labels on `worker-04`
- And a second new node starts its join only when that of `worker-04` is
  recorded

### OPENSHIFT-S13 A join whose key nobody confirmed

Proves: OPENSHIFT-14, OPENSHIFT-52, OPENSHIFT-53, OPENSHIFT-124, OPENSHIFT-125,
DATAFLOW-5.

- Given a running `hub-east` and a new physical worker that the operator booted
  from its `join` image
- When the client CSR arrives
- Then Bootwright leaves it pending, records the `join` step `waiting`, and the
  next plan shows the confirmation `node-key-seen` with the digest of that key
- And it has published the image to no artifact server and generated no second
  image
- When another CSR with another key takes its place before the operator accepts
- Then the acceptance is void, and the plan shows the new digest
- When the operator compared the digest with the console and accepted the plan
- Then Bootwright approves the client CSR and deletes the image
- And it approves the serving CSR of that same node without a further question

### OPENSHIFT-S80 The image of a join is too old

Proves: OPENSHIFT-52, OPENSHIFT-131, OPENSHIFT-133, ARCHITECTURE-14.

- Given a `join` of a physical worker whose image works until Friday 10:00, as
  the message beside its path says
- When the operator runs `bootwright apply` on Thursday, before the worker
  booted
- Then the step keeps the same image
- When the operator runs `bootwright apply` on Friday at 11:00, and the cluster
  has no client CSR of the worker
- Then Bootwright deletes the old image, makes a new one within the same attempt
  and shows its path and its end
- And when that `apply` is cut after the deletion, the next one makes the image
- Given instead that a client CSR of the worker waits for its confirmation, also
  one that came on Friday at 10:30
- Then Bootwright makes no new image, and goes on with that CSR

### OPENSHIFT-S8 The drain of a leaving worker fails

Proves: OPENSHIFT-43.

- Given a running `hub-east`, and a pod on `worker-03` that blocks its eviction
- When the operator runs
  `bootwright destroy --kind Machine --name hub-east-worker-03`
- Then the drain of `worker-03` with `oc adm drain` fails
- And Bootwright reports `apply.step-failed` with the message of the drain
- And it deletes no node and does not remove the Machine

### OPENSHIFT-S7 The removal of a cluster

Proves: OPENSHIFT-45, OPENSHIFT-46.

- Given an installed `hub-west`
- When the operator runs
  `bootwright destroy --kind KubernetesCluster --name hub-west` and types the
  acceptance id
- Then Bootwright removes the add-on runs of `hub-west` first
- And it powers off the six node Machines and ejects their media
- And it erases no disk

### OPENSHIFT-S21 The removal of an interrupted install

Proves: OPENSHIFT-15, OPENSHIFT-33, OPENSHIFT-45, OPENSHIFT-46, OPENSHIFT-91.

- Given an install of `hub-west` that stays `unknown` after the controller
  stopped, with its image published and inserted on two powered nodes
- And the stop of its attempt is admitted (SAFETY-56)
- When the operator runs
  `bootwright destroy --kind KubernetesCluster --name hub-west` and types the
  acceptance id
- Then Bootwright powers off the two nodes that the install recorded at its boot
- And it ejects this install's media from each node
- And it deletes the published image and the work folder of the installer, and
  proves both absent
- And it records `KubernetesCluster/hub-west` `removed` and erases no disk
- And the next `apply` installs `hub-west` again

### OPENSHIFT-S29 The removal of an install that never booted a node

Proves: OPENSHIFT-45, OPENSHIFT-46, OPENSHIFT-67, OPENSHIFT-68, OPENSHIFT-91.

- Given an install of the physical `ocp-east` that published its image and
  failed before it saved the cluster access, so its attempt saved no boot
  intent, and the RAM-only Linux inventory of its three Machines expired
- When the operator runs
  `bootwright destroy --name KubernetesCluster/ocp-east --dry-run`
- Then the preview plans the removal of `ocp-east` and reads none of its
  Machines: no call to a hardware controller, no inventory boot and no disk
  effect
- When the operator types the acceptance id
- Then Bootwright deletes the published image and the work folder, proves both
  absent, records `KubernetesCluster/ocp-east` `removed`, and powers no node off
  or on
- And a work folder whose receipt names other install inputs blocks the removal
  with `openshift.install-inputs-mismatch`
- And a work folder with a receipt that cannot be read whole, or with the boot
  mark or an insert record of the installation, blocks the removal with
  `openshift.install-may-have-booted`, deletes nothing, and names
  `forget --name KubernetesCluster/ocp-east --dry-run` for after the nodes are
  powered off and their media ejected
- And `apply` blocks the same work folder with the same codes instead of
  starting the install again
- And the same holds for `hub-east`, whose nodes are guests on another cluster:
  the removal reads no guest and no host cluster
- And an install that saved a boot intent is removed with the root disks that
  the boot intent recorded, without a fresh Linux inventory

### OPENSHIFT-S81 A controller without nmstatectl

Proves: OPENSHIFT-129.

- Given a controller on which the package `nmstate` is not installed
- When the operator runs `bootwright apply` for a new OpenShift cluster
- Then Bootwright prepares the package before it builds the boot image, and the
  installer checks the network of each node
