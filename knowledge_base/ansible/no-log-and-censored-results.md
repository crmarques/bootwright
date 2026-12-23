# `no_log` prints a secret, or hides a word that is no secret

- **Rules:** OUTPUT-47, OUTPUT-49, SECRETS-1
- **Source:** observed with the pinned ansible-core 2.21 in the collection of
  main
- **Code on main:**
  `ansible/collections/ansible_collections/bootwright/core/plugins/callback/censored.py`,
  `.../plugins/action/machine_power_protocol.py`

## A hidden task still prints what it raised

ansible-core replaces the result of a `no_log` task with a censored notice. It
keeps a fixed set of keys (`exception`, `warnings`, `deprecations`), and the
default callback prints those whole before the notice. A secret escaped this
way through:

- `fail_json` that names an argument;
- a lookup error (`Unable to access the file '<value>'`);
- a template error, or an error of `when` or `loop`;
- an exhausted `until` poll, a rescued failure, the failure of a loop item;
- the `warn()` of a module.

`ignore_errors` does not stop it. `failed_when: false` does, because that
result is `ok` and carries no exception.

What main does: `ansible.cfg` names its own `stdout_callback`, which skips
those keys for a censored result. Check on every new ansible-core that this
override still governs censored results.

An identical `[ERROR]` or `[WARNING]` text prints once per run. So a test that
compares what each task printed gives each task a value of its own.

## A `no_log` option masks every occurrence of each of its values

`AnsibleModule` puts every leaf of a `no_log` option into `no_log_values`.
`exit_json` and `fail_json` pass the whole result through `remove_values`:

- a string equal to such a value becomes `VALUE_SPECIFIED_IN_NO_LOG_PARAMETER`;
- a string that only contains it has each occurrence replaced by `********`.

So a short, non-secret selector inside a hidden option censors every closed
word that contains it. A refusal can come back as `********-foreign`. The
plugin that publishes the result then refused it, with no named reason.

What to do: a module that carries a closed, non-secret selector inside a
`no_log` option removes that value from `module.no_log_values`, after it proved
that the value is one of its closed set. Every other leaf stays masked. A unit
test that calls the helpers of a module never sees this. Run the real entry
point of the module.

## A looped, hidden task that suppresses its failure

A looped task with `no_log: true` prints `(censored due to no_log)` per item,
but `register` still keeps `item`, `stdout` and the rest. So a poll over many
machines can match each result to its machine by the returned `item`, not by
position.

With `failed_when: false`, ansible-core reports a refused item as `ok` and
`failed: false`, with `failed_when_suppressed_exception` and `msg`. So
`result.failed` is not the sign of a refusal. Decide on the reported state: a
missing, empty or unexpected `power` is `unknown`. A result that is `failed` or
`unreachable` still refuses.

See also [retries and timeouts](retries-and-timeouts.md).
