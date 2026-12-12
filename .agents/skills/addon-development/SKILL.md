---
name: addon-development
description: Design, implement or review Bootwright Addon packages and AddonBinding examples, including Helm, Kustomize, approval checks, Ansible observers and undo.
---

# Add-on development

Start from the [package](../../../specs/gitops/packages.md) and
[binding](../../../specs/gitops/bindings.md) contracts. Trace one real target
from its selector through the ordered steps and delivered capability.

- Classify each input as a first value seeded into Git or a continuing
  Bootwright input. Trace public outputs and private files separately.
  Identify the owner after hand-off and the consequence of changing a value.
- Use capabilities for required functionality and explicit ordering for
  sequencing. Check a missing same-target prerequisite with other targets
  still healthy. Include provider dependencies for steps needed before Git.
- Compare the descriptor and templates with their rendered resources.
  Check the [YAML layout](../../../specs/api/yaml.md) after rendering.
  Verify the source, project, destination, checks, approval owner and native
  readiness evidence. Render in an isolated copy to keep generated charts
  out of the example. Inspect [rendering lessons](../../knowledge/index.md)
  for operator-generated objects.
- For an external effect, pair the action with a read-only observer. Exercise
  interruption immediately before and after each write, including output
  persistence. Explain when retry is safe, what undo can remove and what
  survives. Use synthetic credentials in offline tests.
- Review [migration](../../../specs/gitops/git.md#a-new-package-version)
  across existing consumers, including edited overlays. Compare a fresh
  install and a recovered target. Record unverified vendor assumptions in
  the package documentation.

Run `python3 -I tests/test_contracts.py -v` for the example. For playbook
changes, check each entry point with
`ansible-playbook --syntax-check -i /dev/null <playbook>` and run
`ansible-lint --offline <package>/ansible` when available.
Distinguish fixture, render, syntax and live service evidence in the report.
