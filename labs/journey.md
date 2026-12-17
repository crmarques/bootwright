# Lab journeys

Each case has a runbook that takes one lab from a clean host to a clean host:
prepare, render, apply, verify, drill, destroy, clean up and record. The
runbooks are [lab-rhel](lab-rhel/runbook.md), [lab-sno](lab-sno/runbook.md)
and [lab-3-nodes-ceph](lab-3-nodes-ceph/runbook.md). This page holds what the
three share. The [rehearsal contract](../specs/lifecycle/rehearsal.md) owns the
render. The [journey test](journey_test.go) holds every command of these pages
to the current command tree and every named object to the rendered case.

No run counts as accepted until the owner says so. A runbook names the checks
that need a live host; nothing here is evidence of a passed run.

## Conventions

- The commands say `bootwright`. From a checkout use `bin/bootwright`, the
  build that you are testing. `bootwright version` must report
  `source: clean`.
- Each runbook creates one context named like its case and makes it current
  with `context use`, so the commands carry no `--context`. Two cases do not
  share a host unless they follow
  [two contexts on one host](README.md#two-contexts-on-one-host).
- The commands are for a terminal. A command that changes something shows its
  plan and asks once. When the plan has a sensitive effect, such as creating
  a guest disk or removing a guest, type the acceptance id that the plan
  shows. In a script, run the same command with `--dry-run`, read the id and
  repeat it with `--accept <id>`. `--yes` never accepts a sensitive effect.
- Keep the render, the evidence and every credential file outside the
  repository, in a directory that only you can read. These pages use
  `$HOME/lab-renders` for renders, `$HOME/lab-secrets` for credential files
  and `$HOME/lab-evidence` for evidence. Never put a host address, a hostname
  of your site or a secret into a tracked file.
- A drill is a deliberate failure with a stated result. A drill counts only
  when its read-back shows the stated result. An unexpected failure ends the
  run: keep its evidence, clean up and start a new run.

## Capacity

The apply gate counts the guests and the provider's reserve. These are the
figures that the host must have free, not the sizes of the guests alone.

| Case | Host CPUs | Available memory (GiB) | Free disk (GiB) |
| --- | --- | --- | --- |
| `lab-rhel` | 3 | 6 | 50 |
| `lab-sno` | 9 | 18 | 130 |
| `lab-3-nodes-ceph` | 13 | 26 | 220 |

Memory is `MemAvailable` in `/proc/meminfo`; swap never counts. Disk is the
free space of the filesystem under `/var/lib/libvirt/images`. Installer media
and published install images need about 4 GiB beyond the figures for
`lab-sno`, and a RHEL guest needs about 3 GiB beyond its declared disk while
it installs. Each OSD disk of `lab-3-nodes-ceph` beyond the first adds three
times `guest.osdDiskGiB`. Run one case at a time: the cases share the bridge
`virbr-lab`, the guest subnet and the service ports.

```sh
nproc
grep MemAvailable /proc/meminfo
df -h /var/lib/libvirt/images
```

## Prepare the host

Do this once for the build that you test.

1. Use an x86_64 Fedora or RHEL host with `/dev/kvm`, network egress and the
   [sudo policy](../specs/base/controller.md) that `controller check` reads.
   Rendering needs `helm` and `ip`.
2. Prepare the controller. Bootwright adds the host packages itself.

   ```sh
   bootwright controller install --dry-run
   bootwright controller install
   bootwright controller check
   ```

3. Add the media that the case names. The runbook gives the names. Each name
   must match what `values.yaml` and the render use.

   ```sh
   bootwright catalog artifact add --name rhel-9.8-x86_64-dvd.iso --from-file "$HOME/lab-media/rhel-9.8-x86_64-dvd.iso"
   bootwright catalog verify
   ```

4. Free the host ports that the managed services take: the artifact server
   (`host.ports.artifacts`), the proxy (`host.ports.proxy`), DNS and time.
   `apply` refuses a port that a foreign listener holds
   (`safety.foreign`).

## Render and start the context

Each runbook renders its case with the switches that it tests, validates the
result and starts the context from it.

```sh
bootwright validate --from-dir "$HOME/lab-renders/lab-rhel"
bootwright context init --name lab-rhel --from-dir "$HOME/lab-renders/lab-rhel"
bootwright context use --name lab-rhel
```

Set the Secrets that the render leaves for you with `secret set`, which reads
the value from an owner-only file, then generate the declared ones:

```sh
bootwright secret list
bootwright secret generate
```

`secret list` names each Secret that has no value. The runbook says which.

## Read back a drill

Read the state after every interruption, before the next command.

```sh
bootwright status
bootwright operation list
bootwright get --kind Machine --detailed
```

`status` names the unfinished operation and the next command. `operation show
--id <id>` lists the step outcomes of one operation. An outcome is `done`,
`unchanged`, `failed`, `blocked`, `waiting` or `unknown`
([output](../specs/cli/output.md)). A step that a Ctrl-C stopped reads
`unknown` or not `done`. The same `apply` observes it first and then
continues. The exit code of the interrupted command is 130.

To stop an apply without a Ctrl-C, find its process and send the signal to
that one process:

```sh
ps -eo pid,args
kill -9 "$APPLY_PID"
```

Take `APPLY_PID` from the line that shows this run's `bootwright apply`.
The record of the step it was running reads `unknown`, and
`safety.unknown-state` blocks work on that step until the next `apply` has
observed it ([apply](../specs/lifecycle/apply.md), `APPLY-S4`). A forced stop
can leave a worker running; the next `apply` proves that nothing of the old
attempt still works before it acts (`SAFETY-39`).

## Preserve the evidence

`context delete` removes the context's records and operations. Before it
runs, keep what the record needs, outside the repository:

```sh
EVIDENCE="$HOME/lab-evidence/lab-rhel-$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p -m 0700 "$EVIDENCE"
bootwright status -o json > "$EVIDENCE/status.json"
bootwright operation list --detailed -o json > "$EVIDENCE/operations.json"
bootwright operation show --id "$OPERATION" -o json > "$EVIDENCE/operation.json"
bootwright logs --operation "$OPERATION" > "$EVIDENCE/operation.log"
sha256sum "$EVIDENCE"/* > "$EVIDENCE/SHA256SUMS"
sha256sum -c "$EVIDENCE/SHA256SUMS"
```

Repeat the last four commands for each operation that the record needs.
`logs --raw --step <id>` keeps the retained output of one step's attempt.
The evidence names this host and its addresses: keep it private. Delete the
context only after the checksums verify.

## Destroy and clean up

Review the removal first. An installed libvirt guest is removed with its
disks, a `data-loss` effect that needs the acceptance id. Destroy powers a
running guest off itself when its removal needs that.

```sh
bootwright destroy --all --dry-run
bootwright destroy --all
bootwright status
```

Destroy keeps the context, its copies, its keyring and the catalog
(`DESTROY-39`). Delete the context once nothing is left to remove:

```sh
bootwright context delete --name lab-rhel --dry-run
bootwright context delete --name lab-rhel
```

`context delete` refuses while the context still records an object that it
owns (`destroy.in-use`). Media stay in the catalog for the next run.

Prove the host is clean. The preview of `controller uninstall` lists every
domain, network, pool, unit, container and firewall service that Bootwright
names or marks and that still exists. It changes nothing:

```sh
bootwright controller uninstall --dry-run
```

Run `controller uninstall` itself only when no later run needs the controller
prepared. It removes only what it added.

### When destroy cannot finish

- Read the refusal. `destroy.review-required` asks for a protected review file
  that a root administrator writes after checking the named object; its
  fields are in [destroy](../specs/lifecycle/destroy.md). `os.registration-unreachable`
  asks you to make the guest answer. `safety.unknown-state` asks for the next
  `apply` or a stop proof. Run the same `destroy` again after the fix.
- For an object that can no longer be reached, such as a guest whose
  registration cannot be removed, `forget` drops its records and removes
  nothing. It is attended only. List what may still exist first.

  ```sh
  bootwright forget --kind Machine --name rhel-01
  ```

- Remove a leftover by hand only after the confirmation that it belongs to
  this lab. List the libvirt objects, read the owner mark in the inactive XML
  (`https://bootwright.io/substrate/v1`) and match the context and the
  Machine:

  ```sh
  virsh --connect qemu:///system list --all
  virsh --connect qemu:///system net-list --all
  virsh --connect qemu:///system pool-list --all
  virsh --connect qemu:///system dumpxml --inactive -- "$DOMAIN"
  ```

  Remove one exact name at a time with `virsh`, `systemctl` or `podman`, and
  leave anything whose mark you cannot match. Save the status and the logs
  first. A controller that fails `controller uninstall --dry-run` still lists
  what is left.

## Record the result

Write down, privately: the build (`bootwright version`), the case and its
switches, every check and drill with its read-back, the operation ids, the
elapsed time of each phase, and the cleanup proof. Mark a run successful only
when every step for the selected switches passed from preparation to cleanup.
The owner decides whether the run is accepted.
