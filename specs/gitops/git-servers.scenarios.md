# Git servers: scenarios

Rules: [git servers](git-servers.md), [git](git.md) for GIT-9 and GIT-58.

### GIT-S7 External Git and a proposed branch change

Proves: GIT-56, GIT-57, GIT-58.

- Given an external server with existing protected projects and a verified
  engine grant
- When the operator edits the branch of a published repository in `blueprint`
- Then the plan shows the new intent, and sync back still reads the active
  branch
- When a login fails
- Then Bootwright blocks new work without declaring the server lost
- And the people who run the server restore access to the same project before a
  fresh fetch

### GIT-S11 Choose the Git server

Proves: GIT-60, GIT-61, GIT-63, GIT-66.

- Given a new managed server from the binding `git-service` and a private
  namespace
- When the operator publishes two repositories and repeats the operation
- Then each keeps its native identity and protected branch, and each engine
  reader has access only to its own repository
- And a reader grant that the server rejects is refused with
  `git.reader-refused`, and an unanswered check gives
  `git.server-unreachable`
- And a substituted package is refused before the management token is read
- And an external server instead needs projects that exist, and Bootwright does
  no account, repository or branch policy administration there

### GIT-S21 A Git server is lost

Proves: GIT-9, GIT-64, GIT-77.

- Given the published repository `infra` on the managed server of `hub`
- When `hub` times out for an hour
- Then the server is not lost, and `git list` shows `unreachable`
- When the observation of `hub` and its Machines answers `absent`
- Then the server is recorded as `lost`, and `bootwright apply` refuses with
  `state.recovery-required`
- And `bootwright git update --name infra --from-dir ./fix --local` commits only
  to the copy
- When `bootwright recovery activate --point <point-id>` rebuilds and verifies
  the server
- Then the `lost` state is cleared

### GIT-S22 Enrollment is interrupted

Proves: GIT-68, GIT-69, GIT-70, GIT-71, GIT-72, GIT-73.

- Given the managed server `git`, installed, with an empty management Secret
- When an unscoped `bootwright apply` ends
- Then it reports `git.enrollment-required`, and the `blueprint` commit is not
  marked as applied
- When the operator fills the Secret and repeats the apply, and the command dies
  after the server issued the first grant
- Then the next run verifies the saved id of that grant before it issues the
  second one
- And a grant with a wider scope, or a temporary grant that is still open,
  blocks the first push
- And a repeat of the finished enrollment only reads
