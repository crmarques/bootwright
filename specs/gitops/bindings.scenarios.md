# Bindings: scenarios

Rules: [bindings](bindings.md). The scenarios of the input value rules are in
[packages](packages.scenarios.md).

### BINDINGS-S1 One binding on several clusters

Proves: BINDINGS-1, BINDINGS-2, BINDINGS-17.

- Given the `storage` binding that selects the roles `workload` and `hub`,
  with one `pool` override per cluster
- When the operator runs `bootwright apply`
- Then the plan has three add-on runs of `storage`: `east`, `west` and `hub`
- And the add-on run on `east` reads `pool: east-block`

### BINDINGS-S2 A new target joins

Proves: BINDINGS-1, BINDINGS-4.

- Given the `ingress` binding applied to `east` alone
- When the operator adds `west` to `names` and runs `bootwright apply`
- Then the plan has one new add-on run on `west`
- And the add-on run on `east` is skipped

### BINDINGS-S3 A target leaves the selection

Proves: BINDINGS-6.

- Given the `ingress` binding applied to `east` and `west`
- When the operator removes `west` from `names` and runs `bootwright apply`
- Then nothing changes on `west`
- And the plan reports the add-on run on `west` with
  `apply.undeclared-owned` and the `retain`, `detach` and `remove` choices

### BINDINGS-S4 A value that Git owns

Proves: BINDINGS-24, BINDINGS-25.

- Given `storage` applied through Git with `channel: stable-1`
- When the operator sets `channel: stable-2` and runs `bootwright apply`
- Then Bootwright writes nothing to `infra`
- And it gives one note per cluster that names the Git file with the value

### BINDINGS-S5 A value that a playbook reads

Proves: BINDINGS-26.

- Given `storage` applied
- When the operator changes the `pool` override of `east` and runs
  `bootwright apply`
- Then the plan evaluates the playbook step `details` on `east` again
- And the add-on runs on the other clusters are skipped

### BINDINGS-S6 A required capability that nothing delivers

Proves: BINDINGS-14.

- Given a binding of `git-service`, which requires `certManager`, on `west`,
  and an add-on that delivers `certManager` bound only to `hub`
- When the operator runs `bootwright validate`
- Then the command is refused with `bindings.not-delivered`, naming
  `certManager` and `west`
- And nothing changes

### BINDINGS-S7 An output of another binding

Proves: BINDINGS-11, BINDINGS-13.

- Given the `git-service` binding on `hub` that reads `blockStorageClass` from
  `storage`
- When the operator runs `bootwright apply` on an empty environment
- Then the `git-service` add-on run starts after the `storage` add-on run on
  `hub` is done
- And its `storageClass` input is the value that `storage` delivered

### BINDINGS-S8 Add-ons on machines before their cluster

Proves: BINDINGS-27, BINDINGS-28.

- Given a binding `tuning` on the Machines of `store`, one of them `provided`
- When the operator runs `bootwright apply` on an empty environment
- Then the add-on run on each installed Machine starts after its operating
  system is ready, and the one on the `provided` Machine as soon as
  Bootwright reaches it
- And the install of `store` starts after all these add-on runs are done

### BINDINGS-S9 A local prerequisite disappears

Proves: BINDINGS-19, BINDINGS-20.

- Given the `ingress` binding ordered after `storage` by
  `dependsOn.sameTargetRefs`
- When `storage` selects only `hub`, and `ingress` selects `east` and `west`
- Then `validate` refuses with `bindings.invalid` and names `east` and `west`
- And only an explicit `dependsOn.allTargetRefs` would wait for `hub`

### BINDINGS-S10 Standalone installation and later transfer

Proves: BINDINGS-30, BINDINGS-31, BINDINGS-32.

- Given a direct `ingress` binding on `east`
- When the operator applies twice without a Git server
- Then the first apply verifies the installed content, and the second verifies
  the recorded objects without another installation
- When the operator replaces `direct` with `gitOps` and the first sync fails
- Then the transfer stays pending and no second writer starts

### BINDINGS-S11 A prerequisite has no owner

Proves: BINDINGS-33.

- Given `git-service` with a literal database host and no entry for it in
  `externalServices`
- When the operator runs `bootwright validate`
- Then it refuses with `bindings.invalid` and names the missing owner

### BINDINGS-S12 A shared value changes after publication

Proves: BINDINGS-24, BINDINGS-25, BINDINGS-26, BINDINGS-31.

- Given one plain input that a seeded Kubernetes step and a playbook read
- And an operator edited its value in the layer after publication
- When a binding override changes the input for one target
- Then the plan shows the winning override and a live playbook change for that
  target
- And it names the Git-owned path and keeps the edit

### PACKAGES-S8 Two sites select one address range

Proves: PACKAGES-7, PACKAGES-69.

- Given the targets `east` and `west` of one binding, and a range on the LAN
  of `east`
- When a second override gives that range to `west`, on its isolated LAN
- Then validation names `west` and refuses the range that it cannot reach

### PACKAGES-S9 A service is unavailable before Git exists

Proves: PACKAGES-41, PACKAGES-42.

- Given the add-on `git-service` with a database that the operator supplies
- When validation passes but the consumer cannot log in to the database
- Then Bootwright blocks the dependent installation and reports the service
  and its recovery owner, without a credential

### PACKAGES-S10 An unsupported chart selection

Proves: PACKAGES-45.

- Given `git-service`, whose chart lists its supported `chartVersion` values
  in an `enum`
- When a binding selects a version outside that list
- Then validation names the target and `chartVersion` before any change

### PACKAGES-S11 A shared fabric

Proves: PACKAGES-47.

- Given `east` and `west` on one physical network with different reserved
  addresses
- When the operator runs `bootwright validate`
- Then both bindings are accepted
- And a missing segment, a second tag, a reused IPAM subnet or a namespace
  selector that admits every project is refused with `bindings.invalid`

### PACKAGES-S14 Address pools on a secondary network

Proves: PACKAGES-53, PACKAGES-59, PACKAGES-7.

- Given the `ingress` binding on `east` with the pool `services` in its
  machine network, and the pool `data` in the Network `data-east`, limited to
  the interface `br-data`
- When the operator runs `bootwright validate`
- Then validation accepts both pools
- And it refuses `data` without `interfaces`, or with a range in another
  Network or one that holds a node address, a virtual IP or a range of
  another pool
- And it refuses an interface that carries the default route of a node
- And a pool that lists no interface advertises on every interface
