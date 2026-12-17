# A role entry point runs unvalidated, or refuses on a field nobody sent

A role's `meta/argument_specs.yml` declares one entry per entry point, and
ansible-core prepends a `validate_argument_spec` task to an `include_role` that
finds one. The Go side builds each request, so a mismatch shows only when the
role runs. Observed with the pinned ansible-core 2.21.

- **Include an entry point by its key.** `tasks_from: pre_boot` finds the
  `pre_boot` entry and validates. `tasks_from: pre_boot.yml` finds none and runs
  the same file unvalidated. The shipped playbooks use the key form
  (for example `tasks_from: apply`).
- **A role default satisfies `required`.** Defaults are task variables, so a
  required input must have no default or a consumer that forgot it is never
  refused.
- **`required` proves presence, not content.** The validator accepts `''` for a
  required `str` and `[]` for a required `list`. An entry point that needs a
  value asserts it.
- **A type error echoes the value.** The validation task carries no `no_log`, so
  a `bool` given `secret-looking-value` prints it. Pass a credential as the path
  of its material file, never as its bytes.
- **A refused validation is not `ignore_errors`-able.** The play stops. A
  `rescue` around the include catches it.
- **A new request field needs the role metadata.** A worker-level or VM rehearsal
  does not exercise this validation. A field that only some operations reach the
  role with hides longest, for example one read by apply through another path
  and first seen by the role in a destroy, which then failed in
  `Validating arguments against arg spec` after every other cleanup step. Send
  each optional request field to every entry point in a producer-to-role test.

## Extra-vars are trusted templates

`--extra-vars @file` is read with `trusted_as_template`, so every string in it is
rendered when read, argument validation included. An object
`{"__ansible_unsafe": s}` loads as the untrusted plain string `s`, which stays
verbatim through validation, `replace`, `join`, `include_role` variables and the
`vars` and `items` lookups. Mapping keys are never rendered.

The decoder treats any object holding `__ansible_unsafe`, `__ansible_vault` or
`__ansible_type` as that type, and a document that fails JSON decoding is read
again as YAML, where every string is trusted. So a request key spelled like one
of those three must refuse, and the match is exact: `__ansible`,
`__ansible_note` and `_ansible_unsafe` stay ordinary keys, so refusing every
`__ansible` prefix would strand a legitimate document. Go marks request strings
unsafe and reserves the three keys in
[`ansible/variables.go`](../../ansible/variables.go). Request strings are data
([architecture](../../specs/architecture.md)); test both runners' marked output
through `ansible-playbook`.
