# Secrets: scenarios

Rules: [secrets](secrets.md). Scenarios of a changed value are in
[rotation](rotation.scenarios.md).

### SECRETS-S1 The first apply makes the certificates

Proves: SECRETS-1, SECRETS-12, SECRETS-15, SECRETS-17, SECRETS-27.

- Given `internal-ca`, `internal-ca-bundle` and `git-tls` declared with
  `generate`, and no value in the keyring
- When the operator runs `bootwright apply`
- Then the plan lists the three values that it generates, `internal-ca`
  first
- And `git-tls` holds a certificate for `git.example.test` with `ca.crt`
  equal to the certificate of `internal-ca`
- And `internal-ca-bundle` holds that same certificate
- And no plan line, log line or record holds a value

### SECRETS-S2 A pull secret that nobody set

Proves: SECRETS-28.

- Given `pull-secret` of type `dockerConfigJson` with no value
- When the operator runs `bootwright apply`
- Then Bootwright refuses before any change with `secrets.value-missing`
- And `next` names
  `bootwright secret set --name pull-secret --from-file <file>`

### SECRETS-S4 A token near its end

Proves: SECRETS-29, SECRETS-31, SECRETS-32.

- Given the `GitServer` `git` recorded an expiry date for the writer that is
  20 days away
- When the operator runs `bootwright apply`
- Then the plan shows `secrets.expires-soon` for the writer
- Given the date has passed
- When the operator runs `bootwright apply`
- Then each object whose step needs the writer is blocked with
  `secrets.expired`, and the other objects continue

### SECRETS-S5 An authority given to a binding

Proves: SECRETS-20.

- Given a binding whose input `trustBundle` names `internal-ca`
- When the operator runs `bootwright validate`
- Then Bootwright refuses with `secrets.invalid`, and the message names
  `internal-ca-bundle` as the Secret to use

### SECRETS-S7 Deleting a value in use

Proves: SECRETS-56.

- Given the record of the `git-service` add-on run names a version of
  `git-root-password`
- When the operator runs
  `bootwright secret delete --name git-root-password`
- Then Bootwright refuses with `destroy.in-use` and names the add-on run

### SECRETS-S10 Trust bootstrap without a Git copy

Proves: SECRETS-1, SECRETS-4, SECRETS-61, SECRETS-75, PACKAGES-5, PACKAGES-6.

- Given an engine step that runs only on the controller and reads the pinned
  CA certificate
- When the CA rotates and the content is staged for Git again
- Then staging has no reader of the keyring, and gives the same commits as
  before the rotation
- Given a template that can go to Git and requests a Secret input
- Then Bootwright refuses it, also when the delivery is direct
- Given a rendered Kubernetes `Secret`
- Then Bootwright refuses it, also under an administrative grant

### SECRETS-S11 The keyring cannot be opened

Proves: SECRETS-26.

- Given the keyring key file of the context is not readable after a disk fault
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `secrets.keyring-unreadable` before any change
- And the action names the key file, its permissions and the disk before a
  restore from backup

### SECRETS-S13 One key under two Secret names

Proves: SECRETS-9, SECRETS-70.

- Given the Machines `store-01` and `store-02` name `store-01-key` and
  `store-02-key`, the cluster `east` names `node-key` as the login key of its
  members, and an operator imported one key into all three Secrets with
  `secret set`
- When the operator runs `bootwright validate`
- Then validation passes, because the names differ
- When the operator runs `bootwright apply --dry-run`
- Then Bootwright refuses with `secrets.invalid`, names both Machines and the
  cluster with their roles, and builds no plan
- When the operator gives `node-key` a key of its own
- Then the same command shows the plan, although both Machines have one key
- Given instead the clusters `east` and `west` in one Environment, whose
  Secrets `node-key-a` and `node-key-b` hold one key
- Then `bootwright apply --dry-run` refuses with `secrets.invalid` and names
  both clusters and both Secrets

### SECRETS-S14 A sudo policy that logs input

Proves: SECRETS-55.

- Given the host's sudo policy sets `log_input` for the operator's account
- When the operator runs `sudo bootwright machine enroll --name east-01
  --ssh-ask-password` or `sudo bootwright secret set --name git-tls`
  with the value on standard input
- Then Bootwright refuses with `secrets.input-logged` before it prompts or
  reads, and nothing reaches the sudo I/O log
- And `sudo bootwright secret reveal --name git-tls --part tls.key` still
  prints the part, because the policy logs no output
- Given a policy that sets neither input nor output logging
- When the operator runs the same commands
- Then Bootwright prompts, reads and reveals as without `sudo`

### SECRETS-S16 A Machine playbook requests a login

Proves: SECRETS-6, SECRETS-28, SECRETS-55, SECRETS-76, SECRETS-77, SECRETS-78,
PACKAGES-19.

- Given two Machine playbooks that bind the same empty operator Secret with
  `onMissing: prompt`
- When both observers request that login during an interactive apply
- Then Bootwright asks once, repeats each observation with the login and
  leaves no stored value or Secret receipt
- And a later invocation asks again only if an observer still needs the login
  or a step still to run may request it (SECRETS-73)
- And without a terminal it blocks before it acts
- And a pinned value satisfies the request without a prompt

### SECRETS-S17 A late step needs a login during a long apply

Proves: SECRETS-73, SECRETS-6, SECRETS-79, SECRETS-80.

- Given an apply whose first step boots a Machine for minutes and whose
  last step, an add-on on that Machine, binds the empty operator Secret
  `repo-login` with `onMissing: prompt`
- And the preview cannot observe the last step until the Machine is ready,
  so its decision waits for a planned input
- When the operator runs `bootwright apply --yes` at a terminal
- Then before the first step acts Bootwright lists `Secret/repo-login` with the
  step that may request it and asks for its username and password once
- And when the last step's observer requests the login, the answer is used
  without a prompt
- Given instead that two steps bind the same Secret, Bootwright asks once
- Given instead no terminal, the apply refuses with
  `secrets.interaction-required` naming the Secret before any change
- Given instead that the observer reports the typed login as refused, only
  that step blocks with `secrets.login-refused` and names
  `operation resume`, which asks again

### SECRETS-S18 A new value while an operation is unfinished

Proves: SECRETS-71, SECRETS-82, SECRETS-83.

- Given an unfinished operation that pinned version `v1` of `controller-login`,
  the access login of the hardware controller of `east-01`, and `v1` of the
  token `git-owner-token`
- When the operator stores a new version of `controller-login`
- Then `secret set` accepts it, keeps `v1` and changes no pin
- And `operation resume` presents the new version only after the accepted
  rebind of APPLY-26
- When the operator stores a new version of `git-owner-token`
- Then `secret set` accepts it too and keeps `v1`
- And the next `apply` uses both new versions, and `operation resume` keeps
  `v1` of the token
