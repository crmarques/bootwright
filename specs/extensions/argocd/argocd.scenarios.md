# Argo CD: scenarios

Rules: [Argo CD](argocd.md).

### ARGOCD-S1 Project and Application names

Proves: ARGOCD-7, GIT-35, GIT-37.

- Given the repositories `apps`, `root-apps` and `default` on one engine
- Then `root-apps` and `layer-root-apps` identify different projects
- And `layer-default` leaves the denied `default` project untouched
- When a generated child Application would also be named `root-apps`
- Then validation refuses the collision before publication

### ARGOCD-S2 Controlled engine upgrade

Proves: ENGINE-11, ARGOCD-4.

- Given an engine with healthy children on the target cluster
- When the administrator changes the package of the engine
- Then Bootwright leaves a mismatched InstallPlan unapproved
- And it approves no plan that the operator did not accept
- And after it approves the verified plan, it checks the running engine
  profile, the grants and the health of the children before it resumes the
  dependent transfers

### ARGOCD-S3 Cluster administrator rights for an engine

Proves: ARGOCD-1, ENGINE-3, ENGINE-26.

- Given an engine binding that selects `hub-east` and `ocp-east` with the
  vendor permissions
- When the operator sets `grantClusterAdmin: true` and runs
  `bootwright apply --dry-run`
- Then the plan shows one `trust` effect for each of `hub-east` and `ocp-east`

### ARGOCD-S4 An Application in the wrong repository

Proves: ARGOCD-6, ARGOCD-10, ARGOCD-11, ARGOCD-12.

- Given the layer `platform` on `ocp-east`, limited to the namespace `shop`, and
  the engine repository `engines`
- When a contributor merges an `Application` with the project
  `layer-infra-basic` into `platform`
- Then Argo CD does not create it: `root-platform` reads only
  `clusters/ocp-east/platform` of `engines`, and the project `layer-platform`
  does not allow the kind `Application`
- And the repository Secret of `platform` cannot read `engines`
