# Access

- **Area:** `access` (rules `ACCESS-n`, codes `access.*`)
- **Owns:** Sessions to machines and clusters, enrollment of a lifecycle login,
  and delegated access through `SessionAccessPolicy`
- **Related:** [trust](trust.md), [secrets](secrets.md),
  [clusters](../infra/clusters.md), [commands](../cli/commands.md)
- **Background:** `knowledge_base/controller/ssh-client-crypto-policy.md`,
  `knowledge_base/controller/sudo-environment-assignments.md`,
  `knowledge_base/ansible/retries-and-timeouts.md`

## Model

| Command | What it does | Tool |
| --- | --- | --- |
| `machine rsh`, `machine exec` | A shell, or one command on many Machines. | The OpenSSH client. |
| `machine cp` | Copies files from the controller to Machines. | OpenSSH file transfer (`sftp`). |
| `machine enroll` | Sets up the lifecycle login on a `provided` Machine. | The OpenSSH client; `sudo` and `visudo` on the Machine. |
| `cluster rsh`, `cluster exec` | The same as `machine rsh` and `machine exec`, on a member Machine of a cluster. | The OpenSSH client. |
| `cluster client` | Runs a client program of the cluster with Bootwright's identity. | A program that the cluster implementation lists in `clients`. |
| `access set`, `access show`, `access delete`, `access check` | Manage and test the session policy of a context. | `sudo` and the name service (NSS) of the controller. |

The **session commands** are the first five rows without `machine enroll`.
Two kinds of caller use them:

- The **operator**: an account that may run Bootwright on the controller. It
  needs no grant.
- Another local account of the controller. It reaches `machine rsh`,
  `machine exec`, `cluster rsh` and `cluster exec` only through the
  **delegated entry**, and only with a grant of the `SessionAccessPolicy`.

Bootwright uses these identities:

| Target | Identity |
| --- | --- |
| A Machine | Its **lifecycle login**: an account with a key pair from a declared `sshKeyPair` Secret. |
| A member Machine that declares no login | The **member login** that the cluster implementation gives for its members. |
| A Kubernetes cluster | Its administrator kubeconfig, a produced value in the keyring. |

### The session policy

The administrator of the controller host sets one policy per context with
`access set`. It is not an input file and never lives in Git.
`metadata.name` does not choose the context.

```yaml
apiVersion: bootwright.io/v1alpha1
kind: SessionAccessPolicy
metadata:
  name: prod

spec:
  grants:
    - name: store-diagnostics
      subjects:
        - group: platform-support
        - user: analyst@example.test
      targets:
        - kind: Machine
          selector:
            matchLabels:
              role: store
      remoteUser: lifecycle
      exec:
        commands:
          - - "/usr/bin/uptime"

          - - "/usr/bin/systemctl"
            - "is-active"
            - "sshd.service"

    - name: east-shell
      subjects:
        - group: platform-oncall
      targets:
        - kind: Machine
          names:
            - east-01
      remoteUser: lifecycle
      rsh: {}
```

- A `user` matches the user id of the caller. A `group` matches its primary
  or a supplementary group id. Any one subject is enough.
- A target is a set of Machines, or a set of clusters by kind or interface
  name. A cluster stands for its member Machines at the admission.
- `remoteUser` is the account of the login of ACCESS-3.
- For `exec`, the operation is the whole argument vector with its `sudo`
  prefix. It matches a granted vector word for word and in order. The first
  word of a vector is a clean absolute path.
- An empty list of grants denies every delegated session.

## Rules

### Connecting

- **ACCESS-1** When a caller runs a session command, Bootwright MUST open the
  connection or start the client itself, and MUST NOT print a descriptor, a
  command line or a credential for the caller to use.
- **ACCESS-2** Where `--ssh-user` or `--ssh-id-file` is given, Bootwright MUST
  use it for that one command and MUST NOT record it.
- **ACCESS-3** Bootwright MUST connect to a Machine with its lifecycle login.
  For a cluster member that declares no login, it MUST use the member login.
- **ACCESS-63** A plan that lends a login to code of a package that the build
  does not ship MUST name each Machine for which it lends one, and every other
  Machine that the lent key opens (DEC-248). This holds for a play of an add-on,
  and for an extension with the right `machine`, `members` or `host`.
- **ACCESS-64** For that, Bootwright MUST compare the lent key, also a member
  login, with each key that a Machine accepts by its record (SECRETS-106), by
  its `access`, or as a member of its cluster, or gets in this plan. Machines
  that name one Secret count as equal, also before it has a value.
- **ACCESS-4** If the login or the administrator kubeconfig does not exist
  yet, Bootwright MUST refuse the command before any connection. The message
  names the target and the missing access when known, and gives remedies for
  the attempted operation only. It tells an unavailable lifecycle key from a
  supplied SSH key. Only an operation that uses a Kubernetes client gets
  kubeconfig guidance.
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

A private key or a kubeconfig reaches the client as [secrets](secrets.md)
requires. A session command pins the head commit of the `blueprint` copy for
its duration. `machine cp` and `machine enroll` change a Machine and
therefore [hold it](../lifecycle/safety.md). Other session commands take no
hold.

### Crypto policy and lost connections

- **ACCESS-50** Every SSH connection from the controller MUST carry the
  controller's system crypto policy for the OpenSSH client, with its
  algorithm and key-size directives passed explicitly. Bootwright MUST pin
  only the host-key signature algorithms that are both in the trusted key's
  set and admitted by the policy. It MUST NOT offer the SHA-1 `ssh-rsa`
  signature unless the policy admits it. If no algorithm remains, it MUST
  refuse with `access.host-key-excluded` before any connection, naming the
  key type.
- **ACCESS-52** If the policy file is unreadable, is not a root-owned regular
  file that only root may write, or holds any line other than a directive of
  the table below, Bootwright MUST refuse with
  `access.crypto-policy-invalid`.
- **ACCESS-51** Bootwright MUST repeat a refused or timed-out TCP connect
  of an SSH connection, up to three attempts in total. It MUST end a
  connection whose peer stops answering for about 45 seconds. It MUST NOT
  let Ansible repeat an SSH command.

| Topic | Value |
| --- | --- |
| Policy file | `/etc/crypto-policies/back-ends/openssh.config`, which `/etc/ssh/ssh_config` includes. An isolated client skips that include, so Bootwright reads the file itself. |
| Directives | `Ciphers`, `MACs`, `KexAlgorithms`, `GSSAPIKexAlgorithms`, `PubkeyAcceptedAlgorithms`, `HostbasedAcceptedAlgorithms`, `CASignatureAlgorithms`, `RequiredRSASize`, `RekeyLimit`. The first value of a directive wins, as in `ssh_config(5)`. |
| Host-key algorithms | The file states no `HostKeyAlgorithms`. When it is absent, `PubkeyAcceptedAlgorithms` narrows the pinned key. |
| No policy file | OpenSSH's defaults apply. They exclude SHA-1 `ssh-rsa`. |
| Repeated connect | `ConnectionAttempts`, which repeats only the TCP connect. |
| Lost peer | A keepalive every 15 seconds, and the end after three unanswered probes. |
| Ansible's own SSH retries | Zero, because a retry resends a module that is not idempotent. |

A controller under a FIPS policy therefore refuses a trusted Ed25519 key
before any connection. An SSH connection that a product opens between its own
machines follows the rules of its extension.

### Commands on Machines

- **ACCESS-10** Bootwright MUST pass the words after `--` of `machine exec`
  and `cluster exec` as one argument vector that reaches the remote command
  unchanged.
- **ACCESS-11** Where `--sudo` is given, Bootwright MUST prefix the vector
  with `/usr/bin/sudo -n --`.
- **ACCESS-12** When an `exec` command selects several Machines, Bootwright
  MUST connect in parallel within the
  [command limit](../cli/commands.md#parallelism), with each output line
  prefixed by the name of its Machine.
- **ACCESS-13** When a session of `machine rsh`, `machine exec`, `cluster rsh`
  or `cluster exec` ends, Bootwright MUST exit with the remote exit status, or
  with the highest status of all Machines when there are several.

A fixed remote dispatcher reads a NUL-delimited argument count and words,
checks the trailing marker and executes the vector. No word is evaluated as
shell code. The remote host needs Bash with `mapfile -d`. An operator who
wants a shell names it: `-- sh -c '...'`. A `sudo` rule that asks for a
password refuses, because there is no terminal.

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

A copy goes one way, from the controller to the Machines: a regular file or a
directory tree, up to 32 MiB in total. The destination is the absolute path
itself, including the file name for a single file, and its parent must
exist. The server must support the OpenSSH hard-link extension for a new
file and the POSIX rename extension for `--overwrite`. After `unknown`, the
operator reads the destination before repeating the copy.

### Enrolling a provided Machine

- **ACCESS-18** `machine enroll` MUST take either distinct comma-separated
  names or a Machine label selector. Before it prompts or connects, it MUST
  verify the full, nonempty selection: provided OS, SSH access, trusted host
  keys and lifecycle keys. It shows every selected account and host
  fingerprint.
- **ACCESS-53** Bootwright MUST prompt once per administrator credential for
  the whole selection, run independent enrollments under `--parallelism` and
  verify each login separately. It MUST fail the command if any login fails,
  and keep the successful enrollments. It reports each outcome in the order
  of the name list, or sorted by name for a selector.
- **ACCESS-19** After the confirmation, Bootwright MUST check the lifecycle
  login and its declared privilege before it prompts for an administrator
  credential, and skip administrator access where they work. Only an
  unavailable login or a missing privilege on a trusted Machine permits
  setup. A failed trust check or a timeout never does.
- **ACCESS-54** Setup MUST create only the missing parts of the declared
  lifecycle login: the account, its public key and, where `privilege` is
  `sudo`, passwordless `sudo` for that account.
- **ACCESS-22** Bootwright MUST NOT change any account on the Machine other
  than the lifecycle account.
- **ACCESS-55** Before any change, Bootwright MUST require a successful
  administrator command and one proof that the effective UID is zero. A
  terminal notice neither invalidates nor replaces that proof.
- **ACCESS-56** Enrollment MUST work without a writable home of the
  administrator, with private temporary directories for remote modules. It
  installs the key through the verified administrator. It opens the
  lifecycle home only as its owner, and shares no staged module between
  logins. It refuses unsafe paths and conflicting key restrictions.
- **ACCESS-20** Bootwright MUST prove the new login by opening a session with
  it before `machine enroll` reports success. That proof uses a connection
  independent of the administrator's.
- **ACCESS-57** A failed enrollment MUST name its stage with a fixed message,
  also when Ansible reports the target as unreachable. The stages are:
  initial SSH access, staging, privilege check, account identity, home, SSH
  directory, key file, and final login. Bootwright MUST NOT print remote
  output or key contents, and MUST report an input failure separately from a
  remote one.
- **ACCESS-58** `apply` MUST NOT enroll a `provided` Machine. When such a
  Machine fails its lifecycle login check, Bootwright MUST name the SSH or
  the privilege check, suggest a preview of the enrollment, skip the
  dependent probes of that Machine and continue unrelated checks.

Text output shows progress and elapsed time per Machine. Structured results
give the duration of each stage in milliseconds. `destroy` leaves a
`provided` Machine and its account as it found them
([safety](../lifecycle/safety.md)).

### The administrator's credential

- **ACCESS-21** Bootwright MUST NOT store the credential that the operator
  gives for `machine enroll`. The helper that passes the SSH password comes
  from the pinned runtime.
- **ACCESS-59** The prompts and defaults of `machine enroll` MUST follow the
  table below. Prompts need a terminal and are skipped on a preview. An
  interruption or an empty required password stops the command before any
  administrator access. `--yes` confirms the enrollment only.
- **ACCESS-60** An administrator SSH connection MAY be reused only for the
  enrollment of that Machine in this invocation. It MUST use a private
  socket with a limited idle lifetime, closed on every exit. Pipelining is
  used only when no sudo password is needed.

| Input | Behavior |
| --- | --- |
| No `--ssh-user` | The administrator is the verified invoking operator, before local elevation. |
| No SSH flag | Prompts for the SSH password and, unless the remote login is root, for the sudo password. |
| `--ssh-id-file <file>` | Uses that key, and noninteractive sudo. |
| `--ssh-ask-password=false` | Uses the lifecycle key. |
| `--sudo-ask-password` | Prompts for the sudo password, also with a key. |
| `--sudo-ask-password=false` | Skips the sudo prompt and supplies no sudo password. |
| Both passwords requested | The sudo prompt says that empty input reuses the SSH password, for this enrollment only. Nonempty input is used as typed. |
| The Machine's sudo needs a terminal | Bootwright gives a password-protected sudo a remote terminal. |

### Clusters

- **ACCESS-23** When `--node` is given, Bootwright MUST select the member
  Machine whose name equals each value, or else the one whose FQDN equals it.
- **ACCESS-24** If a `--node` value matches no member or several members,
  Bootwright MUST refuse the command before any connection.
- **ACCESS-25** When `--node` is omitted, Bootwright MUST use the
  administration member that the cluster implementation names, or else the
  first member Machine in ascending order of name.
- **ACCESS-26** When `cluster client` runs, Bootwright MUST start the client
  of the cluster's version with the administrator kubeconfig, and with no
  kubeconfig, proxy, plugin or configuration from the caller's environment.
- **ACCESS-61** `--client <name>` MUST name one of the `clients` that the
  cluster implementation lists. Without the flag, Bootwright MUST use the
  first one of that list.
- **ACCESS-27** If the arguments after `--` of `cluster client` name a
  credential or an endpoint, or start with `login`, `logout`, `config` or
  `plugin`, Bootwright MUST refuse with `cli.usage` before it reads a
  credential.
- **ACCESS-28** Bootwright MUST refuse `cluster client` for a cluster whose
  implementation lists no client, and for a client that it does not list.
  The message names the clients that exist.

The client owns standard input, standard output and the exit status.
ACCESS-27 refuses `--kubeconfig`, `--context`, `--cluster`, `--user`,
`--server`, `--token`, `--username`, `--password`, `--client-certificate`,
`--client-key`, `--certificate-authority`, `--insecure-skip-tls-verify`,
`--tls-server-name`, `--proxy-url` and `--cache-dir`. Day-2 work inside a
cluster belongs to Git.

### The policy

- **ACCESS-29** Bootwright MUST read a `SessionAccessPolicy` only from the
  policy store of the controller host, and MUST NOT put it in a context
  backup.
- **ACCESS-30** Bootwright MUST refuse `access set`, `access delete`, and
  `access show` outside the delegated entry, for an account that is not an
  administrator of the controller host.
- **ACCESS-31** When `access set` runs, Bootwright MUST record the id of the
  command's context with the policy.
- **ACCESS-32** When `access set` runs, Bootwright MUST refuse a document that
  breaks the schema or holds an alias, an anchor, a null or a repeated key. It
  MUST also refuse a subject that does not resolve, a target name that the
  head of the context's `blueprint` copy does not declare, and a grant whose
  `names` name a Machine with `spec.access.local`.
- **ACCESS-33** Bootwright MUST replace the active policy in one step, and
  MUST NOT change it when `access set` refuses.
- **ACCESS-34** While no policy is installed, the policy has no grant, or its
  recorded context id differs from the id of the context, Bootwright MUST
  deny every delegated session that starts, and MUST NOT end a session that
  is already open.
- **ACCESS-62** `access check` MUST decide with the admission rules of a
  session: account, group membership, installed policy, applied identity of
  the target and configured login. It MUST NOT open a session or return a
  credential. The real session passes fresh checks, `sudo` included.

The store is `/var/lib/bootwright/policies/<context-id>.yaml` with mode
`0600`. Deleting the context removes the file. A replacement controller needs
its own `access set`.

`access set --dry-run` makes the same checks, writes nothing, and prints each
grant with its subjects and its expanded Machines. `access show` prints the
installed document as it is, so a stale target cannot break it.
`access delete` asks once, and succeeds when no policy exists.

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
  that `sudo` reports, verified on the parent process, and MUST NOT take it
  from a flag or a variable.
- **ACCESS-40** Bootwright MUST resolve every subject of every grant again at
  every admission, and MUST NOT reuse an earlier answer.
- **ACCESS-41** Bootwright MUST deny the whole delegated command, before it
  lends a credential or opens a session, when the policy cannot be read, a
  subject cannot be resolved, a target of a matching grant is not declared,
  or any Machine of the command has no matching grant.
- **ACCESS-42** Bootwright MUST admit a delegated session only when one
  grant matches the caller, Machine, remote account and operation. The same
  grant and target MUST match both the pinned `blueprint` commit and the
  applied commit of the [target record](../lifecycle/state.md), with the
  effective request equal to the recorded one. Missing or conflicting
  evidence of identity, labels or membership denies access.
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
- **ACCESS-48** Bootwright MUST log each admission and each denial as a
  `session` event of the activity log (STATE-120), with the caller, the
  matching grant when there is one, the Machine and the operation. It MUST NOT
  log remote arguments, a credential or the output of the session.
- **ACCESS-49** When `access show` comes through the delegated entry,
  Bootwright MUST print only the grants whose subjects match the caller.

A label change in `blueprint` can narrow a grant at once. It expands access
only after it is applied. A delegated session never records a host key, so an
administrator runs `machine trust` first.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `access.not-ready` | refused | ACCESS-4: the requested connection lacks a usable endpoint or credential. | Check the indicated endpoint or credential in the selected context, then repeat the command. |
| `access.target-not-found` | refused | ACCESS-24 | Name a member Machine of the cluster by name or FQDN. |
| `access.copy-refused` | refused | ACCESS-14, ACCESS-15 | Copy a source with only regular files and directories, or add `--overwrite`. |
| `access.copy-unknown` | failed | ACCESS-17 | Read the destination on the Machine, then repeat the copy with `--overwrite`. |
| `access.enroll-failed` | failed | ACCESS-20, ACCESS-55, ACCESS-57: the setup or its proof failed. | Correct the cause in the message, then repeat `bootwright machine enroll`. It creates only what is missing. |
| `access.not-applicable` | refused | ACCESS-18, ACCESS-28: the target does not support the requested access method. | Select a target, or a client of the cluster, that supports it. |
| `access.policy-invalid` | refused | ACCESS-32 | Correct the part of the document that the message names, then run `bootwright access set` again. The active policy is unchanged. |
| `access.host-key-excluded` | refused | ACCESS-50: the controller's crypto policy admits no signature algorithm of the trusted host key's type. | Record a host key of a type that the policy admits with `machine trust`, or change the controller's crypto policy. Then repeat the command. |
| `access.crypto-policy-invalid` | refused | ACCESS-52: the controller's crypto policy file is unreadable, unprotected or holds a line other than an algorithm or key-size directive. | Restore the controller's system crypto policy file, then repeat the command. |
| `access.denied` | refused | ACCESS-30, ACCESS-34, ACCESS-37, ACCESS-38, ACCESS-41, ACCESS-42 | Ask the administrator of the controller host to run the `access show` command, or to grant the part that the message names. |

## Kinds

- [SessionAccessPolicy](../../apis/core/SessionAccessPolicy.yaml): which local
  accounts of the controller may open which sessions, for one context.
