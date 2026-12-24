# Gitea: scenarios

Rules: [Gitea](gitea.md).

### GITEA-S1 Two repositories on a new instance

Proves: GIT-60, GIT-61, GIT-62.

- Given a fresh managed server with the Gitea binding and a private
  organization
- When the operator publishes two repositories and repeats the operation
- Then each keeps its native identity and protected branch, and each engine
  reader has access to only its own repository
- And a substituted package fails admission before the token is read

### GITEA-S2 Who can change the files of the engines

Proves: GITEA-3.

- Given a first installation, which creates the organization with the management
  account and then the repository `engines`
- Then its list of `writers` is empty, and Bootwright publishes to it
- When a person becomes an administrator of `engines`, or a deploy key may push
- Then the next list names both
