# Git

- **Area:** `git` (rules `GIT-n`, codes `git.*`)
- **Owns:** `GitServer`, `GitRepository` and `AddonContent`, service enrollment, content
  ownership, publication, sync and `git` commands
- **Related:** [bindings](bindings.md), [compatibility](compatibility.md),
  [engine](engine.md), [state](../lifecycle/state.md)

## Model

A [GitServer](../../examples/cloud-platform/input-files/git/servers/platform-git.yaml)
identifies a managed installation or a verified external service. A deployment
with no publication or Git delivery needs neither. Each
[GitRepository](../../examples/cloud-platform/input-files/git/repositories/infra-basic.yaml)
has a declared branch at `<server URL>/<project>.git` and a local
copy with [marks](../lifecycle/state.md). After publication the protected
branch supplies desired state. A checked recovery point supplies restore
state. Publish `blueprint` only if the operator declares it. Engines read
only the GitOps layers.

Each [layer](../../examples/cloud-platform/gitops-repos/) separates access.
The plan defines execution order. For each add-on the layout is:

| Path | Contents |
| --- | --- |
| `<add-on>/metadata.yaml` | [AddonContent](#addoncontent), naming package and steps. |
| `<add-on>/common/<step>/` | Shared Kubernetes templates. |
| `<add-on>/clusters/<cluster>/<step>/` | One cluster's overlay on those templates. |
| `argocd/clusters/<cluster>/` | Protected child Application files. |

Playbooks and placed Secrets have no folder. See the
[FDF example](../../examples/cloud-platform/gitops-repos/infra-basic/fdf-external-ceph/)
and the [path-based layout](#a-step-with-source-repository) for `git-content`.

## Vendor tools

| Effect | Vendor tool or resource |
| --- | --- |
| Commit, fetch, push, compare two histories | The `git` client on the controller, over HTTPS, verified with the server's trust bundle. |
| The Git server | A managed `gitServer` add-on or an existing HTTPS service. |
| Create a managed project | The adapter uses the vendor API for private repositories and branch protection. The operator supplies an external project and its branch controls. |
| Push and fetch credentials | Separate controller credentials. Every engine receives its own [repository grant](engine.md#the-project-and-the-git-credential). |
| Sync back on a schedule | The systemd timer unit of the context, which runs `bootwright git sync --context <name> --yes`. |

## Ownership proof

| Native object | Proof | What absent means |
| --- | --- | --- |
| A project on the Git server | Recorded server, namespace and project identity and branch history, or a verified creation request. An empty project alone proves no ownership. | Create only a managed project with verified absence. Block a missing external project. Never delete either. |

## Rules

### Ownership of Git content

- **GIT-1** Bootwright MUST preserve published history and operator edits.
  Only `git publish --force` with an acceptance id can replace
  published history. Tracked Application entries follow GIT-2.
- **GIT-2** Bootwright MUST seed only steps proved new by the operation
  history. It MUST preserve existing files, including edits to common
  templates. It MUST remove tracked Application entries only under an accepted
  [disposition](../lifecycle/destroy.md) or
  [hub change](fleet.md).
- **GIT-3** Bootwright MUST publish only the declared branch and temporary
  protected staging or [recovery](engine.md) refs on the active route. Roots
  and branch-tracking children MUST NOT watch a staging branch. Reserve
  `bootwright-stage-` followed by the 40 lowercase hexadecimal digits of
  the candidate commit ID for [staging](compatibility.md#before-publication). Keep staged
  commits while a pin requires them. A recovery branch is read-only to
  engines and may serve only an approved recovery point.

Consult the recorded disposition before seeding. A retained run keeps its
recipe, content and active entries. Detach and remove take the verified
entries out of the watched directory, leaving the step folders in Git.
Record the prior identities and disposition through recovery. Never infer a
new run from missing files, a rename or a renewed label match. Reactivation
requires a reviewed [migration](#a-new-package-version) that explicitly
names the old disposition and the new run. Resolve conflicting live
identities first. A detached effect cannot be silently taken back.

The marks and context id stay in protected storage and recovery material
([state](../lifecycle/state.md)), and no secret value reaches Git
(`SECRETS-1`).

### The server

- **GIT-56** A `GitServer` MUST explicitly declare one of `managed` and
  `external`, with a credential-free HTTPS base URL. Reject a query,
  fragment or unsafe path. For external Git require separate controller
  read and write Secret references of type `token` or `usernamePassword`
  and use a `caBundle` reference or the system trust store. Reject
  invalid declarations with `git.invalid`. Keep the selected form immutable.
- **GIT-57** For external Git, Bootwright MUST verify the server and existing
  project identities, authenticated access and history before use.
  Require independent proof of [protected review](compatibility.md)
  and branch policy, including denial of unauthorized routing edits.
  Require scope and rotation evidence for every grant. Block publication
  if enforcement cannot be proved (`apply.step-failed`). Never provision,
  modify or remove the service, its policies, projects or grants. The
  external operator supplies access and recovers that service.

- **GIT-63** An external server MUST use only the HTTPS Git transport.
  The operator supplies existing repositories, protection, a reviewed
  project identity and separate credentials. An external server needs no
  management token or installation binding.

### Managed server contract

- **GIT-4** The binding named by `spec.managed.addonBindingRef` MUST
  select exactly one `OpenShiftCluster` and deliver `gitServer`.
  Otherwise `validate` refuses it with `git.invalid`.
- **GIT-60** The binding alone MUST select the managed implementation.
  Require one `gitServer` run, its `trustBundle` CA output and a trusted
  adapter for the exact package. Match its string `host` input to the DNS
  host of `spec.managed.url`. Check literals during validation and resolve
  typed outputs before dependent writes. Block missing results. Reject
  mismatches and untrusted packages with `git.invalid`. Bind grants to the
  context, adapter, endpoint, namespace and credential generation. Never
  pass the management token to the installation steps, Git or an engine.
- **GIT-61** Each adapter MUST verify its private namespace, repository
  identity, ownership marks, branch protection and distinct grants through
  its supported API over verified HTTPS. Observe before writing and after
  interruption. Refuse foreign or ambiguous evidence. Limit each engine
  to read access on one repository. Verify the same native IDs on restore,
  stage, promotion, repair and retirement.
- **GIT-66** Before a saved reader grant is used or reported as repaired,
  the adapter MUST prove it against the live server with the grant itself:
  the server accepts it for read on the one recorded repository. A check
  of the saved values alone is no proof. A rejected, revoked or wrong
  grant refuses with `git.reader-refused`. A server that does not answer,
  or answers with a 5xx status, gives `git.server-unreachable` and changes
  nothing; only an authentication or authorization refusal is a rejection.
  Every adapter call that reaches the server follows this split.
- **GIT-67** A server adapter MUST pass the
  [conformance suite](../../addons/gitserver/gitservertest/suite.go) before
  the registry lists it. The suite covers observe-first `Reconcile`,
  exact-grant `Retire`, `IssueReader`, `CheckReader` (GIT-66) and
  `ClosePending`, and runs against a fake of the vendor API. The
  in-memory `Fake` passes it too.

### GitLab adapter

- **GIT-5** The supplied GitLab package MUST install the pinned namespaced
  OpenShift release manifest after cert-manager, from its local copy and
  not through OLM, and deploy a GitLab CR with a chart that release
  supports. For first login the example MUST generate a separate
  `usernamePassword` Secret with username `root`. Place it before the
  instance and point the chart at the `password` key. Keep the value out
  of Git. A new Secret value cannot reset an initialized account.
  It MUST transfer the same resources to Git after bootstrap.
  It MUST verify authenticated TLS access to the database, Redis and every
  required bucket before starting the instance, and verify the served
  endpoint from every consumer before hand-off. It MUST preserve retained
  volumes, data services and existing credentials during repair, reject
  mismatched LDAPS and OIDC issuers, callbacks and endpoints, and keep
  automatic identity linking and unrestricted account creation disabled.
  A failing probe blocks dependents (`apply.step-failed`). The
  [GitLab package](../../addons/gitlab/README.md) describes its inputs,
  services and directory sign-in.

A Git copy protects selected repository history, not the GitLab database,
buckets, platform secrets or CI data. For a self-contained deployment the
[gitlab-services](../../addons/gitlab-services/README.md) binding supplies
those services, and the bootstrap set includes them. Each external
requirement needs a [supplier and recovery procedure](bindings.md#direct-delivery).

- **GIT-6** After enrollment, Bootwright MUST use the GitLab REST API
  over verified HTTPS through its adapter. It MUST accept through
  `managementTokenRef` only an expiring personal `api` token of a dedicated
  non-administrator user that created the private top-level group and
  keeps Owner access, and MUST reject bot and administrator accounts
  (`git.invalid`). Never use the initial
  password as an API credential or expose the Owner token to a package,
  Git client or engine. Verify the group identity, policy and membership.
  Store GitLab-issued group credentials separately for controller fetch
  (Reporter with `read_repository`) and push (Maintainer with
  `write_repository`). Bind encrypted outputs to the server and Owner
  credential version. A lost issuance response MUST block duplicate issuance.
  For project creation, protected branches and [engine deploy tokens](engine.md#the-project-and-the-git-credential)
  use an operation-specific Maintainer group token with `api` scope.
  Revoke it and verify closure on exit and before retry. Only the Owner
  manages group tokens. [Rotation](../trust/secrets.md) governs retirement.

The trusted GitLab binding selects enrollment through
`inputs.values.management.enrollment`. Omission means `manual`.

- In `automatic` mode the controller MUST require sensitive approval and
  order enrollment after the verified instance and before Git configuration
  in the same apply. Only the trusted adapter may use the documented
  Toolbox user and token procedures on a fresh installation. Require a
  verified cluster, instance UID, chart, Toolbox release and workload.
  The binding supplies account metadata and a lifetime, never executable
  content. Keep the initial administrator password separate.
- Record intent under the operation's reserved Secret version. Create a
  dedicated regular user with a random password, then an expiring personal
  `api` token. Verify the account and token over HTTPS before exposing the
  version to consumers. An uncertain write permits only read-back or
  attended repair. Never reuse a matching username or automatically issue
  a replacement for missing, revoked or expired credentials.
- Toolbox access ends at enrollment. Recovery requires separate approval
  of a fresh installation under GIT-45. A restored instance uses its
  existing identity. An explicit service-only apply ends before enrollment.

In `manual` mode a first unscoped apply with an empty Owner slot installs
the service and prerequisites. Report enrollment pending without marking
the full revision applied. After enrollment repeat apply for publication
and transfer.

For manual enrollment, create a dedicated non-admin user allowed to create
groups. Use `secret enroll` with its numeric user ID and an owner-only file
containing a temporary administrator API token, or supply an expiring
Owner token with `secret set`. Enrollment MUST check the installed binding,
endpoint and trust, require sensitive approval, record intent before
issuance and store only the GitLab-issued personal token and expiry in the
declared Secret. Request only `api` for 90 days. Never persist administrator
authorization. Revoke it after use. If issuance is uncertain, inspect and
revoke any orphan in GitLab before using `secret set` to recover.

### Gitea adapter

- **GIT-62** For Gitea, Bootwright MUST verify through the Gitea API that
  the account of `managementTokenRef` is a site administrator, and MUST
  refuse another account (`git.invalid`). It MUST use that account only to
  create restricted service accounts, and the organization and repository
  APIs for the rest. It MUST grant read and write separately and limit
  protected branch pushes to the writer team. Account retirement MUST
  disable login and verify the exact identity.

The operator enrolls a dedicated site administrator on a dedicated
instance. [Gitea](../../addons/gitea/README.md) describes installation and
renewal.

### The copy

- **GIT-58** Once published, Bootwright MUST keep using the recorded
  server identity, URL, project identity, path and branch for reads, pushes,
  sync back, engine grants and recovery checks. An `initial` field edit
  reports the proposed route and rebuild effects separately. New roots
  and targets use the same active route. Never redirect a live consumer
  or grant on that basis. Changing the active route needs an authorized
  rebuild or replacement with proof of the new identity, history, grants
  and hand-off. Fence the prior writer before activation.

- **GIT-7** When a GitOps repository is first declared at a pinned commit of
  `blueprint`, Bootwright MUST create its copy with one commit that holds no
  file, on the declared branch, unless `recovery reconstruct --from-git` or
  `git import` made the copy. Before the first plan the operator
  can [preload a layer](../lifecycle/state.md#blueprint-and-its-commits) with
  `git update --name <name> --from-dir <dir> --local`.
  Review the complete tree and pin the resulting commit. Preserve
  compatible existing content and block conflicts before publishing.
- **GIT-8** Bootwright MUST read the content of a repository only from its
  copy, never from the server.
- **GIT-9** While a repository is not published, or its Git server is
  [lost](#git-server-loss),
  Bootwright MUST commit only to the copy; so does `git update --local`
  at any time ([state](../lifecycle/state.md)).
- **GIT-10** While a repository is published and its server is not
  [lost](#git-server-loss),
  Bootwright MUST advance the local branch for an operation or an online
  `git update` only after the server has accepted that change.
- **GIT-11** Bootwright MUST condition each branch update on the exact
  reviewed previous commit or proved absence of a new ref. If the branch
  moved, stop activation, retain the pins and report `apply.pending-object`.
  Check the changed files, consumers and dependencies with [an explicit
  replan](../lifecycle/apply.md) before a new attempt. Never rebase an
  active operation silently.
- **GIT-12** On a definite push refusal Bootwright MUST leave the copy
  unchanged and fail the step (`apply.step-failed`). On an uncertain result
  inspect the remote ref for the recorded commit before retry. If it already
  landed, recover the receipt and verify the hand-off. An unreadable outcome
  is `unknown`.

- **GIT-13** Bootwright MUST name the operation and the step in the message
  of every commit that an operation makes.

`git update` handles a refused push as [state](../lifecycle/state.md)
says. A branch update requires the [candidate checks](compatibility.md)
even for an automated writer. After authority loss, require a checked recovery point and fencing.
[Apply](../lifecycle/apply.md) governs an outage
and distinguishes planned teardown.

### Publish

- **GIT-14** Bootwright MUST plan one publish step for each repository
  in the [requested scope](../lifecycle/plan.md). Require the managed
  server's add-on run or verification of the external service. A direct
  deployment without a publication dependency plans no publish step.
- **GIT-15** Before a managed push, Bootwright MUST verify DNS routing,
  TLS identity at `spec.managed.url` using the `trustBundle` output and
  the namespace and repository identities under GIT-61. A failed check
  stops publication (`apply.step-failed`).
- **GIT-16** Before the first push Bootwright MUST prove project authority,
  history and enforcement of branch protections, review and credential
  policies. Push a reviewed initial commit only to an authorized empty
  branch. Verify authenticated publish and fetch from the controller.
  Verify [engine read access](engine.md#the-project-and-the-git-credential)
  independently before hand-off.
- **GIT-17** When the verified server branch equals the reviewed commit or
  is its expected ancestor, Bootwright MUST confirm equality or fast-forward
  under GIT-11.
- **GIT-18** If server and copy histories diverge, `apply` and `destroy` MUST
  refuse (`git.diverged`). An unexpected rewind of a recorded
  server branch also counts as divergence. Preserve pins for explicit
  recovery.

The engine needs the published repository to read pinned commits. The
[bootstrap set](engine.md) can start before first publish
or from a verified recovery point.

### Sync back

- **GIT-19** The context's timer MUST sync back each published repository at
  its `spec.syncBack.interval`.
- **GIT-20** When a repository is published, or its interval changes,
  Bootwright MUST enable the context's timer instance from the template units
  of [controller](../base/controller.md) with that interval.
- **GIT-21** When the context has no published repository, Bootwright MUST
  stop the context's timer instance.
- **GIT-22** A sync back MUST move the copy's branch only by a fast-forward.
- **GIT-23** If the server branch does not continue the copy branch, the
  recorded branch disappears or the copy has no commit, a sync
  back MUST leave the copy unchanged and report the discrepancy.
- **GIT-24** A sync back MUST only fetch: it applies nothing, pushes nothing
  and holds no object.
- **GIT-25** If a server does not answer, Bootwright MUST give the note
  `git.server-unreachable` and preserve the copy. A stale copy cannot
  authorize new work ([apply](../lifecycle/apply.md)).
- **GIT-26** A command that only reads MUST NOT sync back.
- **GIT-27** A command that reads a copy MUST show the time of its last sync
  back that succeeded, the last failed attempt if later, and the age of
  the last independent recovery copy ([state](../lifecycle/state.md)).
  The timer interval alone gives no bound on data loss.

New `apply` and `destroy` operations sync back published repositories first
([apply](../lifecycle/apply.md)). A sync back never moves a commit that an
operation pinned, so it never disturbs an operation and never waits for one.
It runs the compatibility check on each commit after the compatible mark, the
commits that operations pushed included ([compatibility](compatibility.md)).

### Import

- **GIT-28** When the operator runs `git import`, Bootwright MUST make
  the copy's branch equal to the server's branch.
- **GIT-29** If an import makes commits of the copy unreachable, Bootwright
  MUST show a `data-loss` effect that names each of those commits.
- **GIT-30** If the repository is not published, or its server does not
  answer, `git import` MUST refuse (`git.server-required`).

An import repairs Git history only. Check server identity and branch policy
before accepting it. Preserve operation pins and recheck compatibility.
Recover the keyring and ownership evidence independently on a replacement
controller ([state](../lifecycle/state.md)).

### What Bootwright writes

- **GIT-31** For a new step Bootwright MUST prepare the missing
  `<add-on>/metadata.yaml`, `<add-on>/common/<step>/` and
  `<add-on>/clusters/<cluster>/<step>/` outside all watched refs.
  Prepare its Application file separately for [activation](engine.md).
  Verify the complete candidate, including references from existing
  workloads, before making any new content visible on the watched branch.
- **GIT-32** Bootwright MUST use any existing folder as it is and reject
  ambiguous ownership or conflicting content.
- **GIT-33** Bootwright MUST NOT regenerate seeded content on
  absence. A pending activation resumes the recorded write.
- **GIT-34** Bootwright MUST use the exact prepared commit for new content.
  Advance the watched branch with the prepared entries only after the
  ordered steps pass, under GIT-11. First publication may include the
  directly applied prerequisite folders before a root exists.

GIT-31 files contain package templates, non-secret binding values and
target facts from pinned inputs. Staging has no access to the keyring.
Use [references](packages.md#inputs) for separately placed Secrets.
If a required seed input is unresolved, show the affected steps and
refuse publication with `git.invalid`. They are first values. A later difference between Git and the
binding is a note, and Git wins ([bindings](bindings.md)).

A folder that a person deleted stays deleted, and `diff` shows it. In a
rebuild it fails the compatibility check. The repair is in Git: restore the
folder, or record a retirement decision for the target.

### Names in Git

- **GIT-35** Bootwright MUST name an Application file
  `argocd/clusters/<cluster>/<add-on>-<step>.yaml`, and for a `repeatable`
  add-on the add-on folder `<add-on>-<binding>/` and the file
  `<add-on>-<binding>-<step>.yaml`.
- **GIT-36** Bootwright MUST give an Application the name of its file,
  without `.yaml`.
- **GIT-37** Before publication `validate` MUST reject invalid derived names
  and collisions (`git.invalid`). Check canonical project paths per server,
  generated step names per cluster and every generated Kubernetes identity
  by cluster, API group, kind, namespace and name. Include root Applications,
  children, `root-<repository>` and `layer-<repository>` projects, credential
  Secrets and direct releases. Include recorded routes and proposed names
  when checking changes. A different kind may share the same name. Never
  truncate names to fit a limit. Verify live ownership before any write.

For a binding that targets a Fleet, the step folder and the folder of its
Application file are those of [fleet](fleet.md).

### A step with `source: repository`

A step with `source: repository` ([packages](packages.md)) applies people's
content in the binding's `spec.gitOps.path`, not an add-on folder. GIT-38
and GIT-39 take the place of the folders of GIT-31; the Application file
follows GIT-35. Without `perCluster`, every selected cluster applies `<path>/`
as plain YAML, kustomize or Helm under the [project restrictions](engine.md).

- **GIT-38** Where a binding declares a path without `perCluster`, Bootwright
  MUST create the folder, with one empty file `.gitkeep`, only when it is
  missing and the step is new.
- **GIT-39** Where a binding declares `perCluster: true`, Bootwright MUST
  seed only missing files of a new step, including `<path>/metadata.yaml`,
  `<path>/common/<step>/` with a kustomize Component of no resources, and
  `<path>/clusters/<cluster>/<step>/` with a Kustomization that builds on it.
- **GIT-40** If a path leaves the repository, lies under `argocd/`, or equals
  or contains another binding's path or add-on folder in the same
  repository, `validate` MUST refuse (`git.invalid`).

- **GIT-59** Bootwright MUST distinguish a verified empty sync from
  workload readiness. Empty frames establish a route for a first Git
  change. To claim initial workloads, verify their declared native
  checks on the pinned content before activating dependents. In the
  preloaded example verify the `shop` namespace before its applications.
  A missing prerequisite blocks the dependent child.

### A new package version

- **GIT-41** For an existing folder Bootwright MUST preserve operator edits.
  Compare the previous admitted package, current Git tree and proposed
  package. Show conflicts, affected consumers, changed inputs, step
  identities, outputs, ownership and cleanup in the migration review.
  A person merges `catalog addon export` into the existing templates,
  overlays and `metadata.yaml`. Deleting a step requires a disposition.
- **GIT-42** Bootwright MUST block affected runs on a version mismatch
  (`compatibility.not-compatible`). Check the proposed `blueprint` binding
  and layer commits together with [candidate validation](compatibility.md).
  First rehearse in an isolated cohort using a separate copy of shared
  templates. A change to `common/` affects every consumer. Approve that
  exact set before promotion.
- **GIT-43** Bootwright MUST record package identities in the operation and
  recovery material, without requiring a user-supplied digest in Git.
- **GIT-44** To reactivate a retired identity, Bootwright MUST require
  a reviewed selection, proof of the prior disposition and explicit
  approval of the named identity. Preserve existing content. If native
  ownership conflicts, block with `safety.foreign`.

For coordinated updates, merge the approved `blueprint` intent first.
Hold affected operations until the matching layer is ready. Do not expose a
new layer while its prerequisites are pending. If the change cannot safely
pass through each intermediate state, split it into compatible changes or
keep it blocked.

### Git server loss

- **GIT-64** Bootwright MUST record `lost` as a state of a `GitServer`, and
  MUST treat the server as lost only while that state is recorded. It MUST
  set `lost` for a managed server only when an observation answers `absent`
  for the owned hosting objects of the run that `spec.managed.addonBindingRef`
  names, and for an external server only through an attended `trust`
  effect of `recovery activate --point` that names the server. `--yes`
  never accepts that effect. A timeout, a refused connection, an
  authentication failure or a network partition MUST NOT set it. Only a
  completed `recovery activate --point` that verified the replacement
  server under GIT-45 MUST clear it.

While a server is lost, GIT-9 routes commits to the copy, and
[APPLY-22](../lifecycle/apply.md), [STATE-62 and STATE-73](../lifecycle/state.md)
and [COMPATIBILITY-31](compatibility.md) apply. `git list` and `status`
show its repositories as `lost`.

### A rebuilt server

- **GIT-45** Bootwright MUST fence the old writer before republishing after
  loss. Restore the chosen commits and verify namespace, project and branch
  policies, DNS, TLS and renewed credentials before opening writes.
  An authentication failure alone requires [access repair](../trust/secrets.md),
  never a declaration of loss.
  Check authenticated fetch from every surviving engine and verify a fresh
  authorized reconciliation. Keep restored roots and children pinned until
  [recovery](../lifecycle/state.md) permits branch tracking.
  Any missing evidence blocks the affected transfer.

Recreating projects preserves the independently stored Git objects. It
cannot restore users, merge requests, unmirrored refs or changes after the
selected copy. Restoring those requires a separate Git service backup and its
secrets. Report the missing interval and outstanding restores.

### The `git` commands

[commands](../cli/commands.md) lists the commands and their flags.
`git list` and `git sync` show the state of each repository, as of
the last sync back:

| State | Meaning |
| --- | --- |
| `in-sync` | The server's branch equals the copy's branch. |
| `behind` | The server has commits that the copy lacks, and a sync back takes them. |
| `ahead` | The copy has commits that the server lacks. A publish pushes them. |
| `diverged` | Neither branch continues the other, or a lost controller left the copy without commits. |
| `not-published` | The repository is not on the server yet. |
| `unreachable` | The server did not answer. |
| `lost` | The server is recorded as lost (GIT-64). |

- **GIT-46** `git list`, `git log` and `git clone` MUST read
  only the copy and the result of the last sync back.
- **GIT-47** `git log` MUST list the commits of the copy's branch,
  newest first, and only those that change `--path` when it is given, at
  most `--limit` of them (default 50).
- **GIT-48** `git sync` and `git publish` without `--name` MUST act
  on every declared repository.
- **GIT-49** If the folder of `git clone --output-dir` exists and is not
  empty, Bootwright MUST refuse before it writes (`cli.usage`).
- **GIT-50** When the repository is published, `git clone` MUST set the
  server's address as the remote of the clone.
- **GIT-51** When the operator runs `git publish --force`, Bootwright
  MUST make the server's branch equal to the copy's branch, as a `data-loss`
  effect that names each server commit that is lost. This requires a
  [single-update grant](compatibility.md#before-publication) for the branch, an exact
  expected remote commit and the normal candidate checks. Bootwright MUST
  NOT change branch protection itself. On every exit, including
  interruption recovery, it MUST verify through the closure file
  (COMPATIBILITY-40) that the single-update exception is closed and that
  branch protection is active. Until both are proved it MUST block further
  writes to the repository (`git.protection-required`).
- **GIT-52** If the operator runs `git publish` without `--force` on a
  diverged repository, Bootwright MUST refuse (`git.diverged`).
- **GIT-53** If the server does not answer, `git publish` MUST refuse
  (`git.server-required`).
- **GIT-54** If the repository is still declared, `git delete` MUST
  refuse (`destroy.in-use`).
- **GIT-55** `git delete` MUST NOT change anything on the Git server.
- **GIT-65** If `preflight` finds a repository whose last publication did
  not finish, or whose state is `ahead` or `behind`, Bootwright MUST refuse
  it (`git.sync-required`) and name the repository. For `ahead` it MUST
  name `git publish`, and for `behind` it MUST name `git sync`.

`git publish`, `git import` and `git delete` are refused while
an operation runs in the context ([safety](../lifecycle/safety.md)).
`git delete` of a copy with commits that the server lacks is a
`data-loss` effect. While the server is lost, a person repairs a GitOps
repository with `git update --name <name> --from-dir <dir> --local`
([state](../lifecycle/state.md)).

## Scenarios

### GIT-S1 First publication

Proves: GIT-7, GIT-9, GIT-10, GIT-14, GIT-15, GIT-16, GIT-31.

- Given a new context and an empty Git service
- When the operator runs `bootwright apply`
- Then Bootwright prepares the bootstrap folders locally, verifies the
  managed projects and publishes the initial commits
- And engine steps read protected staging branches before activation
- If the endpoint presents a certificate outside the exported trust
  bundle, publication fails before the first push

### GIT-S2 A person changes a value in Git

Proves: GIT-1, GIT-19, GIT-22, GIT-33.

- Given a handed-off MetalLB address pool
- When a reviewed change to the address range reaches Git
- Then the engine applies it and sync back preserves it in the copy
- And `apply` leaves that folder alone

### GIT-S3 The server's history diverged

Proves: GIT-18, GIT-23, GIT-28, GIT-29.

- Given a person force-pushed `main` of `platform/governance`
- When the timer syncs back
- Then the copy stays on its last commit and the state is `diverged`
- And the next `apply` refuses with `git.diverged` and pushes nothing
- When the operator runs `bootwright git import --name governance`
- Then the plan shows a `data-loss` effect that names the commits of the
  copy that become unreachable, and asks for the acceptance id

### GIT-S4 A new version of a package

Proves: GIT-41, GIT-42, GIT-31.

- Given `fdf-external-ceph` 0.1.2 on all four clusters from `infra-basic`
- When the operator sets the `data-foundation` binding to 0.2.0 in
  `blueprint` and runs `bootwright apply`
- Then the four add-on runs are blocked, because `metadata.yaml` still names
  0.1.2, and nothing changes on the clusters
- When a person checks both revisions, rehearses the migration and merges
  the reviewed 0.2.0 templates and `metadata.yaml` together
- Then the next `apply` unblocks the add-on runs and writes only the folders
  of steps that are new in 0.2.0

### GIT-S5 The Git server does not answer

Proves: GIT-25, GIT-27.

- Given `git.example.test` does not answer
- When the timer syncs back
- Then each published repository shows `unreachable`, and no copy changes
- And `bootwright apply` gives the note `git.server-unreachable` and uses the
  copies only for observation and already authorized independent work
- And `git list` shows the time of the last sync back that succeeded

### GIT-S6 A concurrent merge wins

Proves: GIT-11, GIT-12, GIT-34.

- Given a ready staged step and a root that tracks the existing branch
- When an unrelated merge moves that branch before activation
- Then the conditional push fails and the new child remains pinned
- And an explicit replan rechecks the merged content before activation

### GIT-S7 External Git and a proposed branch change

Proves: GIT-56, GIT-57, GIT-58.

- Given an external server with existing protected projects and a verified engine grant
- When the operator edits the branch of a published repository in `blueprint`
- Then the plan shows the new intent and sync back still reads the active branch
- When authentication fails, Bootwright blocks new work without declaring the server lost
- And the external operator restores access to the same project before a fresh fetch

### GIT-S8 First Git change or initial workloads

Proves: GIT-7, GIT-38, GIT-39, GIT-59.

- Given only a blueprint declaring a new repository-backed content step
- When the engine syncs an empty frame, the route is ready for its first Git change
- And no workload is reported ready from that sync
- Given instead a preloaded local layer with selected workloads and namespace
- Then Bootwright pins the content and proves the namespace before activating those workloads

### GIT-S9 Interrupted upgrade across two repositories

Proves: GIT-11, GIT-41, GIT-42.

- Given an approved package upgrade spanning `blueprint` and a layer
- When publication stops after `blueprint` advances and a person edits the layer
- Then the version mismatch holds affected runs without overwriting the edit
- And the new layer head requires a fresh comparison and promotion review

### GIT-S10 Project and Application names

Proves: GIT-35, GIT-36, GIT-37.

- Given repositories named `apps`, `root-apps` and `default` on the same engine
- Then `root-apps` and `layer-root-apps` identify different projects
- And `layer-default` leaves the denied `default` project untouched
- When a generated child Application would also be named `root-apps`
- Then validation refuses the collision before publication

### GIT-S11 Choose the Git server

Proves: GIT-60, GIT-61, GIT-62, GIT-63, GIT-66.

- Given a fresh managed server with the Gitea binding and a private namespace
- When the operator publishes two repositories and repeats the operation
- Then each retains its native identity and protected branch and each
  engine reader has access to only its own repository
- And with the GitLab binding, a reader grant that the server rejects
  refuses with `git.reader-refused`, and an unanswered check gives
  `git.server-unreachable`
- And a substituted package fails admission before the token is read
- And using an external server such as GitHub instead requires precreated projects
  and performs no account, repository or branch-policy administration

### GIT-S12 Interrupted history replacement

Proves: GIT-51, GIT-52, GIT-53.

A diverged project refuses ordinary publication. An unreachable server
prevents replacement even with consent. After an approved replacement
loses its response, keep writes blocked until the remote head, branch
protection and revocation of the one-use grant are verified. Observing
the approved head requires no second push.

### GIT-S20 Managed installation and approval

Proves: GIT-5, GIT-6.

Start with an empty namespace. Verify that the namespaced operator becomes
available and that its webhook accepts the pinned chart without an Owner
token. In automatic mode verify service, enrollment, group and publication
order, a rejected foreign account, interruption and a read-only replay.
In manual mode verify enrollment refuses an administrator as Owner and repeated
issuance. Enroll and repeat the full apply. Interrupt issuance after the
first group token. Verify its saved ID before issuing the second. Refuse
a changed group, missing token value, wider scope or unclosed temporary
grant. Repeating a completed bootstrap performs reads only.

### GIT-S21 A Git server is lost

Proves: GIT-9, GIT-64.

- Given a published `management` repository on the managed server of `hub-east`
- When `hub-east` times out for an hour
- Then the server is not lost, and `git list` shows `unreachable`
- When the observation of `hub-east` and its Machines answers `absent`
- Then the server is recorded as `lost`, and `bootwright apply` refuses with `state.recovery-required`
- And `bootwright git update --name management --from-dir ./fix --local` commits to the copy only
- When `bootwright recovery activate --point <point-id>` rebuilds and verifies the server
- Then the `lost` state is cleared

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `git.enrollment-required` | note | GIT-6 | Enroll the Owner credential after installation and repeat apply. |
| `git.sync-required` | refused | GIT-65 | Inspect `bootwright git list`, then run `bootwright git publish` for `ahead` or `bootwright git sync` for `behind`. Resolve an unfinished publication first. |
| `git.protection-required` | blocked | GIT-51, COMPATIBILITY-40: protection or closure of the exception remains unverified after a replacement attempt. | Have the independent policy service verify the branch policy and the revocation of the exception and install the closure file, then run the same command again. |
| `git.review-required` | blocked | GIT-16, COMPATIBILITY-16, COMPATIBILITY-38, COMPATIBILITY-39 | Have the trusted policy service install a review of this exact set of revisions and grants at `/etc/bootwright/reviews/<context-id>/<repository>.json`, then run the same command again. |
| `git.diverged` | refused | GIT-18, GIT-52, and `git update` of a published `blueprint` ([state](../lifecycle/state.md)) | Choose: `bootwright git import --name <n>` keeps the server's history; `bootwright git publish --name <n> --force` keeps the copy. |
| `git.reader-refused` | refused | GIT-66: the server rejected the saved reader grant, for example after its revocation. | Reissue the reader grant: have the trusted policy service install a managed repair review at `/etc/bootwright/repairs/<context-id>/<server>.json`, preview `bootwright git repair-access --server <name> --dry-run`, then run it without `--dry-run`. |
| `git.server-unreachable` | note | GIT-25, GIT-66 | Restore access and sync before starting new work. Check the last successful independent copy. |
| `git.server-required` | refused | GIT-30, GIT-53, and `git update` or `recovery reconstruct --from-git` ([state](../lifecycle/state.md)): the command must reach the Git server, and the repository is not published, or the server does not answer or refuses the push. | Read the server's message. Run the same command when the server answers. To publish first, run `bootwright apply`. For `git update` while the server is lost, run it with `--local`. |
| `git.invalid` | refused | [PLAN-47](../lifecycle/plan.md), GIT-4, GIT-5, GIT-6, GIT-31, GIT-37, GIT-40, GIT-56, GIT-60, GIT-62. Missing pin or seed input, invalid server binding, repository name, reserved or overlapping path. | Correct the field that the message names, then run `bootwright validate`. |

GIT-12 and GIT-15 raise `apply.step-failed` ([apply](../lifecycle/apply.md)), GIT-54
raises `destroy.in-use` ([destroy](../lifecycle/destroy.md)), and GIT-49
raises `cli.usage` ([cli](../cli/cli.md)).

## Fields

### GitServer

Choose one server form explicitly. The recorded route remains active until
an authorized replacement (GIT-58). Access rotation must preserve identity.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.managed` | object | one of | | immutable | Bootwright provisions the server. |
| `spec.managed.addonBindingRef` | string | yes | | immutable | The `AddonBinding` that installs the server. It selects exactly one `OpenShiftCluster`. Its add-on delivers `gitServer` with the `trustBundle` output. |
| `spec.managed.namespace` | string | yes | | immutable | Private top-level namespace, which the adapter's server calls a group or an organization. |
| `spec.managed.managementTokenRef` | string | yes | | live | Dedicated `token` Secret supplied or enrolled after installation for the selected adapter. See GIT-6 and GIT-62. A new version selects a new pair of controller grants. |
| `spec.managed.url` | string | yes | | immutable | Stable HTTPS origin without a path for Bootwright and the engines. The operator makes its DNS name point to the server. |
| `spec.external` | object | one of | | immutable | Operator-managed service with existing projects. |
| `spec.external.url` | string | yes | | immutable | Credential-free HTTPS base URL. |
| `spec.external.readCredentialsRef` | string | yes | | live | Controller fetch Secret. |
| `spec.external.writeCredentialsRef` | string | yes | | live | Separate controller publishing Secret. |
| `spec.external.trustBundleRef` | string | no | system trust | live | A `caBundle` Secret for TLS verification. |

See the [managed server](../../examples/cloud-platform/input-files/git/servers/platform-git.yaml).

### GitRepository

One repository on a Git server. The example names each GitOps repository
after its layer.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `spec.description` | string | no | | live | Text for people. `git list` and `get` show it. |
| `spec.serverRef` | string | yes | | immutable | The `GitServer` that holds the repository. |
| `spec.project` | string | yes | | immutable | Explicit project path on the server, for example `platform/infra-basic`. Unique on one server (GIT-37). |
| `spec.branch` | string | no | `main` | immutable | The branch that Bootwright writes and fetches, and that the engines follow. Excludes staging refs under GIT-3. |
| `spec.syncBack.interval` | duration | no | `10m` | live | How often the context's timer syncs back the published repository (GIT-19). |

### AddonContent

The file `metadata.yaml` of an add-on folder, or of a path with `perCluster`.
Bootwright writes it once and never applies it to a cluster. After that, Git
owns it: Bootwright reads it at every plan, so every field is `live`.

| Field | Type | Req | Default | Change | Meaning |
| --- | --- | --- | --- | --- | --- |
| `metadata.name` | string | yes | | live | The name of the folder: the add-on, or `<add-on>-<binding>` for a `repeatable` add-on. |
| `spec.addon.name` | string | yes | | live | The add-on. |
| `spec.addon.version` | string | yes | | live | The package version that the folder's content follows. A person changes it (GIT-42). |
| `spec.steps[]` | list | yes | | live | The `k8s` steps that have a step folder. |
| `spec.steps[].name` | string | yes | | live | The name of the step and of its folder. |
| `spec.steps[].renderer` | string | yes | | live | How the step folder builds: `kustomize` or `helm`. |

See [FDF metadata](../../examples/cloud-platform/gitops-repos/infra-basic/fdf-external-ceph/metadata.yaml).
