# Controller prerequisites and setup

Controller owns inspection and preparation of the local host on which
Bootwright runs. This contract defines `install` and its read-only modes,
`uninstall`, the controller checks of `apply --dry-run`, and the controller
stage. Setup never provisions an operating system or executes a managed
service's lifecycle.

Prerequisites divide by what selects them. **Host prerequisites** are
context-independent: every context on this host needs exactly the same ones, so
`install` owns them and reads no desired state at all. **Context prerequisites**
are selected by one Environment's own graph, so the
[controller stage](state-reconciliation.md#stages-and-the-pause-boundary) of
that context's apply owns them. Each prerequisite belongs to exactly one side,
and neither command performs the other's work.

Bootwright installs and manages only packages its own execution needs.
Tools used solely for an operator runbook's independent diagnostics belong
to that runbook, which documents installation and removal while preserving
packages already present ([D178](milestones/backlog.md#d178)).

| Scope | Prerequisites | Owner |
| --- | --- | --- |
| Host | A [supported](#supported-hosts) OS family and architecture and verified installed-host identity; the fixed root and its [setup subtree](contexts/controller-record.md#the-setup-subtree); the [controller runtime](#the-controller-runtime), a virtual environment on the host's own CPython holding the [locked](#the-runtime-lock) `ansible-core` closure; the baseline [host package](#host-packages) `openssh-clients`. | `install` |
| Context | The target client closure the selected graph needs; the stage closures of the [host package](#host-packages) table the graph selects. | [`apply --stage controller`](#the-controller-stage) |
| Context | The binding between this context and this host ([binding](contexts.md#controller-relationship-and-host-binding)). | the context's first `apply` |
| Context | A positive kernel FIPS mode, when the graph selects a FIPS cluster ([adapter boundary](openshift-clusters.md#adapter-boundary)). | the operator; `apply --dry-run` and `apply` refuse `controller.unsupported` without it |

A host prepared once therefore serves every context later created on it. Every
context's apply still plans its controller stage: one that selects nothing
beyond the baseline runs it with an empty request, which binds the host and
names no tool area.
The [Environment-selected controller Machine](api/environment.md#controller-machine)
names the host a context expects to run on; `install` never reads it.

Setup installs only what is missing and never checks for updates: a host
package is asked of the host's own dnf by name or RPM capability, and the
runtime's wheels are the locked files the running build carries, so setup
downloads none. A ready host is
reported in under a second with no network request, confirmation or write.
The upgrade verb is a new Bootwright build ([D152](milestones/backlog.md#d152)).

## Supported hosts

Admission fails closed before any effect. A host is admitted when all of these
hold, each refusing `controller.unsupported` with its remedy otherwise:

- `/etc/os-release` `ID` is `fedora` or `rhel`, or its `ID_LIKE` names one, so
  CentOS Stream, Rocky and Alma are admitted; another names the remedy of a
  Fedora, RHEL or derivative host;
- the architecture is amd64, matching the Go build;
- `/usr/bin/rpm` and `/usr/bin/dnf` are qualified system executables: each
  path, every link it passes through and its resolved regular file are owned
  by root, and no directory above any of them is writable by group or others;
  another names restoring the host's tool under `/usr/bin` with root
  ownership;
- an interpreter of a locked Python ABI is installed, or the host's dnf offers
  one ([the controller runtime](#the-controller-runtime));
- glibc is at or above the lock's `glibcFloor`, which the lock generator
  computes from the highest manylinux tag among the locked wheels; another
  names a host whose glibc is that floor or newer.

Not yet met: `nativeexec.Qualify` and the runtime guard's `ownedExecutable`
walk the resolved file and the directories above it, and check neither a link
on the way nor the directory that holds it; tracked as [B1779](milestones/m1.md#b1779).

No release name appears in the admission. The lock's `tested` list names the
releases a build was tested on, and [development](../docs/development.md#lock-refresh-and-tested-hosts)
records it. A release outside it is admitted with the informational
`controller.untested-release` line, for example "Fedora 45 is newer than the
releases this build was tested on (43, 44); setup checks its floors and
continues", which never changes readiness, the plan or the next command. This
warning concerns Bootwright's own host, never refuses and is not a component
version rule ([D163](milestones/backlog.md#d163)).

A non-empty `/etc/ld.so.preload` is reported as the informational
`controller.loader-preload` line, for example "/etc/ld.so.preload is not empty,
so it loads libraries into every process, root dnf runs included; setup
continues", and is no refusal anywhere: that file is root-owned and already
applies to every root dnf run. Setup and its dry run
read it without following a link another account owns; a file they cannot
read as an ordinary empty or absent one is reported the same way.

Bootwright's own executable uses Go's cryptography, which stays outside the
host's FIPS-validated modules, while the runtime's Python TLS follows the
host's OpenSSL and crypto-policy and the runtime carries no OpenSSL of its own
([W4](security.md#the-controller-hosts-attacker-model)). Setup,
`install --check` and the controller checks of `apply --dry-run` report the
kernel's FIPS mode as the informational `fips-mode` check, with that statement
when it is enabled. With no selected FIPS cluster, values of 0 and 1 and an
absent flag leave readiness, the plan and the next command unchanged, and so
does an unreadable or invalid flag, which the check reports as `not verified`
with Bootwright's own bounded reason and never the flag's text; a selected FIPS
cluster requires the flag to be 1 and refuses an unreadable or invalid one with
`controller.unsupported`
([adapter boundary](openshift-clusters.md#adapter-boundary)). Bootwright claims no FIPS compliance; a
FIPS-qualified runtime is parked as [B331](milestones/backlog.md#b331).

## The runtime lock

Each build embeds one lock, `internal/controller/runtimelock/lock.json`, in the
format `bootwright.controller.runtime-lock-v1`. It names one `ansible-core`
release of the qualified minor the collection's `requires_ansible` admits, the
Python ABIs it serves, newest first, the glibc floor, the tested releases, the
pip wheel that installs it, and, for each ABI, the exact binary wheel files of
the controller's Ansible runtime, its downloader (urllib3) and the vSphere SDK (pyVmomi), each with its URL on
`files.pythonhosted.org`, size and SHA-256. The closure is `ansible-core`,
`jinja2`, `markupsafe`, `packaging`, `pyvmomi`, `pyyaml` and `urllib3`. It leaves out
`cryptography`, with the `cffi` and `pycparser` that come with it, and
`resolvelib`: ansible-core imports them only behind an import guard, for
vault, an in-memory SSH key, NTLM channel binding and `ansible-galaxy`, none of
which a controller playbook uses ([D248](milestones/backlog.md#d248)).
Its digest is SHA-256 under the domain `bootwright.controller.runtime-lock-v1`
over its canonical JSON re-encoding, so whitespace in the file never moves it.
Beside it, `licenses.json` in the format
`bootwright.controller.runtime-licenses-v1` names each locked distribution's
SPDX license, which the generator reads from the wheel's own metadata, or from
an entry a person recorded with its reason for a wheel that declares none
unambiguously, and `verify` holds to the wheels; it feeds the
[bill of materials](cli.md#bill-of-materials) and moves no digest.

Versions are chosen when the lock is generated, never at setup: each pinned
component is the latest patch of its qualified minor at lock generation, and
setup reads no publisher metadata. `scripts/runtime-lock` generates and verifies the lock,
and [development](../docs/development.md#lock-refresh-and-tested-hosts) owns
refreshing it. Offline `make check` holds the lock to its strict parse, its
one URL host, its digests, one `ansible-core` release across every ABI, each
ABI's wheel tags, its floor and that closure, and the collection's units suite
runs every playbook and imports every plugin with nothing but the closure
importable (`TestTheCollectionTestsNameTheLockedClosure`).

**Carried wheels.** Each build carries every file the lock names, so
installation reads no wheel origin ([D248](milestones/backlog.md#d248)).
`make wheels` places them in `internal/controller/runtimelock/wheels`, which
the executable embeds: each comes from the shared cache, or from its locked
URL, and takes its name only once its size and SHA-256 match the lock;
`make build` runs it first. Only a build reaches `files.pythonhosted.org`. A
build that skipped it compiles and carries none, and its `install`
refuses before the plan, naming `make build`; nothing falls back to a download
(`TestAnExecutableWithoutItsWheelsRefusesBeforeThePlan`), and
`TestTheCarriedWheelsAreTheLockedFiles` holds a build to every locked file or
none.

## The controller runtime

**Interpreter.** The runtime runs on the host's own CPython at its versioned
path, `/usr/bin/python<abi>` for an ABI the lock serves, never
`/usr/bin/python3`, so the path fixes the ABI. Setup prefers the interpreter
its receipt names while it still qualifies, so a newer interpreter installed
later never forces a rebuild, and otherwise takes the newest locked ABI. A
candidate qualifies when it meets the [executable rule](#supported-hosts) of
`rpm` and dnf, when the interpreter's standard library and `lib-dynload`
directories are owned by root with no group or other write on them or any
directory above, when `-I -B` runs a probe
that imports `ssl`, `ctypes`, `zlib`, `bz2` and `venv` and reports its version,
cache tag and glibc, and when that glibc is at or above the floor. With no
qualified interpreter, setup adds the host package requirement `python3.X`
for the first locked ABI X.Y whose package is not installed and whose dnf
preview resolves, newest first
([W1](security.md#the-controller-hosts-attacker-model)).
Setup names the package rather than the `python(abi) = X.Y` capability because Fedora's alternative
interpreters omit that provide, while every supported release's package of a
locked ABI, the OS's own `python3` included, provides `python3.X`: RHEL 9
AppStream's `python3.12` and Fedora's `python3.12`.

When every locked ABI's package is installed and no interpreter qualifies, the
`python-runtime` check is not-ready, "no installed interpreter qualifies", and
setup adds no package
(`TestEveryLockedPackageInstalledWithNoQualifyingInterpreterIsNotReady`).

**Build.** The runtime digest is SHA-256 over
`bootwright.controller.runtime-v1`, the lock digest, the ABI and the
interpreter path, NUL-separated. Setup builds it in a stage the
[setup subtree](contexts/controller-record.md#the-setup-subtree) hands out:

1. `python<abi> -I -m venv --without-pip <stage>`, so the OS pip wheel is no
   dependency;
2. each locked wheel of the ABI, and the pip wheel, is copied into the wheel
   cache from the wheels the executable carries, verified for size and SHA-256
   before it is renamed into place; a cached wheel is not copied again;
3. the stage's own Python runs the cached pip wheel as
   `pip install --isolated --no-index --find-links <only the locked files>
   --no-deps --require-hashes --only-binary=:all: --no-compile --no-input
   --disable-pip-version-check` over one `name==version --hash=sha256:...`
   line per locked file, under `env -i` with `LC_ALL=C.UTF-8`,
   `PATH=/usr/sbin:/usr/bin`, `HOME` the stage and `PIP_CONFIG_FILE=/dev/null`;
4. `compileall` writes unchecked-hash bytecode, which `-B` launches still read;
5. the stage must hold no `*.pth`, `sitecustomize.py` or `usercustomize.py`,
   its `pyvenv.cfg` must exclude the system site-packages, and an import probe
   of `ansible`, `jinja2`, `yaml`, `urllib3`, `pyVmomi`, `pyVim.connect` and the standard modules must
   report the locked versions;
6. a `bootwright-python` shim runs the venv's Python with `-I -B`, the one
   interpreter path Ansible uses for a local module;
7. `runtime.json` records the lock digest, ABI, interpreter, Python release
   and `ansible-core` release, and the stage is
   [published](contexts/controller-record.md#the-setup-subtree) whole.

A failure in any step refuses `controller.install` naming the step, with the
remedy `run bootwright install` again, and leaves no runtime under its digest.

**Launch.** Every private Python launch, a lifecycle block's, a bounded run's
and the controller stage's, locates the runtime of this build's lock on the
interpreter the setup receipt names. It refuses `controller.state`, "the
controller runtime for this build (lock `<12 hex>`, Python `<abi>`) is not
prepared", with the remedy `run bootwright install`, when there is no receipt,
a setup is pending, another build's setup record stands or the runtime
directory is missing. The launch guard holds `flock(LOCK_SH)` on the
runtime's `.lock` for the whole Ansible block, so retirement never removes a
runtime in use, then repeats the ownership walk over the runtime directory,
`bin/python`, its target and the interpreter's standard library, and requires
`runtime.json` to name that runtime. It holds no RPM database lock: an OS
Python update during a run is an accepted risk that setup's import probe
detects. The launch is `bin/python -I -B` with only `LC_ALL`, `LANG`, `PATH`,
`HOME` and `TMPDIR` set; no loader invocation and no `OPENSSL_CONF` override,
so the host crypto-policy applies, and no `-S`, because the venv's own `site`
supplies its packages. The supervisor refuses an interpreter that is not
isolated, writes bytecode or is not a venv. Setup holds a runtime to what a
launch requires: one whose `.lock` is not a regular file Bootwright owns is not
ready, and setup retires and rebuilds it rather than adopt it.

**Cache-only rebuild.** A launch that finds only the runtime directory missing
rebuilds it before it refuses: apply, destroy, the controller stage, a bounded
run and diff, once per operation, before anything registers or runs. A
continuation of either verb rebuilds it before it presents its plan, and an
apply refused over an incomplete removal names that removal's continuation,
which rebuilds it, rather than setup. No decision rebuilds it: that refusal
compares the closure from the setup receipt alone, so a cache that lacks a
wheel is reported by the continuation it names. When the
receipt is [complete](contexts/controller-record.md#the-setup-subtree), its interpreter still qualifies at the same path and the
wheel cache holds every locked wheel of its ABI and the installer, the launch
waits for `controller/install/lock` (it never refuses a held lock as busy), repeats those
checks under it, and builds and publishes the runtime exactly as setup does
from the cache alone: no network, no confirmation and no change to the setup
record, so it is a store-internal effect rather than a setup. A runtime another
launch published while it waited is adopted. It refuses with the message above
and `run bootwright install` when a locked wheel is missing, the interpreter no
longer qualifies or the receipt is incomplete, and a build that fails once
every wheel is cached refuses `controller.state`, "the controller runtime for
this build (…) could not be rebuilt from the wheel cache: `<cause>`", with the
same remedy, `<cause>` being the build's own first message rather than its
setup remedy. Each refusal keeps that code and remedy whatever the setup store
reports for the transaction it ran in. `status` changes nothing: it never rebuilds, and offers
`bootwright install` while the directory is missing.

**Continuation runtime.** A continuation runs in the runtime of the
[execution closure](state-reconciliation.md#dependency-safety-during-recovery)
its operation froze, not the receipt's: under this build's lock a closure of
another locked ABI names the runtime on `/usr/bin/python<ABI>`, which the
continuation locates and rebuilds from the cache under the same conditions,
that interpreter qualifying in place of the receipt's. Apply never rewrites
the receipt. When that interpreter no longer qualifies or the cache lacks one
of its wheels, it refuses `engine.runtime-unprepared` naming the Python it
registered with and the reason, with the exits that remain (the removal that
takes back what it owns, or the deletion that abandons it), never an install,
which keeps only the Python it selects. Setup keeps the current and previous
runtimes and their wheels, so one install that moves the receipt to another
ABI leaves a frozen runtime in place; setup keeps an ABI an unfinished
operation froze only while its runtime is the current or previous one.

**Automation.** The automation is no part of any setup identity. Each
invocation that launches Ansible extracts the embedded tree once into
root-owned staging under `/var/lib/bootwright-staging`, reads it back against
the embedded files and the automation digest, and runs every Ansible of that
invocation from it; the lifecycle runner shares one extraction per invocation,
the controller stage's installer extracts its own. Every adapter process
inherits the extraction's exclusive lock, so the staging sweep never removes a
tree a descendant still runs from, and the invocation releases it at its end.
The digest covers every embedded automation file except documentation, the
collection's root `README` and `CHANGELOG`
([D14](milestones/backlog.md#d14)), under a domain version of its own,
and an extraction holds exactly what it covers. An `ansible/`-only fix
therefore needs a build and an apply, never a setup.

## Host packages

`BaselineHostRequirements` and `StageHostRequirements` in
`internal/controller/prerequisites/hostpackages.go` name the host packages by
name or RPM capability, and `TestHostPackageTableMatchesTheRequirements` holds
this table to them. The table owns each closure's selecting condition; every
other statement of a closure names its row and links here.

| Scope | Selected when | Requirements |
| --- | --- | --- |
| Baseline (setup) | always | `openssh-clients` |
| Baseline (setup) | no qualified interpreter, and a locked ABI's package not installed | `python3.X` |
| Stage | container runtime: a managed service placed on the controller Machine, or a libvirt provider hosted on it, whose emulated BMC runs as a container | `podman` |
| Stage | libvirt client: a libvirt provider hosted on the controller Machine, or any Machine a libvirt provider hosts, derived from placements with no Machine role declared | `libvirt-client` |
| Stage | hypervisor: a libvirt provider hosted on the controller Machine | `libvirt-daemon`, `libvirt-daemon-driver-network`, `libvirt-daemon-driver-qemu`, `libvirt-daemon-driver-storage-core`, `qemu-img`, `qemu-kvm-core`, `swtpm`, `swtpm-tools` |
| Stage | installer media: an Anaconda installation, Agent Linux root preflight or a provided Machine's [hosted DVD pin](managed-os.md#hosted-dvd-pin) publishes through an artifact server on the controller Machine | `lorax`, `xorriso`, `squashfs-tools`, `e2fsprogs`, `binutils` |
| Stage | image mirror: the managed image mirror's `Registry` placed on the controller Machine | `skopeo` |
| Stage | `nmstate`: an agent-installed OpenShiftCluster with a node that references a declared Machine | `nmstate` |
| Stage | `iputils`: an agent-installed OpenShiftCluster with at least two nodes on the `baremetal` platform and an OpenShift-sourced IPv4 virtual IP in a managed libvirt Network of a provider hosted on the controller Machine | `iputils` |

`podman` runs only the containers a context places on the controller Machine:
a managed service whose `machineRef` names it, and the emulated BMC a libvirt
provider hosted on it runs. A controller that runs neither never receives it,
and no Machine declares it ([hardware and substrate](api/machines.md#hardware-and-substrate),
[D247](milestones/backlog.md#d247)). The hypervisor closure names
`qemu-kvm-core`, not the `qemu-kvm` metapackage, which on Fedora also pulls
every QEMU display, audio and block module, because a guest uses only devices
the QEMU core builds in ([domain](substrates.md#machine-realization)).
A container placed on any other Machine, reached over SSH, gets its runtime
there: a libvirt provider's host block installs `podman` with its hypervisor
closure ([hypervisor closure](substrates.md#provider-host-realization)), and a
managed service's apply proves `/usr/bin/podman` runs and refuses naming the
Machine and the package when it does not
([managed service refusals](infrastructure-services.md#host-reservations)).
`skopeo` serves only the [image fill](infrastructure-services.md#mirror-host),
which runs after the stage; on any other mirror host the fill proves it.
An entry names no version; the grammar admits `name = EVR` and no entry uses
it until a specific version issue appears.

**Presence** is `rpm -q --whatprovides` run as the invoking user with no
version logic and no repository access. A versioned capability is queried by
its bare name and matches an installed provider's exact `PROVIDENEVRS` entry,
because rpm reads a whole `name = EVR` string as one provide name.

**Preview** runs as root,
`dnf install --assumeno --setopt=install_weak_deps=False -- <missing>`, before
confirmation. Its standard output is display text, bounded to 64 KiB, with every control
character but newline and tab replaced by `?` (`sanitize` in
`internal/controller/hostdnf`, `TestThePreviewIsBoundedDisplayText`), and shown
unparsed in the plan, never parsed for a decision, because dnf4 and dnf5 render
it differently; its expected exit status 1 is no error. A "no match" for a
requirement and a dependency-resolution failure each refuse `controller.install`
naming the requirement and dnf's last error line, with the remedy of fixing
the host's dnf configuration. A line naming `glibc*`, `libgcc`, `kernel*`,
`systemd*`, `openssl-libs` or the selected `python3.X` appends one
informational note, "this install also adds or updates core packages (glibc); dnf
applies it as for any package install", and never refuses
([W3](security.md#the-controller-hosts-attacker-model)).

**Install** runs as root,
`dnf install --assumeyes --setopt=install_weak_deps=False -- <missing>`, its
output streamed into the run's log. Presence is then read again and must
report nothing missing, or the install refuses `controller.install`, "dnf
finished but nothing provides `<requirement>`", with the remedy of checking
the host's dnf configuration and running `install` again. The evidence records
each requirement's provider NEVRA and the repository `dnf repoquery
--installed` reports for it, because rpm reads no `%{FROM_REPO}`. dnf may
resolve differently between the preview and the install when its metadata
refreshes; the install's output and the recorded NEVRAs are the truth.

**The transaction's added set.** Under `controller/install/lock`, the install
lists every installed package with `rpm -qa` and its `NAME`, `EPOCHNUM`,
`VERSION`, `RELEASE`, `ARCH`, `INSTALLTIME` and `INSTALLTID` before and after the dnf
transaction (an imported `gpg-pubkey` is no package and is skipped). Before dnf
runs, the pending intent records the transaction's start second and the name
and architecture of every package held before it, at most 16384, or the
install refuses `controller.install` naming the bound, with the remedy of
removing the packages the host no longer needs. The packages it added are
those listed after whose name and architecture no package held before and
whose install time lies between the start and the second dnf returned, so an
upgrade of a package already on the host is never among them; each is
recorded by NEVRA and install time in the pending intent as soon as the
package step completes (`TestTheReceiptRecordsWhatTheInstallTransactionAdded`).
A package step that fails or is interrupted after it recorded the held
identities leaves them in the pending intent, and the next install, before
any other step, lists the packages again and records what the transaction
added against them; the window then ends at that listing or at the start
plus dnf's one-hour install deadline, whichever is earlier, so a package
another tool installs after the window ends is not counted
(`TestASetupThatFailsAfterDnfResumesWithItsAddedSet`,
`TestAResumedTransactionWindowEndsAtTheInstallDeadline`).
An install counts the packages in its window only when they share one rpm
transaction (`INSTALLTID`), and a resumed one only when the packages its
interrupted step requested are installed, since an rpm transaction installs
all of its packages or none. Otherwise it refuses `controller.install`,
counting the packages and naming at most 16, the pending intent stays, and the
remedy is `uninstall --keep-packages`, then `install` again; because
uninstall refuses while a context exists, the remedy first names destroying
each environment and deleting each context (`OwnTransactionAdded`,
`TestAResumedTransactionRefusesAnotherTransactionsPackages`,
`TestAResumedTransactionThatNeverRanRefusesAnotherTransactionsPackages`). The receipt carries
forward every earlier install's set beside this one's, keeping only the
members a fresh listing still reports with the recorded install time, so a
package removed, or removed and installed again, drops out
(`TestACarriedAddedSetDropsWhatIsGone`). The set holds at most 1024 packages;
past it setup goes on and records an empty set with the `addedOverflow` flag
on the pending intent and the receipt, reports the informational
`controller.added-set-overflow` line, and never records a partial set again,
because the flag stays once set and every later install carries it. Uninstall
then removes no package, with or without `--keep-packages`, and its plan and
result say the install record could not hold the set, so it keeps every host
package (`TestTheAddedSetPastItsBoundIsRecordedAsOverflowAndStaysSo`,
`TestAnUninstallOfAnOverflowedAddedSetKeepsEveryPackageAndSaysWhy`).
A package another tool installs in its own rpm transaction during the dnf
transaction therefore refuses the install rather than counting as added. The set is never read from dnf's output.

`rpm` and `dnf` get a clean environment, `LC_ALL=C` and
`PATH=/usr/sbin:/usr/bin`, stdin from `/dev/null`, a bounded run time and
bounded output, and only the admitted [route](#egress-and-local-effects). They
are never passed `--allowerasing`, `--nogpgcheck`, `--repofrompath`,
`--enablerepo` or `--releasever`. The host's dnf configuration owns
repositories, mirrors and metalink, Satellite or RHSM, `gpgcheck` and its
keys, `proxy=`, versionlock, excludes, protected packages and plugins
([W2](security.md#the-controller-hosts-attacker-model)); Bootwright never
edits a repository and installs whatever the host's enabled repositories
provide, on RHEL as on Fedora. A host that already holds every package makes
no dnf call. The Ceph node's own package path is unchanged.

## The setup flow

`install`, `install --dry-run` and `install --check` without an explicit context
select no context. They ignore the invoking user's current selection and
resolve no desired state. This allows preparation before context creation or
Environment import and makes one prepared host serve every context on it.
Setup uses the [invoking environment's acquisition route](#the-context-free-acquisition-route).

A contextual installation check requires an explicit `--context <name>` with
`--check`. An empty `--context=` selects the baseline. The check reads the
named context's admitted effective input. An empty context returns
`context.input` with the import command. It uses the controller stage's
tool selection and checks local presence in the exact managed tool area.
It reads the baseline and context-selected host package requirements through
RPM. It contacts no publisher, mirror, package repository or managed host
and executes no managed tool. It writes no setup or lifecycle record.

The controller stage of [`apply --dry-run`](cli/output.md#preflight) previews work
its plan can prepare. A contextual installation check exits 1 for a prerequisite
that remains missing or unverified, even when a preview marks it pending.
Each check carries its scope, so a negative report names the one command that settles it: `install` for a host prerequisite,
and that context's own `apply --stage controller --context <name>` for anything
its graph selects. A context whose graph selects no target client and no stage
closure of the [host package](#host-packages) table still has a controller
stage, so its only context check, the binding, names
`apply --stage controller --context <name>` too. The report's next command and the diagnostic's remedy are
that one decision. An unmet host prerequisite always wins, because the
prerequisites a context adds cannot be prepared on an unprepared host. Global
SSH flags remain unconsumed by these checks.

| Invocation | Required behavior |
| --- | --- |
| `bootwright install --dry-run` | Inspect the host and its private setup state to plan missing work. Report the ordered actions, RPM requirements by name, and the locked wheel inventory in structured output. A feasible plan exits 0 even when prerequisites are missing or setup was interrupted. Admission refusals exit 1 and retain any plan already computed. |
| `bootwright install --check` | Verify supported host and tool admission, installed-host identity, the locked interpreter and published runtime, baseline RPM presence, a [complete receipt](contexts/controller-record.md#the-setup-subtree) for the current runtime, and state-root admission. Report each observed finding and any remedy. Exit 0 when ready and 1 when a prerequisite is missing, unverified or refused. |
| `bootwright install --check --context <name>` | Report the baseline and context-scoped checks, including one finding per managed executable. Verify the state root and context host binding. Exit 0 when ready and 1 when any requirement is missing, unverified or refused. |
| `bootwright install` | Elevate, then inspect read-only: admission, the installed host, FIPS mode, the untested release and loader preload (informational), the setup state, the interpreter and its runtime and the baseline package presence. A ready host prints the receipt table and `Nothing to do.`, with no network request, confirmation or write. Otherwise run the preview and present the plan, confirm, take `controller/install/lock`, inspect again and refuse a host that moved, record the pending intent, install with dnf, copy the carried wheels, build, verify and publish the runtime, and write the receipt, which clears the pending intent. Publish no binding and touch no controller record. |
| `bootwright apply --dry-run --stage controller --context <name>` | Additionally report that context's own target tools and the stage closures of the [host package](#host-packages) table it selects by `rpm` presence, and its host binding, as context-scoped checks. Contact no publisher and read no repository metadata for them. |

Both install read-only modes can elevate to read private setup state. They
use the local RPM database, perform no dnf call or repository resolution,
read no ambient proxy route, and publish nothing. The preview can name the
first missing locked Python ABI as an RPM requirement. Execution resolves
available candidates against dnf's repositories.

The plan names each action setup takes, in order:

- `discard-setup-state`, when the setup record does not decode as this
  build's format or carries another format: "Discard setup state another Bootwright build wrote
  (`<format>`)", which removes the subtree after confirmation;
- `resume`, when a pending intent is present: "An earlier setup
  (`install-000042`) was interrupted during `<step>`; this run re-inspects the
  host and continues";
- `native-packages`, with the unparsed dnf preview and its core-package note;
- `runtime`, for example "Python 3.14 at /usr/bin/python3.14, ansible-core
  2.21.5: 3 of 7 wheels to copy from this executable (2.1 MB), 4 cached".

A dry run, preflight and an interrupted setup never discover versions: the
lock decides every wheel and the host's dnf every package. A valid dry run
exits successfully with unverified checks visibly labeled; it never reports
completed setup. Preflight requires positive current evidence for all
selected checks; an unbound context is a failure that names its controller
stage when it has one, and otherwise `apply --context <name>`, whose first
apply publishes the binding, distinct from host mismatch, which names the
restored host. Its binding check observes that it is not yet bound and that
its first apply binds it, and stays not ready rather than pending.

`--yes` suppresses ordinary confirmation only. Use the
[ordinary confirmation](cli.md#ordinary-confirmation), with the plan before
the prompt; decline, noninteractive input without `--yes`, or cancellation
starts no setup mutation. Setup changes neither current-context selection nor
Environment input, and claims no context.

## The uninstall flow

`uninstall` is the inverse of `install` on a host that
holds no context ([D209](milestones/backlog.md#d209)). It removes the host
packages an install recorded as its own and every root Bootwright keeps on
this host, whole ([D244](milestones/backlog.md#d244)): the store
`/var/lib/bootwright`, the staging directory `/var/lib/bootwright-staging`,
the [log root](contexts.md#log-root) `/var/log/bootwright`, the
[hosted root](contexts.md#hosted-root) `/var/lib/bootwright-hosted` with any
physical-erase receipts under `machines/<machine>/erase/<op>`, the
[holder root](contexts/locks.md#holder-records) `/run/bootwright-holders` when
no live record remains, and the libvirt image prefix `/var/lib/libvirt/images/bootwright` when it is empty, so the
host is as it was before its first install apart from what the operator or a
context's controller stage added. No context remains, so no operation can
read what those roots hold again. It never removes the Bootwright executable,
a package present before Bootwright, a package a
[controller stage](#the-controller-stage) installed, which no record names, or
what a context realized on an SSH placement host, which no uninstall reaches.
Over a store this build reads it removes no data the operator supplied; a
`--discard-unreadable` of a store this build cannot read removes that store's
[media store](managed-os.md#media-store) with it. Uninstall selects no context, refuses
`--context`, and elevates as install does.

| Invocation | Required behavior |
| --- | --- |
| `bootwright uninstall` | Elevate, take the exclusive root lock and [`controller/install/lock`](contexts/controller-record.md#the-setup-subtree), each refused as busy rather than awaited, and inspect read-only. A host where every root is absent and no tree an interrupted uninstall renamed remains prints `Nothing to do.` and changes nothing. A root without a setup subtree has no receipt, so it names no package to remove. Otherwise run the owned-object proof below, present the plan, confirm, inspect and prove again under the same locks and refuse a host that moved, remove the packages, then remove every root, and report what it removed and what it kept. |
| `bootwright uninstall --keep-packages` | The same, without the package action: no `rpm` erase test, dnf preview or dnf removal, and no refusal that only package removal needs. |
| `bootwright uninstall --discard-unreadable` | Discard what this build cannot read or attribute ([B1216](milestones/m1.md#b1216)): accepted when the store refuses as another build's (a registry of another version, or state without a registry), when this build's registry stands beside an entry it cannot attribute and names no context, or when the store is readable and holds no context; it then also takes the guest disks under the libvirt image prefix, and a store this build cannot read goes whole, its media store included. It takes the same locks, a held `controller/install/lock` included when one stands there, runs the same owned-object proof, and removes every root and the image prefix whole. It never removes a package, and reads no receipt of a store it cannot read, so it runs no `rpm` or dnf and reads no egress route. A malformed registry of this build, a store listing that fails, changes while read or outgrows its bound, an I/O, busy or permission refusal, and a registry this build decodes that names any context or a media store holding any image, beside an unattributed entry too, still refuse as the plain uninstall does (`TestADiscardBesideAnUnattributedEntryStillRefusesContextsAndMedia`, `TestADiscardRefusesAListingOrReadFailureOfTheStore`). With `--keep-packages` it is a usage error. It knows no path an earlier build used. |

`uninstall --dry-run` uses the same inspection before presenting its planned changes. It checks package dependencies with the RPM erase test and performs no dnf transaction, confirmation or removal.

**Refusals before any effect.** Each refuses `controller.uninstall` with the
remedy named, unless it names another code:

- without `--discard-unreadable`, a store this build cannot read refuses with
  the store's own refusal and remedy, because uninstall cannot prove it holds
  no context; that remedy names `--discard-unreadable` as the exit once no
  environment of the other build remains;
- a registry that names any context, active or reserved, refuses naming each
  one, with the remedy "destroy each environment
  (`bootwright destroy --context <name>`) and delete each context
  (`bootwright context delete --name <name> --purge`), then run
  bootwright uninstall again";
- a [media store](managed-os.md#media-store) holding any image, record or kept
  stage refuses naming each image, with the remedy
  `bootwright catalog media delete --name <image>` for each, because uninstall
  of a store this build reads never deletes media the operator supplied;
- a host artifact catalog holding any registration refuses naming each entry,
  with the remedy `bootwright catalog artifact delete --name <name>` for each;
- a staging extraction another process holds refuses `context.busy` with a
  retry remedy;
- each root that exists must be a directory `root:root` owns, writable by no
  group or other, not a link, not a mount point (a bind mount included, since
  no rename in its parent can move one) and on its parent's device, or
  uninstall refuses naming it
  (`TestAnUninstallRefusesAMountedRootOrStagingBeforeAnyEffect`,
  `TestAnUninstallNamesGuestDisksAndRefusesForeignRoots`);
- any Bootwright-owned object the owned-object proof below
  finds refuses naming each, such as "libvirt domain bootwright-lab-rhel-01",
  with the remedy to destroy the context that owns it with a build that reads
  it, or remove it by hand, then run uninstall again; a proof that cannot
  answer refuses with what it could not read;
- without `--discard-unreadable`, any entry under
  `/var/lib/libvirt/images/bootwright` refuses naming each as guest disks no
  removal took back, with the remedy
  `bootwright uninstall --discard-unreadable`, because they may hold
  data; a discard removes them only after its plan names each guest disk
  entry and the operator confirms;
- without `--keep-packages`, a setup record that carries a pending intent, or
  that does not decode as this build's format, refuses, because the
  packages that install added are not known: "an earlier install (`<id>`) was
  interrupted before it recorded what it installed" or "the install record was
  written by another Bootwright build", with the remedy "run
  bootwright install, then run bootwright uninstall
  again; or pass --keep-packages to leave every host package";
- without `--keep-packages`, a package to remove that another installed
  package requires refuses naming the dependent packages rpm reports, with the
  remedy "remove the dependent packages first, or pass --keep-packages".

**Packages.** The packages to remove are the members of the receipt's
[added set](#host-packages) still installed, matched by name, architecture
and install time in an `rpm -qa` listing, each named as rpm and dnf select one installed package,
`name-version-release.arch`. A package present before Bootwright, a
dependency it already had included, is never in the set, and one the host no
longer has drops out. A member listed with another install time was removed
and installed again, or updated, since the transaction added it: it is not
the package Bootwright installed, so it stays, and the plan names it among
what uninstall keeps (`TestAnUninstallLeavesAPackageInstalledAgain`). Before the plan, as root,
`rpm --erase --test -- <names>` must succeed; a failure that names a dependent
outside the set is the refusal above, and any other failure refuses with rpm's
own message. The plan then shows, as display text bounded and sanitized as
install's preview is and never read for a decision,
`dnf remove --assumeno --setopt=clean_requirements_on_remove=False -- <names>`.
The removal runs
`dnf remove --assumeyes --setopt=clean_requirements_on_remove=False -- <names>`,
so dnf removes exactly the names and no dependency it would call unused, with
the environment, executable qualification and dnf configuration ownership of
an [install](#host-packages), and streams what dnf prints to the terminal with
each line [display-escaped](cli/output.md#human-output)
(`TestDnfRemovalOutputReachesTheTerminalEscaped`).
`rpm -qa` before and after it then proves the result: a name still listed
refuses `controller.uninstall`, "dnf did not remove `<names>`", with the remedy
of reviewing the host's dnf configuration and running uninstall again, and a
package gone that is not in the set refuses, "dnf also removed packages no
install transaction added: `<names>`", with the remedy of reinstalling them
and running uninstall again (`TestAnUninstallRemovesExactlyTheInstallTransaction`).
A package removal that fails removes no state, so the receipt that names what
to remove survives for the next run.

**The owned-object proof.** Before the plan and again after confirmation,
under the same locks and as root, uninstall proves that no object
Bootwright's names or ownership metadata mark remains on this host
(`internal/controller/hostowned`): libvirt domains and networks on
`qemu:///system` named `bootwright-*` or whose inactive XML carries the
metadata namespace `https://bootwright.io/substrate/v1`, pools named
`bootwright-*` or targeting the image prefix or beneath it, systemd loaded
units and unit files named `bootwright-*`, quadlet sources
`/etc/containers/systemd/bootwright-*.container`, and podman containers named
`bootwright-*`. It fails closed: a missing `virsh` counts as no libvirt only
when no socket exists under `/run/libvirt`, a missing `podman` as no
container and a missing quadlet directory as no source, a missing
`systemctl` refuses, and any non-zero exit, unparseable output or listing
beyond its bound refuses, except that a unit-file listing exiting 1 with no
output on either stream is systemd's answer that no unit file matches and
counts as none ([B1239](milestones/m1.md#b1239),
`TestAHostWithoutLibvirtOrPodmanHoldsNothingOwned`). `virsh`, `systemctl` and `podman` are qualified by the
[executable rule](#supported-hosts) of `rpm` and dnf and run with a fixed
environment and a bounded output. Its limits: it sees only what those tools list now, so it
cannot see a process of an older build that holds no lock, nor anything on an
SSH placement host, whose hosted content stays. A command of another build is
detected only through the locks this build takes, the root lock and
`controller/install/lock`, and a discard reads no context lease of a store it cannot
read, so stop every other build's command before a discard
(`TestEveryOwnedObjectKindIsFound`, `TestTheProofRefusesWhatItCannotRead`).

**State.** After the packages, uninstall renames each root that exists aside
within its own parent, each one atomic rename reached through directories
only, never following a link: `/var/lib/bootwright` to
`/var/lib/.bootwright-uninstall-<32 hex>`, `/var/lib/bootwright-staging` to
`/var/lib/.bootwright-staging-uninstall-<32 hex>`, `/var/lib/bootwright-hosted`
to `/var/lib/.bootwright-hosted-uninstall-<32 hex>`, `/var/log/bootwright` to
`/var/log/.bootwright-uninstall-<32 hex>` and
`/var/lib/libvirt/images/bootwright` to
`/var/lib/libvirt/images/.bootwright-uninstall-<32 hex>`. It then syncs each
parent and removes each renamed tree without following a link or crossing a
device. Each parent uninstall renames or
removes a tree within must be root's and writable by no group or other unless
its sticky bit is set, or uninstall refuses naming that parent before any
effect (`TestAnUninstallRefusesAParentAnotherUserMayWrite`). A renamed tree
that no longer reads as the one inspected is renamed back, never replacing an
entry, and refuses
(`TestAnUninstallRenamesBackATreeThatChangedAcrossItsRename`). Once the store
is renamed no command finds a store, so every one reports a missing install.
An uninstall or discard interrupted after a rename is finished by the next
one, which removes every directory of those names it finds in `/var/lib`, `/var/log` and
`/var/lib/libvirt/images`, owned by `root:root`, and reports them
(`TestTheNextUninstallFinishesAnInterruptedDiscard`). Install ignores them.

The plan names each action in order, then what stays:

- `remove-host-packages`, "Remove the host packages install added: `<names>`",
  with dnf's unparsed preview; absent with `--keep-packages` or when no package
  remains to remove;
- `remove-state`, "Remove Bootwright's state on this host:", naming each root
  that exists with what it holds: the store (the install record, runtimes,
  wheel cache, controller record and tools), the staging directory, the log
  root (operation logs and run output), the hosted root (what contexts
  realized on this host, physical-erase receipts included) and the empty
  image prefix;
- `discard`, in place of `remove-state` with `--discard-unreadable`, "Discard
  what this build cannot read or attribute, with everything beneath it:",
  naming the same roots, the store with its own refusal when this build cannot
  read it, and the image prefix with each guest disk entry; over a store this
  build cannot read it also states that the discard
  [abandons](contexts.md#permanent-deletion) every context that store holds,
  that their objects outside this host and their custodied access, such as an
  administrator kubeconfig, cannot be listed, and that nothing names them
  afterwards, and the confirmation asks to abandon them
  (`TestADiscardOfAnUnreadableStoreNamesWhatItAbandons`);
- `finish-removal`, when an interrupted uninstall left renamed trees, naming
  them;
- what stays: each package marked `present before bootwright`, and, with
  `--keep-packages`, each package install added, with `--discard-unreadable`
  every host package, and always the packages present before Bootwright, the
  packages a controller stage installed, the executable itself and what a
  context realized on an SSH placement host.

The inspection after confirmation repeats the erase test and the preview
check before dnf removes anything, so a dependent installed meanwhile still
refuses; one another dnf installs after that last test is an accepted window.
A media stage a running `catalog media add` holds refuses `context.busy`; an
abandoned stage goes with the state. What is not Bootwright's is left in place
(`TestAnUninstallLeavesWhatIsNotItsOwn`). Each renamed tree is locked while a
run removes it, so a second run refuses busy, and renamed trees go before the
run's own renames, so a failing rename strands none. A state removal that
fails after the packages names the packages already removed
(`TestAnUninstallNeverRemovesAPackagePresentBeforeBootwright`,
`TestAnUninstallWhoseStateFailsNamesTheRemovedPackages`).

`--yes` suppresses the [ordinary confirmation](cli.md#ordinary-confirmation)
only; decline, noninteractive input without `--yes`, or cancellation removes
nothing. What dnf prints during an uninstall is kept in no setup run.

## The controller stage

`apply --stage controller` installs the prerequisites one context's own graph
selects. It is one block in that context's lifecycle plan, or two when its
clients are read from a managed artifact mirror, planned by its
capability from effective state alone and frozen before any effect: the target
client requirements the graph names, the closures it selects with the
[host package](#host-packages) requirements each one names, the libvirt
intent, and the controller Machine's normalized proxy choice. Each stage closure is selected
by its row of the [host package](#host-packages) table and by nothing else; the
[hypervisor closure](substrates.md#provider-host-realization) and the
[installer-media tooling](managed-os.md#installation) name the contracts that
realize them. No closure forces another into the request. The plan presents each selected
requirement by name, `install-host-package <requirement>`; planning reads no
host, so it names what the closures require, and a requirement the host
already provides is left as it is.

Target clients are selected only by the steps that run them: a container
cluster's install and a provider arm's Machines
(`TestEveryToolConsumerIsAStepOwningObject`). OpenShift/OKD clients
(`oc`, `kubectl`) and installer match the selected release; Kubernetes
consumers select Helm. A vSphere provider uses pyVmomi in the locked Python runtime;
a KubeVirt provider some Machine references selects upstream `virtctl`. An
add-on or package providing `kubevirt` selects nothing, since no add-on step
runs `virtctl`. They resolve under the version
intent the Environment's [`dependencyVersions`](api/environment.md#dependency-versions)
declares. OpenShift/OKD installer and clients remain tied to the target
release. A cluster pinned to a release image still selects its clients from
the declared `release.version`; without that version the stage refuses rather
than inferring a client release from the image. Helm and `virtctl`
take the release the build's [tool table](#the-tool-table) names as their
default unless the Environment declares one. No graph shape selects a
standalone `kubectl`, and [dependency versions](api/environment.md#dependency-versions)
name no `kubectl` key; the table's pin serves none. No remote target discovery
or automatic compatibility inference is required, and no stage resolves a newest release. A host package is
whatever the host's repositories provide. The `nmstate` package serves the
installer's `nmstatectl gc` invocation; the `iputils` package serves the
virtual-IP duplicate-address probe.

A declared [artifact mirror](api/environment.md#artifact-mirror) serves every
public-origin client in place of its publisher, verified against the system
trust store plus its optional `trustBundleRef` anchor, which the stage's
request names and its downloading attempt is lent; `apply --dry-run` proves the
mirror holds each file at its pinned size before the stage runs. A managed
mirror splits the stage: `controller-prerequisites` installs its
[host packages](#host-packages) and `controller-mirrored-clients`, which
requires the mirror's `ArtifactServer`, publishes the whole client closure,
vendor clients included, into the one area this context's binding names. The
mirror's server and fill run between them on their
[mirror host](infrastructure-services.md#mirror-host), which may be the
controller Machine: there both run locally, after the container runtime the
first block installs. The packages half names no area and retires none, and
`apply --stage controller` runs the mirror's blocks too. A
[preparation](managed-os.md#automatic-root-disk-discovery) fills no mirror, so
it plans the packages half alone
(`TestAPreparationPlansNoClientFromAnUnfilledMirror`). A client at the default
release its tool table names is acquired by the size
and SHA-256 that table holds, frozen into the stage's request, and no publisher
metadata is read for it, from its publisher or from a
[artifact mirror](api/environment.md#artifact-mirror) alike. Every other
release's SHA-256 comes from its publisher's own metadata, read over TLS to
that publisher and never from a mirror
([dependency versions](api/environment.md#dependency-versions)). The adapter
verifies the source against the frozen SHA-256 before extraction. No
publisher signature is verified for any tool, so the table, or that TLS and
the publisher's metadata, are the whole authenticity a source has, a named
widening of [publisher authenticity](security.md#cryptography-and-supply-chain):

| Tool | A release other than the table's default resolved from | Its SHA-256 from |
| --- | --- | --- |
| OpenShift `oc`, `kubectl` and installer | the declared release | `sha256sum.txt` beside the archive on `mirror.openshift.com` |
| OKD `oc`, `kubectl` and installer | the declared release's GitHub release | the release asset's digest, else `sha256sum.txt` beside the archive |
| Helm | the `helm/helm` GitHub release | `<archive>.sha256sum` on `get.helm.sh` |
| `govc` | the `vmware/govmomi` GitHub release | the release asset's digest, else the release's `checksums.txt` |
| `virtctl` | the `kubevirt/kubevirt` GitHub release | the release asset's digest; a release without one refuses |

The stage is planned on every apply. A context that selects nothing beyond the
host baseline contributes the one block with an empty request: no tool, no
package, every closure off and the route. Its run clears `tools` on the
binding and retires every sealed area no binding names, so a context whose
selection drops to the baseline gives back the area its earlier clients held
(`TestAnApplyDroppingToTheBaselineClearsTheBindingAndRetiresTheArea`). An area
another context reserved and has not sealed is a running stage's intent and
stays (`TestABaselineStageKeepsAnAreaAnotherContextReservedUnsealed`).

The block first reads what is missing. Presence reads each selected host
package requirement, and the target clients are recovered from retained
identities alone, which reads no publisher metadata. A host that already
provides every selected requirement and carries every selected client reports
`unchanged` without dnf, acquisition, repository access or publication. Only
missing tools are resolved.

Before any effect the attempt records its intent, the
[preparation](state-reconciliation.md#state-machine) of its running attempt:
the requirements it is about to ask dnf for and the exact tool source
identities it is about to add, which are first retained in the shared
controller record. The host's repositories decide the libvirt release: the
Environment names none, and the frozen request's `libvirt` member is the
constant `latest` when the libvirt client or the hypervisor is selected and
empty otherwise. A frozen request with any other value refuses before
anything is read.

Missing host packages are installed as root under `controller/install/lock`, so setup and
another context's stage never run dnf beside it; a busy lock refuses rather
than waits. Under the lock the stage refuses an interrupted or foreign setup
record as a launch does, reads presence again and asks only for what is still
missing, previews and installs as [host packages](#host-packages) does,
writing the preview's display text and the install's output into the
attempt's output; cancelling the install sends `SIGTERM` to dnf's process
group. A preview that finds no match or cannot resolve the install refuses,
and the attempt is failed with nothing changed. A failed install, which may
have changed the host, leaves the attempt unknown, and its resolution reads
presence again, which proves the closure complete or absent: the stage records
no evidence that can stay unknown, and a reading it cannot make is its failure. When the controller Machine selects a proxy, dnf receives that
route as `https_proxy` and `no_proxy`.

Target clients are published into a
[tool area](contexts/controller-record.md#tool-areas) named by the digest of
that exact closure, under its reservation, attribution and sealing rules.
Every successful stage, one that published nothing included, ends by naming
on the context's binding the area it proved, or none when it selects no tool,
and then retires every sealed area no binding names, under the
[retirement rules](contexts/controller-record.md#tool-areas); a retirement that
fails after the area was sealed leaves the attempt unknown, and one that fails
on a stage that changed nothing leaves it failed
(`TestEverySuccessfulStageNamesItsAreaAndRetiresTheRest`,
`TestARetirementFailureKeepsTheStageOutcomeHonest`). The block completes only
after every selected requirement is provided again and every tool it published
is proved present by presence alone and its area sealed. An area an earlier
attempt published but never sealed is sealed by every path that completes the
stage, one that installs a missing host package included; a failure before
the seal attempt of a stage that changed nothing leaves the attempt failed,
and one from the seal attempt on leaves it unknown
(`TestAnInterruptedPublicationNeedsAReplayToSeal`,
`TestAReplayThatInstallsAHostPackageSealsTheInterruptedPublication`,
`TestASealFailureAfterAReplayedHostPackageInstallIsUnknown`). Its evidence names
each requirement's installed providers by NEVRA, and each published tool by
kind, release and source digest. Presence is read through `rpm` alone, so a
host that already holds every package runs no dnf; only the reading after an
install also asks `dnf repoquery --installed` for each provider's repository.

The controller-prerequisites Ansible adapter (request version
`ansiblelocal.requestVersion`) acquires target tools and
nothing else. It receives one frozen request with the block's request digest
as its identity, at least one exact tool source, an acquisition deadline in
seconds for each tool source in order, the tool area it may publish into, the
declared egress, and the lent artifact-mirror anchor as `trust`: the mirror's
host and the private file holding its certificate, both empty when none is
lent. That area's writability is the adapter's authority to
change anything at all; the fixed automation runs from the stage's own staged
extraction ([automation](#the-controller-runtime)). The fixed controller
playbook composes `bootwright.core.controller_prerequisites`. It validates the
request, announces the exact sources it is about to add, which must equal the
sources the stage already recorded as the attempt's intent, and installs no
tool before the runner acknowledges its `prepared` and `continue` records
([adapter result protocol](architecture.md#the-adapter-result-protocol)). It
checks every tool first,
then acquires each missing source at once, at most four together and two from
one host, each in a fixed worker interpreter of its own, started through the bounded
process runner and never forked from the Ansible worker, under its own
deadline, and projects
the tools and reports their evidence one after another in the request's order;
after a refusal it starts no further acquisition and names the first refused
tool in that order. Target archives are
verified before safe extraction of only the named regular members into
private versioned tool locations. Existing files are verified by their
streamed digest, never overwritten. A target source streams to disk under its
own acquisition deadline, each chunk written and digested before the next is
read, and its members stream into place the same way, so neither a source nor
a member is ever held whole in memory; an interrupted transfer leaves only an
unlinked file. Only naming a complete, proved file creates the directories it
is named in, so a refused source or member leaves no directory behind. Before
any member of `openshift-clients` is published, its `oc` must name the frozen
release, for both compatibilities. A released `oc` names its release in its
own bytes: the version, NUL-terminated, overwrites the head of a fixed 93-byte
marker. The bytes must hold exactly one marker stamped with the frozen version
and no unstamped one, or neither `oc` nor `kubectl` is published, and the
retained source is all the refusal leaves. The adapter names this refusal to
Go in a [`refused` record](architecture.md#the-adapter-result-protocol) before
it fails, so its diagnostic's remedy names the release-stamp check and asks
for a `release.version` whose `oc` passes it: the same release reuses the
retained source and refuses again, so restoring sources cannot help. No downloaded tool is ever executed,
so the stamp is read, never asked of the tool. Request, downloads, expanded
members and callback frames have fixed bounds. One connection pool serves each
route, direct or through the proxy, for one tool's source.

An adapter that refuses names one closed class to Go in a
[`refused` record](architecture.md#the-adapter-result-protocol) before it
fails, and never the exception's text: an acquisition names `dns`,
`certificate`, `timeout`, `unreachable`, `proxy`, `status`, `redirect`,
`integrity`, `trust` or `storage`, with the `source` of the tool it was
acquiring, and any other refusal is `internal`. Go maps each class to its
diagnostic and remedy, naming the source's host, and for `storage` the tool
area that source was being written into; `internal`, a class without the
source, and a source the run is not installing keep the
generic adapter failure or break the protocol. A run that failed after
announcing its sources but before Go delivered the `continue` acknowledgement,
which authorizes every frozen tool, installed nothing and is failed; once that
acknowledgement may have been delivered, it is unknown (`protocolRun.unauthorized`,
`TestAClientInstallationThatFailsBeforeAnyAcknowledgementIsFailed`,
`TestAClientInstallationAfterAnAcknowledgedToolStaysUnknown`).

The adapter alone proves the retained source and member digests and the `oc`
release stamp before publication. Go verifies the published target inventory
by presence as non-directory entries and retained-source size where known; it does not
stream source archives or reread published member bytes. Subsequent readiness
uses the same presence-only proof, so a client already in a sealed area has
neither its digest nor its release stamp read again.

Every other block of the plan runs the clients this stage installed, and
locates each executable through this block alone, from what the block proved
in the apply whose effects the asking operation runs over: that apply, or the
apply a removal takes back, because the stage's own removal retains and proves
no closure. That proof names the tool area and the exact bytes of each client,
so the stage recovers the closure from the retained identities of exactly
those clients and answers with the file the proved area holds. The host's
retained sources are shared, so recovering the closure from all of them could
name an area another context published and this one never did. An apply that proved no
completed stage, a closure only partly retained or naming another area, an
area that does not exist, or one without the file answers that the executable
is not installed and names `apply --stage controller`, and no search path is
ever consulted instead.

Each client source has an acquisition deadline of 2 minutes plus its declared
bytes at 512 KiB/s, rounded up to a whole second. A non-default release's
declared bytes are its GitHub release asset's size, else the source's HTTP
`Content-Length`; a size that is absent, not positive or above 1 GiB
(`maxToolSourceBytes` in `internal/controller/bundlelocal/tools.go`) refuses
before acquisition (`TestAPublisherSizeThatIsAbsentNotPositiveOrOverTheBoundRefuses`). A tool publication's
deadline is the controller run's 10 minutes plus the acquisition deadline of
every tool source it selects, held to the controller stage's 2-hour ceiling; a
closure whose deadline would pass that ceiling is refused before Ansible
starts, so the ceiling never shortens a run it admits. The
[bounds table](contexts.md#storage-locking-and-publication) names both
constants.

Because the stage is a lifecycle block, what dnf and its Ansible print is
retained as that block's [attempt output](cli/output.md#private-operation-logs),
exactly as every other adapter run's is.

The closure is shared host state. Two contexts selecting the same clients prove
the same sealed files, a different closure gets its own area, and removing a
context retains both: destroying a context uninstalls no host package and
deletes no tool area, so resolving the stage's removal runs nothing and is
always its completion. Only deleting the context drops its binding, and the
area no remaining binding names is then retired. Recovery is idempotent rather than compensating:
dnf installs only what is missing and publication verifies existing bytes
instead of overwriting them, so an interrupted stage is completed by repeating
it. `apply --dry-run --stage controller --context <name>` reports the same closures by
presence, one check each for the stage closures of the [host package](#host-packages)
table the context selects, read through the same requirements, and requires
every one of them; it names this command when one
is not yet installed. Setup remains the owner of the host baseline, and this
stage never installs it, creates a context's binding, or claims another
context's resources; it only names a [tool area](contexts/controller-record.md#tool-areas)
on the binding that exists.

A failure this stage meets in an adapter it shares with setup (the tool
catalog, its publisher metadata, transport, acquisition or trust, or the host's
dnf), or in this stage's own Ansible run, keeps its own diagnostic code and names
this stage's own `bootwright apply --stage controller --context <name>` as
what settles it, never `install`, which installs nothing a context selects.
`apply --dry-run --stage controller --context <name>` names the same command for the same
failures it meets while it recovers that context's clients by presence. That
remedy offers the correction alone, even for a publisher the host could not
reach or resolve: the block froze the controller Machine's proxy choice it
acquires over, and the failed apply holding it can only be
[continued over its exact input](state-reconciliation.md#state-machine), so
another route is nothing that command can settle. A refusal of the controller
record that an apply or this stage meets names its own remedy: a host without
completed setup names `bootwright install` and then the refused command, another
host names the host the state belongs to, and a context bound elsewhere names
its bound Machine input or a new context. A publication of the controller
record whose outcome is unknown names, once storage is healthy,
`bootwright apply --context <name>` while an apply binds the context, reserves
host resources, reserves, attributes, seals or retires a tool area, or retains tool
sources; `bootwright destroy --context <name>` while a destroy releases its
reservations; and `bootwright context delete --name <name> --purge` while a
context deletion, which the registry already records, drops the context's
binding and reservations and retires the tool area only that binding named
(`TestAnUnknownControllerPublicationNamesTheApplyThatMetIt`,
`TestAnUnknownControllerPublicationNamesTheDestroyThatMetIt`,
`TestAnUnknownControllerPublicationNamesTheDeletionThatMetIt`).

### The tool table

Each build embeds one tool table,
`internal/controller/tooltable/tooltable.json`, in the format
`tooltable.Format`. For `govc`, Helm, a standalone `kubectl` and `virtctl`, in
that order, it names the minimum release this build accepts
and the default release it installs when an Environment declares none, with
that default's size and SHA-256 from its publisher, and its SPDX license, which
`make tool-table` holds to the publisher's repository. Releases are
`MAJOR.MINOR.PATCH` without a `v`, and the default is at or above the
minimum (`TestTheEmbeddedToolTablePinsEachClientAtOrAboveItsMinimum`). The
table moves only with a new build: when an advisory reaches a default or a
minimum, that build raises both to the first fixed release. The table governs
only the plan of a fresh apply. A settling apply and a removal run the release
the completed apply proved, even below this build's minimum
([lifecycle unit](state-reconciliation.md#lifecycle-unit)), and a continuation
keeps the release its frozen request names
([continuation guards](state-reconciliation.md#continuation-and-removal)), so
a retained release moves to the new default only after a destroy and a fresh
apply. `status` and `diff` report each
client an apply's completed controller stage proved below this build's minimum
([outdated clients](cli.md#outdated-clients)); taking a raised release without
a destroy is declined ([D257](milestones/backlog.md#d257) (1)).

Not yet met: the tool table pins a standalone `kubectl` that no graph shape
selects; tracked as [B1783](milestones/m1.md#b1783).

What each client kind is, beside its releases, has one owner: the descriptor
table `tooltable.Descriptors` in
`internal/controller/tooltable/descriptors.go`, a Go literal and no format.
Each descriptor names the kind, the compatibilities a request may name
(`openshift-install-fips` only `openshift`, `virtctl` only `kubevirt`, the
generic clients none), the archive (`tar.gz` or `binary`), the members a tool
area holds, whether the publisher's origin is public (an `okd` compatibility
always is), and the publisher's location, filename, release repository and
checksum location. Request admission, source URLs, archives, members, mirror
paths, origins, checksum locations and the release metadata contacts derive
from it, byte for byte as before
(`TestEveryDescriptorDerivesTheDefinitionsTheSwitchesBuilt`). The collection
keeps its own copy of the vocabulary in `tool_files`, which a collection test
holds to `testdata/tool_vocabulary.golden`
(`TestTheCollectionAcceptsTheToolVocabularyGoFreezes`). A tool the collection
refuses before any acquisition (its identity, release, source, kind,
compatibility or projection) is named to the runner by that closed reason and
the tool's source, and refuses `controller.unsupported` naming the kind and
release, with the remedy "use one Bootwright build; report this as a defect".

A declared release is compared by its leading `MAJOR.MINOR.PATCH`, a
prerelease suffix ranking below the release it precedes; one below the
minimum, or one without that triple, refuses at plan while its client is
selected ([refusal table](api/environment.md#refusal-table)). The OpenShift and
OKD clients and installer follow the cluster's release and take no minimum.
`make tool-table` reads each default's checksum and size from its publisher
and fails when either differs, and likewise the pinned `go.mod` of a client
whose binary names no module
([the vulnerability gate](security.md#the-vulnerability-gate)), and `make tool-table-outdated` names newer
stable releases; only these contact a publisher, and
[development](../docs/development.md#lock-refresh-and-tested-hosts) owns the
refresh.

## Egress and local effects

[Acquisition origins](security.md#acquisition-origins) classes every origin a
context acquires from and names each artifact's mirror route; this section
owns the controller's own.

With a context, the controller Machine's normalized
[proxy choice](api/machines.md#machine-proxy) is the sole route selection: the
controller stage and context preflight support direct access and qualified
unauthenticated external proxies using the qualified system trust store, whose
`tls-ca-bundle.pem` the adapter reads as its certificate blocks only, ignoring
the `# <label>` lines `update-ca-trust` writes, which may hold UTF-8; only a
connection to the artifact mirror's own host and port adds that mirror's
declared anchor. That route follows the [Proxy endpoint](api/infrastructure-services.md#proxy-dns-ntp-and-registry-deployment)
and [proxy choice](api/infrastructure-services.md#proxy-choice) grammar:
admission refuses an endpoint or bypass entry outside it, and controller
selection proves it again, naming the Proxy or Machine field that breaks it
with a remedy. A managed Proxy, `proxyAuthRef`, `trustBundleRef`, a Proxy with
`httpProxy` but no `httpsProxy`, and every other limit of this executable the
[controller refusal table](api/environment.md#refusal-table) lists refuse
before registration with their remedies, and selection refuses the first of
them naming its field; an `httpProxy` alone names `connection.httpsProxy`,
because every dependency source is HTTPS. Never fall back to direct access or
read Secret material to probe an unsupported route; an authenticated or
privately trusted Proxy needs its own Secrets consumer and recovery
definition. The one Secret the stage and preflight read is the
[artifact mirror](api/environment.md#artifact-mirror)'s anchor, for the
mirror's own host and port.

**No wheel origin.** Setup contacts no wheel origin: every wheel comes from
the executable's [carried wheels](#the-runtime-lock), so pypi.org,
`files.pythonhosted.org` and GitHub are never contacted to install it.

### Locked files and the dnf route

**`install --dry-run` with JSON or YAML output** lists every locked file the
executable carries under `files`: its Python ABI (absent for the pip wheel),
filename, the URL a build fetches it from, and SHA-256.
See the [preview result fields](cli/output.md#json-output).

**The dnf route.** When the admitted route is a proxy, dnf receives it as
`https_proxy` and `no_proxy`, and a `proxy=` in the host's dnf configuration
wins over it. Nothing else ambient is forwarded, and credentials and
`ALL_PROXY` stay unsupported. A local `file://` repository, a DVD, Satellite
or a mirror in dnf's own configuration all serve, and a host that already
holds the packages makes no dnf call.

### The context-free acquisition route

A command that acquires before any context exists has no Environment to select
a route from, so it reads one from the environment that invoked it. An admitted
invocation's parsed flags decide this, never its command path alone, and
Three forms read it. `install` and `uninstall` read it when they can call
dnf. `catalog media add --from-url` reads it to download the image. The
install and uninstall dry runs perform no acquisition.
Every context-backed shape, including `apply --stage controller`,
`apply --dry-run` and every lifecycle block, continues to
take its Machine's normalized proxy choice alone, so one context never acquires
over two routes. A local shape, such as `catalog media add --from-file`, and an
invocation that is not admitted read no route, so neither refuses over nor
forwards a route it never uses.

The route is read from `HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY`, in either
case. An unset environment is direct access. The two spellings of one name set
to different nonempty values refuse rather than resolve, because either choice
discards an explicit operator value. `ALL_PROXY` and every other variable are
ignored, and no proxy configuration file, user profile or package-manager
setting is consulted.

Every approved source is HTTPS, so `HTTPS_PROXY` alone selects the route and
`HTTP_PROXY` without it refuses rather than acquiring directly. The endpoint
is admitted under the declared external Proxy's [endpoint
grammar](api/infrastructure-services.md#proxy-dns-ntp-and-registry-deployment).
An endpoint with `userinfo` refuses, so this route never carries a secret and
needs no Secret consumer. The endpoint's host is recorded in lowercase.

`NO_PROXY` is a comma-separated list of bypass entries, each admitted under the
[proxy choice](api/infrastructure-services.md#proxy-choice) grammar. Entries are
trimmed, deduplicated and bounded by what the controller stage's acquisition may
carry, matching consults no resolver, and a bypass list without a selected
proxy is nothing. An unqualified value refuses before any
privilege escalation, acquisition or local effect, and names the variable to
correct.

The route selects transport only. It never moves a lock digest, wheel digest,
version or approved closure, and it reconfigures nothing on the host. A setup
interrupted and repeated over another route re-inspects and continues, because
nothing it recorded depends on the route.

A publisher setup could not reach or resolve is therefore offered a proxy
through `HTTPS_PROXY`, kept out of `NO_PROXY`, and never an external Proxy on
the controller Machine, which setup does not read; a failure setup meets names
`bootwright install` as what settles it. The same adapter failure met by a
context's controller stage names [that stage](#the-controller-stage) instead.

Local privilege is where this route is qualified. The unprivileged invocation
reads and admits it before `sudo` can prompt, then forwards exactly the
canonical variables to the elevated child, which `env_reset` would otherwise
drop. A sudoers rule that permits neither `SETENV` nor `ALL` refuses that
forwarding, and the refusal, human or JSON, names the `SETENV` tag as its
remedy ([local privilege](cli.md#local-privilege-and-user-identity)); running as
root reads the environment directly. Child processes
still receive no proxy variable of their own: the route reaches the
automation and dnf as request data, exactly as a declared route
does.

Reject a bootstrap dependency on a proxy or other service whose readiness
requires this setup or a subsequent apply. Admission of a reference is not
readiness evidence. TLS verification against system trust, digest checks,
bounded redirects and acquisition limits follow [Security](security.md).
Source URLs contain no credentials; Python, pip, Ansible and executable-path
configuration cannot alter the approved closure.

Controller consumes typed local inspection, host-package, runtime, staging and
tool-publication ports. Requests carry exact target evidence, dependency
identities, authorized actions, route, limits and cancellation. Results report
per-action postconditions and `unchanged`, `changed`, `failed`, `canceled` or
`unknown` outcomes; they contain no raw subprocess transcript. Pure policy
selects and orders actions; composition binds fixed local adapters. Local tool
installation crosses the same controlled
[Go/Ansible boundary](architecture.md#go-and-ansible-responsibility-boundary)
as managed automation. Playbook and role selection is fixed by Bootwright,
never supplied by desired-state input.

## Host identity and shared prerequisites

Controller verifies the executing installed host; a Machine name, address,
DNS answer or `access.local` cannot prove it. `linux-installed-v1` combines the
canonical 32-digit lowercase machine-id, canonical DMI product UUID and root
filesystem UUID. Missing, all-zero or all-ones identity evidence refuses. The
private host digest is SHA-256 over `bootwright.controller.installed-host`, the
provider and those three values, separated by NUL without a trailing separator.
Boot IDs, hostnames, kernel versions and mount namespace IDs are not durable
identity. This preserves an ordinary reboot while detecting relocation that
changes any required evidence.

Acquisition uses bounded trusted file handles, checks procfs/sysfs identity,
compares the executing process and PID 1 mount namespaces, and refuses known
container markers. The root mount's block source must match its trusted
`/dev/disk/by-uuid` entry. Btrfs uses its real block source rather than treating
an anonymous subvolume device number as the filesystem identity. XFS/ext4 also
cross-check the root mount device. Mutable ancestry or identity files refuse;
setup does not repair their permissions. These checks detect observable
substitution and namespace contradictions, not hardware attestation. A complete
clone preserving all three identity values and the relevant namespace view is
indistinguishable; copied identity bytes alone are never a claim of clone
resistance. Full-store restore follows the
[restore boundary](contexts.md#format-and-restore-boundary); a changed host
identity is resolved by
[`bootwright rebind-host`](contexts.md#controller-relationship-and-host-binding).

[Workspace](contexts.md#controller-relationship-and-host-binding) persists the
verified identity and context relationship. Setup prepares the host without
claiming any context and writes no controller record; the first apply that
uses a prepared host creates the [controller record](contexts/controller-record.md)
with this host's identity and publishes its binding. Later operations and
context preflight verify that exact binding under
[controller-host protection](state-reconciliation.md#controller-host-protection);
they never silently rebind.

Host package mutation across every context is serialized by
`controller/install/lock`, which setup, runtime publication and the controller
stage's dnf take; a launch takes none and holds its runtime's `.lock` shared
instead. Root-lock and lease holds and waits follow the
[lock table](contexts.md#storage-locking-and-publication), and preflight holds
a shared root lock when the root exists, for coherent stored evidence. An absent root
reports missing setup with `install` guidance and creates nothing. The OS
package-manager lock is an additional requirement, not a replacement for
Bootwright coordination.

**Setup subtree.** Setup keeps its pending intent, receipt, runtimes and wheel
cache in `/var/lib/bootwright/controller/install/`, beside the
controller record's `controller/record/`, independently versioned as
`prerequisites.SetupStateFormat` and outside the registry; the
[controller record](contexts/controller-record.md#the-setup-subtree) owns its
layout and bounds. Its dnf output is kept under the
[log root](contexts.md#log-root), not here.

**Execution closure.** An operation freezes
`prerequisites.RuntimeClosureFormat`: SHA-256 over that name, the lock
digest and the ABI, with the ABI and `ansible-core` release a refusal names
([dependency safety](state-reconciliation.md#dependency-safety-during-recovery)).
An OS Python z-stream update, an OS release upgrade that keeps the ABI, and any
rebuild with the same lock continue a live operation; a new lock or another
ABI refuses its continuation, naming the build that registered it, whose `install`
restores its runtime from the wheels that build carries, because [retention](#publication-and-interrupted-setup)
keeps only the current and previous runtimes and a setup-format discard keeps
none, or the destroy that takes back what it owns. That `install` restores the
frozen ABI only while setup selects its interpreter: setup keeps the
interpreter its receipt names while it qualifies, so once setup moved to
another ABI, a continuation the destroy cannot replace names the
orphan-acknowledged context deletion as its remaining exit.

No service port or container name is reserved by setup.
[Infrastructure services](infrastructure-services.md#host-reservations) defines
those conflict identities and joins this host coordination through the shared
root lock and the stored reservation record. Dependency readiness never
establishes service ownership or authorizes another context's resources.

## Publication and interrupted setup

Setup's receipt is private durable evidence, separate from lifecycle operation
state and logs, in the [setup subtree](contexts/controller-record.md#the-setup-subtree).
What its dnf prints is kept under the [log root](contexts.md#log-root) in a
[setup run](cli/output.md#setup-run-output), which is troubleshooting material
only: an output that cannot be created or written leaves dnf's output discarded
and never changes the outcome or the receipt, and what an output's name admits
is the [log root](contexts/log-root.md#setup-output)'s. A receipt is no lifecycle operation ID, ownership of the host or
GitOps readiness.

**Intent before effect.** Before dnf or the runtime build runs, setup writes
and synchronizes the pending intent: its setup ID, plan digest, remaining
actions, start time and missing package requirements, as the
[setup record](contexts/controller-record.md#the-setup-subtree) specifies. Each finished action shortens that list, and the
receipt written last clears it. A setup that fails before any dnf transaction
began, as a failed wheel copy does, also clears it, because a runtime
publishes only whole and nothing else changed, so the runtime a kept receipt
names still launches. Interrupted or failed setup may leave approved
packages installed; nothing is rolled back, and install never removes a
package: only [uninstall](#the-uninstall-flow) removes what a receipt records.

**An unknown outcome blocks every consumer.** A launch that finds the pending
intent refuses `controller.state`, "a controller setup (`install-000042`) was
interrupted before it finished", with the remedy `run bootwright install` or,
when it keeps a receipt, the `install` of the build whose lock that receipt names,
which keeps its runtime. Setup itself
re-inspects: its plan names the interrupted run and the step it stopped in and
asks for confirmation, then installs only what is still missing and publishes
a runtime only whole, so both effects are idempotent. No stranded, abandoned
or canceled receipt exists, and no setup refuses an earlier one's route or
executable.

**Format healing.** A setup record that does not decode as this build's
format, or a setup subtree holding an entry this build does not list, is
another build's; a record or subtree that cannot be read for an I/O, bound or
permission reason refuses, setup and `uninstall` alike, and is kept
for the operator to repair; setup's read and its locked transaction judge it alike. Setup plans "Discard setup state another
Bootwright build wrote (`<format>`)", removes the subtree after confirmation,
taking every runtime's `.lock` exclusively without waiting; a runtime a
running command holds refuses the discard as `context.busy` and removes
nothing (`TestDiscardRefusesWhileALaunchHoldsARuntime`); otherwise it
proceeds. Because the discard removes every runtime and the wheel cache, the
plan treats them as absent: its `runtime` row counts every locked wheel as one
to copy, and setup copies, builds and publishes the runtime before the
receipt names it. A launch refuses as the
[setup subtree](contexts/controller-record.md#the-setup-subtree) states. A
future setup-format change therefore never leaves setup
unable to heal its own state, but the discard also removes the previous
runtime: an operation registered under the discarded closure continues only
through its registering build's `install`, which copies the wheels
that build carries again and discards this build's subtree in turn, or through the removal that supersedes it.

**Publication.** A runtime is published only whole, as the
[setup subtree](contexts/controller-record.md#the-setup-subtree) defines.

**Retention.** Setup's outputs follow the
[log root](contexts/log-root.md#setup-output). The receipt names the current runtime and the
record's `runtimes` the current and the immediately previous distinct one. After
each setup that writes its receipt, under the same `controller/install/lock` and before it
reports:

- every published runtime but those two is retired, each under
  `flock(LOCK_EX|LOCK_NB)` on its `.lock`; one a running command holds is
  skipped and kept, and setup reports the informational
  `controller.runtime-retention` line "kept: `<N>` runtimes (`<M>` in use)";
  a runtime whose `.lock` is gone is retired, since no launch can hold it;
- the wheel cache is pruned to the wheels every runtime still published names
  (read from the `requirements.lock` its build left, which also names the
  installer wheel that build used), this build's locked wheels of the
  receipt's ABI and this build's installer wheel; every other cache
  entry is removed.

The previous runtime keeps a live operation registered with the earlier lock
continuable offline until a later lock change or a setup-format discard
retires it. A fault in retention never changes the setup's outcome or
receipt: setup reports it as a `controller.runtime-retention` line and the next
setup retries. A setup with nothing to do writes nothing and retires nothing.

Cancellation stops authorization of new effects. Once dnf is running, the
install is ended by `SIGTERM` to its process group, and dnf's own transaction
handling decides what it leaves; the next setup reads presence again. The
unprivileged sudo supervisor relays the operator's interrupt and waits for the
elevated command with no deadline of its own, so a second operator signal is
the only kill ([local privilege](cli.md#local-privilege-and-user-identity)).

An input update may change a context's controller prerequisite intent, which
its next controller stage installs, but cannot silently change an established
controller Machine/host binding. A host prerequisite that loses readiness is
prepared again by `install`. What deleting a context removes from shared host
state follows the
[host-binding rules](contexts.md#controller-relationship-and-host-binding).

## Results and qualification

Both commands support human, JSON and YAML results through the
[shared output contract](cli/output.md#json-output). A dry run preserves its
existing JSON result schema; other structured results project the returned
checks, actions, preview, receipt and next command through CLI-owned tagged
DTOs, suppressing streamed progress. Order checks and actions by dependency
order, then stable prerequisite identity. Show the
baseline or explicit context scope, the resolved acquisition route with what
selected it, required/observed versions, planned changes, readiness and next
safe command. A direct route names what chose it too: `direct (no
HTTPS_PROXY)` for an invoking environment that names no proxy, and `direct
(Machine <name>)` for a context's controller Machine. A refused or failed
setup's next command is the `bootwright` command its remediation names, and it
names none when the remediation names none, as beside a confirmation refusal,
whose remedy repeats the operator's own invocation with `--yes`. Both commands
stream [long-running progress](cli/output.md#long-running-progress): the
scope, then one `Checks` row per host check as it is verified, and, after
confirmation, one `Progress` step per action. The host checks are `host`,
`installed-host`, `fips-mode`, `state-root`, `setup-state`, `python-runtime`
and `host-packages`; the context checks are `target-tools`, `container-runtime`,
`libvirt-client`, `hypervisor`, `installer-media`, `image-mirror`, `nmstate`, `iputils`, `controller-binding`
and one `listener-firewall` row per declared controller socket.

The contextual installation check includes the selected context and controller
Machine in text, JSON and YAML. Its structured result includes `context` and
`machine`, and includes a `tools` list when the context selects executables.
Each tool finding names `executable`, `version`, optional `compatibility`,
`selectedBy` (sorted effective object identities), `status` and `observed`.
Findings follow the controller's canonical tool-request order and member
order. `TestContextInstallCheckVerifiesEverySelectedManagedExecutable` and
`TestCommandOutputMatchesItsGoldens` hold the report to the
selected closure and output contract.

Context preflight and public `apply --dry-run` inspect the controller's managed DNS
(TCP and UDP), NTP (UDP), proxy (TCP), artifact listeners (TCP), and locally
hosted emulated BMC listeners. Loopback listeners require no ingress admission.
Exact bind addresses, or every declared endpoint of a wildcard listener, must
belong to one local interface. A hostname endpoint is resolved under the
inspection deadline, with at most 64 returned addresses; it must give one
distinct global-unicast address on exactly one local interface. Duplicate
records and IPv4-mapped equivalents name the same address. Failed, empty,
oversized, non-local or ambiguous answers remain `unknown`; DNS names receive
no loopback omission. Every inspection resolves the name anew, including the
exclusive-transaction recheck. Inspection reads that interface's runtime
firewalld zone and reports the socket, interface, zone and `open`, `closed` or
`unknown` result. Inspection never changes firewall configuration. One check
reads the host-wide firewalld state, policies and direct rules once and each
zone and service once, under one shared deadline; a socket reached after that
deadline reports the exhausted budget. Checks that run at the same time in one
invocation, such as the boundary rechecks of steps an apply starts together,
share each read that began after the check did, because firewalld answers one
query at a time; a check never reuses a read that began before it. The controller Machine's explicitly
managed host firewall is prepared by the controller stage through the
[host firewall capability](managed-os.md#host-firewall-requirements).

Only an explicit runtime port/range or an accepting zone proves admission in
the bounded interface-zone shape. An active policy with target `CONTINUE`,
no transport rules, no redirect or masquerade, and only ICMPv6 accept rules
is harmless to the inspected TCP/UDP sockets regardless of its name; this
includes the [shipped host IPv6 policy](https://github.com/firewalld/firewalld/blob/main/config/policies/allow-host-ipv6.xml).
A fully inspected forwarding policy is also harmless when neither its ingress
nor its egress zones include `HOST`, its target is `ACCEPT`, and it has no
services, transport rules, redirect, masquerade or rich rules. Each zone list
is nonempty, has no duplicate entries and uses a symbolic zone only alone:
`ANY` excludes `HOST`, as defined by
[firewalld policies](https://firewalld.org/documentation/man-pages/firewalld.policies.html).
This forwarding exception never proves host admission; the interface zone
must still admit the socket. It does not exempt policies for host output or
policies with `DROP` or `REJECT` targets.
Source-bound zones, other policies, direct or passthrough rules, rich rules,
admission depending on unresolved service expansion, and unsupported or
ambiguous inspection report `unknown`. A stopped, missing or inaccessible
firewalld also reports `unknown`; another firewall's presence or absence is
never inferred safe. On an operator-managed host, the operator must verify the declared port from every
BMC, installer and client, configure the operator-owned firewall, and repeat
preflight. These rows inspect the local zone, not end-to-end reachability.

Unknown and closed required sockets cannot pass preflight. Public `apply --dry-run`
retains its preview and includes the observations and manual remedy. Before
claims or registration, `apply` checks every starting listener and the
listeners its starting consumers depend on, including listeners already
proved ready. It repeats inspection under the exclusive transaction. An explicitly managed firewall prerequisite may prepare closed sockets before
its dependent listener starts; live admission is rechecked at that boundary. A
controller-only stage prepares the controller Machine's declared host firewall and needs no listener
admission unless one of its own dependencies serves a listener. The native queries use the runtime semantics documented by
[firewall-cmd](https://firewalld.org/documentation/man-pages/firewall-cmd.html)
and [zone targets](https://firewalld.org/documentation/man-pages/firewalld.zone.html).

Setup's ready path renders a short receipt table:

```text
Host      Fedora Linux 44 (amd64), glibc 2.43 — tested
Runtime   Python 3.14.8 (/usr/bin/python3.14), ansible-core 2.21.5 — ready
Packages  podman 5:5.8.1-1.fc44 (updates), openssh-clients 10.2p1-1.fc44 (present before bootwright)
Nothing to do.
```

`Host` names the operating system and release, the architecture, the glibc of
the selected interpreter and whether the release is in the lock's `tested`
list. `Runtime` names the interpreter, its path and the ansible-core version,
then `ready` or `not prepared`. `Packages` names each receipt package as its
provider's name and version with the repository it came from, or `present
before bootwright` for one setup did not install, and names what is missing
instead when a package is. The ready path ends with `Nothing to do.`.
The dry run prints planned changes or reports that none are needed. The check
prints the readiness rows with their observed values and overall outcome. Its
state-root row reports whether the store location is usable, while the setup
state row requires the current receipt even on a host where setup can create
the root.

Host fingerprints, credentials, environment dumps and raw native-tool output
are not public results. The one private path setup names is the directory of
the [setup run](cli/output.md#setup-run-output) file under the
[log root](contexts.md#log-root) keeping dnf's output, as a `Logs` field
before dnf starts and again with the result, each with the `Follow` command
that reads it; a failure of dnf leads its remedy
with that file and that reading it needs root.
Neither command has a lifecycle receipt or a private operation log.

Each check reports `ready` or `not-ready`, or `unverified` where a dry run
cannot verify it. An informational line, `controller.untested-release` or
`controller.loader-preload`, is a `warning` diagnostic on standard error,
written once with the result; it never changes the outcome or exit status.
Setup writes the lines its plan carried before that plan and its prompt, and
those raised after it, such as `controller.runtime-retention`, with the result.

The [diagnostic taxonomy](cli/output.md#diagnostic-taxonomy-and-order) owns
`preflight.*` and `controller.*` failure codes; existing context, privilege
and cancellation codes retain their meanings. Every refusal names its remedy.
A failed acquisition names the publisher host it could not use and
distinguishes unresolvable names, an untrusted certificate, an expired
acquisition timeout and an unreachable endpoint, because each needs a
different operator action and none of them is a corrupt retained dependency.
Request paths, transport text and operating-system error strings stay private.
The [output contract](cli/output.md) owns streams and exit
status, including complete negative readiness reports and partial setup
outcomes. No setup failure may imply that already verified effects rolled back.

Fedora and RHEL share one set of host-independent request/result tests
covering clean installation, the ready no-op, context-free preparation,
read-only preflight and dry-run, unsupported hosts, substituted executables,
an interrupted setup, another build's setup format, cancellation and package
failures. A fake adapter proves this contract and never proves an executed
dnf install. Collection syntax, pinned lint, sanity, unit and local
integration checks qualify the shipped Ansible entrypoints as content; sanity
also imports every module and module utility under a pinned interpreter of the
oldest Python a managed host may run, which
[development](../docs/development.md#lock-refresh-and-tested-hosts) records. A
fixed worker the automation sends to a managed host as source, and an
entrypoint it runs inside a container image, imports only the target
interpreter's standard library. Each release a build runs on is an
[acceptance ledger](../docs/acceptance.md#ledger) row, in place of a list of
qualified releases.
[Milestones](milestones.md#completion-and-verification) own the verification
model and which acceptance remains operator-run.
