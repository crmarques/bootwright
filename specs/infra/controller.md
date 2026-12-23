# Controller

- **Area:** `controller` (rules `CONTROLLER-n`, codes `controller.*`)
- **Owns:** The controller host: build, install, who may run Bootwright, logs,
  preparation for a context, FIPS mode of the host
- **Related:** [uninstall](controller-uninstall.md), [downloads](downloads.md),
  [extensions](../core/extensions.md), [access](../trust/access.md),
  [machines](machines.md), [git](../gitops/git.md)
- **Background:** `knowledge_base/controller/sudo-environment-assignments.md`,
  `knowledge_base/controller/directory-checks-on-btrfs.md`

## Model

| Command | Does |
| --- | --- |
| `controller install` | Prepares the host once for one Bootwright build. It reads no desired state and serves every context. |
| `controller status`, `controller check` | Only read. |
| `controller prepare` | Adds the packages and client tools that one context needs. `apply` does the same first. |
| `controller trust` | Edits which downloads this controller trusts ([downloads](downloads.md)). |
| `controller uninstall` | Removes Bootwright from the host ([uninstall](controller-uninstall.md)). |

An upgrade of Bootwright is a new build, then `controller install`. It
continues from the records of the contexts.

The [storage](../lifecycle/storage.md) tree names every place on the host. The
build ships the Ansible runtime, default add-ons and bundled extensions.

### Host packages

`controller install` adds these when they are missing:

| Package | Why |
| --- | --- |
| `openssh-clients` | Bootwright reaches machines over SSH. |
| `git` | Bootwright keeps the copies of repositories. |
| `python3` | The Ansible runtime needs the host's Python. |
| `gnupg2` | `gpgv` verifies vendor signatures, and `gpg` reads a key file ([downloads](downloads.md)). |
| `bubblewrap` | The runner limits package code with `bwrap` ([PROTOCOL-12](../core/protocol.md)). |

Any other package comes from `spec.hostPackages` of an
[implementation](../api/definitions.md), for the operations that the selected
scope needs. Check and
preparation leave out the packages of a service that runs on the controller:
the step of that service adds them. Resolving an image can still need
`skopeo` on the controller.

### The controller as a Machine

The controller host is the Machine with `spec.access.local`.
[Machines](machines.md) allows at most one. Declare it to place a service or
a provider on it. Use `os.provided: {}` and `access.local: {}`, and give
the addresses that others dial under `network.contacts`. A service never
gives Bootwright control of the host's addresses.

### Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| Catalog entry of a default add-on or bundled extension | The SHA-256 that the catalog recorded when `controller install` added it. | `controller install` adds it. |
| Client in the tool cache | Its tool name and version, and a complete file. | The step that needs it gets it again. |
| Host package that Bootwright added | An entry of the package record: `<name>.<arch> <epoch>:<version>-<release> <install time>` as `rpm` lists it after the transaction, whose `<name>.<arch>` the listing before the transaction lacked. | The package was there before, or another tool added it. `controller uninstall` keeps it. |
| Store, log directory | The marker file `.bootwright`, in a root-owned `0700` directory. | Not Bootwright's. |
| Account `bootwright-call` | Its user id in the installation receipt. | `controller install` makes it. |
| Hosted root, staging | Its fixed name; a root-owned directory that no group or other may write, not a link, and on its parent's device. | Not Bootwright's. |

The runtime, the template units and the controller Machine are never owned.
`controller install` makes the first two whole.

## Rules

### Build

- **CONTROLLER-35** `make container-build` MUST build the Linux CLI in a
  container with the pinned Go toolchain and the same locked runtime as
  `make build`, as this table states. A failed build or incomplete export
  MUST leave an existing executable intact.

  | Point | Value |
  | --- | --- |
  | Engine | `CONTAINER_ENGINE`; by default Podman before Docker. |
  | Export | Only `bootwright`, into `CONTAINER_OUT` (default `bin`). |
  | Proxy and module settings | Passed as build secrets. |
  | Identity | The host captures the CLI-14 identity. Before export, the binary must report the supplied commit. |
  | Build context | Holds no Git metadata file. |

### Install

- **CONTROLLER-1** If the host is not an x86_64 host with Fedora or an
  enterprise distribution of its family, with `dnf` and `rpm`, Bootwright
  MUST refuse `controller install`. The build targets `linux/amd64` only: code
  that needs the host's kernel interfaces carries the `linux && amd64` build
  constraint, and its `!(linux && amd64)` counterpart only refuses.
- **CONTROLLER-2** When `controller install` or a step needs a package that the
  controller lacks, Bootwright MUST add it with the host's own `dnf` and
  repositories before it acts, and MUST NOT change the repositories, turn off
  a check of `dnf` or ask the operator to install it.
- **CONTROLLER-3** If the host's repositories cannot supply such a package,
  Bootwright MUST refuse `controller install`
  (`controller.package-unavailable`) or fail the step (`apply.step-failed`,
  [apply](../lifecycle/apply.md)).
- **CONTROLLER-4** `controller install` MUST prepare the Ansible runtime from
  files inside the build and MUST NOT download any Python package.
- **CONTROLLER-5** `controller install` MUST add each default add-on and each
  bundled extension of the build to the catalog, and MUST NOT remove or
  replace any catalog entry. EXTENSIONS-2 and EXTENSIONS-3 say which version is
  active.
- **CONTROLLER-75** `controller install` MUST make the system account
  `bootwright-call`, with a group of the same name and without a password, a
  login shell or a home, and record its user id in the receipt. Package code
  runs as this account unless it has the right `root` (PROTOCOL-12). When
  another account or group of that name exists, Bootwright refuses
  (`controller.account-taken`).
- **CONTROLLER-6** `controller install` MUST add the sync timer template
  units. It starts no timer. A context without a published Git repository
  needs no sync instance.
- **CONTROLLER-7** When the host already has everything that
  `controller install` prepares for this build, Bootwright MUST report
  "Nothing to do." and MUST NOT change anything or use the network.
- **CONTROLLER-8** While an operation runs in any context, Bootwright MUST
  refuse `controller install` (`safety.context-busy`,
  [safety](../lifecycle/safety.md)).
- **CONTROLLER-9** While `controller install` or `controller uninstall` works,
  Bootwright MUST refuse a second one of either and every operation
  (`safety.context-busy`).
- **CONTROLLER-10** If this build has not completely prepared the controller,
  Bootwright MUST refuse every command (`controller.not-installed`) except
  `controller install`, `controller uninstall`, `controller status`,
  `controller check`, `version`, `help`, `completion`, `explain`, `schema`,
  and offline `validate --from-dir` without a context. That last one uses the
  packages inside the build and needs no controller state, so CI can run it.
- **CONTROLLER-42** Before Bootwright starts the host's Python interpreter and
  on every entry into the prepared runtime, it MUST check the base
  interpreter outside the pinned runtime tree as this table states.
  Otherwise it MUST refuse (`controller.interpreter-unsafe`), and
  `controller check` reports the interpreter as failed.

  | What | Must hold |
  | --- | --- |
  | The resolved executable, the standard library `lib64/python<abi>`, its `lib-dynload` beside it, and every directory above each | Owned by root and not writable by group or others. |
  | Both standard library directories | Hold no `sitecustomize`, `usercustomize` or `.pth` startup hook. |
  | The started interpreter | Reports the checked directories as its standard library. |

The operator installs the Bootwright executable owned by root, in directories
that only root can change. Preparation binds its SHA-256 and that of the
runtime tree in a private installation receipt. Job files stay outside the
prepared tree. Each
published repository of a context has its own `bootwright-sync@` instance and
interval. The unit receives validated names and runs only `git sync`.
Credentials stay in the keyring.

### Status and check

- **CONTROLLER-32** `controller status` MUST only read the installation
  receipt. It MUST report whether the controller is installed, the recorded
  build and runtime, and whether the receipt matches this executable
  (`matchesBuild`). With no receipt it reports not installed and still
  succeeds.
- **CONTROLLER-33** `controller check` MUST report the local readiness of this
  table, also before installation, without a change. It includes the fields
  of `controller status`. Another build fails the check.

  | Checked | Detail |
  | --- | --- |
  | Host | Supported platform, base packages, Python ABI against the embedded lock. |
  | Installation | Protected store and log directories, receipt and executable match, runtime digest, sync templates, default add-ons, bundled extensions. |
  | Tool policy | `tools.json`; for each signer, that its key file passes CONTROLLER-34 and its key is not expired or revoked. A signer that fails is reported by name and blocks only the downloads in its scope. |
  | Hardware ledger, operation log | If present: their protection under CONTROLLER-13 and CONTROLLER-14. |
  | Limits of calls | A test call as `bootwright-call` cannot connect, read the store or write outside its folders ([PROTOCOL-12](../core/protocol.md)). |

- **CONTROLLER-36** `controller check` MUST also check the named context or,
  when omitted, the current context of the invoking account, with the same
  report for both forms: identity, readable keyring, records, local
  `blueprint`, required packages and executables, and the local archives and
  cached clients that exist. An unfinished operation uses its recorded inputs
  and tool pins. Only an absent selection allows a host-only check. An
  invalid, stale or unknown selection MUST fail.

- **CONTROLLER-59** `controller check` MUST never contact a target, fetch
  content, write controller state, install or refresh a client, or print
  credentials. Remote checks belong to execution.
- **CONTROLLER-37** Bootwright MUST report each independent check, and a
  remedy for each failure. If any check fails, it returns the completed
  report with exit 1 (`controller.not-ready`). A missing dependency that
  preparation can add is marked `[NEED]` with `canPrepare: true`; any other
  problem is `[FAIL]`. A refusal before inspection has no report.

### Who may run Bootwright

- **CONTROLLER-11** When a command needs root rights and the account is not
  root, Bootwright MUST use the host's `sudo`.
- **CONTROLLER-12** If the account is not root and the host's `sudo` does not
  allow it, Bootwright MUST refuse the command
  (`controller.root-required`), except a session command or `access show`
  that [access](../trust/access.md) passes to the delegated entry.
- **CONTROLLER-41** When `sudo` starts Bootwright as root, Bootwright MUST,
  before it reads any other variable, treat the environment as this table
  states. Before it runs `sudo`, Bootwright MUST pass it only the variables
  that it keeps.

  | Variables | Treatment |
  | --- | --- |
  | Set by sudo: `HOME`, `LOGNAME`, `USER`, `USERNAME`, `MAIL`, `SHELL`, `PATH`, `TERM`, `LANG`, `LANGUAGE`, `LC_*`, `SUDO_COMMAND`, `SUDO_USER`, `SUDO_UID`, `SUDO_GID`, `SUDO_HOME`, `SUDO_TTY` | Keep. |
  | Ambient proxy: `HTTPS_PROXY`, `https_proxy`, `NO_PROXY`, `no_proxy` | Keep. |
  | Terminal hints: `COLORTERM`, `NO_COLOR` | Keep. |
  | Act on the process before they can be removed: `GODEBUG`, `GOTRACEBACK`, `GOGC`, `GOMEMLIMIT`, `GOMAXPROCS`, `GORACE`, `GLIBC_TUNABLES`, and each name that starts with `LD_` or `MALLOC_` | Refuse the command before it acts (`controller.environment-refused`). |
  | Every other one | Remove. |

- **CONTROLLER-56** When Bootwright cannot resolve the invoking account, from
  the identity that `sudo` reports when it runs as root or from its own
  process otherwise, it MUST refuse the command before it acts
  (`controller.account-unverified`).
- **CONTROLLER-52** While an ordinary command runs through Bootwright's own
  sudo elevation, the unprivileged parent MUST refresh the local sudo
  timestamp without a question, from the same parent and terminal, as this
  table states. It MUST NOT read a password, change policy or refresh a
  delegated session.

  | Point | Value |
  | --- | --- |
  | Interval | Half the listed positive timeout, at most 30 seconds; 30 seconds when unknown. |
  | Skipped | When the timeout is disabled, unlimited or impractically short. |
  | One refresh | At most five seconds. |
  | A refresh fails | Stop refreshing and let the command finish. In text mode, warn once after the child exits if refresh stopped after a success. |
  | Cancellation | Forward it, stop and reap the helpers, and keep the child's output and exit status. |

The host's administrator decides which accounts may become root, not the
`SessionAccessPolicy` of [access](../trust/access.md).

### Files and logs

- **CONTROLLER-13** Bootwright MUST keep the store, with the keyrings and the
  catalog, readable by root only. It MUST read or append hardware claims,
  context records, journal snapshots, event logs and audit logs only through
  verified root-owned regular files with mode `0600` and one link. It rejects
  a symbolic link in the path and refuses a special file.
- **CONTROLLER-14** Bootwright MUST write the events of `controller install`,
  `controller prepare` and `controller uninstall` to the activity log of the
  controller, `/var/log/bootwright/activity.jsonl`
  ([STATE-120](../lifecycle/operations.md)). The output of each package
  transaction stays there as `packages-<UTC time>.output`, bounded as
  [OUTPUT-34](../lifecycle/operations.md) states. A completed uninstall
  removes these files with the log directory; a failed one keeps them.
- **CONTROLLER-54** Bootwright MUST create each file and folder that a command
  writes at a path the operator names (`--output-file`, `--output-dir`) with
  the rights of the invoking account. When `sudo` started Bootwright, it
  never creates them as root, and what it creates belongs to the invoking
  account.
- **CONTROLLER-55** Bootwright MUST refuse with `cli.usage` an output path that
  the invoking account cannot write, and an output file that already exists,
  and write nothing there.

No rule reads a log, so losing the logs changes no outcome.

### Preparation for a context

- **CONTROLLER-38** For a new operation, `controller prepare` and `apply` MUST
  derive the preparation from the selected context and scope, in this order.
  Preparation alone MUST leave the platform and the Git copies untouched.
  `controller check` and a dry run MUST acquire nothing.

  | Step | What happens |
  | --- | --- |
  | 1. Review | Shows missing host packages, downloads and extractions before the controller changes. `apply` shows this phase first. |
  | 2. Confirm | The operator accepts it. Then required Secret references are checked, before any package is installed. |
  | 3. Acquire | Adds the packages (CONTROLLER-2) and the tools (CONTROLLER-39). |
  | 4. Infrastructure | Reviewed only after preparation. An earlier acceptance of infrastructure never approves new tools. |

- **CONTROLLER-60** For a host executable, Bootwright MUST check the same
  fixed list of paths, in the same order, during check and at runtime. Only
  an absent path permits the next one. An unsafe candidate blocks. After
  installation, it reports a missing executable with its package and the
  checked paths.

### FIPS

- **CONTROLLER-25** If a step of the plan needs FIPS mode on the controller, as
  its implementation states, and the controller kernel is not in FIPS mode
  (`/proc/sys/crypto/fips_enabled`), Bootwright MUST refuse the command before
  any change (`controller.fips-required`).

Bootwright does not turn FIPS mode on or state FIPS compliance.

### Steps on the controller

- **CONTROLLER-26** Where a service or a provider is placed on the controller
  Machine, Bootwright MUST do its steps on the controller host directly,
  without SSH.

The controller host is never a target of a step that installs, erases,
powers off or removes a machine ([safety](../lifecycle/safety.md)).

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `controller.unsupported` | refused | CONTROLLER-1 | Use an x86_64 host with Fedora or an enterprise distribution of its family, with `dnf` and `rpm`. |
| `controller.package-unavailable` | refused | CONTROLLER-3 | Fix the host's repositories or its registration, then run `bootwright controller install` again. |
| `controller.not-installed` | refused | CONTROLLER-10 | Run `bootwright controller install`. |
| `controller.not-ready` | blocked | CONTROLLER-37, PROTOCOL-12 | Follow the remedies of the failed items and repeat `bootwright controller check`. |
| `controller.account-taken` | refused | CONTROLLER-75 | Rename or remove the account or group `bootwright-call` that another tool made, then install again. |
| `controller.root-required` | refused | CONTROLLER-12 | Run the command as root, or ask the host's administrator for `sudo`. |
| `controller.interpreter-unsafe` | refused | CONTROLLER-42 | Restore the named path as the host's Python package installs it; `rpm -V` shows what changed. Remove a startup hook. Then repeat the command. |
| `controller.account-unverified` | refused | CONTROLLER-56 | Use an account that `getent passwd <account>` finds, directly or through `sudo`, without changing `SUDO_UID`, `SUDO_GID` or `SUDO_USER`. |
| `controller.environment-refused` | refused | CONTROLLER-41 | Remove the named variable from what passes it to root: the sudo policy's `env_keep` or `SETENV`, `/etc/environment` or a `pam_env` configuration. Then repeat the command. |
| `controller.fips-required` | refused | CONTROLLER-25 | Put the controller in FIPS mode, or declare the named object without FIPS. |
