# Security

Security is an invariant of every Bootwright boundary. Desired state declares
intent; it does not grant filesystem, process, network, remote-host, secret, or
privilege authority. Any ambiguous, malformed, unbounded, unverifiable, or
partially observed security decision fails closed and reports a safe typed
diagnostic.

## Trust model and input bounds

Treat authored YAML, native-shaped maps, payload files, paths, environment
variables, tool streams, remote facts, network responses, dependency content,
and persisted state Bootwright did not write as untrusted. Bootwright's own
state is trusted when it was published in the root-only store through held
verified handles, under the
[controller host's attacker model](#the-controller-hosts-attacker-model), and
keyring state also when its MAC verifies ([local keyring](secrets.md#local-keyring)).
Parse once into closed typed structures, normalize once, and pass only those
values across ports. Unknown fields, duplicate meanings, implicit coercions,
and adapter-invented defaults are errors. A strict JSON document ends with its
value: anything after it but whitespace, a closing brace or bracket included,
is trailing data and refuses.

Text a host or native tool wrote reaches an operator only as a closed cause
with bounded detail ([evidence host text](architecture.md#evidence-host-text)).

Every input boundary defines and tests fixed limits: bytes per file and
operation, directory depth and entry count, YAML depth and node count, object
and reference count, string and collection length, decoded payload size,
diagnostic count, log and subprocess
output, target concurrency, redirects, retries, and wall-clock duration. Limit
failures are explicit and deterministic; partial input is never accepted as
complete. The sessions of several Machines that `machine exec` and `cluster exec`
run are bounded by the target-concurrency limit of
[machine SSH sessions](cli.md#machine-ssh-sessions); no boundary runs
unbounded fan-out. Enforce limits before proportional allocation or work except for
the explicitly qualified desired-state
[per-document parser boundary](api/input.md#parser-boundary): verified source-byte
limits precede parsing, while representation limits follow composition of one
document. Cancellation stops admission of new work and releases bounded
resources at the owning boundary's documented cancellation points.

Validation must distinguish absence, known value, and unknown result. A failed
or ambiguous probe is unknown, never proof that a machine, object, credential,
path, or effect is absent. The one narrowing is the single replay-safe removal
retry that [resolution outcomes](state-reconciliation.md#resolution-outcomes)
owns.

### The controller host's attacker model

On the controller host the attacker is an unprivileged local account, and any
network adversary between the host and the publishers it acquires from. Root,
and anything only root can write, is trusted; the operator's sudo rule is
treated as granting everything it permits. Administrative sudo grants carry
authority over every context. The [delegated session entry](api/session-access-policy.md#delegated-execution)
requires an active grant and limits the operations that entry accepts. Every
file the controller executes or loads, the interpreter, its standard library
and `lib-dynload`, the controller runtime, `rpm` and `dnf` included, but not
the re-executed Bootwright binary, is therefore admitted only when it and every directory above it are owned by root
and writable by neither group nor others, a sticky directory included
(`nativefs.StickyRefused`, `TestEveryStickyPolicyDecidesAWorldWritableStickyDirectory`). The re-executed Bootwright binary's walk is owned
by [local context privilege](#local-context-privilege), which admits the
invoking account's own build output and exempts a root-owned sticky
directory. A defence against root, such
as byte digests of root-owned system libraries, is no boundary here and is not
kept ([D152](milestones/backlog.md#d152)).

Controller setup widens the trusted set in four named ways, each stated
here once:

- **W1, the OS interpreter.** The controller runtime runs on the host's own
  CPython at its versioned path `/usr/bin/python3.X`, which the root `dnf`
  transaction already trusts; no separately published interpreter is trusted.
- **W2, the host's repositories.** Host packages come from every repository
  and signing key the operator configured in dnf, copr included, as any
  `dnf install` does; Bootwright records and shows the repository each
  provider came from.
- **W3, a root `dnf install --assumeno` before confirmation.** The preview
  changes no package, but it may refresh dnf's metadata cache, as
  `dnf-makecache.timer` does.
- **W4, the system OpenSSL and crypto-policy.** The runtime's Python TLS
  follows the host's crypto-policy and FIPS mode, and the runtime carries no
  OpenSSL of its own. Bootwright's Go binary stays outside the host's
  FIPS-validated modules; a FIPS-qualified runtime stays parked as [B331](milestones/backlog.md#b331).

### Remote principals

Each remote principal is reached only over the verified channel
[network, remote systems, and privilege](#network-remote-systems-and-privilege)
requires, and is trusted only for what it asserts about its own resources. Its
report of identity, readiness or positive absence proves those resources and
nothing about another principal's. Its compromise is outside what Bootwright
defends: at most it misreports or strands its own resources and discloses the
material lent to it.

| Principal | Trusted to assert | Receives |
| --- | --- | --- |
| Managed host, as its pinned host key | Its installed identity and the objects it holds | The fleet SSH identity and the material its blocks lend or place |
| Management controller | Its system's identity, power and virtual-media state | Its credential and the private virtual-media URLs it fetches |
| Provider host or API | The objects it hosts | Its access credential and the images pushed to it |
| Cluster API server | Its own objects' state and readiness | The administrator kubeconfig's access and every Secret placed in it |
| Registry, mirror or publisher | Nothing beyond bytes a digest or publisher metadata verifies | Its registry credential |

Native tool output is no principal: it is untrusted input decoded under the
[process boundary](#process-boundary).

## Sensitive material

Passwords, tokens, pull secrets, private keys, kubeconfigs, provider and
management-controller credentials, credential-bearing URLs, generated secret
material, and outputs containing them are sensitive. A URL whose query carries
a signature is a credential: `catalog media add` takes one through
`--from-url-file <path|->` and refuses a `--from-url` carrying any query
([flag safeguards](cli/commands.md#flag-relationships-and-safeguards)),
records only its scheme, host and path, and names it in no output. The
[Secret schema](api/secrets.md#secret) owns source declarations and defaults;
desired state never carries secret values.

Secret values and secret-derived digests must never enter authored or effective
state, normal or verbose output, diagnostics, logs, command-line arguments,
environment variables, plan hashes, ownership or operation evidence, examples,
fixtures, crash reports, inventory, facts, or caches. Names, public keys, public
certificates, fingerprints, endpoints, image references and digests,
desired-state hashes, ownership identifiers and a `usernamePassword` Secret's
username, which is identity metadata, are non-secret only when they
embed no credential; private-estate identifiers still do not belong in public
examples. The prohibition covers Bootwright-owned sinks. A management
controller necessarily receives a private virtual-media URL to fetch an image
and may retain it or log it in its own access records; treat those records as
confidential too. An emulated BMC has the same behavior.

The context journal may retain the verified invoking account's numeric UID
and login name as local attribution. It does not substitute the service's
elevated account if it cannot verify the caller. It stores normalized command
scope and authorization kinds with their declared targets, never the raw
command line, a token or its digest, a credential, or the account's home
directory. Treat journal copies as private context records.

Bootwright keeps Secret material in owned byte buffers and clears those
buffers when it is done with them. When asked to reveal a value through
`--secrets`, `--object-user` or structured `secret show` output, Bootwright
can create transient Go strings and encoder copies that may remain in memory
until the process exits. Plain `secret show` writes its bytes directly. A
terminal, pipe or other reader can retain its own copies of any revealed value.

`validate` and `render effective` read no Secret material under the
[compiler boundary](api.md#compiler-boundary), and desired state names no
Secret payload path, so `secret set` is the only command that opens an
operator's Secret file. A
context-backed invocation may read only the metadata
required to resolve the selected context and its immutable desired-state input
view; it reads no lifecycle or confidential state.

The [durable context boundary](contexts.md#storage-locking-and-publication)
owns publication, record bounds, locked reads and corruption refusal; its
manifest freezes authored input only, and source paths never authorize payload
access during admission or inspection.

Secret materialization takes the selected context's keyring as its only
authority, which is no access control between the accounts the sudo rule
admits, and must not fall back to ambient credentials. Secret bytes stay in
bounded memory, an inherited descriptor or standard input, or an
operation-scoped `0600` file beneath a `0700` directory.

A lifecycle adapter receives each secret part only as a lent file. The
material values its request carries beside those files are non-secret, such as
names, public keys, certificates and fingerprints. A task reads a lent file
only inside the module argument or template that consumes it, under `no_log`,
and no fact or registered result keeps its bytes. A task placed on a remote
host that receives material runs with pipelining, so the module payload that
carries it crosses the connection's standard input and no remote temporary
file; a file transfer to a remote host carries no material.

The adapter configuration enables pipelining
(`TestRemotePlacedTasksRunWithPipelining`), and the runner refuses a material
value equal to, or containing, a confidential part of the material it lends
(`TestNoMaterialValueEqualsBoundMaterialBytes`). A role writes a file that
carries lent material with `bootwright.core.private_file`, whose argument holds
the bytes and which stages them owner-only beside the destination, sets their
mode and renames them over it, refusing a link there, removing its own stage on
failure and the stages of the same destination an interrupted run left; it
never runs `async`. The adapter configuration pipelines the controller-local
connection too. No task of a role's tasks or handlers, or of a playbook, that
transfers a file (`copy`, `unarchive` or `assemble` without `remote_src`,
`template`, `script`, `synchronize`, under any of their names) reads lent
material, through a file, template, unvault or pipe lookup or the bytes a slurp
of a lent file registered, directly or through a role variable, or names a lent
file as its source, and a template named by a variable that resolves to no
checked role template is refused (`test_no_file_transfer_carries_lent_material`,
`test_no_playbook_transfer_carries_lent_material`).

The lifecycle runner writes each lent file once
and then clears its copy of the value, as it clears every copy a refused or
failed preparation took, removing what it wrote
(`TestAFailedPreparationKeepsNoSecretBytes`), so a run request whose material list
names one file twice, or binds one adapter variable to two files, refuses with
`runner.request-invalid` before the runner creates its job directory or writes any
file. It writes each file at its name joined to the job directory, and the
adapter finds each file's path beside the request's material values in one
variable map, so a file named by anything but one segment of lowercase letters,
digits, `.`, `_` and `-` that does not begin with a dot, or by a name the
runner gives a job entry itself, and a material value named as a file's
variable refuse the same way. Cleanup is bounded and recorded without
recording the value or its digest. Retries use the same bound external version or confidential material, as the
[immutable binding](secrets.md#immutable-binding-and-contexts) states.

A pull secret reaches a mirror host's release copy only as an auth document
the controller derives in Go for that attempt, holding the pull secret's
`quay.io` token and the image mirror Registry's credential for its own
location and nothing else, lent as one file the copy's module writes `0600` in
a private directory under `/run/bootwright` and passes to `oc -a` with a
private `HOME`. The child inherits the lease. Cleanup and later lends remove
directories whose leases are free. The controller clears the document when the run returns
([release custody](infrastructure-services.md#mirror-host)).

A managed-OS registration's organization and
activation key are read from their lent material files by the controller
module that opens the guest connection; they cross that pinned SSH session
only on the standard input of a fixed root worker and reach the subscription
service only through the RHSM D-Bus API's private registration bus. They never
enter an Ansible variable, an argument, an environment variable, evidence, a
result or a log, and a value that is not one line of printable ASCII without
whitespace is refused without being repeated. A
[subscription package source](managed-os-subscription-source.md) adds one
route for those two values and the Satellite's CA bundle: copied as files into
the attempt's [private publication](managed-os.md#physical-private-publication),
fetched once by the installer over verified TLS, held in shell variables and a
mode-0600 file in the installer's memory, given to the installer's own
registration, and withdrawn with the private subtree; the same exclusions
hold.

Generation uses an operating-system
cryptographic random source and a maintained, reviewed construction appropriate
to the secret type; weak fallback randomness is forbidden.

### Lent material

The engine reopens a step's binding whole but hands a block's Go code only what
the block's capability declares for the kind of read: an attempt of any
operation, a start check, a binding proof, a quiescence probe, a start power
proof, a kept power read, a registered power transition, a diff observation, a
root reset, a sign-on suspension or resumption, an administrator credential
update, a readiness re-proof, which lends a serving step its own
declaration, and a [secret update](state-reconciliation.md#update-member),
which lends the leaves its `SecretLeafUpdater` declares from the binding the
update issued, and the same leaves at the version the step's previous binding
pins as a separate pinned lend, plus the parts its `SecretUpdateReader` names
for the re-proof it runs. A block is lent the Secrets its `SecretReferences` names, a
Secret it classes a trust anchor without its private key or password, and a
root reset only the Secrets the reset names. The plan-time host-key qualifier
is lent only the value of the known_hosts Secret its claim names. A run's files
are cut from that lend, and the map the engine lends is emptied when the call
returns; a declaration the capability cannot state refuses with
`lend.undeclared`. Every reader of a reopened binding hands a capability only
that lend, and only the lend functions read a step's reopened bindings
(`TestOnlyTheLendFunctionsReadTheReopenedBindings`); every corpus block
answers alike with its declared lend and with the whole binding
(`TestEveryBlockReadsOnlyWhatItsCapabilityDeclares`). A removal step
[settled by declaration](state-reconciliation.md#removal-dispositions) runs no
adapter, so its attempt is lent nothing
(`TestADeclaredRemovalRunsNoAdapterAndLendsNothing`).

On a managed mirror host, `lent_custody` stages private directories under
`/run/bootwright`. Each copy worker inherits its directory's lease. Lends and
the registry inverse collect only abandoned directories whose leases they can
take.

| Route | Material in host custody | Lifetime |
| --- | --- | --- |
| Image mirror fill | Registry login and trust anchor | One copy, including a worker that outlives the module |
| Image and release mirror reads | Registry trust anchor | One bounded read session |
| Release mirror copy | Publisher token, registry login and trust anchor | One signature-qualified copy and its bounded retries |

Ceph has two registry credential consumers. The
[invocation-local broker](ceph.md#registry-broker) holds upstream credentials
for Bootwright's image pulls and lends the native client a local identity.
[Native Ceph deployments](ceph.md#native-pull-route-table) use the retained
host login on their declared pull routes. Observation and removal receive no
refresh lend.

## Filesystem and artifact safety

The [Secrets runtime contract](secrets.md) qualifies local key custody,
cryptography, rotation, material input and sensitive reveal.

An invocation in the [catalog's run-nothing set](cli/commands.md#command-and-flag-catalog)
creates no cache, temporary file, state
record, output path, or log; [the output contract](cli/output.md#private-operation-logs)
owns the logs and artifacts any other invocation leaves.

API discovery rejects a symlink root and discovered YAML symlinks, never
descends through a symlink, and excludes the exact directory classes and
payload roots defined in
[API discovery](api/input.md#discovery). Resource
selection cannot re-enter them. A selected regular file is opened relative to
a held, verified directory handle with no-follow semantics; type, device,
inode, link policy, size, and stability are verified on the opened handle.
Concurrent replacement or mutation makes the read fail. Security decisions
must not use a check-then-open path sequence.

All managed writes remain beneath an explicitly selected and verified root.
Components are validated single path segments; traversal, absolute
substitution, links, special files, alternate streams, and unexpected mount or
device crossings are rejected. Directories use mode `0700` and private files
use `0600`, with a restrictive creation mask: an elevated process sets
`0077` before it runs anything, so its children inherit it
(`TestAnElevatedProcessStartsItsChildrenUnderAPrivateCreationMask`,
`TestARootProcessRestrictsThenSweepsBeforeItWiresServices`), and a file or
directory that grants a group or other accounts anything sets that mode
explicitly rather than through the mask
(`test_every_created_mode_is_set_explicitly`). These are the only exceptions:

- A tool area's published executables are
  [Workspace's](contexts/controller-record.md#location-and-file-modes)
  executable-file exception.
- A setup runtime's contents hold the ordinary modes a Python virtual
  environment creates ([the setup subtree](contexts/controller-record.md#the-setup-subtree)).
- A [private consumer publication](infrastructure-services.md#private-consumer-publication)
  serves `0640` `root:root` files beneath `0711` directories, because the
  artifact server's workers read them as group `root`; its confidentiality
  assumes no interactive account holds group `root`.

Temporary and final files are
created exclusively, written through held handles, bounded, flushed where
durability is required, and atomically published without overwriting unrelated
content. Parent directory durability is established when the owning state
contract requires it.

Failure paths close handles, remove only operation-owned temporary artifacts,
and preserve the durable evidence needed for safe diagnosis or continuation.
Cleanup must use recorded identities and verified roots, never a rediscovered
broad path or unresolved wildcard.

## Process boundary

A subprocess requires a pinned, verified executable and an exact allowlisted
argument vector.
Authored values never select the executable, form shell text, enable `eval`, or
become unreviewed native arguments. Invocation uses no shell, a fixed safe
working directory, a minimal allowlisted environment, and only required file
descriptors. Ambient `PATH`, user configuration, proxy variables, inventory,
plugins, roles, caches, SSH options, and privilege settings are not authority.
A child process therefore receives no proxy variable of its own; an
acquisition route reaches it as request data. An adapter that hands such a
route to a native tool through its environment sets the upper- and lower-case
spelling of each proxy variable to the same value, so a spelling the request
did not set cannot supply a route of its own. A privileged re-execution carries
only the [context-free route](controller.md#the-context-free-acquisition-route)
its invoker already admitted.

A remote fixed worker, which a module starts over an SSH session of its own,
is a named exception to the no-shell rule: the protocol carries its command as
one string, which the remote account's shell interprets. It is admitted only
in one shape: an absolute remote interpreter run through `sudo -n`, code
shipped with the selected automation and never authored, data only on the
worker's standard input, every token of the command string a literal or a
closed validated token joined by one shared quoting function, and worker output
read only through its bounded protocol. That function is the collection's
`module_utils/remote_command.py`; `test_python_sites.py` refuses shell quoting
or a `shell=` argument anywhere else under `plugins/`, and lists every file
that names the SSH client and every file that hands a session a remote command.

An SSH remote command the Go side composes is the second named exception:
`machine exec`, `cluster exec` and the SSH-arm capacity observation. The remote
login shell parses its SSH command string, each word quoted by
`sshlocal.quoteWord`, so the remote command receives the exact argument vector
(`TestACommandReachesTheRemoteShellAsTheExactWordsGiven`). The escalated
capacity probe's string runs the fixed absolute
`/usr/bin/sudo -H -n -k -u root` and `/bin/sh -c` with the one literal wrapper
[capacity admission](substrates.md#capacity-admission) states, and the probe's
arguments are only that wrapper's positional parameters.

A runner hands Ansible every value as data, never as a template. ansible-core
loads an `--extra-vars @file` document as trusted template text, so each runner
writes every string of that document, the frozen request, its digest, material
paths and values and output paths alike, as an `__ansible_unsafe` object,
which ansible-core never renders. Mapping keys are never templated.
ansible-core decodes an object holding a key named exactly `__ansible_unsafe`,
`__ansible_vault` or `__ansible_type` as a typed value, and reads a document it
cannot decode as JSON again as YAML with every string trusted, so a runner
refuses a document holding such a key; any other key, one that only starts as
they do included, is ordinary. The frozen request bytes and every digest are
unchanged. A fresh `apply` and its `--dry-run` preview refuse a block whose request holds such a
key, so a request that plans is one its runner can encode, and, as defence in
depth, one whose request holds `{{`, `{%` or `{#`
([plan and execution](state-reconciliation.md#plan-and-execution)).

The adapter bounds runtime, input, output, and the descriptors and
environment it inherits. Cancellation terminates and reaps the whole owned process tree.
Standard output and error are untrusted and potentially sensitive: consume
them with bounded structured decoding, sanitize them before any presentation,
and do not treat prose or exit status alone as proof of effect, ownership, or
rollback.

A lifecycle adapter dies with its invocation, even an invocation killed
outright, as the elevated child is when its sudo parent dies. Its runner starts
it with a parent-death signal from an operating-system thread held until the
adapter is reaped, because Linux sends that signal when the creating thread
ends, not the process. The adapter's supervisor, a child subreaper, arms the
same signal for itself and then re-checks that its original parent still
lives, because a parent that died first sends none. On that signal it kills
every descendant, including an Ansible worker that moved into a session of its
own, then exits. Its `ansible-playbook` child is also
an orphan-reaping subreaper: before Ansible loads, it installs a dedicated
parent-death handler, arms `SIGUSR2` and re-checks the supervisor's identity.
When the supervisor is killed outright, the surviving child kills and reaps
its own descendants, including session-isolated workers, then exits.
The dedicated signal is separate from Ansible's `SIGTERM`/`SIGINT` handlers.

Every execute holds a tree lock of its own: an anonymous file the runner locks
exclusively and passes to the supervisor at a declared descriptor, with the
supervisor's termination bound, `adapterprotocol.TerminationCeiling`; the
runner keeps no copy once the adapter starts, so every process holding it is
one of that execute's tree. A process an Ansible module starts through
`subprocess` closes inherited descriptors, so a free lock alone proves
nothing: the supervisor, a child subreaper, also walks its descendants. Cancellation, a deadline and a protocol refusal end
the tree in one order, in both runners: the runner sends the supervisor that
signal; the supervisor gives up its own copy of the tree lock; when the run's
request declares a stop grace, it sends every descendant `SIGTERM` and reaps
for at most that grace, never on its parent's death; then it kills its
descendants pass after pass, a thread-group leader that reads as a zombie while
its other threads run included, until none runs and the tree lock is free, or
the bound passes. Once it proved the tree ended it exits with a status of its
own, 123, and signals no group that holds itself; past the bound it exits with
status 124. A stopped run reads only that proven status as its tree's end: past
the bound, or ended any other way after the runner signaled it, a kill by the
OOM killer included, the run ends `runner.stop-unproved`, of certainty
`unproved`, never canceled
(`TestAStopWhoseTreeEndIsUnprovenRecordsNoCancellation`,
`TestOnlyTheProvenStatusEndsAStoppedRunCanceled`). The runner reads the
adapter's exit without reaping it and kills the process group before the reap,
without waiting for a descendant that holds its output, or at a backstop past
the supervisor's bound, whichever comes first, the backstop counting the
declared grace; a backstop kill proves no end either. An adapter that exits
before any stop stays unreaped, so its group ID names no other group, until its
result channel is read to its end or the drain passes; a stop meanwhile kills
the group, reaps the adapter and proves the group empty, and an adapter a
signal ended proves nothing (`TestAStopAfterAnUnstoppedExitKillsTheGroup`).
The drain only bounds what it reads after the exit and never kills. A group kill
alone never reaches a worker in a session of its own, and sent first it would
end the supervisor before its handler ran. This ends every process of a
lifecycle run on the controller, or the run says it did not. A worker a run started on a
managed host over SSH is not in that tree: a Ceph native worker ends its
process group on `SIGHUP`, `SIGTERM` or `SIGINT`, and a concurrent bootstrap is
fenced by its attempt marker.

A worker on a managed host still survives a lost SSH channel that delivers no
signal until its aggregate limit (640 seconds for a Ceph native worker, longer
for a package or bootstrap worker), so that window stays; it is proved rather
than assumed. A Ceph worker that may outlive its channel holds its block's
lease, keyed by the cluster's original apply owner and the block, under the root-only
`/run/bootwright/lease`, throughout the worker and the commands it launches
with that descriptor. A read finds a held lease as an effect still in flight, which an
observation reports as unknown, never as residue
([resolving an unknown outcome](state-reconciliation.md#resolving-an-unknown-outcome)).
A new effect refuses `runner.remote-run-active` while the lease is held, before
any effect, and a symlinked or foreign-owned lease path refuses as well
([stops](cli/stops.md#adapter-run-stops)). An apply and the removal of one
block share the lease. A worker shares the cluster owner's admission lock.
The removals that take back a cluster's footprint on a host
(the kept teardown's host removal, the kept host release and a retained-root
physical host removal) hold it exclusively while proving all block leases
free, sealing admission for that owner and taking back the footprint.
The removal lease stays named until a separate lock acquisition proves every
inherited copy closed. The admission lock and sealed entry stay under
`/run/bootwright` until reboot. A delayed mutating call from the old owner
refuses during that boot. Reads, kept teardown's unused-cluster and manager
proofs, and footprint removal may continue. Restoring a removed cluster uses
its new apply owner.

A controller run arms no parent-death signal, so its tree outlives its
invocation; its supervisor carries the same termination handler, and its
cancellation, deadline and drain follow the
[adapter result protocol](architecture.md#the-adapter-result-protocol).

Each controller run owns a job directory `bootwright-controller-run-<n>`
beneath `/run`, created with its lock held and passed to the supervisor and
the processes it forks. A later controller run, the setup's and a context's controller stage
alike, refuses with `controller.conflict` while an earlier job's lock is still
held, and removes a job no process holds any more with its scratch; a run
whose tree still holds the lock when it settles keeps its job for that refusal
(`TestAControllerRunsSuccessorRefusesWhileItsTreeHoldsTheLock`). A run sweeps
and claims while it holds `/run/bootwright-controller.lock` exclusively, so two
runs started together never both claim
(`TestTheSweepAndTheClaimHoldTheJobsLock`), and the sweep removes a
`bootwright-controller-new-<n>` directory a crash left between a job's birth
and its rename.

Each lifecycle adapter invocation owns a job directory `bootwright-run-<n>`
beneath `/run`, which holds its lent material and never survives a reboot, and
a scratch directory `bootwright-scratch-<n>-<m>` that carries its job's
`<n>` beneath `/var/lib/bootwright-staging/runs`, where no other account can
create a name. Its maximum path length leaves room for Ansible's local RPC
Unix socket. The runner on the
controller and `lifecycle_scratch` on an SSH
execution host create that parent, and the staging parent above it, when
absent. A parent that is a link, owned by another account, or open to another
account's write, or a scratch parent other than mode 0700 or on a noexec
filesystem, refuses before any scratch is touched, naming the directory and
its remedy: the runner with `runner.scratch-unusable` before any job exists or the
adapter runs, the module by failing its task
(`TestAnUnsafeOrNoexecScratchParentRefusesBeforeTheRun`,
`TestTheRunnerScratchesBeneathTheStagingParent`). Before it writes anything else into
the job, the runner takes an exclusive advisory lock on its `lock` file, then
one on its `holder` file, which only the invocation holds: it is opened
close-on-exec and never handed to the adapter. It then records beside them the
context the run is for, its block and description, and the adapter's
implementation, operation, Machine and request digest. A run that names no
valid context, or whose record a sweep could not read back, refuses before any
job exists. The adapter inherits the lock, and so do the `ansible-playbook`
child its supervisor forks and every Ansible worker, so the lock is free only
once none of them runs; a worker still being stopped keeps holding it. A run refuses with `runner.adapter-running`,
and starts nothing, only while a job of its own context holds its lock, or a
held job without an attributable record or a holder does, except for its own
live sibling adapters. That exemption requires the private
[invocation scope](state-reconciliation.md#stages-and-the-pause-boundary)
to prove the exact original lock and holder file identities; context,
operation and attribution bytes alone never authorize it. An invocation
whose run ended closes its lock, then waits, at most the result drain, for
the lock to come free before it frees its holder, so adapter processes still
exiting stay its live sibling meanwhile
(`TestReleaseWaitsForAnExitingDescendantAndReapsTheJob`,
`TestTheNextRunStartsAfterADescendantOutlivesItsRunByAMoment`). A released
job whose descendants still hold the lock after that wait loses the
exemption. The runs of one
[power batch](cli.md#machine-power-operations) share one such scope and are each
other's live siblings. While
the invocation that started that job still holds its holder, the refusal names
the job's context, description, operation and Machine and says to wait for it
to end; only once the holder is free, so that what holds the lock is what the
invocation left behind, does it name the lock and advise ending the processes
that hold it. A held job of another context neither refuses nor goes, so
bounded runs of two contexts proceed together. A held job whose record is
unreadable or names no valid context, or that has no holder, refuses a run of
every context with `runner.adapter-running`, naming the held lock, until it ends
(`TestTwoContextsRunsProceedTogether`,
`TestASameContextRunRefusesNamingTheHeldJob`,
`TestAHeldJobWithoutAnAttributableRecordRefusesEveryContext`). An invocation removes its
own directories when it ends only if their lock is free; otherwise they stay,
with the material in them, for the processes that still use them. Every run
first removes each job on the host whose lock is free, whatever its context,
with its scratch, and each scratch whose job is gone, as after a reboot empties
`/run` (`TestTheSweepRemovesAnotherContextsUnheldJob`), and every elevated
command does the same once it starts, refusing nothing it finds held
(`TestTheElevatedSweepRemovesAKilledRunsJobAndRefusesNothing`). Like the
[abandoned media stage](contexts.md#media-acquisition), it considers only
entries with the runner's exact names that are private directories owned by
root, reaches each through its held parent, decides on the opened handle,
which must be the entry listed, follows no link, crosses no filesystem and
fails closed when it cannot remove one, or when a parent holds more run
directories of its own or a tree more depth or entries than its bounds allow,
and reads no more than 4 KiB of a held job's record. An entry another account
owns, or that is open to other accounts, neither counts toward the
run-directory bound nor stops a run
(`TestRunDirectoryNamesAnotherAccountCreatedStopNoRun`).
Only a job's own processes hold
its lock exclusively. A sweep takes it shared, which it can only once none of
them runs and which keeps it so, and removes the job only while it also holds
the job directory's own lock exclusively, which keeps every other sweep from
removing it too: a sweep that cannot take that lock leaves the job to the one
removing it, and one that takes it after the job went finds the job's record
gone and leaves it. A job a sweep is removing therefore never looks held, and
neither refuses a run of its own context nor names the sweeping process as
one to end (`TestAJobAnotherSweepIsRemovingRefusesNoRun`,
`TestARunBesideAnotherContextsSweepsNeverRefusesOverItsEndedJob`). A sweep
likewise removes a scratch, with its job or once its job is gone, only while
it holds the scratch directory's own lock exclusively, so two sweeps never empty
one scratch together: one that cannot take that lock leaves the scratch to
the sweep removing it, and one that takes it after the scratch went leaves it
(`TestAnOrphanedScratchAnotherSweepIsRemovingRefusesNoRun`,
`TestTwoContextsSweepsOverOneOrphanedScratchNeverRefuse`). A sweep removes
only scratch its own controller issued. A role reaching a host over SSH
creates its run scratch there under the issuing runner's name, already holding
a `bootwright-remote-scratch` mark, because it builds the directory with the
mark inside under another name and renames it into place; the host's own sweep
never removes a marked scratch, which only its issuer's cleanup removes, mark
last, once it is otherwise empty. Scratch the runner made on its own host is
never marked and is swept as before. A remote scratch whose issuer never
returns stays until an operator removes it, and never counts toward the bound
on what one sweep lists, so leftovers never refuse the host's own runs
(`TestTheSweepLeavesScratchAnotherControllerIssuedOverSSH`,
`TestRemoteScratchLeftoversNeverReachTheSweepBound`). An issuer that stops
between creating its staging directory and renaming it into place leaves a
`.bootwright-remote-staging-*` directory in the scratch parent, which no sweep
removes; once no controller runs a role against that host, remove each
leftover marked scratch and staging directory there with `rm -r`. A held
job's record and holder decide what it says to a run only while its lock is
still held once they are read; a job let go meanwhile is free. A job's
record, holder and lock go last, in that order, so a job it could not remove
fails every later sweep closed too, while a job without its record is still
being created, or already going, and is left alone. A job publishes its
record whole, written under another name and renamed into place once its
holder exists, so a sweep never reads one half written, and another context's
job a sweep finds mid-claim or mid-removal neither refuses nor goes
(`TestASweepBesideAnotherContextsClaimsAndReleasesNeverRefuses`).

The [holder root](contexts/locks.md#holder-records) `/run/bootwright-holders`
follows the same pattern for a busy lock's holder: a root-owned `0700`
directory reached by no-follow descent, and refused unread when it is a link or
not private. A loser reads at most 4 KiB of each record, opened beneath that
root with no-follow semantics and proved private, decodes it closed, and names
a holder only when its record lock, process start time and boot all match. An
unelevated reader that cannot open the root names no holder, and no record
decides exclusion.

The process that runs a Bootwright-owned operation cancels it on SIGHUP exactly
as on SIGINT and SIGTERM, so a closed terminal or a lost session interrupts the
operation instead of ending the process past its cleanup. A process started
with SIGHUP ignored, as `nohup` starts it, keeps ignoring it. The unprivileged
supervisor of a sudo invocation relays a hangup to the elevated child as it
relays SIGINT and SIGTERM.

Native-shaped authored maps are closed against the pinned supported native
schema before projection. Only their owning typed renderer may produce an
allowlisted argument or private native file. Generated scripts are
deterministic, inspectable artifacts with fixed command structure and safe
argument encoding; they do not use `eval`, inline secrets, or execute as part
of generation.

The installer process of a cluster's image build receives its route under the
same rule: it reaches the release payload through the controller Machine's
proxy choice, given from its frozen request in both spellings of
`HTTPS_PROXY`, `HTTP_PROXY` and `NO_PROXY`. Each release read
verifies its registry's certificate against the system roots and the trust
bundles the cluster selects, though the installer asks its `oc` to skip that
check. The build lends those bundles in a private directory named by
`SSL_CERT_DIR`, which makes them trusted for every peer it reaches over TLS,
and removes it when it ends; a base-image read that fails refuses the build.
A source the cluster maps with `NeverContactSource` is never dialled by the
build: its reads go to the listed mirrors only, and a read in a call shape the
build does not know refuses
([adapter boundary](openshift-clusters.md#adapter-boundary)).

## Local context privilege

The [context store](contexts.md#storage-locking-and-publication) owns
root-only storage, and the [CLI boundary](cli.md#local-privilege-and-user-identity)
owns sudo authentication and credential refresh. Before `sudo`, the
unprivileged supervisor refuses `runtime.privilege` to re-execute a Bootwright
file that another account can write: one whose resolved file or any directory
above it is owned by a UID other than 0 or the invoking account's, or is
writable by group or others. A root-owned sticky directory such as `/tmp` is
exempt, because its sticky bit stops another account from replacing an entry
it does not own; a sticky directory another account owns still refuses
(`TestReexecutionRefusesAWritableParentDirectory`,
`TestReexecutionAcceptsTheInvokersOwnBinary`). The remedy installs the binary to a root-owned path; the
[CLI boundary](cli.md#local-privilege-and-user-identity) owns the report.
A file that passes with root owning it and every directory above it is
re-executed by that absolute path, so a sudoers rule can name the installed
binary, and the child confirms before it acts that it runs the file its
supervisor runs, as `/proc/<supervisor pid>/exe` names it, and that the path
sudo was named, the first word of `SUDO_COMMAND`, is that file and root-owned,
so an install path holding a space refuses; only the invoking account's own
build output is re-executed through `/proc/<pid>/exe`. Every root invocation
whose parent is the qualified sudo, a supervised child or a command an
operator ran with sudo by hand, refuses `runtime.privilege` before it acts on
any variable outside the names sudo sets (`sudoVariables` in
`internal/controller/privilege`, with `LC_*`), the
[route vocabulary](controller.md#the-context-free-acquisition-route), the
PAM session variables `KRB5CCNAME`, `DBUS_SESSION_BUS_ADDRESS`,
`XDG_RUNTIME_DIR`, `XDG_SESSION_*`, `XDG_SEAT` and `XDG_VTNR`, and the exact
terminal hint `COLORTERM`. A `SETENV` tag admits no further variable names;
execution-affecting variables such as `GODEBUG` and `ANSIBLE_CONFIG` still
refuse before effects.

It unsets those session variables and `COLORTERM` before it starts any
process, without interpreting or using the hint's value. A failed removal
refuses `runtime.privilege` before a process starts. `COLORTERM` needs no sudo
or PAM configuration change. A host whose PAM stack, `/etc/environment` or
pam_env configuration, or a sudoers `env_keep` entry, exports any other variable into sudo's commands refuses
naming it; `env -i PATH=/usr/bin:/bin sudo -u '#0' -- /usr/bin/env` lists what a
root command receives there. This sudo-entry guard does not inspect or strip
the environment of a root process that was not started by qualified sudo.

No password enters Bootwright
memory, argv, environment, durable state or output. Per-user selection is
non-authoritative input under [context identity](contexts.md#identity-and-selection),
validated against the root registry and never written by root followed by
chown.

[Permanent context deletion](contexts.md#permanent-deletion) requires positive
disposal proof and an exact recorded deletion identity before any unlink;
partial removal never restores ordinary usability or weakens identity checks.
The one exception to disposal proof is the explicit orphan acknowledgement of
the [reconciliation guard](state-reconciliation.md#context-mutation-evidence):
it abandons what recognized evidence attributes to the context instead of
proving it gone, and waives nothing else.

## Network, remote systems, and privilege

Network access requires an application-authorized typed request with validated
scheme, endpoint, port, target identity, and bounded request and response
sizes. URLs containing `userinfo` are invalid. Redirects are disabled
unless the port contract allows them; every permitted hop is revalidated for
scheme, destination, credentials, and private-address policy. Credential
discovery is forbidden, and so is proxy discovery from configuration files,
user profiles or tool defaults. A route is always an explicit admitted value:
either the selected Machine's declared proxy choice, or, for the
[commands that acquire before any context exists](controller.md#the-context-free-acquisition-route),
the named variables the invoking environment set. That route is admitted
against the declared endpoint and bypass grammar before it is used, carries no
credential, and selects transport alone. When the admitted route is a proxy,
the host's `dnf` receives it under the [process boundary](#process-boundary)
rule, as `https_proxy` and `no_proxy` and nothing else ambient, and a `proxy=`
in the host's dnf configuration wins over it; dnf's own
configuration owns its repositories, mirrors, signing keys and `gpgcheck`, and
Bootwright never passes `--allowerasing`, `--nogpgcheck`, `--repofrompath`,
`--enablerepo` or `--releasever` ([host packages](controller.md#host-packages)).

TLS certificate and name verification and SSH host identity verification fail
closed by default. The [client TLS trust contract](secrets.md#client-tls-trust)
permits an explicit endpoint-scoped exact-certificate identity without matching
the endpoint name, or an explicit unverified connection where the consuming
capability allows it. An insecure exception must be explicit, endpoint-scoped, visible in
effective intent, and incapable of becoming a global default. DNS resolution
and every connection target are checked against the same authorization so
rebinding or alternate-address retries cannot expand scope.

The BMC-to-artifact-server virtual-media leg imports the server's certificate
by default. Its one insecure exception, `disableVerification`, is explicit,
declared on one Machine and visible in that Machine's effective state. It is
never inherited, never a provider default and never an Environment kind
default. Private media may use the explicit per-Machine exception with its
weaker bootstrap provenance recorded; management TLS remains verified. Both
physical and emulated BMCs import the serving certificate and prove
media-fetch verification through the same client. Colocation of the artifact
server and BMC grants no transport exception. A
BMC's own transport verifies against its declared public trust bundle alone, or
against the system trust store when it declares none
([Machine BMC trust](api/machines.md#bmc)).

The watcher token the agent installer mints with a cluster's image crosses the
machine network in cleartext. The assisted service on the cluster's rendezvous
host answers plain HTTP, and the installer's own client of it, through which
`agent wait-for` watches the cluster, authenticates with that token. The
install block sends the same token once more, in the one bounded read of the
registered hosts after a stalled wait, which reaches only an address its frozen
request declares ([container clusters](openshift-clusters.md#installation)).
This is no credential discovery: the token is the installer's own, read from
the member of the installer's asset state that the installer reads it from, in
the installation's root-owned work area. It is never an argument, a result,
evidence, output or a log entry.

A KubeVirt host cluster is reached only at the server its provider's
kubeconfig names, verified against the certificate authority that kubeconfig
embeds and authenticated by its client certificate or token, and a kubeconfig
that disables verification, carries no certificate authority, names a proxy,
refers to files or runs a plugin (an `exec` or `auth-provider` entry) refuses
before the adapter's first request, in the provider proof every Machine of
the provider waits for and again in every block and port entry point
([KubeVirt machine realization](substrates.md#kubevirt-machine-realization)),
because each would let the host connection run or trust something the
declaration does not name. A host cluster the context builds is reached the
same way, through a kubeconfig the arm's lend mints for each run, carrying
only a token of the ServiceAccount its `kubevirt` instance owns in the
provider's namespace, requested for that run's deadline plus ten minutes and
bound to a per-lend Secret the lend's return deletes when the run returns,
so the host stops accepting the token within seconds of that deletion
([lent access revocation](substrates.md#lent-kubevirt-access-revocation))
and its expiry bounds it only when that revoke fails; the host installation's administrator kubeconfig
reaches that lend and its revoke alone
([KubeVirt machine realization](substrates.md#kubevirt-machine-realization)).
Its CDI upload proxy is verified against the
ingress certificate authority read through that verified connection, never with
`--insecure`. A vCenter is reached at its declared server and port over TLS
verified using the system trust store or its explicit bundle. VM guestinfo and
the private staging datastore are within the trust boundary for installer and
first-boot material. Access to VM advanced configuration and datastore contents
must be restricted accordingly. vCenter task and event history and hypervisor
backups can retain earlier guestinfo values, including the delivered SSH host
private key. Restrict history, logs, snapshots, backup access and retention to
the same trust boundary. Clearing the live seed cannot erase historical
copies. [VM reconfiguration event](https://developer.broadcom.com/xapis/vsphere-web-services-api/latest/vim.event.VmReconfiguredEvent.html). A pushed image leaves the controller only to those
verified endpoints, and its destination's access control is recorded as inside
the trust boundary of what it embeds
([container clusters](openshift-clusters.md#boot-media)). On KubeVirt that boundary
outlives the release: the eject deletes the upload DataVolume, but the claim
that held the image, and with it the pull secret and installer state the image
embeds, stays bound until the node's VirtualMachine next stops, so whoever can
read claims in the provider's namespace can read it until then. Bootwright
restarts no node to shorten that window; the operator's first `machine stop`
of each node, or the cluster's removal, releases the claim, and the Machine's
removal proves it absent.

Not yet met: a released node's image claim is ejected live where the host
enables declarative hotplug; tracked as [B925](milestones/m3.md#b925).

Managed probes and effects use the
[Ansible boundary and locked runtime closure](architecture.md#go-and-ansible-responsibility-boundary),
generated inventory/configuration, and pinned allowlisted `bootwright.core`
entrypoints. An SSH connection they open neither creates, joins nor outlives a
shared control connection, so no other process's authenticated channel carries
it. Only operation-required facts and the least authorized local and
remote privilege are available. No environment or adapter default grants
privilege escalation.

The application request fixes exact targets and authorization before adapter
execution. The adapter cannot widen targets, privileges, retries, or effects.
Live remote identity, host-key or certificate identity, ownership, power state,
and claimed absence are positively proved where required; probe failure is
unknown. Secrets reach Ansible only by the channels
[sensitive material](#sensitive-material) permits. Every task, result, and diff
that could carry one uses `no_log` and no-diff behavior and must not persist it
in inventory, facts, caches, evidence, logs, or adapter results.

### SSH client configuration

Every `ssh` client an adapter runs, and the runner's SSH arm, reads only a
configuration generated for that run. The runner's SSH arm includes the
controller's crypto-policy back end whole (`cryptoPolicyConfig`); every other
client takes a back end reduced to its crypto directives, as the following
paragraphs state. Such a configuration takes no system or personal configuration, no
known hosts but the one entry the request binds, no proxy, control socket,
agent, forwarding or ambient identity, and carries `ServerAliveInterval=15` and
`ServerAliveCountMax=3`, so a peer that stops answering ends the connection
rather than the run's deadline. The runner's SSH arm retries the TCP connect
alone: it carries `ConnectionAttempts=3`, so OpenSSH makes a refused or
timed-out connect again, one second apart, before any session exists, and
adds at most two connect timeouts and two seconds to a task's connect (with
ansible-core's 10-second `ConnectTimeout`, at most 32 seconds, inside the
run's deadline). A connection that was accepted and then lost, during key
exchange, authentication or the command, is not retried: the task is reported
unreachable and never sent again. The runner sets no ansible-core reconnection
retry, because it repeats the whole command, effects included, and not only
the connection that carries it
([lesson](../.agents/knowledge/ansible-core-retries-and-timeouts.md)). The
adapters' own clients below keep one connect attempt, inside the session
bounds their requests freeze.

The Ceph host, cluster and SMB blocks' controller sessions take the
controller's crypto-policy back end, reduced to its crypto directives, and the
managed-OS guest session's option set, with `HostKeyAlgorithms` set to the
pinned key's algorithms that the policy, as `ssh -G` evaluates it, admits, in
pinned order. When it admits none for a host the request's known hosts pin,
the block refuses `ssh-policy-host-excluded`, naming that host and its key
type, before any host is contacted; a policy that cannot be read or evaluated
refuses `ssh-policy-unavailable`. The controller, placement-host, direct-session
and contained-tunnel reducers retain `GSSAPIKeyExchange no`, case-insensitively,
and refuse every other value for that directive. The fixed disabling form is
part of the crypto-only reduction, never permission for another SSH Boolean
or connection directive. The contained cephadm tunnel's client runs
inside the selected Ceph image and keeps that image's back end: its
policy parser admits its algorithm directives and the additional fixed
`GSSAPIKeyExchange no` form only, case-insensitively; every other value for
that directive refuses. It retains the disabling line and admits no connection
directive or policy context. Its configuration pins, for each host, the pinned
key's algorithms that the back end's first `HostKeyAlgorithms` value admits
under the list and pattern rules of ssh_config(5) (no value, or a `+` or `^`
form, keeps them all; a `-` form
removes those it matches; any other value keeps those it matches). Before
the cluster block claims or authorizes any host, each manager host it will
authorize renders that configuration in a read-only round trip, and an empty
intersection refuses `tunnel-host-key-excluded` there. Strict host-key
checking and the pinned known hosts are unchanged. The Go session reducer and
the Python placement and Ceph tunnel reducers all give the verdicts of one
shared table of policy lines (`TestThePolicyReducerFollowsTheSharedCorpus`,
`test_ssh_crypto_policy_corpus.py`). Keeping a host policy, in these clients and in a
[direct session](#direct-ssh-sessions), is access compatibility, not FIPS
certification.

### Listener exposure

The Machine's host/OS firewall owner realizes capability-published listener
requirements when its [firewall policy](managed-os.md#host-firewall-requirements)
is managed. Provided hosts require explicit opt-in; otherwise the operator
owns their firewall policy and Bootwright makes no change. On an installed
Machine, the enabled install profile selects automatic realization unless
its Machine policy is external. Each managed listener binds only its declared
addresses; the Client restriction column states which clients can reach it. A
wildcard bind exposes all matching host interfaces and requires source
restrictions on each reachable interface. The
[operator guide](../docs/operator-guide.md#network-exposure) owns the firewall
procedure and ports by source.

Each listener names its exposure (`machine.Exposure`). A `host-control`
listener controls its host. An `auth-bypass` listener bypasses its front end's
authentication. A `bearer-token` listener serves any token holder. A `service`
listener authenticates clients or serves public content.

A listener declares up to 64 sorted, canonical, nonzero-length source
prefixes. An open `service` instead names its `machine.OpenReason`:
`public-content`, `boot-clients`, `any-object-client` or `operator-access`.
Planning requires exactly one of sources and an allowed open reason
(`TestARequirementWithNeitherSourcesNorOpenRefuses`,
`TestOpenOutsideTheServiceClassRefuses`). The host firewall
[enforces auth-bypass and emulated BMC sources](managed-os.md#listener-source-restrictions).

Not yet met: every publisher names its real exposure class and sources.
Publishers still awaiting that migration use `service` with `operator-access`;
tracked as
[B1773](milestones/m1.md#b1773).

Not yet met: a listener serves only its declared consumers, and a privileged
listener or one carrying cleartext credentials binds loopback or a host-only
address unless the operator explicitly places it on a trusted network;
tracked as [B1773](milestones/m1.md#b1773).

| Listener | Clients | Transport and authentication | Privilege | Client restriction |
| --- | --- | --- | --- | --- |
| Managed Proxy | Selected graph's Machine addresses, network CIDRs and loopback | HTTP proxy; no client credential | Root container with host networking | Squid source ACL derived from the graph; other clients refused. Loopback and link-local destinations refused; with `allowedDestinations`, only those and the mirror hosts admitted and each refusal logged ([destination rule](infrastructure-services.md#managed-network-services)) |
| Managed DNSServer | Selected Machines and the controller; cluster consumers when declared | DNS over UDP and TCP; no client authentication | Root container with host networking | Bind address and operator firewall; every reachable client can query and use declared forwarders |
| Managed NTPServer | Selected graph's Machine addresses, network CIDRs and loopback | NTP over UDP; no client credential | Root container with host networking, without host clock adjustment | Chrony source ACL derived from the graph |
| Managed ArtifactServer | BMCs fetching virtual media, installers fetching packages or private material, and controller probes | Authored HTTP or HTTPS; HTTPS verifies the declared serving certificate; private URL is a capability | Root container master with application-user workers and host networking | Bind address and operator firewall; HTTPS alone serves the private subtree with its token |
| Managed Registry | Machines and clusters pulling images, the controller and whoever fills it | HTTPS alone with the declared serving certificate; basic authentication against a bcrypt password file derived from the declared `usernamePassword` Secret, for every push and pull | Root container with host networking | Bind address and operator firewall; every request needs the credential |
| Ceph object gateway ingress | S3 clients | The declared frontend on the virtual address, with the object gateway's S3 access policy | Ceph-managed ingress on its declared hosts | Open `service` with `any-object-client` in the zones of the virtual address's interfaces |
| Ceph NFS and management ingress | NFS clients and Ceph operators | The declared NFS or management frontend on the virtual address | Ceph-managed ingress on its declared hosts | Open `service` with `operator-access` in the zones of the virtual address's interfaces |
| Ceph dashboard and monitoring with sign-on capability | Gateway and declared Ceph clients | HTTPS through the gateway for browsers | Dashboard administration and monitoring | Managed firewall [restricts source prefixes](ceph.md#dashboard-and-monitoring-listener-sources) before sign-on |
| Emulated BMC | Controller | Verified HTTPS with basic authentication and the provider's bound serving certificate | Root container with host networking, SELinux label disabled and access to the libvirt socket | Loopback on the controller or a managed firewall admitting the controller's declared addresses to the exact socket |
| Libvirt guest display | Root, the emulator's account (`qemu`) and members of the `qemu` group on the provider host, and any client allowed to manage `qemu:///system`, which is root-equivalent | VNC on a UNIX socket in libvirt's per-domain private directory; no TCP listener and no VNC password | The guest's emulator process; every guest's QEMU runs as `qemu`, so isolation between guests rests on their sVirt labels | No other local account and no network client can open the socket |

Private URL capabilities travel over verified TLS by default. The
explicit per-Machine [unverified media policy](api/machines.md#bmc)
is the only media exception. Unverified media has weaker bootstrap provenance;
connection pinning does not restore assurance in keys delivered through it.
Public package trees carry no credentials.
Preflight and plan report each declared controller listener's runtime firewall
admission. Closed or unknown required sockets refuse before registration unless the frozen
plan will first realize their managed firewall prerequisite. Live admission is
then rechecked before a listener or dependent consumer starts; inspection
changes no firewall rules. The
[controller contract](controller.md#results-and-qualification) owns the bounded
firewalld query and manual remedy.

Not yet met: the emulated BMC does not refuse a non-loopback bind and has no
confined SELinux type; tracked as [B334](milestones/backlog.md#b334).

### Direct SSH sessions

An [explicit SSH session](cli.md#machine-ssh-sessions) runs one pinned client
whose identity is verified before launch, never a client resolved through an
ambient path. Its server identity is proved first, from the one authorized
source the session resolved, and pinned to that exact key and algorithm, so an
unproved or substituted key ends the session before a credential is offered.
The client decides no trust and records none: a first-use record requires an
explicit interactive confirmation of the displayed fingerprint, and a changed
key is superseded only by an explicit re-trust. A host-key observation offers
no credential, proves nothing by itself, and is never the source of a record.
Under `--yes` or a structured format, [host-key trust](cli.md#host-key-trust)
records or re-trusts only a key whose fingerprint the operator supplied.

Session material — the private key, the pinned host key and the client
configuration — stays in anonymous mode-0600 files held by the launcher until
the client exits. The client reopens the launcher's actual descriptors through
`/proc/<launcher-pid>/fd/<fd>` under the same credentials, so client startup
closing its inherited descriptors cannot remove access. Material contents
reach no named file, argument or environment value. An operator-offered key
file joins that material: it is opened under the
invoking account's credentials without following a link at its name, proved on
the received handle to be a regular file the invoking account owns and no other
account can read, and copied through that handle into anonymous session
material, so the bytes the client reads are those of the file that was proved
and the client never reopens the operator's file. The configuration is
Bootwright's own: it carries only allowlisted cryptographic directives from the
host crypto-policy backend where that exists, so site and FIPS policy is
retained, and it admits no identity, certificate, agent, command, forwarding
or host rule from system or personal configuration. A backend line is admitted
only when it is an allowlisted directive, or `GSSAPIKeyExchange no`, whose
value holds only letters, digits and `@.,_+^*?!/ -`; any other line refuses
`access.unavailable` rather than being skipped, by the shared table of
[SSH client configuration](#ssh-client-configuration).
For `operatorIdentity` without an offered key, the launcher gives only the
generated policy and proved host pin to a helper running under the verified
invoking account. The helper holds the anonymous files under that UID and
starts the same qualified SSH client, which reads the invoking account's
default identities.
The pinned host key's algorithms are intersected with that policy as the
pinned client itself evaluates it (`ssh -G` over the reduced configuration,
contacting no endpoint), and the session pins only the intersection, so
command-line pinning cannot re-enable an algorithm the policy excludes. An
empty intersection refuses `access.unavailable`, naming the Machine and the key
type, before any session opens; a policy the client cannot evaluate refuses
the same way, with no fallback. A host with no policy backend keeps the pinned
algorithms under OpenSSH's defaults.
The client receives only terminal-identifying environment values, so a
caller-selected askpass helper, agent, loader or crypto-provider override
cannot cross the process boundary. The session is a waited child whose streams
and exit status are the operator's; it publishes no operation, ownership,
evidence or retained output.

The preflight guest checks and the libvirt
[capacity admission](substrates.md#capacity-admission) read also cross the
pinned client, as fixed read-only commands with absolute paths whose only
authored values are declared names passed as argv elements. A command's output
is bounded by the caller's bound or `preflightlocal.MaxOutput`, and an overflow
fails the read. The guest checks retry `id -u` and run `firewall-cmd` under
`/usr/bin/sudo -n` with no shell (`internal/storage/preflight/guests.go`). Under
a lifecycle login whose `privilege` is `sudo`, only a capacity command runs as
root through noninteractive `sudo -n`, as one fixed `/bin/sh -c` wrapper that
receives the probe's argv as positional data (`escalatedCapacityProbe`); a
login that cannot prove noninteractive sudo fails the read. These reads publish
no operation, ownership or retained output.
`TestTheEscalatedCapacityProbeKeepsSudoRefusalApartFromAnAbsentPath` holds the
wrapper.

## Explicit file copy safety

[Machine copies](cli/machine-copy.md) extend direct SSH access with one
fixed file worker. Its code is shipped by the binary, never selected by payload,
and its protocol carries only bounded metadata and explicit file bytes. Python
runs isolated with bytecode writes disabled. The local worker runs with the
verified invoking UID, GID and supplementary groups and no ambient environment;
root never opens local payload paths. Its absolute interpreter is qualified
before launch. The remote worker uses the resolved login without escalation.

Filesystem walks open each ancestor without following links, and source objects
are first held through path-only descriptors and proved regular or directory
before a read open. Source identity and stability are checked on read handles.
Destination writes use held parent descriptors. A private, exclusive mode-0700
staging directory holds a mode-0600 file until the stable source read completes;
publication uses the held private-directory descriptor. Destination parents
must be owned by root or the receiving account;
shared writable parents must also be sticky. Other owners and writable shared
parents without the sticky bit refuse. This protects staging names from
another UID.
Cleanup never removes a replacement staging container. Root and the receiving
account themselves are trusted principals, as for the direct-session boundary.

Explicit copied payloads are an exception to internal private-file final modes:
ordinary source permissions are retained, with special bits stripped. Newly
created directories remain private until completion. Existing directories are
not chmodded. Overwrite replaces a regular destination name by rename, never
opens it for truncation or follows its link; no-overwrite publishes without
replacing an existing name. No file content, key or raw worker output enters
logs, diagnostics or lifecycle evidence. A lost publication acknowledgement is
unknown, never a proven refusal. Cancellation joins every local worker and SSH
child; cleanup is best effort after uncatchable process or connection loss.

## Cryptography and supply chain

Use maintained standard cryptographic libraries and constructions; do not
invent algorithms, protocols, encodings, or random generators. Each
cryptographic capability defines algorithm, key type and size, randomness,
storage, rotation, expiry, revocation, and compatibility policy.
Policy-required validated modules must be selected explicitly and tested;
silent fallback is forbidden.

Use the [dependency selection rule](architecture.md#dependency-selection-and-reuse).
Release packaging must satisfy the license and notice obligations of shipped
artifacts before distribution. Each build's
[bill of materials](cli.md#bill-of-materials) names the license of every embedded
and pinned component but the project's own collection, from a table beside the lock that pins it, which the tool
that refreshes the lock reads from the component and a check holds to it, so a
build needs no network to know them; the build writes the third-party notices
of every embedded component beside the executable and fails without them, and
they name the digest of the bill of materials they were composed from, which
the [release recipe](#the-vulnerability-gate) checks before it ships either. The
container build's Go image is pinned by tag and digest like every other
artifact, and a test holds its tag to the `go` directive of `go.mod`.

Every artifact Bootwright selects or embeds is pinned by an immutable version
and content digest: Go modules, `ansible-core`, collections, controller Python
packages and SDKs, execution-environment images, playbooks, add-on packages,
executables, and downloaded artifacts. Verify integrity and required publisher authenticity from
separately trusted metadata before use. Bootwright embeds no publisher key or
fingerprint: a signature it checks for a cluster's images or packages verifies
only with keys the operator declares as
[TrustedSigners](api/secrets.md#trustedsigner). Repository-owned automation is
content-digested as part of the selected implementation. Implicit upgrade,
floating tags during execution, and ambient external tools are forbidden for
every artifact Bootwright selects or embeds. An operator an add-on installs
through OLM is outside that rule: an authored
[`catalogSource`](api/addons.md#subscription) may name its catalog image by
tag, a built-in package selects its operator by channel and `startingCSV`
from a catalog no digest pins, and a later CSV the owner approves under
`installPlanApproval: Manual` comes from that catalog, unpinned, so that trust
lies in the binding that selects it
([executable OLM add-ons](api/addons.md#executable-olm-add-ons),
[D250](milestones/backlog.md#d250)).
The controller runtime's Python packages are pinned by the
[runtime lock](controller.md#the-runtime-lock) each build embeds: every wheel's
URL, size and SHA-256, chosen when the lock is generated and never at setup,
carried by the executable itself, and installed with `--no-index --no-deps
--require-hashes --only-binary=:all:` from a cache that verified each one, so
installation reaches no package index and no setup resolves, discovers or
checks for a newer version; the upgrade is a new build. Host packages are the
exception: the host's `dnf` resolves them under its own signature policy
([W2](#the-controller-hosts-attacker-model)), and the evidence records each
provider's NEVRA and repository. A target client at its default release is
pinned like the runtime: the build's
[tool table](controller.md#the-tool-table) holds its release, size and
SHA-256, read from its publisher when the table was refreshed, and the
controller stage acquires it by that digest alone. Every other target tool is a
named widening of publisher authenticity: a
[target tool's](controller.md#the-controller-stage) SHA-256 is its publisher's
own release metadata, the release's asset digest or the publisher's checksum
file, read over verified HTTPS from the publisher even when a mirror serves the
bytes. No publisher signature is verified, so a publisher compromised at the
table's refresh, or at a declared release's first acquisition, is trusted
from then on: the digest and size recorded then pin every later use. A tool
whose publisher offers no such metadata refuses. Each build names every one of
these pinned artifacts, with its version and digest, in its
[bill of materials](cli.md#bill-of-materials). A frozen operation never
substitutes an update silently; recovery follows
[state reconciliation](state-reconciliation.md#dependency-safety-during-recovery).

### The vulnerability gate

`make build` and `make check` fail on a known vulnerability in what a build
carries or pins: `govulncheck` over the executable's packages, failing only on
a finding whose trace reaches a function, and OSV for every
[locked wheel](controller.md#the-runtime-lock). Each default client of the
[tool table](controller.md#the-tool-table) is judged by the compact scanner
record extracted from its exact pinned binary. The refresh checks the size
and digest of the publisher file before extraction and records the scanner
version, release digest and compressed record digest in the reviewed scan
lock. The tool-table workflow reproduces the records from the pinned files.
The build gate verifies the lock and the local records, then runs
`govulncheck` in binary mode against them,
which reads the Go toolchain and the modules the executable's
build information names and fails only on a finding whose symbols the binary
links. A server component that the client's top-level module also holds
therefore fails nothing unless the client links it. Binary mode cannot judge a
module whose build information has no release version, so the gate asks OSV
about each, at the client's own release, from a table that maps govc's
`github.com/vmware/govmomi` and kubectl's `k8s.io/` staging modules and refuses
one it does not map. An executable that names no module beyond the toolchain,
as `virtctl`'s release does, is also judged by its top-level Go module through
OSV and by every module of the `go.mod` its release was built from: the gate
reads a local copy of the publisher's `go.mod` at the release tag, verified
against the SHA-256 and size pinned in
`scripts/tools/clientassets/buildmodules.json` (a release with no pin fails
the gate, and `make tool-table` reads the publisher's file and fails on a
pin that differs or names a release the table no longer defaults), applies its
`replace` directives (a version-specific one outranks one for any version, a
directory under the release's own tree is part of the release and is judged by
the top-level module, and any other local path fails the gate) and asks OSV about each required module, direct or
indirect, at its version. These findings are conservative: OSV judges a module
at a version, not the symbols the executable links, and the `go.mod` holds the
modules of every KubeVirt binary, so a finding for a module `virtctl` does not
link still needs an exception, which says whether the release file holds a
symbol of the affected package. A scheduled job of
`.github/workflows/vulnerability.yml` scans each managed service's and the
emulated BMC's image by the digest the bill of materials names, with a scanner
pinned by tag and digest, and reports the high and critical findings of each
image in its summary without failing a build (a scan that cannot run is named
and marks the job), because a base image always
carries findings a build cannot fix
(`TestTheScheduledImageScanTakesItsImagesFromTheBillOfMaterialsAndPinsItsScanner`).
The only way past
a finding is a reviewed exception in `cmd/bootwright/vulnerability-exceptions.json`
naming the advisory and its aliases, the component's `bom-ref`, `not_affected`
with a CycloneDX justification or `no_fix`, a reason, and an expiry at most 90
days ahead. An expired exception, one further ahead, and one that matches no
finding fail too, so every exception is decided anew at least every 90 days
(`TestAnExceptionThatIsExpiredTooDistantOrIncompleteFails`). The gate warns,
without failing, of each exception that expires within 14 days, grouped by
date, and the scheduled vulnerability workflow copies the warnings into its
summary (`TestAnExceptionThatExpiresWithinTwoWeeksWarnsWithoutFailing`). The executable
embeds the exceptions, which its bill of materials carries as VEX, and the
build stamps the verdict `version` prints. `VULNCHECK=skip` builds without the
databases and stamps the executable `unchecked`.

`make release` is the only recipe that ships a build, and it refuses what the
gate did not pass. It refuses `VULNCHECK=skip`, any variable that does not come
from the Makefile other than its named release inputs, a `GO_IMAGE` not pinned
by digest, `make -n`, `-i`, `-t` and `-q`, a
tree with any modified or untracked file (again after the build), a missing
`VERSION`, a `VERSION` that names a dirty tree, a `COMMIT` that is not `HEAD`
and, in the host build, an ignored file under `ansible/collections` that the
executable would embed, each before it builds, with the gate
forced on, in either the host build (the default) or the container build
(`RELEASE_BUILD=container`), each run with an allowlisted environment and no
go env file. It then runs the executable and
refuses unless `version` reports a passed vulnerability check from the current UTC date, the requested
version, `HEAD` and a clean source, unless `bootwright.cdx.json` is what that
executable's `sbom` writes, and unless `bootwright.notices.txt` names the
SHA-256 of that document. It ships the executable, the two documents and a
`SHA256SUMS` over them, and nothing else, into `dist` (`RELEASE_DIR`)
([`TestReleaseRefusesWhatItMustNotShip`](../test/tooling/release_recipe_test.go),
which runs the real Makefile against stand-ins for the engine and `scripts/go`,
and `TestReleaseOnTheHostRefusesAnIgnoredFileTheCollectionWouldEmbed` for the
embedded ignored file).
The release is unsigned and no provenance statement accompanies it; the
verdict it carries is the one the gate wrote during that build.

### Acquisition origins

Every artifact a context acquires, or hands a Machine to acquire, comes from
one of four kinds of origin. The class follows who may publish on the serving
host, never who wrote the content:

| Origin | Who publishes there | Who connects |
| --- | --- | --- |
| The host's package repositories | Whoever the host's package manager is configured to trust ([W2](#the-controller-hosts-attacker-model)) | Each host's own package manager |
| A vendor origin | Red Hat or IBM alone, the vendors of the platforms a context installs, as on a client download site, an entitled registry, Red Hat's subscription and update services or an add-on catalog IBM publishes | The Machine that needs the artifact, directly or through its declared proxy |
| A public origin | Any account, or a project other than those vendors; also any host no list names and the desired state does not declare | The same Machine, unless the artifact's mirror route moves it |
| A declared origin | Whoever the host the desired state declares as its own origin admits, such as an operator's own registry | The same Machine, by its declared route; never mirrored |

OpenShift's release payload is vendor content served from a registry on which
any account publishes, so its origin is public. IBM's `icr.io`, which serves
IBM's operator catalogs and images and on which IBM's cloud customers also
publish, is a vendor origin by the owner's choice, so a cluster keeps taking
its operators' later updates from it ([D250](milestones/backlog.md#d250)).

#### Origin classification

One classifier, [`acquisition.Classify`](../internal/acquisition/origins.go),
decides the class of every origin: the acquisition list's rows, each managed
service's and the emulated BMC's image route, and each target tool's route,
by the host of its publisher URL. It holds the vendor and public host lists
and takes the hosts the desired state declares, which
[`infrastructureservices.DeclaredOrigins`](../internal/infrastructureservices/origins.go)
collects: every Registry's URL and the selected image mirror's location, the
artifact mirror, each Entitlement's registry and Satellite, each install
profile's configured repositories and keys, each storage cluster's package
repository and key, and each cluster's `imageDigestSources` mirrors. A host
named only inside an image reference, such as `spec.image.public`, is not
declared for any route; an operator's own image belongs in `spec.image.local`.
The [acquisition list](cli.md#acquisition-list) alone classes it with the
hosts that every desired-state image reference names (a service's
`spec.image`, a cluster's `distribution.release.image`, a storage cluster's
images and an add-on's catalog image), so a private registry named that way is
listed declared while no route changes
(`TestAHostAnImageReferenceNamesIsDeclaredForTheListingAlone`). The
precedence is the vendor list, then the public list, then the declared hosts;
any other host is public (`TestClassifyPrefersVendorThenPublicThenDeclared`,
`TestClassifyClassesAnUnknownHostPublic`). A declared host on the public list
stays public, since any account publishes there whoever names it; its
content keeps the route its consumer takes. Every apply and dry run prints a
`public-origin` [plan check](state-reconciliation.md#checks-before-the-first-effect)
row for each listed acquisition read from it, naming the consumer, the route
and the verification, or one row saying nothing is read from it; a row whose
content is verified by TLS alone, neither digest-pinned, checksummed nor
signed, is a warning with a remedy, never a refusal
(`TestADeclaredOriginOnAPublicHostIsClassedPublicAndThePlanSaysSo`,
`TestAPublicOriginRowNamesEachConsumersRouteAndWarnsOfUnverifiedContent`). The
[acquisition list](cli.md#acquisition-list) also labels a host package row
`host repositories`, an operator-named media row `media store`, a catalog
selection `artifact catalog` and a row of the fetch-only vendor-delivery
exception `vendor delivery`.

An explicitly selected [artifact catalog](infrastructure-services.md#artifact-catalog)
origin is a declared acquisition by the mirror host. The artifact registration
authorizes that endpoint and the consuming capability still pins the bytes.
A controller-owned catalog payload travels as a public file input to the
placement connection, outside the adapter's bound Secret material.

#### Routes and verification

A mirror route changes where the bytes come from. Where the request froze a
digest, the consumer verifies it and the mirror is trusted for nothing
([remote principals](#remote-principals)). A storage cluster image authored
by tag takes its digest from the registry its Entitlement names, so that
registry, mirror or not, is trusted for that binding. Each artifact's owner
states its route and how its content is verified, which the
[acquisition list](cli.md#acquisition-list) prints as each row's Route and
Verification:

| Artifact | Default origin | Mirror route | Verification |
| --- | --- | --- | --- |
| Host packages | The host's repositories | The host's own dnf configuration ([host packages](controller.md#host-packages)) | package signer |
| Target tools | Each tool's publisher: a vendor origin for an OpenShift release's clients and installer, a public one for every other tool, an OKD release's included | The [artifact mirror](api/environment.md#artifact-mirror) serves every client whose publisher host `acquisition.Classify` classes public, at its pinned release; vendor clients stay on their publisher ([the controller stage](controller.md#the-controller-stage)) | digest where the tool table pins it, else the publisher's checksum |
| A managed service's image | The executable's compiled default | The [image mirror](api/environment.md#image-mirror) for a public-origin image, or the service's `spec.image.local` ([management and placement](api/infrastructure-services.md#management-and-placement)); a managed mirror's own [mirror host](infrastructure-services.md#mirror-host) copies the image from its origin by digest, with the Registry's credential and anchor lent to that copy alone, and its own services read their origins | digest |
| The emulated BMC's image | The executable's compiled default | The [image mirror](api/environment.md#image-mirror); without it the provider host acquires the image, and only when it does not hold it ([Machine realization](substrates.md#machine-realization)) | digest |
| Operating-system media | The file or URL the operator names | The operator's own choice of source ([media store](managed-os.md#media-store)) | digest where the media add names a checksum |
| A container cluster's release images | The release's publisher registries | The cluster's [registry policy](api/openshift-clusters.md#registry-policy); under a managed image mirror the [mirror host](infrastructure-services.md#mirror-host) copies the release from `quay.io` with the release's own `oc`, checked against its publisher's `sha256sum.txt`, lent only the pull secret's `quay.io` token and the Registry's credential, by the digest whose signature the host's skopeo verified first with the cluster's declared [TrustedSigners](api/secrets.md#trustedsigner), a pinned digest included | digest; a release the mirror host copies from its public origin, publisher signature, verified before the copy |
| An add-on's catalog image | The `catalogSource` image the add-on authors, on the registry its author chose | The catalog's contents are the cluster's mirror tooling's (`oc-mirror`); the image's registry is classed by its host under `acquisition.Classify` | digest when its reference pins one, else TLS |
| A connected cluster's default OperatorHub catalogs and update service | `registry.redhat.io` and `api.openshift.com`, vendor origins, which Bootwright leaves enabled | The cluster's own GitOps, which disables the defaults ([OLM installation](add-ons.md#olm-installation)) | TLS |
| An installed Machine's repositories | `cdn.redhat.com` and `subscription.rhsm.redhat.com` for a hosted subscription, a vendor origin | The Entitlement's Satellite, or the profile's `repositories.configure` entries ([registration](managed-os.md#registration)) | package signer where the repository checks signatures, else TLS |
| A storage cluster's images and packages | The distribution's vendor origins | The Entitlement's registry namespace and the cluster's package repository ([CephCluster](api/ceph.md#cephcluster)) | digest for a pinned image, else TLS to the Entitlement's registry; for packages, the publisher signature checked with the cluster's declared [package signers](api/ceph.md#package-signers) only |

A registry's token service and blob delivery hosts take the class of the
serving host as well: Docker Hub's and `quay.io`'s are public origins, and
`dd2.icr.io`, which serves `icr.io`'s blobs, and `access.redhat.com`, which
serves `registry.access.redhat.com`'s signatures, are vendor origins. Red
Hat's registries redirect blob reads to shared `quay.io` delivery hosts, which
a controlled network admits as fetch-only vendor-delivery exceptions
([deferred](deferred/controlled-network.md#the-rule)).
[The acquisition list](cli.md#acquisition-list) labels that vendor registry's
shared-host edge `vendor delivery`, separate from `public` rows for a
`quay.io` pull on the same host. The serving host itself stays public in
`acquisition.Classify`, so the exception changes no image mirror route.
Docker Hub's token, registry and CloudFront hosts receive no exception.

[Red Hat's delivery protocol](https://access.redhat.com/articles/7084334)
issues a time-limited redirect to a specific blob. The exception admits
vendor-issued blob downloads, not an arbitrary URL on a shared host. A
host-and-port allowlist alone cannot prove that provenance or enforce
read-only methods inside an HTTPS tunnel: the network's filtering layer
owns that restriction and its evidence. A shared-host route still permits
other content when a client obtains another valid signed URL; the
exception does not promise vendor-only content or eliminate that residual
fetch risk. [B1250](milestones/backlog.md#b1250) owns the live proof.

Time and name service are no acquisition and follow the same rule through
their own selections: a managed resolver forwards only to its declared
forwarders, and a Machine or cluster with no
[NTP selection](api/infrastructure-services.md#dns-and-ntp-selection-lists)
keeps its operating system's default sources.

Public-origin artifacts follow their declared mirror routes; vendor origins
and their approved delivery exceptions stay direct. The
[mirror host ordering](infrastructure-services.md#mirror-host) names the
bootstrap consumers that still read their origins before the mirror can
serve. The [controlled network design](deferred/controlled-network.md)
holds the mirror host, its declaration and how it is filled.

## Logs, output, and diagnostics

Output and private logging follow [the CLI contract](cli.md). Logs live under
the [log root](contexts.md#log-root), `/var/log/bootwright`, outside the store,
in a `root:root` `0700`/`0600` tree reached without following a link, and
contain only bounded normalized records; nothing there is evidence.
Raw callback bytes, terminal control sequences, secret values or digests,
credential-bearing values, environment dumps, and any field protected by
`no_log` are forbidden. Attacker-controlled text is escaped; redaction is
structural and occurs before formatting or persistence. Truncation and dropped
records are explicit.

Retained adapter output is the one bounded exception to that rule. Each
attempt's and bounded run's [retained output](cli/output.md#private-operation-logs)
is raw, private and bounded, and no decision reads it back. Only [`bootwright
logs`](cli/output.md#reading-and-following-logs) presents it: the text output
escapes every line with the display escaping, and raw bytes leave only through
the structured export, base64 when they hold a control byte, or the file itself.
Tasks that handle material use `no_log` at the source. Before retaining new
lifecycle adapter output, the runner matches exact lent value, password and
private-key parts of at least eight bytes, including across writes. The runner
reports the first match as `adapter.output-redacted` through an attempt warning
or an available private event log. Redaction labels omit the Secret name
when printing it would reproduce lent material. This filtering applies to
bytes newly written to the adapter output stream. The runner passes public adapter values
separately from lent material file paths. Values remain data and the runner
refuses any value containing lent Secret bytes. The module's result mask
covers bound and produced material paths. Public selectors, hardware pins and
lineage identifiers remain available to admitted result fields. Every task that receives bound or
[produced](secrets.md#produced-material) material sets it, and so does every
completion, except the completions that read no bound material and whose
refusal the attempt's retained output carries, the bare-metal proof and
observation publications
([physical machine realization](substrates.md#physical-machine-realization)),
so the material never reaches the adapter's own streams. ansible-core censors
such a task's result but keeps the error, warnings and deprecations the task
raised, and its default output prints them whole, so an assertion's templated
message, a module error naming an argument, or a lookup or template error
naming a value would print what the task was given. The adapter therefore
prints through the collection's `bootwright.core.censored` callback, which
`ansible/ansible.cfg` names and beside which it enables no other: it prints
what the default prints, but nothing a result `no_log` censors raised, so a
hidden task that fails shows its name and that it failed. Because the
adapter's output keeps nothing of such a task's failure but that it failed, a
task that reaches a management controller never fails itself: it registers
its result, and the next step, with only the protocol's group records between
them and before anything else acts, either refuses outside `no_log` with the
controller's own message, printable and bounded and never with what the task
was given, or publishes the result as an unproved observation, as its role
chooses. The refusal decides on that result alone and stops the play
whenever the controller refused: no condition, loop or tolerated failure of
its own lets the play go on to act on what was refused.

Required logs exist before effects or resolution observations, and a failure
to create, write, flush or finalize one is a durable fault under
[state reconciliation](state-reconciliation.md#converging-an-effect). Logs are
troubleshooting material, never authoritative evidence or a continuation
cursor. Verbosity cannot weaken redaction, `no_log`, permissions, bounds, or
stream separation.

Diagnostic codes and locations may identify a failed field, object, safe
source, target identity, or private log reference. Messages must not
echo untrusted payloads or sensitive values merely to explain a failure. An
internal error exposes a correlation identity and safe summary, not a stack,
memory dump, request body, or provider response.

## Custom code

Authored add-ons, [`ClusterAddon`](api/addons.md) declarations, are
declarative data that only qualified Bootwright-owned code consumes, except the
[executable OLM shape](api/addons.md#executable-olm-add-ons); built-in
[add-on packages](add-ons.md) are reviewed Go code whose program the
[cluster object adapter](add-ons.md#the-cluster-object-adapter) runs. Built-in
and authored origins have the
same integrity, isolation, and negative-proof requirements.

An authored add-on of the executable OLM shape selects a catalog image, a
`startingCSV` and the custom resources it creates. The operator it installs
runs with the privileges that catalog and ClusterServiceVersion request, so
the binding that selects it is the trust decision. Its
[admission rules](api/addons.md#executable-olm-add-ons) are defense in depth,
not a containment boundary.

Neither origin by itself grants process, adapter, target, effect, inventory,
endpoint, dependency, credential, or privilege authority; every other authored
shape is inert data. Package-carried executable content is never loaded or
run, and Bootwright's own code may enter only its pinned embedded adapter and
locked dependency closure under
[architecture](architecture.md#go-and-ansible-responsibility-boundary).

A built-in add-on package is Go code reviewed with the executable: its
admission and rendering are pure, it never patches, adopts or deletes a
cluster object it did not create, and its only remote effects are those of the
[cluster object adapter](add-ons.md#the-cluster-object-adapter), which starts
only the located `oc`. A built-in package grants privileges to identities it
does not own only as its configuration selects: the operator chosen by
catalog, channel and `startingCSV` receives the permissions its CSV declares
when Bootwright approves its plan, an operator-managed package's operator
receives what the plans it approves declare, and a role its configuration
names is bound as the GitOps bootstrap's access is. The operator's declaration
is the trust decision, and the grant outlives a physical cluster's context.

[`CustomPlaybook`](api/custom-playbooks.md) is a reserved, non-executable
shape whose admission and refusal that page owns. An exit status, source
revision, signature, or sandbox alone cannot prove the identity, ownership,
reversibility, or absence of exfiltration for arbitrary remote effects.
Executable custom automation therefore requires a separately user-authorized
typed schema with declared effects and ownership-aware inverse operations;
immutable source and dependency identity with bounded extraction or checkout;
an exact Machine inventory; bounded secret materialization; authorization;
failure and cancellation behavior; continuation; fail-closed durable evidence;
and a qualified, isolated, pinned runner. The broad `extraVars`, target, and
source fields grant none of that authority.

## Stateful mutation

[State reconciliation](state-reconciliation.md) owns immutable authorization,
leases, durable plans/evidence, exact identity and ownership, positive-absence
proof, live revalidation, unknown-outcome recovery and
[confirmation and authorization](state-reconciliation.md#confirmation-and-authorization).
Each effect defines idempotence/replay, retries, timeout, cancellation, safe
compensation where available, and success evidence before implementation.
Recovery evidence survives cleanup and partial failure. Confirmation and
irreversible authorization are separate typed decisions, and neither bypasses
validation, identity, ownership, bounds, logging, or live probes. The
explicit `machine stop --force` power-off choice does not override those
proofs or authorize adoption; [machine power](substrates.md#identity-and-power-operations)
owns its bounded behavior.

A removal records a host-bound effect removed without contacting its host
only when a frozen coverage of that host meets the step's declared
[retirement need](state-reconciliation.md#retirement-need-and-host-coverage):
a physical erase that keeps the root disk never retires the
[host firewall](managed-os.md#firewall-requests-and-removal) on it.

## Required security proof

Security-sensitive changes require executable negative proof, not only
successful examples, and proof that prohibited effects do not occur. Each
invariant names the tests that guard it and, where proof is known to be
missing, the backlog item that adds it. Destructive and remote paths also
require qualified real-system tests, recorded in the
[acceptance ledger](../docs/acceptance.md), before production use.

| Invariant | Guarding tests | Gap |
| --- | --- | --- |
| Malformed, ambiguous, oversized, over-deep and high-cardinality input refuses at every declared bound. | `TestExpandedDepthCeilingIsInclusiveAndStopsLaterNormalizers`, `TestDiagnosticCeilingDeduplicatesAndStopsLaterValidators`, `TestFileReaderRejectsOversizeBeforeReading`, `TestAmbientRouteRefusesEveryAmbiguousOrUnqualifiedValue`, `TestTheSweepRefusesBeyondItsBounds`, `TestEveryStrictYAMLRuleRefusesWithItsCode`, `TestNoDecoderTakesMoreAsTheEndOfItsDocument`, `TestEvidenceFollowedByAClosingDelimiterIsRefused`, `TestThawRefusesAClosingDelimiterAfterTheRequest`, `TestDecodeEvidenceAdmitsOnlyOneBoundedValueOfItsShape` | none |
| Traversal, symlink, hard-link, special-file, concurrent-replacement, permission, atomic-publication and cleanup failures fail closed. | `TestDiscoveredYAMLSymlinkIsRejected`, `TestSecretSubtreeRefusesUnsafeEntriesBeforeCallback`, `TestSecretReplaceRejectsSameByteInodeSubstitution`, `TestPublicationLeavesNoStageOnFailure`, `TestAnInterruptedPublicationLeavesAUsableStoreAndItsRetryConverges`, `TestTheSweepNeverFollowsALinkOrTouchesWhatIsNotItsOwn`, `TestTheSweepNeverEmptiesAMount`, `TestAJobThatCannotBeRemovedKeepsFailingClosed`, `TestAnInvocationKeepsAJobWhoseLockWasReplaced`, `TestARefusedControllerPublicationLeavesNoStage`, `TestARenameTheFilesystemRefusesLeavesNoStage`, `TestTheNextLeaseCollectsWhatAKilledPublicationLeft`, `TestTheCollectorLeavesWhatItCannotProve`, `TestARefusedRegistryReplacementLeavesNoStage`, `TestARefusedSecretReplacementLeavesNoStage`, `TestTheNextRegistryTransactionCollectsRootRegistryStages`, `TestAnAreaRefusesARecordNamedAsAStage`, `TestARefusedLeaseIsReleasedAndNeverHeld`, `TestAnUnsafeOutputFailsTheRun`, `TestOutputsAreRefusedOffTheController`, `TestTheLifecycleSecretsAreaChecksLikeMutateSecrets`, `TestTheLifecycleSecretsAreaClosesWithTheTransaction` | none |
| Executable, argument, environment, working-directory, descriptor, inventory, plugin, endpoint, redirect, DNS, proxy and privilege substitution refuses. | `TestReexecutionPathPinsRunningExecutable`, `TestSupervisorRefusesAnAssignmentOutsideTheRouteVocabulary`, `TestInventoryPinsTheSSHIdentityAndHostKey`, `TestDownloadsFollowNoRedirectAndRefuseAnythingButOneServedImage`, `TestExplicitProxyIgnoresAmbientAndMatchesWithoutDNS`, `TestOnlyContextFreeAcquisitionConsumesTheInvokingEnvironment`, `TestOnlyContextFreeAcquisitionForwardsTheInvokingRoute`, and the collection's `test_every_command_starts_an_executable_the_allowlist_names`, `test_every_container_names_its_entrypoint_and_nothing_runs_a_debugger`, `test_the_token_goes_only_to_a_rendezvous_address_the_request_declares` and `test_an_answer_that_cannot_prove_which_node_is_missing_names_none` | none |
| An authored, operator or remote string reaches Ansible as data and is never rendered as a template. | `TestExtraVariablesMarkEveryStringAsData`, `TestExtraVariablesRefuseAKeyAnsibleCoreReserves`, `TestThePlanRefusesEveryKeyTheRunnersCannotEncode`, `TestTheAdapterReadsEveryRequestStringAsData`, `TestTheLifecycleRunnerWritesTheCollectionsFixture`, `TestTheLargestRequestStillFitsTheVariablesBound`, `TestTheControllerRunnerWritesEveryRequestStringAsData`, `TestTheControllerRunnerWritesTheCollectionsFixture`, `TestAPlanRefusesARequestHoldingATemplateDelimiter`, `TestTheControllerPrerequisitesBlockIsScannedLikeEveryOther`, `TestARequestWithoutATemplateDelimiterPlans`, `TestEveryProvenPathToARequestRefusesItsTemplateDelimiter`, and the collection's `test_a_runner_request_string_reaches_the_module_verbatim` and `test_the_same_strings_unmarked_are_rendered` | none |
| Invalid TLS and SSH identity, failed and ambiguous remote probes, target drift and unauthorized scope expansion refuse. | `TestCertificateValidationRejectsMismatchExpiryUsageAndFalseChain`, `TestADeclaredHostKeyForAnotherTargetRefuses`, `TestInstalledHostIdentityRefusesUntrustedOrAmbiguousEvidence`, `TestContinuationRefusesDriftedInputExecutableOrHost`, `TestEveryCapabilityHonoursTheCapabilityContract`, `TestOnlyADoneBareMetalApplyProofPinsAMachine`, `TestAProvedMachineCarriesItsIdentityToTheAdapter`, `TestAnUnreadableProofRefusesBeforeAnyPromptOrRun`, `TestTLSVerificationRefusesAPlainHTTPBMCAddress`, `TestEraseRefusesAPlainHTTPBMC`, `TestAProviderBundleIsNotInheritedByAMachineThatOptsOut`, `TestProviderVirtualMediaDisableVerificationRefuses`, `TestAMachineKindDefaultCannotDefaultDisableVerification`, `TestDisableVerificationIsNeverAKindDefault`, `TestAKindDefaultTrustBundleSkipsAMachineThatOptsOut`, `TestAPrivateInstallationFreezesExplicitDisabledVerification`, `TestImportCertificateNeedsAnHttpsImageAndItsCertificate`, `TestTheClaimReadsTheControllerThroughItsBundle`, `TestPowerCarriesTheControllerBundle`, `TestEachReadTargetReadsItsOwnBundle`, `TestTheProbeVerifiesTheListenerAgainstTheBoundServingCertificate` | B73 |
| Secret and credential material never reaches output, diagnostics, verbose paths, logs, adapter events, retries, errors, cancellation or `no_log` handling. | `TestSecretNormalOutputsAndStateNeverContainMaterialOrDigests`, `TestMaterialNeverAppearsInMetadataOrErrors`, `TestVariablesCarryPathsNotMaterial`, `TestProducedMaterialNeverReachesRecordsLogsOrAdapterOutput`, `TestSecretCommandsNeverListOrTouchProducedMaterial`, `TestTheInstallOffersItsKubeconfigOnlyOnProvedCompletion`, `TestManagedAndExternalStorageClustersAreNotApplicableAndReadNoCustody`, `TestAFailedRunReadsNoOutput`, `TestClusterKubeconfigWritesExactlyItsBytesOrOneDiagnostic`, `TestTheAdapterOutputPrintsNothingANoLogTaskRaised`, and the collection's `test_no_material_or_completion_reaches_the_adapters_own_output`, `test_the_censored_callback_prints_nothing_a_hidden_task_raised`, `test_no_management_controller_refusal_is_censored`, `test_every_controller_refusal_names_the_controllers_message_and_nothing_it_was_given`, `test_the_module_reports_the_registration_and_never_the_token` and `test_the_read_after_a_stall_runs_inside_the_wait_under_no_log` | none |
| Time, retry, concurrency, memory, disk, log and process-output limits hold, including cancellation and process-tree reaping. | `TestAdapterOutputStreamsWhileItRunsAndBoundsWhatItKeeps`, `TestGuardedCommandDiesAndIsReapedAfterParentExit`, `TestAKilledInvocationTakesItsAdapter`, `TestStoppingAnAdapterEndsItsTreeBeyondItsGroup`, `TestThreadChurnNeverSignalsARunningAdapter`, `TestAnAdapterStillRunningRefusesTheNextRun`, `TestAStaleRunDirectoryIsRemovedWithItsSecretFiles`, `TestHangupCancelsTheOperationLikeTerminate`, `TestAnIgnoredHangupLeavesTheOperationRunning`, `TestHangupIsRelayedToThePrivilegedOperation`, `TestRunnerReapsAnUnauthorizedChildOnCancellation`, `TestLifecycleConcurrencyBound`, `TestOperationBoundaryPreservesOrdinaryCancellationAndDeadline`, `TestABoundedRunCancelledInsideItsCallKeepsNoMaterial`, `TestABoundedConsumerCancelledInsideItsCallKeepsNoMaterial`, `TestABoundedConsumerCancelledWhileReadingRunsNothing`, and the collection's `test_the_read_is_bounded_in_time_however_slowly_the_answer_arrives` and `test_the_read_is_bounded_in_size` | B17, B23 |
| Dependency integrity, lock agreement and native-schema compatibility hold, and runtime-tool substitution or drift refuses. | `TestFrozenToolRejectsVersionRouteAndChecksumSubstitution`, `TestTheLockCarriesOneAnsibleCoreEverywhere`, `TestEveryLockedURLIsOnFilesPythonhosted`, `TestACarriedWheelWithAnotherHashIsRefused`, `TestDecodeRefusesPackagesItsClosuresDoNotSelect`, `TestEveryCapabilityHonoursTheCapabilityContract`, `TestThePowerRolesAdmitTheRequestsThisBuildSends`, `TestTheRoleAdmitsEveryRequestThisBuildSends`, `TestRoleVersionAssertionsMatchTheirArgumentSpecs` | none |
| Mutation crash points, lease conflict, replay, partial success, rollback, evidence loss and required-log write failure leave a recoverable context. | `TestCrashReleasesLocksAndLeavesCompleteSelection`, `TestLifecyclePublicationCheckpointsFireAndFailClosed`, `TestMutationGuardLayoutAndLeases`, `TestAPartlyRealizedBlockWhoseRetryFailsIsConvergedByRepeatingTheOperation`, `TestRequiredLogFaultStopsTheOperation`, `TestARestorationWhoseClearFailsStartsNothing`, `TestAJourneyKilledAtAnyWriteLeavesAUsableStoreAndConvergesOnRetry`, `TestEveryDurableWriteHasAKillPoint`, `TestAnUnknownDestroyBlockResolvesByWhatItsRemovalProves`, `TestAnInterruptedRemovalFinalizationIsCompletedByTheNextDestroy`, `TestARemovalWhoseBindingReleaseFailsReportsIncompleteFinalization`, `TestAnInterruptedApplyFinalizationIsCompletedByTheRepeatedApply`, `TestARunningOperationWhoseBlocksAreAllDoneIsFinalized`, `TestAFreshApplyOverAnUnfinalizedRemovalFinishesItFirst`, `TestNoFinalizationOverContradictedRecords`, `TestAReservationHeldBesideACompletedRemovalIsReleasedByTheNextDestroy`, `TestAFinalizationRefusesWhenTheContextChangedBeforeIt`, `TestEvidenceProtectsTheContextBeforeItBindsOrReserves`, `TestAFreshApplyClaimsItsOperationBeforeItBinds`, `TestAFailedEvidencePublicationBindsNothing`, `TestConcurrentFreshAppliesThatBothFailLeaveNothingRaised`, `TestABindingListingThatFailsRefusesOnlyWhatReopensABinding`, `TestARegistrationThatProvablyFailedRestoresTheEvidence`, `TestAFailedRegistrationWithReservationsKeepsItsEvidence`, `TestARegistrationThatMayHaveHappenedKeepsItsBinding`, `TestAContinuationProjectsBeforeItsFirstEffect`, `TestTheNextRegistrationReleasesBindingsNoOperationNames`, `TestADestroyReleasesWhatAnInterruptedRegistrationLeft`, `TestAnApplyWhoseBindingAnUnclaimedReleaseTookRefuses`, `TestAnApplyRefusesWhenAnotherClaimRaisedTheEvidenceAgain`, `TestAnApplyOverACompletedDestroyRefusesWhenAFinalizationTookItsBinding`, `TestADestroyOverUnindexedRecordsRefuses`, `TestARemovalRaisesItsEvidenceBeforeItRegisters`, `TestAnApplyInterruptedBeforeItRegistersGivesBackWhatItRaised`, `TestAFailedRestorationIsReportedBesideItsCause`, `TestADestroyReleaseRefusesWhenAnOperationRegisteredBeforeIt`, `TestARemovalWhosePublicationFailedCollectsNothing`, `TestAClaimedOperationRegistersIntoItsDirectory`, `TestAnUnknownOperationWhoseBlocksAreAllDoneIsFinalizedByItsOwnVerb`, `TestAFreshApplyWhoseClaimFailedRestoresTheEvidenceItsDirectoryMayHold`, `TestAnUnclaimedReleaseCollectsOnlyTheBindingsItReadFirst`, `TestAFinalizationCollectsOnlyTheBindingsItReadFirst`, `TestAnIncompleteApplyWithoutAContradictionIsStillRemovable`, `TestAnInitializationResumesOverATornStageAtEveryStagedWrite`, `TestAnInitializationRefusesAStageThatParsesButAttributesNothing`, `TestAContextInitRetryResumesOverATornKeyringStage`, `TestTheKillHarnessReachesTheCustodyPublications`, `TestTheKillHarnessFailsEachPlantedDefect`, `TestAFailedPublicationLeavesTheAttemptUnknown`, `TestADestroyAfterAFailedPublicationCapturesBeforeAnyInverse`, `TestAnAgentInstallWhosePublicationFailedIsCapturedBeforeItsRemoval`, `TestACancelledPublicationLeavesItUnknown`, `TestAStoppedDestroyKeepsTheAccess`, `TestAFinalizationWithdrawsWhatAnInterruptedRemovalLeft` | none |
| An invocation in the [catalog's run-nothing set](cli/commands.md#command-and-flag-catalog) performs no writes, payload reads, processes, network access, secret lookup or generation. | `TestImmutableInputAndReadOnlyLifecycleBoundary`, `TestALifecycleInspectionRunsNothing`, `TestPlanPreviewsWithoutWritingAnything`, `TestStubServicesRemainStubs`, `TestReadsNeverCollectAStage` | none |
| Rejected operations perform no effect. | `TestCancellationBeforeAnyEffectRegistersNothing`, `TestDeclinedConfirmationRegistersNothing`, `TestUnsupportedObjectsRefuseBeforeRegistration`, `TestInvalidAdmissionAndUnavailableRoutesDoNotWrite`, `TestADestroyOverAnIncompleteApplyWithAContradictedBlockRefuses`, `TestARepeatedApplyOverACompletedApplyWithABlockNotDoneRefuses`, `TestATransitionRefusesWhenItsFrozenPlanChangedBeforeMutation`, `TestATransitionRefusesWhenTheOperationRecordChangedBeforeMutation`, `TestAContinuationRefusesWhenABlockWasRetriedBeforeMutation`, `TestAFrozenPlanThatIsNotItsOperationsRefuses`, `TestARepeatedMaterialRefusesBeforeAnyJobExists`, `TestAnUnsafeMaterialNameOrValueRefusesBeforeAnyJobExists`, `TestAFrozenPlacementOffTheControllerRefusesEveryVerb` | none |
| A failed security check cannot be bypassed by confirmation, retry or adapter behavior. | `TestMissingSafeguardsCannotBeReplacedByConfirmationFlags`, `TestOrphanAcknowledgementClaimsNothingAndReplacesNoOtherSafeguard`, `TestDestroyOverAnInterruptedApplyIsStillGated` | none |
| Package content cannot select code, and configuration selects code only through the declared catalog, channel and CSV; neither can carry Secret bytes into a request, adopt a foreign object or force a field conflict, and a placed Secret's value reaches no record or output. | `TestDeclaredSecretPlacementLendsOnlyMappedPartsGolden`; the collection's cluster object adapter tests | [B751](milestones/delivered.md#b751), [B753](milestones/m4.md#b753) |
| A Ceph consumer's keys and external-cluster details reach only custody and the consuming cluster's owned Secret, never a request, record, evidence, log, diagnostic, argument or output; no gateway private key leaves the Ceph side; an export never adopts or alters an entity it did not mint. | `TestExportDeclaresProducedOutputOnlyForItsFrozenIdentity`, `TestExportRequestRejectsExpandedCapsAndRuntimeScope`, `TestExportProducedDetailsValidator`, `TestProducedPlacementLentOnlyForApplyAndNeverSerialized` | none |
