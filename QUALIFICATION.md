# Release qualification

Use the [lifecycle matrix](LIFECYCLE.md) to choose an available operation.
Use the [compatibility manifest](qualification.json) to identify the specific
[reference deployment](examples/cloud-platform/README.md) that the offline
suite covers. No configuration in this release has passed live qualification.

| Evidence | Meaning |
| --- | --- |
| `implemented` | A code path exists. Its binaries or server combination still need verification. |
| `offline-tested` | Tests exercise the selected declarations, dependency graph, package contracts or tool selection. They cannot establish vendor support or interoperability. |
| `live-qualified` | A reviewed run passed on the stated hardware, release digests and tools. The list starts empty. |
| `unsupported` | An explicit exclusion enforced by the corresponding driver or package contract. |

Treat an unlisted combination as unqualified. Check vendor support, catalog
availability, image digests, FIPS mode, trust and the actual controller
clients before a live run. A successful render alone cannot promote a release.
For a changed pin, review both the installation and Git targets, regenerate
the manifest with `python3 -I -B scripts/qualification.py --write` and run
`make verify`. Regenerate the lifecycle table with `make lifecycle` after
changing planner contracts. The suite rejects stale output.

## Acceptance runner

Run [the script](scripts/acceptance.py) from the checkout on an isolated
controller. Each invocation performs one phase. Select the installed binary
with `--binary` if needed. Use a fresh evidence path in private storage.
The runner never initializes a context or issues credentials. Start with an
existing disposable context and a current independent recovery point.

```sh
python3 -I -B scripts/acceptance.py prerequisites \
  --context "$LAB" --evidence "$PRIVATE/prerequisites.json"

python3 -I -B scripts/acceptance.py provision \
  --context "$LAB" --evidence "$PRIVATE/preview.json"
```

The first phase reads the controller and native state. Unverified checks
give `incomplete`. Before a fresh installation some prerequisites can only
be verified after a scoped provision. The second command previews the
operation. Use the matching native Bootwright command with `--dry-run` to
inspect the complete plan and obtain any necessary acceptance ID.

| Phase | Exercise and verification |
| --- | --- |
| `prerequisites` | Validate the selected blueprint, run offline preflight, then observe. |
| `provision` | Apply all or select `--kind` and `--name` together. For managed Git, follow the [enrollment sequence](examples/cloud-platform/README.md#authorize-the-first-group) before full apply. |
| `repeat` | Require every preview step and applied object to be unchanged. Check observed drift again. |
| `interrupt` | Start an apply with pending work, optionally scoped. Signal only the child process once a new unfinished apply holds the lock. Verify its durable record. |
| `resume` | After [worker verification](specs/lifecycle/safety.md#unfinished-work), pass the recorded apply `--id`. Check convergence. |
| `handover` | Check repositories and observed drift. Match publication, child and owning root revisions. Complete the [independent rehearsal](HANDOVER.md) separately. |
| `day2` | Prepare a reviewed change through its normal owner first. Apply and verify convergence. Repeat after reverting the change. |
| `rotate` | Stage the management credential privately first. Pass `--name` and follow [rotation](specs/trust/secrets.md#rotation) through verified retirement. Preparation returns incomplete. Run a reviewed full apply to switch consumers, supply the independent retirement review, then repeat `rotate` with fresh consent. |
| `replace` or `disk` | Prepare [maintenance](specs/lifecycle/maintenance.md) with cluster `--name`, `--from` and `--to`. Supply `--kind` for a member or `--machine` for a disk. Verify the maintenance freeze. |
| `verify-replacement` or `recover-maintenance` | After attended vendor work, pass the pending `--id`. Verify that the maintenance freeze ends only after the selected membership is proved. |
| `restore` | Restore the archive independently on an isolated controller, then exercise activation with `--point`. Check the recovery freeze and observed state. Verify a data sample separately. |
| `retire` | Select a single `--kind` and `--name`. Require an owned removal and verify retirement of the records. An add-on uses the remove disposition. |

### Authorization and evidence

A preview cannot execute a change. For each write, supply both
`--disposable` and `--execute PHASE:CONTEXT_ID`. Obtain the immutable ID
from `bootwright context current` after confirming the selected lab.
The disposable flag is an operator attestation. Independently verify
isolation, including every shared endpoint and physical device.

When the CLI requires sensitive consent, pass the independently reviewed
`--accept` value. The runner compares it with a fresh preview. It never
copies an approval from the preview. Interrupt, replacement preparation,
disk, recovery activation and retirement also require
`--authorize-loss PHASE`. This also applies whenever the reviewed effects
include data loss, such as initial disk installation. No phase authorizes
a subsequent phase.

```sh
python3 -I -B scripts/acceptance.py repeat \
  --context "$LAB" --evidence "$PRIVATE/repeat.json" \
  --disposable --execute "repeat:$LAB_ID"
```

Evidence contains only the phase, manifest digest, timestamp, call count
and outcome. The runner discards raw subprocess output. Keep the independent
identity, release, restoration and vendor evidence privately alongside the
reports. A preview, interruption or incomplete phase cannot certify the
deployment. If a phase fails, inspect `bootwright status` before retrying.
A lost reply cannot authorize another write.

The [production review](PRODUCTION.md) covers the required failure drills.
The [Metro-DR rehearsal](examples/metro-dr/README.md) covers admission,
planning and rendering. Its example pins are recorded separately. The
reference does not establish vendor support, management-plane survival
or successful workload recovery.
