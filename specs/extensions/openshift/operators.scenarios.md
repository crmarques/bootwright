# OLM operators: scenarios

Rules: [OLM operators](operators.md).

### PACKAGES-S2 Only the first install plan is approved

Proves: OPENSHIFT-120, PACKAGES-11.

- Given an add-on run on `ocp-east` with a gate of the extension `openshift`,
  whose step folder in Git names `demo-operator.v4.22.0-202611031655`
- When OLM creates the first InstallPlan for that CSV
- Then Bootwright approves it
- And it leaves a later InstallPlan for a newer CSV unapproved

### PACKAGES-S3 A Subscription that does not match Git

Proves: PACKAGES-12.

- Given a person set `installPlanApproval: Automatic` in the `operator` step
  folder of an add-on for `ocp-west`
- When `ocp-west` is lost and the operator runs `bootwright apply`
- Then the run of that add-on on the rebuilt `ocp-west` is blocked with
  `packages.approve-mismatch`, and the one on `ocp-east` is not touched

### OPENSHIFT-S78 A reviewed upgrade of an engine operator

Proves: ENGINE-43, OPENSHIFT-122.

- Given an engine package whose operator gate has `reviewedUpgrades: true`
- When its binding names a new version
- Then the plan shows the installed and the new CSV as a `trust` effect, and the
  gate approves that InstallPlan after the acceptance
- When a new generation of the plan appears before the approval
- Then the gate approves nothing, and the next plan shows the new one
- And an add-on that delivers no `gitOpsEngine` with that field is refused with
  `packages.invalid`

### VERSIONS-S4 A manual operator upgrade

Proves: OPENSHIFT-98, VERSIONS-15, VERSIONS-16, VERSIONS-18.

- Given an operator that Git manages and an installed CSV
- When a commit changes its `startingCSV`
- Then the new InstallPlan stays pending
- And the live comparison reports the installed CSV until the authorized
  approval and its completion

### VERSIONS-S6 A catalog selected by the step

Proves: OPENSHIFT-116, OPENSHIFT-117, VERSIONS-15, VERSIONS-16, VERSIONS-17.

- Given a step that selects an existing catalog by name and namespace
- Then it needs no `CatalogSource` of its own
- Given a step that supplies its own catalog
- When the image has only a tag, or the Subscription selects another catalog
- Then validation fails
- When the live digest changed, or the CSV was resolved from another catalog
- Then the approval is blocked with `packages.approve-mismatch`
- And a matching first InstallPlan may proceed, and a later one stays pending

### VERSIONS-S7 An operator moves past the pinned CSV

Proves: OPENSHIFT-121, VERSIONS-25.

- Given an add-on pinned at `demo-operator.v4.20.1` on `hub-east`
- When the Subscription of the operator reports `demo-operator.v4.20.3`, and
  two surviving approved Manual plans chain `v4.20.1`, `v4.20.2` and `v4.20.3`
  through `replaces`
- Then the observation reads the step as installed and notes the chain
- And a CSV with no such chain, an unapproved or Automatic plan, a plan of
  another Subscription, a gap in the chain or a CSV that is not `Succeeded`
  blocks with `packages.approve-mismatch`
- And after the transfer to Git the same observation needs only a `Succeeded`
  installed CSV, whatever the plans are

### OPENSHIFT-S83 OLM deleted the proof of an upgrade chain

Proves: OPENSHIFT-121, OPENSHIFT-132.

- Given an operator that moved on by seven upgrades since the pinned
  `demo-operator.v4.20.1`, of which OLM kept the last five InstallPlans
- When the operator of the platform runs `bootwright apply`
- Then the gate blocks with `packages.approve-mismatch`, and names the installed
  CSV, the last proved one and the input to change
- When they set `startingCSV` to the installed CSV and run `bootwright apply`
- Then the gate passes and approves nothing
