# Ansible renders the strings of an `--extra-vars` file as templates

- **Rules:** PROTOCOL-2
- **Source:** observed with the pinned ansible-core 2.21
- **Code on main:** `ansible/variables.go`

`--extra-vars @file` is read with `trusted_as_template`. So every string in the
file is rendered when it is read, argument validation included. Text from an
input file or from a product then runs as a Jinja template.

## Mark a string as data

An object `{"__ansible_unsafe": s}` loads as the untrusted plain string `s`. It
stays as it is through argument validation, `replace`, `join`, the variables of
`include_role`, and the `vars` and `items` lookups. Mapping keys are never
rendered.

## Three keys that a request must not hold

The decoder treats any object that holds `__ansible_unsafe`, `__ansible_vault`
or `__ansible_type` as that type. A document that fails to decode as JSON is
read again as YAML, where every string is trusted. So a request key that is
spelled like one of those three must be refused.

The match is exact. `__ansible`, `__ansible_note` and `_ansible_unsafe` stay
ordinary keys, so to refuse every `__ansible` prefix would strand a valid
document.

Main marks every request string as unsafe and reserves the three keys. Test the
marked output through `ansible-playbook` itself.
