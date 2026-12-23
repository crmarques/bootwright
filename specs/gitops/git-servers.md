# Git servers

- **Area:** `git` (rules `GIT-n`, codes `git.*`)
- **Owns:** The `GitServer`: external and managed servers, enrollment, grants,
  loss of a server and its replacement
- **Related:** [git](git.md), [engine](engine.md),
  [its interface](../../apis/core/interfaces/GitServer.yaml),
  [rotation](../trust/rotation.md), [recovery](../lifecycle/recovery.md)

## Model

| Form | Who installs it | Who administers projects, protection and grants |
| --- | --- | --- |
| external: with `managed: false` | Others | Others. Bootwright uses two logins, one to read and one to write. |
| managed: the default, with `extension` | An add-on, through `addonBindingRef` | The extension, with a login of its own that `enroll` gives it. |

A **grant** is one login for one use: one repository, one consumer, read or
write. The server knows it by a native id.

## Rules

### The server

- **GIT-56** A `GitServer` MUST have an HTTPS base URL without credentials,
  query, fragment or unsafe path. A managed one names the binding that installs
  it (OBJECTS-35). An external server needs separate read and write Secrets of
  type `token` or `usernamePassword`, and a `caBundle` Secret or the system
  trust store. Otherwise it is refused (`git.invalid`). The form is immutable.
- **GIT-57** Before it uses an external server, Bootwright MUST verify the
  server and project identities, authenticated access and history. It MUST
  have independent proof of [protected review](compatibility.md) and branch
  policy, with the denial of an unauthorized routing edit, and of the scope
  and rotation of every grant. Otherwise publication is blocked
  (`apply.step-failed`).
- **GIT-63** An external server MUST use only the HTTPS Git transport. Its
  operator supplies and recovers the service, protected repositories, a
  reviewed project identity and separate credentials, but no management token.
  Bootwright MUST NOT provision, change or remove the service, its policies,
  projects or grants.

### Managed server contract

- **GIT-4** The binding that `spec.addonBindingRef` names MUST select
  exactly one `KubernetesCluster` and deliver `gitServer`. Otherwise
  `validate` refuses it (`git.invalid`).
- **GIT-60** The binding alone MUST select what installs the managed server.
  Bootwright MUST check this list: literals in `validate`, typed outputs
  before a dependent write. A missing result blocks. A mismatch is refused
  (`git.invalid`) before the management token is read.

  - One run delivers `gitServer`, with CA certificates in `trustBundle`.
  - Its string input `host` equals the DNS host of `spec.url`.
  - `validate` of the implementation accepts that package.

- **GIT-68** Bootwright MUST bind each grant to the context, implementation,
  endpoint, namespace and management credential version. It MUST NOT pass the
  management token to an installation step, a Git client or an engine.
- **GIT-61** Through the supported API of the server and verified HTTPS, each
  implementation MUST verify its private namespace, repository identity, owner
  marks, branch protection and separate grants. It observes before a write and
  after an interruption, refuses foreign or ambiguous evidence, and limits
  each engine to reading one repository. It verifies the same native ids on
  restore, stage, promotion, repair and retirement.
- **GIT-66** Before a saved reader grant is used or reported as repaired, the
  implementation MUST prove it with the grant itself: the live server accepts
  it for read on the one recorded repository. A check of saved values is no
  proof. A rejected, revoked or wrong grant is refused (`git.reader-refused`).
  No answer or a 5xx status gives `git.server-unreachable` and changes
  nothing: only a refused login or right is a rejection. This holds for every
  call to the server.
- **GIT-67** An implementation MUST pass the `GitServer`
  [conformance suite](../harness.md) before Bootwright uses it. The suite also
  covers `act` that observes first, `revoke` of the exact grant, the proof of
  GIT-66, and closing the grants that an interrupted call left.

### Enrollment and grants

- **GIT-69** `enroll` MUST verify the login in `managementTokenRef` and refuse
  an account that the implementation does not allow (`git.invalid`). It gives
  the controller two separate grants, to read and to push. They are stored
  encrypted, bound to the server and the version of the management credential.
- **GIT-70** Enrollment is a `trust` effect. It MUST run after the verified
  installation and before the first Git configuration. When the management
  Secret is empty and no planned step fills it, an unscoped apply installs the
  service and its prerequisites, reports `git.enrollment-required` and does
  not mark the `blueprint` commit as applied.
- **GIT-71** Bootwright MUST record intent before a grant or an account is
  issued. A lost answer MUST block a second issue: only a read-back or an
  attended repair may follow. Bootwright never replaces a missing, revoked or
  expired credential by itself, and never accepts an account by its name.
- **GIT-72** When a change needs more rights than the two grants have, the
  implementation MUST use a grant for that operation only, revoke it, and
  verify its end on exit and before a retry.
- **GIT-73** Bootwright MUST record the native id and the expiry or renewal
  deadline of each grant. [Rotation](../trust/rotation.md) replaces and
  retires it, by that id only.

### Git server loss

- **GIT-64** Bootwright MUST treat a `GitServer` as lost only while its state
  `lost` is recorded. For a managed server it sets `lost` by itself only when
  an observation answers `absent` for the owned hosting objects of the run
  that `addonBindingRef` names. A timeout, a refused connection, a failed
  login or a network partition MUST NOT set it; GIT-77 is the way for a server
  that never answers again. Nor does it set `lost` by itself for a server
  whose run a `destroy` or `forget` selects or has retired. The recorded loss
  gets a fresh random id, which its fencing file names. The completed
  `destroy` of that run ends `lost`; a `forget` does not, because it proves
  nothing.
- **GIT-77** For an external server, and for a managed one whose hosting
  objects give no answer or whose run a `forget` gave up, `lost` MUST come
  only from an attended `trust` effect of `recovery activate --point` that
  names the server; `--yes` never accepts it. Recording that loss is a pass of
  its own: it needs no fencing file for that server (STATE-74 still holds),
  ends after the record, and shows every value that the fencing file must
  hold. Only a completed `recovery activate --point` that verified the
  replacement (GIT-45), or the `destroy` of GIT-64, clears `lost`.

Then APPLY-22, STATE-62, STATE-73 and COMPATIBILITY-31 apply too.

### A rebuilt server

- **GIT-45** After loss, Bootwright MUST fence the old writer before it
  publishes again. It restores the chosen commits, and verifies namespace,
  project and branch policies, DNS, TLS and renewed credentials before it
  opens writes. A failed login alone needs
  [access repair](../trust/rotation.md), never a declaration of loss.
- **GIT-75** Bootwright MUST verify an authenticated fetch from every
  surviving engine, and one fresh authorized sync. Restored roots and children
  stay pinned until [recovery](../lifecycle/recovery.md) releases them.
  Missing evidence blocks the transfer.

The copy holds Git objects only. Users, merge requests, unmirrored refs, the
data and secrets of the server, and later changes need a backup of the
service. The report names the missing interval and the open restores.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `git.enrollment-required` | note | GIT-70 | Enroll the management credential, then repeat apply. |
| `git.reader-refused` | refused | GIT-66 | Run `bootwright git repair-access --server <name> --dry-run`, compare the shown server and heads, then accept the plan ([rotation](../trust/rotation.md)). |

## Kinds

- [GitServer](../../apis/core/GitServer.yaml): one Git service.
