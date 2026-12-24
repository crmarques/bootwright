# Git

- **Area:** `git` (rules `GIT-n`, codes `git.*`)
- **Owns:** Repositories and their copies, content that Bootwright writes to
  Git, publish, sync back, import, `git` commands
- **Related:** [git servers](git-servers.md), [bindings](bindings.md),
  [compatibility](compatibility.md), [engine](engine.md)

## Model

Without publication and Git delivery, no [Git server](git-servers.md) is needed.
A `GitRepository` is one project at `<server URL>/<project>.git` with one
declared branch. Bootwright keeps a local **copy** with
[marks](../lifecycle/state.md). After publication the protected branch is the
desired state. `blueprint` is published only when declared. Engines read only
the GitOps repositories: the **layers** with the content, and the [engine
repository](engine.md) with the engine files. A layer separates access, not
order.

| Path in a layer | Holds |
| --- | --- |
| `<add-on>/metadata.yaml` | `AddonContent`: the package version and the steps. |
| `<add-on>/common/<step>/` | Kubernetes templates that all clusters share. |
| `<add-on>/clusters/<cluster>/<step>/` | The step folder: the overlay of one cluster. |

The `git` client of the controller works over HTTPS, verified with the trust
bundle of the server. The timer of the context, a systemd unit, runs
`bootwright git sync --context <name> --yes`.

A project is proved by its recorded server, namespace and project identity
with its branch history, or by a verified creation request, never by being
empty. After verified absence Bootwright creates a managed project and blocks
on an external one. It never deletes either.

## Rules

### Ownership of Git content

- **GIT-1** Bootwright MUST preserve published history and the edits of
  people. Only `git publish --force` with an acceptance id can replace
  published history.
- **GIT-2** Bootwright MUST seed only steps that the operation history proves
  new, and MUST preserve every existing file, common templates included. It
  removes an engine file only under an accepted
  [disposition](../lifecycle/destroy.md) or [hub change](fleet.md), and leaves
  the step folder in Git.
- **GIT-78** Before it seeds, Bootwright MUST read the recorded disposition.
  It MUST NOT infer a new run from missing files, a rename or a label that
  matches again. A retained run keeps its recipe, content and engine files.
- **GIT-79** The prior identities and the disposition of a detached or removed
  run MUST stay recorded, also in a recovery.
- **GIT-3** Bootwright MUST publish only these refs, on the active route:

  | Ref | Use | Limit |
  | --- | --- | --- |
  | The declared branch | Desired state. | A root or a branch-following child watches no other ref. |
  | `bootwright-stage-<the 40 lowercase hexadecimal digits of the candidate commit>` | [Staging](compatibility.md#before-publication), protected. | Kept while a pin needs its commit. |
  | A recovery branch | One approved recovery point ([ENGINE-50](engine.md)). | Read-only for engines. |

### The copy

- **GIT-58** Once a repository is published, Bootwright MUST keep the recorded
  server identity, URL, project identity, path and branch for all work, new
  roots and targets included. An edit of an immutable field only shows the
  proposed route and its effects; it never redirects a live consumer or grant.
- **GIT-74** A change of the active route MUST be an authorized rebuild or
  replacement that proves the new identity, history, grants and hand-off, and
  fences the former writer first.
- **GIT-7** When a GitOps repository is first declared at a pinned `blueprint`
  commit, Bootwright MUST create its copy with one commit without files on the
  declared branch, unless `recovery reconstruct --from-git` or `git import`
  made it. Before the first plan the operator can preload a layer with
  `git update --name <name> --from-dir <dir> --local`. Bootwright then plans
  from the complete tree at that commit, keeps its content, and blocks a
  conflict with it before publication.
- **GIT-8** Bootwright MUST read the content of a repository only from its
  copy, never from the server.
- **GIT-9** While a repository is not published, or its server is
  [lost](git-servers.md#git-server-loss), Bootwright MUST commit only to the
  copy. `git update --local` always does so. Otherwise it MUST advance the
  local branch only after the server accepted the change.
- **GIT-11** After the [candidate checks](compatibility.md), each branch
  update except GIT-51 MUST be a fast-forward, conditional on the exact
  previous commit that the plan showed or on proved absence of a new ref. If
  the branch moved, Bootwright stops the activation and reports
  `apply.pending-object`. The next [apply](../lifecycle/apply.md) prepares the
  change again on the new head and checks it. A running operation is never
  rebased silently.
- **GIT-12** On a definite refusal of a push, Bootwright MUST leave the copy
  unchanged and fail the step (`apply.step-failed`). On an uncertain result it
  first looks for the recorded commit on the remote ref. If it is there,
  Bootwright recovers the receipt and verifies the hand-off. An unreadable
  outcome is `unknown`.
- **GIT-13** Every commit that an operation makes MUST name the operation and
  the step in its message.

### Publish

- **GIT-14** Bootwright MUST plan one publish step for each repository in the
  [requested scope](../lifecycle/plan.md), after the run of the managed server
  or the verification of the external one. When the server branch already
  equals the planned commit, it only confirms that. A direct deployment
  without publication plans none.
- **GIT-15** Before a push to a managed server, Bootwright MUST verify the DNS
  route, the TLS identity at `spec.url` with the `trustBundle` output,
  and the identities of GIT-61. A failed check stops publication
  (`apply.step-failed`).
- **GIT-16** Before the first push, Bootwright MUST prove its right to the
  project, the history, and the [branch
  protection](compatibility.md#before-publication) (COMPATIBILITY-51). It
  pushes the first commit only to an authorized empty branch, and verifies an
  authenticated push and fetch. The [read access of the engine](engine.md) is
  proved apart.
- **GIT-18** If server and copy diverge, `apply`, `destroy` and `git publish`
  without `--force` MUST refuse (`git.diverged`) and keep the pins for
  recovery. An unexpected rewind of a recorded server branch is a divergence.

### Sync back

- **GIT-20** While a repository is published, Bootwright MUST keep the timer
  instance of the context enabled, from the template units of the
  [controller](../infra/controller.md), and sync back the repository at its
  `spec.syncBack.interval`. Without a published repository it MUST stop the
  instance.
- **GIT-22** A sync back MUST only fetch and move the branch of the copy by a
  fast-forward. It applies nothing, pushes nothing and holds no object.
- **GIT-23** If the server branch does not continue the copy, the recorded
  branch is gone, or the copy has no commit, a sync back MUST leave the copy
  unchanged and report it.
- **GIT-25** If a server does not answer, Bootwright MUST give the note
  `git.server-unreachable` and keep the copy. An old copy cannot authorize
  [new work](../lifecycle/apply.md).
- **GIT-27** A command that reads a copy MUST show the time of the last
  successful sync back, of a later failed one, and the age of the last
  independent [recovery copy](../lifecycle/recovery.md). The timer interval is
  no limit on data loss.

A sync back never moves a pinned commit, so it never waits for an operation.

### Import

- **GIT-28** `git import` MUST make the branch of the copy equal to the branch
  of the server, after a check of the server identity and branch policy. It
  keeps the pins of operations, checks compatibility again, and repairs
  neither the keyring nor ownership records.
- **GIT-29** A `git import` that makes commits of the copy unreachable, and a
  `git delete` of a copy with commits that the server lacks, MUST show a
  `data-loss` effect that names each of those commits.
- **GIT-30** If the server does not answer, `git import` and `git publish`
  MUST refuse (`git.server-required`). So does `git import` of a repository
  that is not published.

### What Bootwright writes

- **GIT-31** For a new step Bootwright MUST prepare the missing
  `<add-on>/metadata.yaml`, `<add-on>/common/<step>/` and
  `<add-on>/clusters/<cluster>/<step>/` outside every watched ref, and its
  engine file for the engine repository, for [activation](engine.md). It
  verifies the complete candidate, with references from existing workloads,
  before new content is visible on the watched branch.
- **GIT-32** Bootwright MUST use an existing folder as it is, refuse ambiguous
  ownership or conflicting content, and never write seeded content again
  because it is absent. A pending activation continues the recorded write.
- **GIT-34** Bootwright MUST use the exact prepared commit for new content. It
  adds the prepared engine files to the engine repository only after the ordered
  steps pass, under GIT-11. The first publication may include directly applied
  prerequisites before a root exists.
- **GIT-83** Bootwright MUST publish the layer before the engine files of its
  pair. Pairs that are ready at the same time publish one after the other. For
  the engine repository the plan shows the base and the exact files of each pair
  or withdrawn run, in place of the commit. A commit of the same operation on
  that base is no moved branch (GIT-11, COMPATIBILITY-16, DESTROY-52).
- **GIT-84** Other pairs move the branch of the engine repository too. For a
  root, a commit MUST count as the approved or selected one when it descends
  from that commit and holds the same engine folder of the pair. Any other
  difference needs what ENGINE-52, DESTROY-23 or STATE-64 asks.
- **GIT-80** The files of GIT-31 hold package templates, binding values that
  are not secret, and target facts from pinned inputs. Staging MUST have no
  access to the keyring; content [refers](packages.md) to placed Secrets. An
  unresolved value refuses publication and names the affected steps
  (`git.invalid`).

When Git and the binding differ later, Git wins ([bindings](bindings.md)). A
folder that a person deleted stays deleted, and `diff` shows it. In a rebuild
it fails the compatibility check: restore it, or retire the target.

### Names in Git

- **GIT-35** Bootwright MUST name an engine file, and the child that it
  defines, `<add-on>-<step>`; the file adds `.yaml`. For a `repeatable` add-on
  the add-on folder is `<add-on>-<binding>/` and the name
  `<add-on>-<binding>-<step>`. A Fleet target uses the folders of
  [fleet](fleet.md).
- **GIT-37** Before publication `validate` MUST refuse an invalid or colliding
  derived name (`git.invalid`), and never shorten one to fit a limit. It
  checks recorded and proposed routes together. Live ownership is verified
  before any write.

  | Names | Unique in |
  | --- | --- |
  | Canonical project paths | One Git server |
  | Generated step names, also of direct releases | One cluster |
  | Generated Kubernetes objects, with the roots, children, limits and login Secrets of the engine implementation | Cluster, API group, kind, namespace and name |

### A step with `source: repository`

Such a step ([packages](packages.md)) applies people's content from the
binding's `spec.gitOps.path`. GIT-38 and GIT-39 replace the folders of GIT-31.
Without `perCluster`, every selected cluster applies `<path>/` as plain YAML,
kustomize or Helm, within the [engine limits](engine.md).

- **GIT-38** For a path without `perCluster`, Bootwright MUST create the
  folder, with one empty file `.gitkeep`, only when it is missing and the step
  is new.
- **GIT-39** For `perCluster: true`, Bootwright MUST seed only missing files
  of a new step: `<path>/metadata.yaml`, `<path>/common/<step>/` with an empty
  kustomize Component, and `<path>/clusters/<cluster>/<step>/` with a
  Kustomization that builds on it.
- **GIT-40** If a path leaves the repository, or equals or contains the path or
  add-on folder of another binding in the same repository, `validate` MUST
  refuse it (`git.invalid`).
- **GIT-59** Bootwright MUST report a verified empty sync as a ready route for
  a first Git change, never as a ready workload. To claim first workloads, it
  verifies their native checks on the pinned content before it activates
  dependents. A missing prerequisite, such as a namespace, blocks the
  dependent child.

### A new package version

- **GIT-41** For an existing folder Bootwright MUST preserve the edits of
  people. It compares the previous package, the Git tree and the proposed
  package, and shows conflicts, consumers, changed inputs, step identities,
  outputs, ownership and cleanup. A person merges the files of `addon export`.
  Deleting a step needs a disposition.
- **GIT-42** Bootwright MUST block the affected runs while the versions in
  `metadata.yaml` and the binding differ (`compatibility.not-compatible`). It
  [checks](compatibility.md) the proposed `blueprint` and layer commits
  together. Such an update is first rehearsed in an isolated group with its own
  copy of the shared templates. A change under `common/` affects every
  consumer, and exactly that set is approved.
- **GIT-81** For a coordinated update the approved `blueprint` commit is
  merged first. Bootwright MUST hold the affected operations until the
  matching layer is ready, and MUST NOT expose a layer while its prerequisites
  are pending. A change without safe intermediate states is split or blocked.
- **GIT-43** Bootwright MUST record package identities in the operation and in
  recovery material, and ask for no digest in Git.
- **GIT-44** To activate a retired identity again, Bootwright MUST require a
  reviewed selection of the old disposition and the new run, proof of that
  disposition, and explicit approval. It preserves existing content. A
  conflict of native ownership blocks (`safety.foreign`).

### The `git` commands

`git list` and `git sync` show the state of each repository as of the last
sync back ([flags](../cli/commands.md)):

| State | Meaning |
| --- | --- |
| `in-sync` | The branches of server and copy are equal. |
| `behind` | The server has commits that the copy lacks. A sync back takes them. |
| `ahead` | The copy has commits that the server lacks. A publish pushes them. |
| `diverged` | Neither branch continues the other, or the copy of a lost controller has no commits. |
| `not-published` | The repository is not on the server yet. |
| `unreachable` | No answer. |
| `lost` | GIT-64. |

- **GIT-46** A command that only reads, such as `git list`, `git log` and
  `git clone`, MUST read only the copy and the result of the last sync back,
  and MUST NOT sync back.
- **GIT-47** `git log` MUST list the commits of the branch of the copy, newest
  first, at most `--limit` of them (default 50), and with `--path` only those
  that change it.
- **GIT-48** `git sync` and `git publish` without `--name` MUST act on every
  declared repository.
- **GIT-49** If the folder of `git clone --output-dir` exists and is not
  empty, Bootwright MUST refuse before it writes (`cli.usage`). The clone of a
  published repository has the address of the server as its remote.
- **GIT-51** `git publish --force` MUST make the server branch equal to the
  copy, as a `data-loss` effect that names each lost server commit. It needs the
  exact expected remote commit and the candidate checks, and follows
  [history replacement](compatibility.md#history-replacement).
- **GIT-76** On every exit of a forced publish, also after an interruption,
  Bootwright MUST prove again that branch protection is active
  (COMPATIBILITY-40). Until then it blocks further writes to the repository
  (`git.protection-required`).
- **GIT-54** If the repository is still declared, `git delete` MUST refuse
  (`destroy.in-use`). It MUST NOT change the Git server.
- **GIT-82** While an operation runs in the context, `git publish`,
  `git import` and `git delete` MUST refuse
  ([safety](../lifecycle/safety.md)).
- **GIT-65** If the last publication of a repository did not finish, or its
  state is `ahead` or `behind`, `preflight` MUST refuse (`git.sync-required`)
  and name the repository and the command: `git publish` for `ahead`,
  `git sync` for `behind`.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `git.sync-required` | refused | GIT-65 | Resolve an unfinished publication first. Then run `bootwright git publish` for `ahead` or `bootwright git sync` for `behind`. |
| `git.protection-required` | blocked | GIT-16, GIT-76, COMPATIBILITY-40, COMPATIBILITY-51, COMPATIBILITY-54, COMPATIBILITY-56: the branch is not proved to be protected, others may change it, or an exception for a forced publish may still be open. | Close the exception and turn on the protection on the server. Then repeat the command. For an external server that does not show its policy, accept the plan that asks for the confirmation. For named writers, remove them on the server or accept the plan that lists them. |
| `git.diverged` | refused | GIT-18, and `git update` of a published `blueprint` | `bootwright git import --name <n>` keeps the history of the server; `bootwright git publish --name <n> --force` keeps the copy. |
| `git.server-unreachable` | note | GIT-25, GIT-66 | Restore access and sync before new work. Check the last independent copy. |
| `git.server-required` | refused | GIT-30, and `git update` or `recovery reconstruct --from-git`: the repository is not published, or the server does not answer or refuses the push. | Run the command when the server answers. To publish first, run `bootwright apply`. While the server is lost, use `git update --local`. |
| `git.invalid` | refused | PLAN-47, GIT-4, GIT-37, GIT-40, GIT-56, GIT-60, GIT-69, GIT-80, or a rule of the implementation | Correct the field that the message names, then run `bootwright validate`. |

## Kinds

- [GitRepository](../../apis/core/GitRepository.yaml): one project and branch.
- [AddonContent](../../apis/core/AddonContent.yaml): `metadata.yaml` of an
  add-on folder or a `perCluster` path. Bootwright writes it once, never
  applies it, and reads it at every plan.
