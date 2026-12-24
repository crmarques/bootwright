# The transfer to GitOps

This is the second step of the [delivery](../delivery/README.md) example. The
same binding, package, target and inputs now select a Git layer. No Bootwright
build reads these files yet. They use the [definitions](../../README.md).

## What it needs

- An existing Git server with the private projects `platform/infra-basic` and
  `platform/engines`, each with a protected branch `main`. Only administrators
  can change either one.
- Its certificate authority.
- Four separate logins: one reader and one publisher for the controller, and for
  the engine one reader for each project.

## Files

`input-files/` is the platform part that `delivery` describes, plus
`transfer/`.

| File in `transfer/` | Holds |
| --- | --- |
| `shared.yaml` | The Git server that others run. |
| `infra-basic.yaml`, `route.yaml` | The repository, and which engine applies it to `ocp-east`. |
| `gitops-engine.yaml`, `argocd.yaml`, `engines.yaml` | The binding that installs the engine, the engine, and the repository of its own files. |
| `cert-manager.yaml` | The same binding, now with `gitOps`. |
| `credentials.yaml` | The five Secret declarations. They hold no values. |

For GitHub or GitLab, see [git-servers](../git-servers/README.md).

## Run it

Compare the new input with the last verified direct result. Make no more direct
changes. Then update the blueprint of the same context.

```sh
bootwright git update --from-dir input-files
bootwright secret set --name git-ca --part ca.crt --from-file <file>
bootwright secret set --name controller-read --part token --from-file <file>
bootwright secret set --name controller-write --part token --from-file <file>
bootwright secret set --name east-reader --part token --from-file <file>
bootwright secret set --name east-engine-reader --part token --from-file <file>
bootwright apply --kind AddonBinding --name cert-manager --dry-run
```

Check the preview, then run `apply` without `--dry-run`. Verify that the live
objects kept their identity and that the engine tracks them. After an
interruption run `apply` again. A failed Git read never gives the add-on back
to direct delivery. `plan.golden` is derived from the definitions.
