# GitLab: scenarios

Rules: [GitLab](gitlab.md).

### GIT-S20 Managed installation and approval

Proves: GIT-5, GIT-6.

- Given an empty namespace
- Then the namespaced operator becomes available, and its webhook accepts the
  pinned chart without an Owner token
- When enrollment runs in `automatic` mode
- Then the service, enrollment, group and publication order holds, a foreign
  account is rejected, and after an interruption a replay only reads
- When enrollment runs in `manual` mode
- Then it refuses an administrator as Owner, and repeated issuance
- When the operator enrolls and repeats the full apply, and issuance is
  interrupted after the first group token
- Then the saved ID of that token is verified before the second is issued
- And a changed group, a missing token value, a wider scope or an unclosed
  temporary grant is refused
- And a repeat of the completed bootstrap performs reads only

### GITLAB-S1 Unsupported chart selection

Proves: PACKAGES-45.

- Given the GitLab package with its pinned operator and supported chart list
- When a binding selects a chart version outside that list
- Then validation names the affected target and `chartVersion` before any host
  changes

### GITLAB-S2 A reader token that GitLab rejects

Proves: GIT-6, GIT-61, GIT-66.

- Given a published repository with the GitLab binding
- When GitLab rejects the saved reader grant
- Then the use is refused with `git.reader-refused`
- And an unanswered check gives `git.server-unreachable`

### GITLAB-S3 Who can change the files of the engines

Proves: GITLAB-20.

- Given the project `platform/engines`, a Maintainer of the group `platform`, a
  Developer of it, and a deploy key that may push to `main`
- When Bootwright reads the `writers` of `platform/engines`
- Then the list has the Maintainer and the deploy key
- And it has neither the Developer nor the tokens of the controller
