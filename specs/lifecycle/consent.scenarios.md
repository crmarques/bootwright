# Consent: scenarios

Rules: [consent](consent.md).

### SAFETY-S2 An unattended install after a disk was replaced

Proves: SAFETY-4, SAFETY-19, SAFETY-20, SAFETY-22.

- Given the system on `store-01` was lost, and `bootwright apply --dry-run`
  showed the install on its root disk as a `data-loss` effect with the serial
  number of the disk and the acceptance id `3f9a1c0b2e7d`
- And then the root disk was replaced, and the operator declared the new
  serial number with `git update`
- When a pipeline runs `bootwright apply --accept 3f9a1c0b2e7d`
- Then the list of sensitive effects names the new serial number
- And Bootwright refuses with `safety.acceptance-required` before any change
- And `--yes` without `--accept` would be refused in the same way

### SAFETY-S9 A changed artifact at the same trusted address

Proves: SAFETY-19, SAFETY-20, SAFETY-22, SAFETY-25.

- Given a reviewed plan and a changed image digest at its trusted source
- When a fresh operation resolves that reference
- Then the consent lists both digests and the consumers, and the old id fails
- And a pinned continuation cannot accept a different digest

### SAFETY-S11 A commit merged after the dry run

Proves: SAFETY-19, SAFETY-22, SAFETY-47, SAFETY-48.

- Given
  `bootwright apply --kind KubernetesCluster --name east --dry-run`
  showed ordinary changes only and the acceptance id `5d02e81c47aa`
- And then a commit that changes an input of `east` was merged into
  `blueprint`
- When a pipeline runs
  `bootwright apply --kind KubernetesCluster --name east --accept 5d02e81c47aa`
- Then the plan pins the new commit and shows another acceptance id
- And Bootwright refuses with `safety.acceptance-required` before any change
- When the pipeline runs a new dry run and passes its id with `--accept`
- Then Bootwright starts the steps without a question

### SAFETY-S21 An extension makes a class stricter, never weaker

Proves: SAFETY-25.

- Given an implementation that reports an ordinary change as `trust`, and a
  disk erase as an ordinary change
- When the operator runs `bootwright apply --dry-run`
- Then the plan lists the first effect as `trust`
- And it lists the erase as `data-loss`

### SAFETY-S24 A confirmation in the plan

Proves: SAFETY-21, SAFETY-68, SAFETY-69, SAFETY-70, SAFETY-73.

- Given `west` has no declared consumer left, and Bootwright cannot see
  whether somebody outside the platform uses it
- When the operator runs `bootwright destroy --kind KubernetesCluster --name
  west --dry-run`
- Then the plan shows the cluster id with the sentence "No consumer outside
  this platform uses the thing any more", what happens when it is false, the
  `data-loss` effects, and one acceptance id for both
- And it asks for nothing that it observed itself, such as the members
- When the operator runs the command with `--accept` and that id
- Then the removal starts, and the record holds the sentence, the subject, the
  account and the time as "confirmed by the operator"
- When the removal is interrupted and the operator runs it again
- Then the plan asks for the confirmation again

### SAFETY-S25 The world contradicts the operator

Proves: SAFETY-71, SAFETY-74.

- Given an accepted plan with `consumers-released` for `west`
- When Bootwright reads `west` right before its removal and finds the claim of
  another context on it
- Then the confirmation is void, and the step is blocked with
  `safety.confirmation-required`
- And no confirmation makes a thing with a foreign owner mark removable

### SAFETY-S26 A fact that becomes true later

Proves: SAFETY-72.

- Given a plan whose last step waits until the operator compared a key on a
  console, and that key does not exist yet
- When the operator runs `bootwright apply`
- Then the plan already lists the later confirmation
- And everything else runs, the step ends `waiting`, and the exit code is 4
- When the operator runs `bootwright apply` again
- Then the plan shows the sentence with the exact key

### SAFETY-S27 A confirmation that an extension declares

Proves: SAFETY-75.

- Given an extension that declares the confirmation `demo-checked`
- When a step of it needs the fact, and the operator accepted the plan
- Then the call finds `demo-checked` with its subject in `confirmed`
- And a call that names `demo-other` in `confirm`, which no descriptor
  declares, fails

### SAFETY-S28 A second person approves

Proves: SAFETY-76, SAFETY-77, SAFETY-78.

- Given `Environment.spec.approval: independent`, and a plan with a `data-loss`
  effect and the acceptance id `9b1e77d0c3a4`
- When the operator runs the command with `--accept 9b1e77d0c3a4`
- Then Bootwright refuses with `safety.approval-required` and names the path of
  the approval file, and changes nothing
- And a file whose `approvedBy` is the operator's own account does not count
- When another person writes the file, and the operator repeats the command
- Then the plan runs
- And a commit that sets `approval: operator` is itself a `trust` effect that
  needs the approval

### SAFETY-S30 One confirmation is not true yet

Proves: SAFETY-70, SAFETY-83, SAFETY-19.

- Given a plan with twelve steps, one of which asks for `credential-released`
  for the Secret `git-token`, and a build server that still uses the old token
- When the operator runs `bootwright apply --dry-run --leave-out
  credential-released:Secret/git-token`
- Then the plan shows that step as `waiting` with what needs it, the other
  steps, and another acceptance id than without the flag
- When the operator accepts that id
- Then the other steps run, and the old token still works
- And the next `bootwright apply` asks for the confirmation again
