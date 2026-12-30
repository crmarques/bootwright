# Controller

- **Area:** `controller` (rules `CONTROLLER-n`, codes `controller.*`)
- **Owns:** The host that runs Bootwright: its preparation, its folders, how a command
  becomes `root`
- **Related:** [downloads](downloads.md), [command line](../cli/cli.md),
  [context](../lifecycle/context.md), [services](services.md)
- **Background:** `knowledge_base/controller/sudo-environment-assignments.md`,
  `knowledge_base/controller/ssh-client-crypto-policy.md`

## Model

The **controller** is the one Linux host where people run Bootwright. Bootwright is one
file, and it runs only while a command runs. It leaves no account of its own there. Two
things keep running: the declared [artifact server](services.md), and after the hand-over
a timer that fetches the [copies of the repositories](../lifecycle/copies.md).

| Command | Does |
| --- | --- |
| `controller install` | Checks the host, adds missing packages, makes the folder for contexts. |
| `controller check` | Says for each point whether it is ready, and what to do when it is not. |
| `controller uninstall` | Removes the folders of Bootwright. |

| Place | Holds | May be deleted by hand |
| --- | --- | --- |
| The file `bootwright`, where the operator put it | The program, the extensions and the add-ons | |
| `/var/lib/bootwright/contexts/<name>/` | A [context](../lifecycle/context.md): records, keyring, logs, copies of the repositories | Never |
| `/usr/local/libexec/bootwright/` | The program that the timer starts, a copy of the file `bootwright` | No, `apply` puts it there again |
| `/var/lib/bootwright/services/<context>/<name>/` | The files of a service that runs here | Never |
| `/var/lib/bootwright/downloads/` | Verified programs of vendors ([downloads](downloads.md)) | Yes, they are fetched again |
| `/run/bootwright/<context>/` | Private files of the running command, in memory only | When no command runs |
| `/etc/bootwright/keys/` | The public keys of vendors that the administrator trusts | It belongs to the administrator |

In the input, the controller is the Machine with `access.local`.

## Rules

### Install

- **CONTROLLER-1** `controller install` MUST refuse a host that is not x86_64 with
  Fedora or an enterprise distribution of its family, `dnf`, `systemd` and Python 3.9 or
  newer (`controller.unsupported`).
- **CONTROLLER-76** `controller install` MUST refuse a host on which SELinux is not
  enforcing (`controller.selinux`), and never change its mode.
- **CONTROLLER-77** `controller install` MUST add the packages that Bootwright itself
  needs, which are Git, the OpenSSH client, GnuPG and OpenSSL, and each `package` that an
  implementation of the build names in `tools`. So no command later stops because of a
  missing package.
- **CONTROLLER-90** Bootwright MUST bring Helm and Kustomize itself, built from the
  pinned sources of its build. It never takes one from the host. So a render needs no
  package, no download and no further key.
- **CONTROLLER-2** Bootwright MUST add packages only with the `dnf` and the repositories
  of the host. It changes no repository and turns off no check of `dnf`. When a package
  cannot be had, it names the package and the extension that needs it
  (`controller.package-missing`).
- **CONTROLLER-13** `/var/lib/bootwright` MUST belong to `root` with mode `0700`, and
  each file with secret or private content has mode `0600`. When another account could
  write to one of the folders above it, or owns an entry directly in it, every command
  refuses (`controller.not-ready`).
- **CONTROLLER-7** When the host already has everything, `controller install` MUST say
  "Nothing to do." and change nothing. It can be run again at any time, for example
  after a new build of Bootwright.

### Check

- **CONTROLLER-33** `controller check` MUST show each point below, for each one that
  fails also the remedy, and MUST change nothing and contact nothing. It works before
  `controller install` too.

  | Point | Fails when |
  | --- | --- |
  | Host, SELinux | CONTROLLER-1 or CONTROLLER-76 refuses. |
  | Packages | One of CONTROLLER-77 is missing. |
  | Folders | One is missing, or breaks CONTROLLER-13. |
  | Disk space | Less than 20 GiB are free below `/var/lib/bootwright`. |
  | Keys of vendors | A key that a download needs is missing or not valid ([downloads](downloads.md)). |
- **CONTROLLER-78** Before its first effect, a command MUST check the folders, and the
  packages and vendor keys that its own units need, and refuse when one fails
  (`controller.not-ready`).
- **CONTROLLER-25** A program with `fips: true` in `tools` MUST be fetched and used only
  for an object with `security.fips.enabled: true`. When the kernel of the controller is
  not in FIPS mode then, Bootwright refuses before the first effect
  (`controller.fips-required`).

### Uninstall

- **CONTROLLER-79** `controller uninstall` MUST refuse while a context exists, and name
  it (`controller.in-use`).
- **CONTROLLER-80** `controller uninstall` MUST remove `/var/lib/bootwright`,
  `/run/bootwright` and what the timer left (COPIES-6), and follow no link while it does
  so. Then it names what stays: the
  packages, the file `bootwright`, and `/etc/bootwright` when it exists.

### Becoming root

- **CONTROLLER-81** To become `root` (CLI-52), Bootwright MUST replace its own process
  with `/usr/bin/sudo`, and MUST start its own file by its full path. So the terminal,
  the interrupt and the exit code stay those of one process.
- **CONTROLLER-41** As `root`, Bootwright MUST take nothing from the environment except
  the terminal, the language, the account that called `sudo` and the variables of
  CLI-38. Each program that it starts gets a new environment (CALLS-10), also the shell
  of `ssh`. `sudo` writes its arguments and the variables that it passes on into its log.
  So the proxy variables, which can hold a login, go to `root` in a private file that is
  read once and removed.
- **CONTROLLER-54** A file that Bootwright writes at a path that the operator names MUST
  belong to the account that called it. Bootwright never writes through a link, and never
  replaces a file there. One that it reads there must be a regular file.

### On the host

- **CONTROLLER-26** Work on the Machine with `access.local` MUST run directly on the
  controller, without SSH.
- **CONTROLLER-82** A secret value MUST be in a plain file on the controller only below
  `/run/bootwright/<context>/`, for `root` only. Exceptions are a private file of a
  publication while it lasts, and what a [service](services.md) here needs to start
  again, such as its private key. A command that changes a context empties this folder
  when it starts. It leaves what belongs to a command that still runs, such as a fetch
  (COPIES-3).

## Diagnostics

| Code | When | What the operator does |
| --- | --- | --- |
| `controller.unsupported` | CONTROLLER-1 | Use another host. |
| `controller.selinux` | CONTROLLER-76 | Set SELinux to enforcing in `/etc/selinux/config`, restart the host, then run `controller install` again. |
| `controller.package-missing` | CONTROLLER-2 | Give the host a repository with the named package, then run `controller install` again. |
| `controller.not-ready` | CONTROLLER-78, CONTROLLER-13 | Run `bootwright controller check` and follow the remedies. |
| `controller.fips-required` | CONTROLLER-25 | Use a controller in FIPS mode, or declare the named object without FIPS. |
| `controller.in-use` | CONTROLLER-79 | Does the platform of a named context go on? Then `export` it and give it up with `context delete --abandon`: nothing is removed. Run `destroy --all` only when nobody needs the platform. |
