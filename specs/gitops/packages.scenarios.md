# Add-on packages: scenarios

Rules: [packages](packages.md), and the input value rules in
[bindings](bindings.md#input-values).

### PACKAGES-S1 A binding names a version that the catalog lacks

Proves: PACKAGES-34.

- Given the binding `ingress` names the add-on `ingress` `0.3.0`, and the
  catalog holds only `0.2.0`
- When the operator runs `bootwright apply`
- Then Bootwright refuses before any change with `packages.not-in-catalog`

### PACKAGES-S7 Ambiguous exports and incompatible outputs

Proves: PACKAGES-2, PACKAGES-43, PACKAGES-44.

- Given a second capability that exports `url` in the package `git-service`
- When the operator adds the package
- Then Bootwright refuses it with `packages.invalid`
- And a package that delivers a writer token as `trustBundle` is refused too

### PACKAGES-S13 A stale condition

Proves: PACKAGES-9.

- Given a `ready` check on the `Available` condition of a Deployment whose
  `metadata.generation` is 4
- When the Deployment reports `Available=True` while
  `status.observedGeneration` is 3, or the condition itself carries
  `observedGeneration: 3`
- Then the check does not hold until the controller reports generation 4

### PACKAGES-S20 A gate approves one effect

Proves: PACKAGES-60, PACKAGES-61.

- Given a `k8s` step of `ingress` on `east` with the gate `install` of a type
  of the extension `fake`
- When the content is applied, and `check` answers `wait`, then `pass` with
  the effect `approve demo-1`
- Then Bootwright records that effect, calls `approve` for it once, checks
  again, and only then counts the `ready` checks
- And when the product later offers `demo-2`, Bootwright approves nothing
- And after an interruption between `approve` and its result, the next apply
  checks first and does not approve another effect

### PACKAGES-S21 A gate stops a step

Proves: PACKAGES-60, PACKAGES-62.

- Given an `ansible` step of `storage` with the gate `script` that gives the
  file `run.py`
- When `check` answers `stop`, because the live copy differs from the
  admitted one
- Then the step blocks with `packages.approve-mismatch` and no playbook runs
- And when it answers `pass`, the playbook reads the file at
  `bw.gates.script['run.py']`, and the file is gone when the step ends
