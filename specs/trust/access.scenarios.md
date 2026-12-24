# Access: scenarios

Rules: [access](access.md).

### ACCESS-S1 A shell on a machine

Proves: ACCESS-1, ACCESS-3, ACCESS-6.

- Given the Machine `store-01`, installed by Bootwright, with a trusted host
  key
- When the operator runs `bootwright machine rsh --name store-01`
- Then Bootwright opens the shell with the lifecycle login
- And no credential is printed, and the key file is gone after the session

### ACCESS-S2 One command on many machines

Proves: ACCESS-10, ACCESS-11, ACCESS-12, ACCESS-13.

- Given seven Machines with the label `role: store`
- When the operator runs `bootwright machine exec -l role=store --sudo --
  systemctl is-active sshd.service`
- Then each Machine receives
  `/usr/bin/sudo -n -- systemctl is-active sshd.service`
- And Bootwright connects to the seven Machines in parallel
- And every output line starts with the Machine name
- And the exit status is the highest of the seven

### ACCESS-S3 Enrolling a provided Machine

Proves: ACCESS-18, ACCESS-19, ACCESS-20, ACCESS-21, ACCESS-53, ACCESS-54.

- Given a `provided` Machine whose host key was recorded with `machine trust`,
  and whose login declares `privilege: sudo`
- When the operator runs `bootwright machine enroll` with `--ssh-user` and
  `--ssh-id-file` of an existing account
- Then Bootwright creates the lifecycle account, its public key and its
  `sudo` rule
- And it opens a session with the new login to prove it
- And it stores no part of the given credential

- Given a verified lifecycle login on one Machine and a missing one on another
- When the operator confirms the enrollment of both
- Then only the second gets administrator access and a fresh login check
- And a repeat after success needs no administrator credential

- Given two provided Machines, selected by label or by name
- When one lacks a trusted host key
- Then neither enrollment starts
- When both keys are trusted but only one lifecycle login succeeds
- Then Bootwright reports both results and fails the command

### ACCESS-S4 The cluster client

Proves: ACCESS-26, ACCESS-27, ACCESS-28, ACCESS-61.

- Given `east` is installed and its kubeconfig is in the keyring
- When the operator runs `bootwright cluster client --name east -- get nodes`
- Then the first client that the implementation lists runs, in the version of
  the cluster, with a private kubeconfig that is removed when it ends
- And `bootwright cluster client --name east -- get nodes --server
  https://192.0.2.1` is refused before the kubeconfig is read
- And `bootwright cluster client --name store -- get nodes` is refused with
  `access.not-applicable`, because its extension lists no client

### ACCESS-S5 A delegated command that a grant allows

Proves: ACCESS-35, ACCESS-42, ACCESS-47, ACCESS-48.

- Given the grant `store-diagnostics` and a caller in the group
  `platform-support` that `sudo` admits only to the delegated entry
- When the caller runs `bootwright machine exec --context prod
  --name store-01 -- /usr/bin/uptime`
- Then Bootwright admits the command and runs it with no terminal
- And the admission is logged with the caller and the grant

### ACCESS-S6 A delegated command that no grant allows

Proves: ACCESS-41, ACCESS-43.

- Given the same caller
- When the caller runs `bootwright machine exec --context prod
  --name store-01,east-01 -- /usr/bin/uptime`
- Then Bootwright denies the whole command and names `east-01`
- And no credential is lent and no session opens

### ACCESS-S7 A host key that is not trusted

Proves: ACCESS-6, ACCESS-7.

- Given a Machine with no recorded host key
- When the operator runs a session command on it
- Then Bootwright blocks the Machine with `trust.host-key-not-trusted` before
  it offers a credential
- And the host-key trust of the context is unchanged

### ACCESS-S8 A bad policy

Proves: ACCESS-32, ACCESS-33.

- Given an active policy and a new file that names the Machine `store-09`,
  which `blueprint` does not declare
- When the administrator runs `bootwright access set --from-file sessions.yaml`
- Then Bootwright refuses and the active policy stays as it was

### ACCESS-S9 An unapplied label expands a selector

Proves: ACCESS-41, ACCESS-42.

- Given a grant for Machines with `role: store` and an applied Machine without
  that label
- And the local `blueprint` commit adds the label
- When a delegated caller requests access to that Machine
- Then Bootwright denies the command before it lends a credential
- And a later admission checks the selected commit and the applied membership
  again

### ACCESS-S10 A controller under a FIPS crypto policy

Proves: ACCESS-50.

- Given a controller whose crypto policy admits only ECDSA and SHA-2 RSA
  signatures, and AES ciphers with NIST curve key exchange
- And the Machine `store-01` with a trusted RSA host key
- When the operator runs `bootwright machine rsh --name store-01`
- Then the client receives the policy's ciphers, key exchange, MACs and
  minimum RSA size, with `HostKeyAlgorithms=rsa-sha2-512,rsa-sha2-256`
- Given the Machine `store-02` with a trusted Ed25519 host key
- When the operator runs `bootwright machine rsh --name store-02`
- Then Bootwright refuses with `access.host-key-excluded`, names
  `ssh-ed25519`, and opens no connection

### ACCESS-S11 A Machine that restarts sshd or leaves the network

Proves: ACCESS-51.

- Given an Ansible step on the Machine `store-01`
- When its sshd restarts and refuses the next connect once
- Then the client connects again on its next attempt and the step continues
- And no task runs twice
- When the Machine stops answering in the middle of a task
- Then the connection ends after about 45 seconds, before the step deadline

### ACCESS-S12 Credentials of the administrator

Proves: ACCESS-4, ACCESS-59.

- Given an enrollment with only `--name`
- Then the administrator is the invoking operator, and the new login is the
  declared lifecycle account
- And for a login that is not root, Enter at the sudo prompt reuses the SSH
  password, and a typed password is used instead
- When a key and `--sudo-ask-password` are given and the sudo password is empty
- Then the command stops
- When a prompt is interrupted
- Then the command stops before any administrator access to a Machine
- When the lifecycle key is missing
- Then the message names the Machine and the key before any prompt, and gives
  no guidance for a Kubernetes client

### ACCESS-S13 Setup on a difficult machine

Proves: ACCESS-20, ACCESS-55, ACCESS-56, ACCESS-57.

- Given `sudo` that needs a terminal
- Then the administrator check runs with one, and a privilege failure is told
  from a failed account lookup
- Given an administrator without a home and with a working `sudo`
- Then the login warning is tolerated, and modules are staged in private
  directories under `/var/tmp`
- And a staging failure is reported as that stage, before any account change
- Given `sudo` limited to root and no support for file ACLs
- Then the missing key is installed as the lifecycle user
- And a repeat keeps other keys and adds no duplicate
- And links, unsafe permissions and restricted duplicates are refused
- When the final login fails
- Then the message names that check and the command reports no success

### ACCESS-S14 A key that opens more than one Machine

Proves: ACCESS-63, ACCESS-64.

- Given `east-01` and `east-02` with one key in two Secrets, `east-03` with a key
  of its own, and a binding that runs an add-on that the build does not ship on
  `east-01`
- When the operator runs `bootwright apply --dry-run`
- Then the `trust` effect names `east-01` as the target, and `east-02` as a Machine
  that the lent key opens too
- And it does not name `east-03`
- When `east-02` gets a key of its own, but its old key is not removed yet
- Then the plan still names `east-02`
- Given instead a `provided` Machine whose `access.ssh` names another Secret with
  the key of `east-01`
- Then the plan names it too
