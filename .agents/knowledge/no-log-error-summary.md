# What a failed task under `no_log` prints, and what a `no_log` option masks

Observed 2026-09-30 with the pinned ansible-core 2.21.4, reproducing what X31
found. [The security rule](../../specs/security.md#logs-output-and-diagnostics)
owns what the adapter's output may carry; this page records why the adapter
prints through a callback of its own.

## A censored result keeps what the task raised

ansible-core replaces a hidden task's result with its `censored` notice but
keeps a fixed set of keys, `exception`, `warnings` and `deprecations` among
them (the `PRESERVE` set in ansible-core's ansible/_internal/_task.py), and
`ansible.builtin.default` prints those whole, before the censored body,
through `_handle_warnings_and_exception`:

```text
TASK [assert templating a value] ***********************************************
[ERROR]: Task failed: Action failed: secret is S3CRET-VALUE
Origin: .../play.yml:5:7
...
fatal: [localhost]: FAILED! => {"censored": "the output has been hidden due to the fact that 'no_log: true' was specified for this result", "changed": false}
```

The value printed the same way through a module's `fail_json` naming an
argument (`file (S3CRET-VALUE) is absent`), a lookup error (`Unable to access
the file 'S3CRET-VALUE'`), a template error (`object of type 'dict' has no
attribute 'S3CRET-VALUE'`), a `when` or `loop` expression error, an `until`
poll that ran out, a failure a `rescue` caught, a loop item's failure and a
module's own `warn()`. `ignore_errors` did not stop it; `failed_when: false`
did, because that result is `ok` and carries no exception.

The adapter's output therefore goes through `bootwright.core.censored`, which
`ansible/ansible.cfg` names: it prints what the default prints and skips those
keys for a censored result, so a hidden task that fails shows only its name
and the censored notice. Re-run `tests/unit/test_censored_output.py` when
moving beyond ansible-core 2.21. It checks that the callback's
`_handle_warnings_and_exception` override still governs censored results.

## An identical message prints once

ansible-core's `Display` prints a given `[ERROR]` or `[WARNING]` text once per
run and drops a later identical one. A playbook written as JSON gives its
errors an origin with no line, so two tasks raising the same text print it
once. A test that compares what each task printed gives each task a value of
its own, as the collection's `test_censored_output.py` does.

## A `no_log` option masks each of its values inside every result string

Observed 2026-11-03 with the pinned ansible-core 2.21.5 (B1079). An
`AnsibleModule` collects every leaf value of an option declared `no_log` into
its `no_log_values` set, and `exit_json` and `fail_json` pass the whole result
through `remove_values` (ansible/module_utils/common/parameters.py,
`_remove_values_conditions`). A result string equal to such a value becomes
`VALUE_SPECIFIED_IN_NO_LOG_PARAMETER`; a string merely containing it has each
occurrence replaced by `********`. Only `None` and Boolean members are kept.
So a short non-secret value carried inside a hidden option censors every
closed word that contains it: the `ceph_cluster` module's `material` carried
the retirement selector `tiebreaker`, and its refusals came back as
`********-foreign` and its evidence version as `ceph-********-evidence-v1`,
which the protocol plugin then refused to publish, so the playbook failed
with no named reason.

A module that carries a closed, non-secret selector inside a `no_log` option
discards that value from `module.no_log_values` once it has proved it one of
its closed set, as `ceph_cluster.SELECTORS` does; every other leaf stays
masked. `test_ceph_refusal_record.py` runs the real module entry point
through this masking.

The second case surfaced only after a real erase (2026-11-18, B1578): the
`physical_erase` module's `material` carries the removal's `originalAttempt`,
which the erase receipt repeats, so the receipt reached Go as
`VALUE_SPECIFIED_IN_NO_LOG_PARAMETER` and the destroy refused `physical erase
receipt has another removal attempt lineage`, while the receipt file on the
controller read correctly. `physical_erase.unmask_lineage` discards the
attempt and the apply operation once each matches its identifier's shape;
`test_physical_erase_run.py` polls through the real masking. A unit test that
calls a module's helpers directly never sees this. Phase 7 extended the boundary to the adapters tracked by
[B1089](../../specs/milestones/delivered.md#x1034--roles-name-reasons-and-go-renders-diagnostics).
