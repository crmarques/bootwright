# Controller: scenarios

Rules: [controller](controller.md), [uninstall](controller-uninstall.md).

### CONTROLLER-S1 First install

Proves: CONTROLLER-2, CONTROLLER-4, CONTROLLER-5, CONTROLLER-6, CONTROLLER-75.

- Given a Fedora controller without `git`
- When the operator runs `bootwright controller install`
- Then Bootwright shows the missing packages and asks once
- And it adds `git`, makes the account `bootwright-call`, prepares the runtime,
  adds the default add-ons and the bundled extensions to the catalog and adds
  the sync timer template units
- And `bootwright context init --name lab` works afterwards

### CONTROLLER-S2 Install on a ready controller

Proves: CONTROLLER-7.

- Given a controller that this build has prepared
- When the operator runs `bootwright controller install` again
- Then Bootwright says "Nothing to do." and changes nothing

### CONTROLLER-S3 A package that the repositories lack

Proves: CONTROLLER-3.

- Given a host whose repositories do not offer `git`
- When the operator runs `bootwright controller install`
- Then Bootwright refuses with `controller.package-unavailable`
- And the message names `git` and the answer of `dnf`

### CONTROLLER-S4 A new build before install

Proves: CONTROLLER-10.

- Given a controller that an older build prepared
- When the operator runs `bootwright apply` with the new build
- Then Bootwright refuses with `controller.not-installed`
- And after `bootwright controller install` the same `apply` continues from
  the records

### CONTROLLER-S5 A step that needs FIPS mode

Proves: CONTROLLER-25.

- Given the implementation of cluster `east` states that its install needs
  FIPS mode on the controller, and the controller kernel is not in FIPS mode
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `controller.fips-required` before any change

### CONTROLLER-S11 A check on a half-prepared controller

Proves: CONTROLLER-10, CONTROLLER-32, CONTROLLER-33.

- Given a controller whose runtime tree no longer matches its receipt
- When the operator runs `bootwright controller check`
- Then Bootwright reports `controller.not-ready` and names the runtime tree
- And it changes nothing, and `bootwright controller status` still reports
  the recorded build

### CONTROLLER-S13 Local readiness with a current context

Proves: CONTROLLER-33, CONTROLLER-36, CONTROLLER-37, CONTROLLER-59.

- Given a current context and a controller prepared for a different
  executable
- When the operator checks with and without naming that context
- Then both reports identify the build mismatch and every missing tool
- And the checks leave the context, catalog and cache unchanged
- And an unknown explicit name fails without falling back to the current one

### CONTROLLER-S12 Container build

Proves: CONTROLLER-35.

- Given a host without Go, an explicit engine and an output directory
- When the developer runs `make container-build`
- Then the exported CLI runs with `--help`, and outside the checkout
  `version` reports the host commit
- When the engine fails or exports no executable
- Then the previous binary still runs, and the temporary settings and the
  export directory are gone

### CONTROLLER-S15 A variable that sudo keeps

Proves: CONTROLLER-41.

- Given a sudo policy whose `env_keep` passes `ANSIBLE_CONFIG` and `GODEBUG`
- When the operator runs `sudo bootwright apply` with
  `ANSIBLE_CONFIG=/tmp/a.cfg`
- Then the root process removes `ANSIBLE_CONFIG` before it reads any setting
  and continues
- When the operator runs it with `GODEBUG=x509sha1=1`
- Then Bootwright refuses with `controller.environment-refused`, names
  `GODEBUG` and changes nothing
- And an unprivileged run passes neither variable to `sudo`

### CONTROLLER-S16 A writable standard library

Proves: CONTROLLER-42.

- Given a prepared controller whose `/usr/lib64/python3.12` became
  group-writable, or holds a `sitecustomize.py`
- When the operator runs `bootwright apply`
- Then Bootwright refuses with `controller.interpreter-unsafe` and names the
  path before any Python process starts
- And `bootwright controller check` reports the Python interpreter as failed

### CONTROLLER-S26 A command outlasts the sudo timestamp

Proves: CONTROLLER-11, CONTROLLER-41, CONTROLLER-52.

- Given a local sudo policy with a one-minute timeout
- When an operator runs an apply that takes several minutes
- Then the parent runs `sudo -n -u '#0' -v` every 30 seconds without reading
  the terminal or writing to the progress display
- And if a refresh fails, the apply continues and its result determines the
  exit status, and a structured invocation still writes only one document
- And on interruption the parent stops refreshing and waits for `sudo` to
  exit

### CONTROLLER-S30 Output under a path that the operator names

Proves: CONTROLLER-54, CONTROLLER-55.

- Given an operator account that runs Bootwright through `sudo`, and a
  context with a changed Machine
- When the operator runs `bootwright diff --output-dir review`
- Then every file and folder under `review` belongs to the operator's
  account, which can read them
- And when `review` is a link to a folder that only root can write, the
  command is refused with `cli.usage` and writes nothing there

### CONTROLLER-S7 Uninstall while a context exists

Proves: CONTROLLER-27.

- Given the context `lab` exists
- When the operator runs `bootwright controller uninstall`
- Then Bootwright refuses with `destroy.in-use` and names the context
- And the next step is `bootwright context delete --name lab --dry-run`

### CONTROLLER-S8 Uninstall with an artifact in the catalog

Proves: CONTROLLER-28, CONTROLLER-30.

- Given no context exists and the catalog holds the artifact
  `demo-client-2.4.1`
- When the operator runs `bootwright controller uninstall`
- Then Bootwright refuses with `destroy.in-use` and names the artifact
- And after `bootwright catalog artifact delete --name demo-client-2.4.1` the
  same command removes Bootwright's files and keeps every host package that
  Bootwright did not add

### CONTROLLER-S17 Uninstall with objects left behind

Proves: CONTROLLER-29, CONTROLLER-43.

- Given no context exists, but the unit `bootwright-lab-dns.service` remains
  after a `forget`, and the implementation `demo-cloud` lists the guest
  `bootwright-lab-node-1` as left on this host
- When the operator runs `bootwright controller uninstall`
- Then Bootwright refuses with `controller.uninstall-blocked`, names each of
  them and changes nothing
- And after the operator removes them the same command removes the store, the
  log directory, the hosted root and the staging, and reads back that each is
  gone

### CONTROLLER-S31 A leftover proof without an answer

Proves: CONTROLLER-61.

- Given no context exists, and the implementation `demo-cloud` gives no
  complete answer to `leftovers`
- When the operator runs `bootwright controller uninstall`
- Then Bootwright refuses with `controller.uninstall-blocked`, says that it
  could not read what `demo-cloud` left, and removes nothing

### CONTROLLER-S18 Uninstall removes only the packages it added

Proves: CONTROLLER-30, CONTROLLER-44, CONTROLLER-45.

- Given `controller install` added `git` and its dependency `perl-Git`, the
  host had `openssh-clients` before, and the operator later installed a
  package that requires `perl-Git`
- When the operator runs `bootwright controller uninstall`
- Then Bootwright removes `git` with `dnf`, keeps `perl-Git` and
  `openssh-clients`, and reads back that only `git` went
- And when `rpm` still lists `git` afterwards, Bootwright fails with
  `controller.uninstall-incomplete` and keeps the store

### CONTROLLER-S19 Uninstall over a store another build wrote

Proves: CONTROLLER-27, CONTROLLER-46, CONTROLLER-62.

- Given the context `lab` whose records another build wrote and no other
  context
- When the operator runs `bootwright controller uninstall`
- Then Bootwright refuses with `destroy.in-use`, says it cannot read `lab`
  and names `bootwright controller uninstall --discard-unreadable --dry-run`
- When the operator runs it with `--discard-unreadable` while an operation of
  `lab` holds its lock
- Then Bootwright refuses with `safety.object-busy`
- And after that operation ends and the operator types the acceptance id, the
  store, `lab` and the log directory are gone
