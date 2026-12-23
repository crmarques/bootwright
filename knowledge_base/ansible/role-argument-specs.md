# A role entry point runs unchecked, or refuses a field that nobody sent

- **Source:** observed with the pinned ansible-core 2.21 in the roles of main

`meta/argument_specs.yml` of a role declares one entry per entry point.
ansible-core puts a `validate_argument_spec` task before an `include_role` that
finds one. The caller builds each request, so a mismatch shows only when the
role runs.

- **Include an entry point by its key.** `tasks_from: pre_boot` finds the
  `pre_boot` entry and validates. `tasks_from: pre_boot.yml` finds none and runs
  the same file without any check.
- **A default of the role satisfies `required`.** Defaults are task variables.
  So a required input must have no default, or a consumer that forgot it is
  never refused.
- **`required` proves presence, not content.** The validator accepts `''` for a
  required `str` and `[]` for a required `list`. An entry point that needs a
  value asserts it.
- **A type error prints the value.** The validation task has no `no_log`, so a
  `bool` that is given `secret-looking-value` prints it. Pass a credential as
  the path of its file, never as its bytes.
- **`ignore_errors` does not catch a refused validation.** The play stops. A
  `rescue` around the include catches it.
- **A new request field needs the metadata of the role.** A rehearsal of the
  worker or of a VM does not run this check. A field that only some operations
  bring to the role hides longest: one that `apply` read by another path reached
  the role first in a `destroy`. It then failed in
  `Validating arguments against arg spec`, after every other cleanup step. Test
  from producer to role that each optional request field is accepted by every
  entry point.

See also [extra-vars are templates](extra-vars-are-templates.md).
