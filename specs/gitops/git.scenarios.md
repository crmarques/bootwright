# Git: scenarios

Rules: [git](git.md).

### GIT-S1 First publication

Proves: GIT-7, GIT-9, GIT-14, GIT-15, GIT-16, GIT-31.

- Given a new context and an empty managed Git server
- When the operator runs `bootwright apply`
- Then Bootwright prepares the bootstrap folders locally, verifies the managed
  projects and publishes the first commits
- And engine steps read protected staging branches before activation
- And if the endpoint presents a certificate outside the exported trust
  bundle, publication fails before the first push

### GIT-S2 A person changes a value in Git

Proves: GIT-1, GIT-20, GIT-22, GIT-32.

- Given a handed-off step of the add-on `ingress` on `east`
- When a reviewed change of its address range reaches Git
- Then the engine applies it and sync back keeps it in the copy
- And `apply` leaves that folder alone

### GIT-S3 The history of the server diverged

Proves: GIT-18, GIT-23, GIT-28, GIT-29.

- Given a person force-pushed `main` of the repository `apps`
- When the timer syncs back
- Then the copy stays on its last commit and the state is `diverged`
- And the next `apply` refuses with `git.diverged` and pushes nothing
- When the operator runs `bootwright git import --name apps`
- Then the plan shows a `data-loss` effect that names the commits of the copy
  that become unreachable, and asks for the acceptance id

### GIT-S4 A new version of a package

Proves: GIT-31, GIT-41, GIT-42.

- Given the add-on `storage` 0.1.3 on `east`, `west` and `hub` from `infra`
- When the operator sets its binding to 0.2.0 in `blueprint` and runs
  `bootwright apply`
- Then its three add-on runs are blocked, because `metadata.yaml` still names
  0.1.3, and nothing changes on the clusters
- When a person checks both commits, rehearses the migration and merges the
  reviewed 0.2.0 templates and `metadata.yaml` together
- Then the next `apply` unblocks the add-on runs and writes only the folders of
  steps that are new in 0.2.0

### GIT-S5 The Git server does not answer

Proves: GIT-25, GIT-27.

- Given the server `git` does not answer
- When the timer syncs back
- Then each published repository shows `unreachable`, and no copy changes
- And `bootwright apply` gives the note `git.server-unreachable` and uses the
  copies only for observation and already authorized independent work
- And `git list` shows the time of the last sync back that succeeded

### GIT-S6 Another merge wins

Proves: GIT-11, GIT-12, GIT-34.

- Given a ready staged step and a root that follows the existing branch
- When an unrelated merge moves that branch before activation
- Then the conditional push fails and the new child stays pinned
- And the next `apply` checks the merged content before activation

### GIT-S8 First Git change or first workloads

Proves: GIT-7, GIT-38, GIT-39, GIT-59.

- Given only a `blueprint` that declares a new step with
  `source: repository`
- When the engine syncs the empty folder
- Then the route is ready for its first Git change, and no workload is reported
  ready
- Given instead a preloaded local layer with workloads and their namespace
- Then Bootwright pins the content and proves the namespace before it activates
  those workloads

### GIT-S9 Interrupted upgrade across two repositories

Proves: GIT-11, GIT-41, GIT-42.

- Given an approved package upgrade in `blueprint` and in `infra`
- When publication stops after `blueprint` moved, and a person edits `infra`
- Then the version mismatch holds the affected runs, and the edit stays
- And the new commit of `infra` needs a fresh comparison and review

### GIT-S10 Derived names collide

Proves: GIT-35, GIT-37.

- Given an engine implementation that names the root of a repository
  `top-<repository>`, and the repository `apps` on engine `engine`
- When a generated child on the same cluster would also be named `top-apps`
- Then validation refuses the collision with `git.invalid` before publication
- And a repository with the name `top-apps` gets a root and limits of its own,
  different from those of `apps`

### GIT-S12 Interrupted history replacement

Proves: GIT-18, GIT-30, GIT-51, GIT-76.

- Given a diverged repository
- Then ordinary `git publish` refuses, and with an unreachable server also
  `git publish --force` with consent refuses
- When an approved replacement loses its answer
- Then writes stay blocked until the remote commit, the branch protection and
  the revocation of the one-use grant are verified
- And when the approved commit is observed, no second push follows

### GIT-S23 Many pairs, one engine repository

Proves: GIT-83, GIT-84.

- Given two clusters with two layers each, whose four pairs become ready in any
  order
- When the operator runs `bootwright apply`
- Then the plan shows the base of `engines` and the files of each pair, and no
  commit that it cannot know yet
- And the four commits follow each other, and none ends with
  `apply.pending-object`
- And the root of the first pair stays verified, although its branch has three
  newer commits
- When a person changes a file in the folder of that pair
- Then this counts as a newer commit that needs fresh validation
