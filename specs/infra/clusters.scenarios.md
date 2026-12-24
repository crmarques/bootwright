# Clusters: scenarios

Rules: [clusters](clusters.md).

### CLUSTERS-S1 A new cluster that boots its members

Proves: CLUSTERS-6, CLUSTERS-7, CLUSTERS-8, CLUSTERS-9, CLUSTERS-10,
CLUSTERS-11.

- Given cluster `east` with the members `east-01`, `east-02` and `east-03` on
  provider `rack`, whose installer makes its login before a member starts
- When the operator runs `bootwright apply` and types the acceptance id
- Then the plan listed one `data-loss` effect per member with its disk
- And Bootwright records the install inputs and stores the login before the
  first member starts
- And the three members start in parallel from the same medium
- And after the last member is ready, Bootwright ejects the medium from each
  member, withdraws it and records the install `done`

### CLUSTERS-S2 A Machine in two clusters

Proves: CLUSTERS-1, CLUSTERS-2.

- Given `east-01` is a member of `east` and of `west`
- When the operator runs `bootwright validate`
- Then it refuses with `clusters.invalid` and names both clusters
- And it also refuses a Machine with `spec.os.clusterInstalled` that no cluster
  names, and `store` with such a Machine as a member

### CLUSTERS-S3 An endpoint with two sources

Proves: CLUSTERS-3, CLUSTERS-4.

- Given an endpoint of `east` that names a `LoadBalancer` and also declares an
  address
- When the operator runs `bootwright validate`
- Then it refuses with `clusters.invalid`
- And it also refuses a member whose FQDN equals the endpoint name of `west`
- When the declared address is removed
- Then the checks and the install inputs use the address of the `LoadBalancer`

### CLUSTERS-S4 A check fails before the first member starts

Proves: CLUSTERS-5.

- Given an endpoint name of `east` that also resolves to an old address, and
  another host that answers on an address that `west` itself will hold
- When the operator runs `bootwright apply`
- Then `east` is blocked with `clusters.not-ready` and `west` with
  `safety.foreign`, and none of their members starts
- And `store` continues
- And the same happens to `east` when its time server, registry or artifact
  server does not answer

### CLUSTERS-S5 The controller stops during an install

Proves: CLUSTERS-12, CLUSTERS-13.

- Given an install of `east` that is `unknown` after the controller stopped
- When the operator runs `bootwright apply`, and `east` answers with the
  recorded identity
- Then Bootwright waits for the same install, and starts no member again
- When no endpoint answers, and `east-03` is off while the others show this
  install
- Then Bootwright starts only `east-03`, from the same medium
- When a member shows something else
- Then only `east` is blocked with `safety.unknown-state`, with two ways out
- And in no case does Bootwright make new install inputs

### CLUSTERS-S6 An interrupted install that reached no member

Proves: CLUSTERS-12.

- Given an install of `east` that stopped before any member received it, with
  no medium offered
- When the operator runs `bootwright apply`
- Then Bootwright treats `east` as `absent` and installs it

### CLUSTERS-S7 The product reports a failed install

Proves: CLUSTERS-8, CLUSTERS-12.

- Given an install of `east` whose members started
- When the product reports that `east-02` failed a check
- Then the step is `failed` with `apply.step-failed`, that message and
  `east-02`
- And Bootwright ejects and withdraws the medium
- And the next `apply` starts no new install before `destroy` removed `east`

### CLUSTERS-S8 Another cluster answers

Proves: CLUSTERS-14, CLUSTERS-27.

- Given `east` is recorded, and its endpoint answers with another identity
- When the operator runs `bootwright apply`
- Then `east` is blocked with `safety.foreign` and nothing on it changes
- And the same happens to the external cluster `hub` when its new kubeconfig
  leads to a cluster with another `kube-system` UID

### CLUSTERS-S9 An unhealthy cluster with a newer release

Proves: CLUSTERS-15, CLUSTERS-16, CLUSTERS-17.

- Given `store` is `done`, a newer release was installed by a declared hop, and
  one member is down
- When the operator changes only the install release and runs
  `bootwright apply`
- Then Bootwright reports the member as unhealthy
- And it installs nothing, upgrades nothing and does not go back

### CLUSTERS-S10 Two hops

Proves: CLUSTERS-17, CLUSTERS-24.

- Given `store` with two declared hops, and its pool `StoragePool/data`
- When the first hop is interrupted and the operator runs `bootwright apply`
- Then Bootwright observes that hop and waits for it, without a second start
- And the second hop starts only after the first is complete
- And `StoragePool/data` waits for both hops

### CLUSTERS-S11 A member joins

Proves: CLUSTERS-18, CLUSTERS-19.

- Given a running `east` and a new member `east-04`
- When its Machine asks to join, and another machine asks with the same name
- Then Bootwright admits only the request that is bound to `east-04`, and
  reports the other one
- When `east-03`, which joined before, is missing from the list of `east`
- Then Bootwright does not join it again (`safety.unknown-state`)

### CLUSTERS-S12 A member leaves

Proves: CLUSTERS-20, CLUSTERS-21.

- Given a commit that removes `store-04` from `store`
- When the operator runs `bootwright apply`
- Then Bootwright removes nothing
- When the operator runs `destroy` for it and the safety check of the product
  does not pass
- Then it refuses with `destroy.leave-unsafe` before any change
- And when the drain fails later, the step fails with `apply.step-failed`, and
  the member and its Machine stay

### CLUSTERS-S13 The removal of a cluster

Proves: CLUSTERS-22, CLUSTERS-23, CLUSTERS-25.

- Given `store` with `StoragePool/data`, and disks that its product clears
- When the operator runs
  `bootwright destroy --kind StorageCluster --name store`
- Then the plan lists `store` with its identity, `StoragePool/data` and each of
  those disks, and no other disk
- And Bootwright runs the removal of the product once, and no removal of
  `StoragePool/data` alone
- And of a cluster whose installer wrote the systems of its members, each member
  is off and its medium is out before the step is `done`
- When `store-02` does not answer
- Then the step is `unknown` and the record of `store` stays
- And an object that joins `store` with another cluster refuses the removal
  with `destroy.in-use` until it is withdrawn

### CLUSTERS-S14 An existing Kubernetes cluster

Proves: CLUSTERS-26, CLUSTERS-28, CLUSTERS-29, CLUSTERS-30.

- Given the external cluster `hub`, a kubeconfig Secret, and the add-ons
  `storage` and `ingress` bound to it
- When the operator runs `bootwright apply`
- Then Bootwright proves the API, the identity and the login, and installs only
  the add-ons, in the same way as on `east`
- And a kubeconfig that starts a program is refused with
  `secrets.value-unfit`
- And a login without the rights of an administrator blocks with
  `clusters.not-ready`
- And `ingress`, which needs `appsDomain`, is refused with `clusters.invalid`
  when `hub` does not give it
- When the operator runs
  `bootwright destroy --kind KubernetesCluster --name hub`
- Then Bootwright refuses with `destroy.disposition-required` and names both
  runs, because they stay on a cluster that stays
- And after `--disposition remove` of both runs, the same command drops the
  record and leaves the cluster running

### CLUSTERS-S15 An existing cluster of a known product

Proves: CLUSTERS-26, CLUSTERS-31, OBJECTS-35, OBJECTS-36.

- Given the external cluster `hub` with `extension: demo-kube`, and two add-ons
  that ask for a `KubernetesCluster` with `extension: demo-kube`: `storage`, and
  `release` with the role `clusterRelease`
- When the operator runs `bootwright validate`
- Then `storage` fits, and `release` is refused with `bindings.invalid`, because
  others upgrade that cluster
- When the operator takes `release` away, and `kubeconfigRef` leads to a cluster
  of another product
- Then `apply` blocks `hub` with `clusters.wrong-product`, and nothing on that
  cluster changes
- And without `extension` in `hub`, `storage` is refused with
  `bindings.invalid`, and the operator can add it later without a removal

### CLUSTERS-S16 A cluster that is newer than the backup

Proves: CLUSTERS-32, STATE-57, SAFETY-9.

- Given a backup, a cluster `west` that a later `apply` installed, and a context
  that was restored from that backup, with its fencing file admitted
- When the operator previews `bootwright recovery activate --point <point-id>
  --dry-run`
- Then `west` is `unknown`, and the message names `bootwright secret set --of
  KubernetesCluster/west` with a saved kubeconfig before `forget`
- And no command offers to remove or to install `west`
- When the operator stores the kubeconfig and repeats the preview
- Then a `trust` effect offers to take `west` back, with its id and the operation
- And with the kubeconfig of another cluster it is `foreign`, and nothing on it
  changes
