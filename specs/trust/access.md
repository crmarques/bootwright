# Access

- **Area:** `access` (rules `ACCESS-n`, codes `access.*`)
- **Owns:** Machine and cluster sessions, lifecycle enrollment and delegated access
  through `SessionAccessPolicy`
- **Related:** [trust](trust.md), [secrets](secrets.md),
  [machines](../base/machines.md), [commands](../cli/commands.md)

## Model

The session commands are `machine rsh`, `machine exec`, `machine cp`,
`cluster rsh`, `cluster exec`, `cluster oc` and `cluster kubectl`. Two kinds
of caller use them:

- The operator: an account that may run Bootwright on the controller. It
  needs no grant.
- Another local account of the controller. It reaches `machine rsh`,
  `machine exec`, `cluster rsh` and `cluster exec` only through the delegated
  entry, and only with a grant of the `SessionAccessPolicy`. The
  administrator of the controller host sets that policy.

| Command | What it does | Vendor tool |
| --- | --- | --- |
| `machine rsh`, `machine exec` | A shell, or one command on many Machines. | The OpenSSH client. |
| `machine cp` | Copies files from the controller to Machines. | OpenSSH file transfer (`sftp`). |
| `machine enroll` | Sets up the lifecycle login on a `provided` Machine. | The OpenSSH client; `sudo` and `visudo` on the Machine. |
| `cluster rsh`, `cluster exec` | The same as `machine rsh` and `machine exec`, on a node. | The OpenSSH client. |
| `cluster oc`, `cluster kubectl` | Runs the cluster's client with Bootwright's identity. | `oc` or `kubectl` of the cluster's version. |
| `access set`, `access show`, `access delete` | Manage the `SessionAccessPolicy` of a context. | `sudo` and the controller's name service (NSS). |

A node is a member Machine of a cluster. The identities:

- On a Machine: its lifecycle login, an account with a key pair from a
  declared `sshKeyPair` Secret.
- On a member Machine of an OpenShift cluster that declares no login: the
  account `core` with the cluster's node SSH key.
- On an OpenShift cluster: its administrator kubeconfig, a produced value in
  the keyring.

```yaml
# not in the example: a policy is a file given to `access set`, not an input file
apiVersion: bootwright.io/v1alpha1
kind: SessionAccessPolicy
metadata:
  name: cloud-platform

spec:
  grants:
    - name: ceph-diagnostics
      subjects:
        - group: platform-support
        - user: analyst@example.test
      targets:
        - kind: Machine
          selector:
            matchLabels:
              role: ceph
      remoteUser: lifecycle
      exec:
        commands:
          - - "/usr/bin/uptime"

          - - "/usr/bin/systemctl"
            - "is-active"
            - "chronyd.service"

    - name: east-node-shell
      subjects:
        - group: platform-oncall
      targets:
        - kind: Machine
          names:
            - ocp-east-01
      remoteUser: core
      rsh: {}
```

`access set`, `access show` and `access delete` act on the policy of the
command's context ([cli](../cli/cli.md)). `metadata.name` does not choose the
context.

## Rules

### Connecting

- **ACCESS-1** When a caller runs a session command, Bootwright MUST open the
  connection or start the client itself, and MUST NOT print a descriptor, a
  command line or a credential for the caller to use.
- **ACCESS-2** Where `--ssh-user` or `--ssh-id-file` is given, Bootwright MUST
  use it for that one command and MUST NOT record it.
- **ACCESS-3** Bootwright MUST connect to a Machine with its lifecycle login,
  or, for a member of an OpenShift cluster that declares no login, with the
  account `core` and the cluster's node SSH key.
- **ACCESS-4** If the login or the administrator kubeconfig does not exist
  yet, Bootwright MUST refuse the command before any connection.
  Name the affected target and access requirement when known. Give
  remedies for the attempted operation only. Distinguish an unavailable
  lifecycle key from a supplied SSH key. Reserve kubeconfig guidance for
  operations that use a Kubernetes client.
- **ACCESS-5** If Bootwright cannot obtain the client of the cluster's
  version, it MUST end the command before any connection with
  `trust.content-unavailable` ([trust](trust.md)).
- **ACCESS-6** If a Machine fails the host-key check of [trust](trust.md),
  Bootwright MUST block it with `trust.host-key-not-trusted` before it offers
  a credential.
- **ACCESS-7** Bootwright MUST NOT record or replace a host key in any command
  of this file.
- **ACCESS-8** Bootwright MUST open every SSH connection with only the
  context's host-key trust and the credential of the command, and MUST NOT
  use a system or personal SSH configuration, an SSH agent or forwarding.
  The one exception is the crypto policy of ACCESS-50.
- **ACCESS-9** If `--name` names no declared object, or a selector matches no
  Machine, Bootwright MUST refuse the command before any connection, with
  `cli.unknown-object` or `cli.empty-selection` of [cli](../cli/cli.md).
- **ACCESS-50** Every SSH connection that Bootwright opens from the
  controller MUST carry the controller's system crypto policy for the
  OpenSSH client. Bootwright MUST pass its algorithm and key-size
  directives explicitly. It MUST pin only the host-key signature
  algorithms that are both in the trusted key's set and admitted by the
  policy. If none remains, Bootwright MUST refuse with
  `access.host-key-excluded` before any connection, naming the key type.
  It MUST NOT offer the SHA-1 `ssh-rsa` signature unless the policy admits
  it. If the policy file is unreadable, is not a root-owned regular file
  that only root may write, or holds any line other than such a directive,
  Bootwright MUST refuse with `access.crypto-policy-invalid`.
- **ACCESS-51** Bootwright MUST repeat a refused or timed-out TCP connect
  of an SSH connection, up to three attempts in total. It MUST end a
  connection whose peer stops answering for about 45 seconds. It MUST NOT
  let Ansible repeat an SSH command.

The policy is the file that `/etc/ssh/ssh_config` reaches through the
crypto-policies include, `/etc/crypto-policies/back-ends/openssh.config`.
An isolated client skips that include, so ACCESS-50 reads the file itself
and passes `Ciphers`, `MACs`, `KexAlgorithms`, `GSSAPIKexAlgorithms`,
`PubkeyAcceptedAlgorithms`, `HostbasedAcceptedAlgorithms`,
`CASignatureAlgorithms`, `RequiredRSASize` and `RekeyLimit` as client
options. The first value of a directive wins, as in `ssh_config(5)`.
crypto-policies writes no `HostKeyAlgorithms` for the client and states its
signature set as `PubkeyAcceptedAlgorithms`, so that list narrows the
pinned key when `HostKeyAlgorithms` is absent. With no policy file,
OpenSSH's defaults apply, and they exclude SHA-1 `ssh-rsa`. A
controller under the FIPS policy therefore refuses a trusted Ed25519 key
before any connection. The Ceph cluster's own tunnel admits the same
directives on its placement host, and the sessions that cephadm opens
between Ceph hosts carry them too (CEPH-91 and CEPH-92 of
[ceph](../base/ceph.md)). An installed cluster gains them in place at its
next apply (CEPH-94).

OpenSSH's `ConnectionAttempts` repeats only the TCP connect and sends no
command twice, so ACCESS-51 uses it, with a keepalive every 15 seconds
that gives up after three unanswered probes. Ansible's own SSH retries
stay at zero, because a retry resends a module that is not idempotent. A
sshd restart or a network reapply on the Machine then costs a retry, not
the step.

A private key or a kubeconfig reaches the client as [secrets](secrets.md)
requires. The output of a session belongs to the remote command, so
[cli](../cli/cli.md) refuses `-o json` and `-o yaml` on every session command
except `machine cp`.
A session command pins the head commit of the `blueprint` copy for its
duration. Delegated sessions also require the evidence of ACCESS-42.
`machine cp` and `machine enroll` change a Machine and therefore
[hold it](../lifecycle/safety.md). Other session commands take no hold.

### Commands on Machines

- **ACCESS-10** Bootwright MUST pass the words after `--` of `machine exec`
  and `cluster exec` as one argument vector that reaches the remote command
  unchanged.
- **ACCESS-11** Where `--sudo` is given, Bootwright MUST prefix the vector
  with `/usr/bin/sudo -n --`.
- **ACCESS-12** When an `exec` command selects several Machines, Bootwright
  MUST connect in parallel within the [command limit](../cli/commands.md#parallelism),
  with each output line prefixed by
  the name of its Machine.
- **ACCESS-13** When a session of `machine rsh`, `machine exec`, `cluster rsh`
  or `cluster exec` ends, Bootwright MUST exit with the remote exit status, or
  with the highest status of all Machines when there are several.

The OpenSSH transport uses a fixed remote dispatcher. It reads a
NUL-delimited argument count and words, checks the trailing marker and
executes the vector without evaluating a word as shell code. The remote
host needs Bash with `mapfile -d`. An operator who needs shell evaluation
names it explicitly, for example `-- sh -c '...'`. A `sudo` rule that asks for a password refuses, because
there is no terminal.

### Copying files

- **ACCESS-14** Bootwright MUST refuse a `machine cp` source that holds
  anything other than regular files and directories.
- **ACCESS-15** If a destination file exists and `--overwrite` is not given,
  Bootwright MUST refuse before it writes on any Machine.
- **ACCESS-16** Bootwright MUST make each copied file appear under its final
  name only when it is complete.
- **ACCESS-17** If a connection ends after some files reached their final
  names, Bootwright MUST report that Machine as `unknown` and MUST NOT remove
  what it copied.

A copy goes one way, from the controller to the Machines. The current
controller accepts a regular file or a directory tree up to 32 MiB in
total. Give the absolute destination path itself, including the filename
for a single file. Its parent must exist. The server must support the
OpenSSH hard-link extension for exclusive publication and the POSIX
rename extension for overwrite. After `unknown`,
the operator reads the destination before repeating the copy.

### Enrolling a provided Machine

- **ACCESS-18** `machine enroll` MUST take either distinct comma-separated
  names or a Machine label selector. Before prompting or connecting,
  verify the full nonempty selection, including provided OS, SSH access,
  trusted host keys and lifecycle keys. Show every selected account and
  host fingerprint. Prompt once per requested administrator credential
  for the whole selection. Run independent enrollments under
  `--parallelism`, verify each login separately and report each outcome
  in name-list order or sorted by name for selectors. Fail the command if
  any login fails. Keep successful enrollments on other machines.
  Show per-machine progress and elapsed time in text. Return stage
  durations in milliseconds with structured results.
- **ACCESS-19** After confirmation, check the pinned lifecycle login and
  its declared privilege before prompting for administrator credentials.
  Skip administrator access for verified logins. Only an unavailable login
  or missing privilege on a trusted machine permits setup. Never use a
  failed trust check or timeout as permission to change an account.
  During setup Bootwright MUST create only the
  missing parts of the declared lifecycle login: the account, its public key
  and, where `privilege` is `sudo`, passwordless `sudo` for that account.
- **ACCESS-20** Bootwright MUST prove the new login by opening a session with
  it before `machine enroll` reports success. On failure distinguish
  initial SSH access, account setup, privilege checks and final login
  verification using fixed messages. Before any change, require a successful
  administrator command and a single effective UID proof of zero. A terminal
  notice must neither invalidate nor substitute for the proof. Never print
  remote output. Enrollment MUST work without a writable administrator
  home directory. Use private temporary directories for remote modules.
  A later staging or account lookup failure must identify that stage even
  when Ansible reports the target as unreachable. Stage key installation
  through the verified administrator. Access the lifecycle home only as
  its owner, without sharing staged modules between logins. Refuse unsafe
  paths or conflicting key restrictions. Distinguish account identity,
  home, SSH directory and key file failures without exposing key contents.
- **ACCESS-21** Bootwright MUST NOT store the credential that the operator
  gives for `machine enroll`. Use the pinned runtime for the SSH password
  helper. Default the existing administrator to the verified invoking
  operator before local elevation. Prompt for SSH and, unless the remote
  login is root, sudo. Key authentication defaults to noninteractive sudo.
  When both passwords are requested, state at the sudo prompt that empty
  input reuses the SSH password for this enrollment only. Use any nonempty
  response verbatim. With `--sudo-ask-password=false`, skip the sudo prompt
  and supply no sudo password. Require a terminal for prompts, skip them
  on preview and stop on interruption or an empty required password.
  `--yes` confirms enrollment only.
  Report input failures separately from remote access failures. Support
  a remote terminal for password-protected administrator sudo.
  An administrator SSH connection may be reused only by that machine's
  enrollment in this invocation. Use a private socket, close it on all exits
  and limit idle lifetime. Use pipelining when no sudo password is required.
  The final lifecycle proof MUST use an independent connection.
- **ACCESS-22** Bootwright MUST NOT change any account on the Machine other
  than the lifecycle account.

When a provided Machine fails its lifecycle login check, identify the
SSH or privilege check and suggest an enrollment preview. Skip dependent
playbook probes on that target until access works. Keep unrelated checks
running. Applying the blueprint never enrolls a provided Machine implicitly.

Override the administrator with `--ssh-user`. Use `--ssh-id-file` for a
supplied key or `--ssh-ask-password=false` for the lifecycle key. Set
`--sudo-ask-password` to prompt with a key or `--sudo-ask-password=false`
for passwordless sudo. Trust the host key first (ACCESS-6). `destroy` leaves a `provided`
Machine and its account as it found them ([safety](../lifecycle/safety.md)).

### Clusters

- **ACCESS-23** When `--node` is given, Bootwright MUST select the member
  Machine whose name equals each value, or else the one whose FQDN equals it.
- **ACCESS-24** If a `--node` value matches no member or several members,
  Bootwright MUST refuse the command before any connection.
- **ACCESS-25** When `--node` is omitted, Bootwright MUST use the cephadm
  administrator host of a Ceph cluster, or the first member Machine in
  ascending order of name of an OpenShift cluster.
- **ACCESS-26** When `cluster oc` or `cluster kubectl` runs, Bootwright MUST
  start the client of the cluster's version with the administrator kubeconfig
  and with no kubeconfig, proxy, plugin or configuration from the caller's
  environment.
- **ACCESS-27** If the arguments after `--` name a credential or an endpoint,
  or start with `login`, `logout`, `config` or `plugin`, Bootwright MUST
  refuse with `cli.usage` before it reads a credential.
- **ACCESS-28** Bootwright MUST refuse `cluster oc` and `cluster kubectl` for
  a cluster that is not an OpenShift cluster.

The client owns standard input, standard output and the exit status. ACCESS-27
refuses `--kubeconfig`, `--context`, `--cluster`, `--user`, `--server`,
`--token`, `--username`, `--password`, `--client-certificate`, `--client-key`,
`--certificate-authority`, `--insecure-skip-tls-verify`, `--tls-server-name`,
`--proxy-url` and `--cache-dir`. Day-two work inside a cluster belongs to Git.

### The policy

Administrators can use `access check --user <user> --kind Machine
--name <name> --action rsh` or `--action exec -- <command>`. The check
evaluates the account, group membership, installed policy, applied target
identity and configured login using the session admission rules. It
neither opens a session nor returns credentials. The actual invocation
must pass fresh checks, including sudo authorization.

- **ACCESS-29** Bootwright MUST read a `SessionAccessPolicy` only from the
  policy store of the controller host, and MUST NOT put it in a context
  backup.
- **ACCESS-30** Bootwright MUST refuse `access set`, `access delete`, and
  `access show` outside the delegated entry, for an account that is not an
  administrator of the controller host.
- **ACCESS-31** When `access set` runs, Bootwright MUST record the id of the
  command's context with the policy.
- **ACCESS-32** When `access set` runs, Bootwright MUST refuse a document that
  breaks the schema, a subject that does not resolve, a target name that the
  head of the context's `blueprint` copy does not declare, or a grant whose
  `names` name a Machine with `spec.access.local`.
- **ACCESS-33** Bootwright MUST replace the active policy in one step, and
  MUST NOT change it when `access set` refuses.
- **ACCESS-34** While no policy is installed, the policy has no grant, or its
  recorded context id differs from the id of the context, Bootwright MUST
  deny every delegated session that starts, and MUST NOT end a session that
  is already open.

`access set --dry-run` checks the document in the same way, writes nothing,
and prints each grant with its subjects and its expanded Machines.
`access show` prints the installed document as it is and expands nothing, so
a stale target cannot break it. `access delete` asks once, and succeeds when
no policy exists.

The [delegated entry](../../internal/cli/delegate.go) resolves the caller
through the verified sudo parent. It checks every selected Machine before
opening a connection. The controller compares the effective request with
the recorded request and reads labels from the applied commit. The same
grant and target must match both revisions. An unverified dependency,
changed membership or missing record denies access. Audit records contain
the caller, command, decision, Machine and matching grant when available.
Remote arguments, credentials and session output stay out of the log.

The controller stores each policy in `/var/lib/bootwright/policies/<context-id>.yaml`
with mode `0600`. Context deletion removes it. A replacement controller
requires its own policy installation.

### Delegated sessions

An administrator admits a group with a `sudo` rule such as this one, written
with `visudo`. The path of the executable is an example.

```
%platform-support ALL=(root) /usr/local/bin/bootwright __bootwright_delegate *
```

- **ACCESS-35** When the caller of a session command or of `access show` is
  not an account that may run Bootwright on the controller, Bootwright MUST
  run the command again as `sudo -n <executable> __bootwright_delegate
  <command line>`, and MUST NOT open the session itself.
- **ACCESS-36** If a delegated command does not name `--context`, Bootwright
  MUST refuse it with `cli.usage`.
- **ACCESS-37** Bootwright MUST admit only `machine exec`, `machine rsh`,
  `cluster exec`, `cluster rsh` and `access show` through the delegated
  entry.
- **ACCESS-38** Bootwright MUST refuse a delegated session to a Machine with
  `spec.access.local`.
- **ACCESS-39** Bootwright MUST take the caller's account from the identity
  that `sudo` reports, and MUST NOT take it from a flag or a variable.
- **ACCESS-40** Bootwright MUST resolve every subject of every grant again at
  every admission, and MUST NOT reuse an earlier answer.
- **ACCESS-41** Bootwright MUST deny the whole delegated command, before it
  lends a credential or opens a session, when the policy cannot be read, a
  subject cannot be resolved, a target of a matching grant is not declared,
  or any Machine of the command has no matching grant.
- **ACCESS-42** Bootwright MUST admit a delegated session only when one
  grant matches the caller, Machine, remote account and operation. Check
  the same target against both the pinned `blueprint` and the effective
  request in the [target record](../lifecycle/state.md). Verify identity,
  matching labels and membership at admission. Missing or conflicting
  evidence cannot authorize access.
- **ACCESS-43** When it denies a command, Bootwright MUST name the Machine,
  the remote account or the command that no grant of the caller matched.
- **ACCESS-44** Bootwright MUST offer only the login of ACCESS-3 in a
  delegated session.
- **ACCESS-45** If a delegated command carries `--ssh-user`, `--ssh-id-file`
  or `--ssh-ask-password`, Bootwright MUST refuse it with `cli.usage` before
  it lends a credential.
- **ACCESS-46** Bootwright MUST turn off the escape character in every
  delegated session.
- **ACCESS-47** Bootwright MUST run a delegated `exec` with no terminal and a
  closed standard input.
- **ACCESS-48** Bootwright MUST log each admission and each denial with the
  caller, the grant, the Machine and the operation, and MUST NOT log the
  output of the session.
- **ACCESS-49** When `access show` comes through the delegated entry,
  Bootwright MUST print only the grants whose subjects match the caller.

For `exec`, the operation is the whole argument vector with its `sudo`
prefix: it matches a granted vector word for word and in order. A cluster
target stands for the member Machines of that cluster at the admission. A
delegated session never records a host key, so an administrator runs
`machine trust` first. A label change in `blueprint` can narrow a grant
immediately. It can expand access only once applied. The delegated entry
is hidden from help and completion ([cli](../cli/cli.md)).

`machine rsh`, `machine exec`, `cluster rsh`, `cluster exec`, `cluster oc` and
`cluster kubectl` exit with the remote status, and with 255 when Bootwright
refuses them; `machine cp` uses the exit codes of [output](../cli/output.md).

## Scenarios

### ACCESS-S1 A shell on a Ceph machine

Proves: ACCESS-1, ACCESS-3, ACCESS-6.

- Given the Machine `ceph-dc1-01`, installed by Bootwright, with a trusted
  host key
- When the operator runs `bootwright machine rsh --name ceph-dc1-01`
- Then Bootwright opens the shell with the lifecycle login
- And no credential is printed, and the key file is gone after the session

### ACCESS-S2 One command on all Ceph machines

Proves: ACCESS-10, ACCESS-11, ACCESS-12, ACCESS-13.

- Given seven Machines with the label `role: ceph`
- When the operator runs
  `bootwright machine exec -l role=ceph --sudo -- systemctl is-active chronyd.service`
- Then each Machine receives `/usr/bin/sudo -n -- systemctl is-active chronyd.service`
- And Bootwright connects to the seven Machines in parallel
- And every output line starts with the Machine name
- And the exit status is the highest of the seven

### ACCESS-S3 Enrolling a provided Machine

Proves: ACCESS-18, ACCESS-19, ACCESS-20, ACCESS-21.

- Given a verified lifecycle login on one machine and a missing login on another
- When the operator confirms enrollment for both
- Then only the second receives administrator access and a fresh login check
- And retry after success requires no administrator credentials

- Given two provided machines selected by label or by name
- When one lacks a trusted host key
- Then neither enrollment starts
- When both keys are trusted but only one lifecycle login succeeds
- Then Bootwright reports both results and fails the command

- Given a `provided` Machine whose host key the operator recorded with
  `machine trust`, and whose login declares `privilege: sudo`
- When the operator runs `bootwright machine enroll` with `--ssh-user` and
  `--ssh-id-file` of an existing account
- Then Bootwright creates the lifecycle account, its public key and its
  `sudo` rule
- And it opens a session with the new login to prove it
- And it stores no part of the given credential
- With only `--name`, the existing account is the invoking operator and
  the new login remains the declared lifecycle account
- For a non-root password login, pressing Enter at the sudo prompt reuses
  the SSH password. Typing a password supplies that value instead
- With a key and `--sudo-ask-password`, reject an empty sudo password
- If a prompt is interrupted, stop before contacting the Machine
- If sudo requires a terminal, perform the administrator check with one
  and distinguish a privilege failure from a failed account lookup
- With a missing administrator home and a working sudo login, tolerate
  the login warning and stage modules in private directories under
  `/var/tmp`. If staging fails, report that step before account changes
- With sudo limited to root and no file ACL support, install the missing
  key as the lifecycle user. A retry preserves other keys and adds no
  duplicate. Refuse links, unsafe permissions and restricted duplicates
- If the final login fails, identify that check and withhold success
- If the lifecycle key is missing, identify the Machine and key requirement
  before prompting. Give no Kubernetes client recovery instructions

### ACCESS-S4 The cluster client

Proves: ACCESS-26, ACCESS-27.

- Given `ocp-east` is installed and its kubeconfig is in the keyring
- When the operator runs `bootwright cluster oc --name ocp-east -- get nodes`
- Then the client of version `4.22.22` runs with a private kubeconfig that is
  removed when it ends
- And `bootwright cluster oc --name ocp-east -- get nodes --server https://192.0.2.1`
  is refused before the kubeconfig is read

### ACCESS-S5 A delegated command that a grant allows

Proves: ACCESS-35, ACCESS-42, ACCESS-47, ACCESS-48.

- Given the grant `ceph-diagnostics` and a caller in the group
  `platform-support` that `sudo` admits only to the delegated entry
- When the caller runs `bootwright machine exec --context cloud-platform
  --name ceph-dc1-01 -- /usr/bin/uptime`
- Then Bootwright admits the command and runs it with no terminal
- And the admission is logged with the caller and the grant

### ACCESS-S6 A delegated command that no grant allows

Proves: ACCESS-41, ACCESS-43.

- Given the same caller
- When the caller runs `bootwright machine exec --context cloud-platform
  --name ceph-dc1-01,ocp-east-01 -- /usr/bin/uptime`
- Then Bootwright denies the whole command and names `ocp-east-01`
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

- Given an active policy and a new file that names the Machine `ceph-dc9-01`,
  which `blueprint` does not declare
- When the administrator runs `bootwright access set --from-file sessions.yaml`
- Then Bootwright refuses and the active policy stays as it was

### ACCESS-S9 An unapplied label expands a selector

Proves: ACCESS-41, ACCESS-42.

- Given a grant for Machines with `role: ceph` and an applied Machine without that label
- And the local `blueprint` commit adds the label
- When a delegated caller requests access to that Machine
- Then Bootwright denies the command before lending a credential
- And a later admission checks both the selected commit and applied membership again

### ACCESS-S10 A controller under a FIPS crypto policy

Proves: ACCESS-50.

- Given a controller whose crypto policy admits only ECDSA and SHA-2 RSA
  signatures, and AES ciphers with NIST curve key exchange
- And the Machine `ceph-dc1-01` with a trusted RSA host key
- When the operator runs `bootwright machine rsh --name ceph-dc1-01`
- Then the client receives the policy's ciphers, key exchange, MACs and
  minimum RSA size, with `HostKeyAlgorithms=rsa-sha2-512,rsa-sha2-256`
- Given the Machine `ceph-dc1-02` with a trusted Ed25519 host key
- When the operator runs `bootwright machine rsh --name ceph-dc1-02`
- Then Bootwright refuses with `access.host-key-excluded`, names
  `ssh-ed25519`, and opens no connection

### ACCESS-S11 A Machine that restarts sshd or drops off the network

Proves: ACCESS-51.

- Given an Ansible step on the Machine `ceph-dc1-01`
- When its sshd restarts and refuses the next connect once
- Then the client connects again on its next attempt and the step continues
- And no task runs twice
- When the Machine stops answering in the middle of a task
- Then the connection ends after about 45 seconds, before the step deadline

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `access.not-ready` | refused | ACCESS-4: the requested connection lacks a usable endpoint or credential. | Check the indicated endpoint or credential in the selected context, then repeat the command. |
| `access.target-not-found` | refused | ACCESS-24 | Name a member Machine of the cluster by name or FQDN. |
| `access.copy-refused` | refused | ACCESS-14, ACCESS-15 | Copy a source with only regular files and directories, or add `--overwrite`. |
| `access.copy-unknown` | failed | ACCESS-17 | Read the destination on the Machine, then repeat the copy with `--overwrite`. |
| `access.enroll-failed` | failed | The setup or the proof of ACCESS-20 failed. | Correct the cause in the message, then repeat `bootwright machine enroll`. It creates only what is missing. |
| `access.not-applicable` | refused | ACCESS-18, ACCESS-28: the target does not support the requested access method. | Select a target that supports the requested access method. |
| `access.policy-invalid` | refused | ACCESS-32 | Correct the part of the document that the message names, then run `bootwright access set` again. The active policy is unchanged. |
| `access.host-key-excluded` | refused | ACCESS-50: the controller's crypto policy admits no signature algorithm of the trusted host key's type. | Record a host key of a type that the policy admits with `machine trust`, or change the controller's crypto policy. Then repeat the command. |
| `access.crypto-policy-invalid` | refused | ACCESS-50: the controller's crypto policy file is unreadable, unprotected or holds a line other than an algorithm or key-size directive. | Restore the controller's system crypto policy file, then repeat the command. |
| `access.denied` | refused | ACCESS-30, ACCESS-34, ACCESS-37, ACCESS-38, ACCESS-41, ACCESS-42 | Ask the administrator of the controller host to run the `access show` command, or to grant the part that the message names. |

## Fields

### SessionAccessPolicy

One policy for one context: which local accounts of the controller may open
which sessions. It is not an input file and never lives in Git. The
administrator of the controller host sets it with `access set`. Every field
is `live`: it takes effect at the next admission.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `metadata.name` | string | yes | | live | A DNS label. It does not choose the context. |
| `spec.grants` | list | yes | | live | The grants. An empty list denies every delegated session. At most 128 entries. |
| `spec.grants[].name` | string | yes | | live | A DNS label, unique in the policy. |
| `spec.grants[].subjects` | list | yes | | live | One or more subjects. The grant applies to a caller that matches any of them. |
| `spec.grants[].subjects[].user` | string | one of | | live | A user name that the name service resolves. It matches the user id of the caller. |
| `spec.grants[].subjects[].group` | string | one of | | live | A group name that the name service resolves. It matches the primary or a supplementary group id of the caller. |
| `spec.grants[].targets` | list of target sets | yes | | live | One or more sets of Machines or clusters. Cluster grants cover member Machines. Machines with `spec.access.local` are always excluded. |
| `spec.grants[].targets[].kind` | string | yes | | live | `Machine`, `OpenShiftCluster` or `CephCluster`. |
| `spec.grants[].targets[].names` | list of string | one of | | live | Names of objects of that kind. Exactly one of `names` and `selector`. |
| `spec.grants[].targets[].selector` | selector | one of | | live | `matchLabels` and `matchExpressions`, resolved at each admission. |
| `spec.grants[].remoteUser` | string | yes | | live | The account on the Machine. It is the account of the login of ACCESS-3. |
| `spec.grants[].exec` | object | one of | | live | Grants commands. Exactly one of `exec` and `rsh`. |
| `spec.grants[].exec.commands` | list of list of string | yes, in `exec` | | live | Argument vectors. The first word is a clean absolute path. Words match literally and in order. |
| `spec.grants[].rsh` | object | one of | | live | `{}` grants an interactive shell as `remoteUser`. |

Every value is a plain YAML string. `access set` refuses a file with an
alias, an anchor, a null, an unknown field or a repeated key.
