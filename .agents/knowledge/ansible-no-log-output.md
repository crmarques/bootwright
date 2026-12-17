# A secret or an empty result appears where `no_log` should hide or inform

[Outside text and secrets](../../specs/cli/output.md#outside-text-and-secrets)
owns what adapter output may carry. These ansible-core facts decide how the
collection meets it.

## A hidden task still prints what it raised

ansible-core replaces a `no_log` task's result with a censored notice but keeps
a fixed key set (`exception`, `warnings`, `deprecations`), and the default
callback prints those whole before the notice. A secret therefore escaped
through `fail_json` naming an argument, a lookup error (`Unable to access the
file '<value>'`), a template error, a `when` or `loop` error, an exhausted
`until` poll, a rescued failure, a loop item's failure and a module's `warn()`.
`ignore_errors` did not stop it; `failed_when: false` did, because that result
is `ok` and carries no exception. `ansible.cfg` therefore names
`stdout_callback = bootwright.core.censored`
([`censored.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/callback/censored.py)),
which skips those keys for a censored result. Re-check that its override still
governs censored results whenever ansible-core moves.

An identical `[ERROR]` or `[WARNING]` text prints once per run, so a test that
compares what each task printed gives each task a value of its own.

## A `no_log` option masks every occurrence of each of its values

`AnsibleModule` puts every leaf of a `no_log` option into `no_log_values`, and
`exit_json` and `fail_json` pass the whole result through `remove_values`. A
string equal to such a value becomes `VALUE_SPECIFIED_IN_NO_LOG_PARAMETER`; a
string merely containing it has each occurrence replaced by `********`. A short
non-secret selector carried inside a hidden option censors every closed word
that contains it, so a refusal can come back as `********-foreign` and the
protocol plugin then refuses to publish it, with no named reason.

A module that carries a closed, non-secret selector inside a `no_log` option
discards that value from `module.no_log_values` once it has proved it one of its
closed set. Every other leaf stays masked. A unit test that calls a module's
helpers directly never sees this; run the real module entry point.

## A looped, hidden, failure-suppressing task

A looped task with `no_log: true` prints `(censored due to no_log)` per item,
yet `register` keeps `item`, `stdout` and the rest. That is what lets a poll over
many machines match each result to its machine by the returned `item` instead
of by position. With `failed_when: false`, ansible-core reports a refused item
as `ok`, `failed: false`, with `failed_when_suppressed_exception` and `msg`, so
`result.failed` is not the refusal signal. Decide on the reported state: a
missing, empty or unexpected `power` is `unknown`
([`machine_power_protocol.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/action/machine_power_protocol.py),
`observed`). A result flagged `failed` or `unreachable` still refuses.

See also [retries and timeouts](ansible-retries-and-timeouts.md).
