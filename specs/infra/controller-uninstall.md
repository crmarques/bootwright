# Controller uninstall

- **Area:** `controller` (rules `CONTROLLER-n`, codes `controller.uninstall-*`)
- **Owns:** What `controller uninstall` refuses, proves, removes and keeps
- **Related:** [controller](controller.md), [extensions](../core/extensions.md),
  [destroy](../lifecycle/destroy.md), [state](../lifecycle/state.md)

## Rules

### What stops it

- **CONTROLLER-27** If a context exists, or Bootwright cannot tell whether one
  exists, Bootwright MUST refuse `controller uninstall` (`destroy.in-use`,
  [destroy](../lifecycle/destroy.md)), except under CONTROLLER-46.
- **CONTROLLER-28** Bootwright MUST refuse `controller uninstall`
  (`destroy.in-use`) when the catalog holds an artifact, downloads of
  `controller prepare` included, or an add-on or extension that
  `controller install` did not add. It also refuses when sync registrations or
  hardware claims remain, or when a required check fails. It names each
  blocking context, artifact and package version with the command to review
  its removal, and names the affected store without repeating unverified
  names or file contents.
- **CONTROLLER-43** Before the plan and again after confirmation, under the
  controller lock and as root, Bootwright MUST prove that no object remains
  on the controller that the names or owner marks of this table identify. Any
  object refuses the uninstall by name (`controller.uninstall-blocked`), with
  the remedy to destroy the context that owns it or to remove it by hand.

  | Looked for | Proof of none |
  | --- | --- |
  | systemd units and unit files named `bootwright-*`, other than the two sync templates | `systemctl` answers. An empty unit-file listing may exit 1. |
  | podman containers named `bootwright-*` | `podman` answers or is not installed. |
  | `/etc/containers/systemd/bootwright-*.container`, `/etc/firewalld/services/bootwright-*.xml`, `/etc/NetworkManager/system-connections/bootwright-*.nmconnection`, `/etc/bootwright-routing` | No such file. A missing directory holds none. |
  | What an implementation can leave on a controller host | The operation `leftovers` of each version that a step here used (EXTENSIONS-17) lists nothing but empty folders (`empty: true`). |

- **CONTROLLER-61** The proof of CONTROLLER-43 MUST fail closed. A missing
  `systemctl`, another non-zero exit, no complete answer of an
  implementation, or output that is not a bounded list of names refuses with
  what could not be read. Bootwright makes the proof also when CONTROLLER-28
  refuses, so an added extension is asked before the operator deletes it. For
  a revoked one, EXTENSIONS-20 holds.

### What it removes and keeps

- **CONTROLLER-29** `controller uninstall` MUST remove, each whole: the sync
  timer template units, the Ansible runtime, the tool cache, every
  `SessionAccessPolicy`, the staging, the hosted root, the store, the log
  directory, the account `bootwright-call` and each empty folder that
  `leftovers` lists. Each of them that exists MUST pass its ownership proof. For
  a listed folder that is: its last name is `bootwright` or begins with
  `bootwright-`, root owns it, no group or other may write it, and it is no link
  and on the device of its parent.
  Otherwise Bootwright MUST refuse before any effect and name it
  (`controller.uninstall-blocked`).
- **CONTROLLER-30** `controller uninstall` MUST NOT remove the Bootwright
  executable, `/etc/bootwright`, a backup, or a host package that the package
  record does not name. A package that a step added stays: its record goes
  with the context that owns it.
- **CONTROLLER-31** When nothing of Bootwright is on the host, Bootwright MUST
  report "Nothing to do." for `controller uninstall`.
- **CONTROLLER-44** `controller uninstall` MUST remove each package of the
  package record whose entry the current `rpm` listing still shows unchanged,
  install time included, and that no other installed package requires. A
  package updated, installed again or removed since stays. The removal is one
  `dnf remove` of the set with `clean_requirements_on_remove` off.

  | Case | What happens |
  | --- | --- |
  | `rpm --erase --test` reports a requirement | `rpm --query --whatprovides` maps it to the package of the set that provides it. That package stays, and the test runs again until it passes. |
  | Output that cannot be read | Refuse (`controller.uninstall-blocked`). |
  | A record whose transaction did not finish | Refuse. The remedy is `controller install`, which repeats that transaction and completes the record. |

- **CONTROLLER-45** After the removal, Bootwright MUST read back that every
  removed package, unit and directory is absent and that no other package
  went. Anything else fails with `controller.uninstall-incomplete` and names
  what remains or what went. A failure before the store goes keeps the
  package record, so the same command continues.

### A store that this build cannot read

- **CONTROLLER-46** `controller uninstall --discard-unreadable` MUST be
  attended only. It MUST discard, as one `data-loss` effect bound to the
  acceptance id:

  | Discarded | When |
  | --- | --- |
  | Entry of the context store | No valid name or identity, or a context whose records are unreadable, disagree with the operation history or have another format ([STATE-83](../lifecycle/state.md)). |
  | Hardware claims | Always, also an unreadable claim ledger. |

- **CONTROLLER-62** The effect of CONTROLLER-46 MUST list each discarded
  context and claim and count the unnamed entries. Bootwright MUST refuse it
  with `safety.object-busy` while any process holds a lock of a discarded
  context, and keep every such lock until the store is gone. Every other
  refusal of CONTROLLER-27, CONTROLLER-28 and CONTROLLER-43 still holds: a
  context that this build can read still needs `context delete`.

Only destroying a context removes what it made on another host.

## Diagnostics

| Code | Class | When | What the operator does |
| --- | --- | --- | --- |
| `controller.uninstall-blocked` | refused | CONTROLLER-29, CONTROLLER-43, CONTROLLER-44, CONTROLLER-61 | Destroy the context that owns each named object, or remove it by hand. Repair a named directory's ownership. Run `bootwright controller install` to complete an interrupted package record. Then uninstall again. |
| `controller.uninstall-incomplete` | failed | CONTROLLER-45 | Review what is named and the latest `packages-*.output` in the log directory, reinstall a package that went by mistake, then uninstall again. |
