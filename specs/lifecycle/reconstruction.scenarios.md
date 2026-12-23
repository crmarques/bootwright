# Reconstruction: scenarios

Rules: [reconstruction](reconstruction.md).

### STATE-S5 A lost controller without a backup

Proves: STATE-66, STATE-68, STATE-69, STATE-70.

- Given a lost controller, no backup, a Git server that answers and the
  context id saved independently of the platform
- And the administrator cut the old controller off and wrote the fencing file
  for the context `lab`
- When the operator runs `bootwright recovery reconstruct --name lab
  --from-git https://git.example.test/platform/blueprint.git --owner-id
  ctx-5d0c3e9a1f7b4c2e8a6d0b9f3e1c7a24`
- Then Bootwright shows the isolation report, and each repository with its URL,
  branch, head and authority, as one `trust` effect
- And after acceptance the context has that id, an empty keyring and copies of
  `blueprint`, `infra` and `apps`
- When the operator runs `bootwright apply --dry-run`
- Then `east` stays `unknown` and cannot be taken back
- When the operator stores the saved administrator credential of `east` and
  repeats the preview
- Then only verified marks, native ids and provenance allow the plan to
  propose a separate `trust` effect that takes it back

### STATE-S15 Reconstruction credentials stay out of storage

Proves: STATE-70, STATE-76, STATE-107.

- Given an isolated old controller, and a `blueprint` that names the
  repositories `infra` and `apps`
- When the operator runs `bootwright recovery reconstruct` and gives the read
  credential of `blueprint`
- Then only the server of the typed URL gets that credential, and the plan
  shows the URLs of `infra` and `apps`
- When the operator gives credentials for `blueprint` and `infra` only
- Then the preview refuses with `state.recovery-incomplete` and names `apps`
- When the operator types one read credential per repository at the terminal
  prompts
- Then the copies are imported, and the keyring, the records and the copies
  hold no credential
