---
name: addon-development
description: Design, implement or review Bootwright Addon packages and AddonBinding examples, including Helm, Kustomize, Ansible steps, observers, approval checks, capabilities and undo. For a new way to manage a product, use extension-development.
---

# Add-on development

An add-on is content for a target that already works. Start from the
[package](../../../specs/gitops/packages.md) and the
[binding](../../../specs/gitops/bindings.md), and for an `ansible` step from the
[playbooks](../../../specs/gitops/playbooks.md). Follow one real target from its
selector through the steps to the capability that it gets.

- **Inputs.** Follow each one to every reader, after overrides. A plain value can
  seed a Git step and stay live for a playbook. Check typed outputs, matching
  parts of a Secret, and what a rendered file makes public.
- **Order.** Ask for a function with a capability, and order steps explicitly.
  Take away a prerequisite on one target while the others stay healthy. Include
  what must exist before Git does.
- **Delivery.** If the package allows direct delivery, test both ways and the
  transfer: rights, rendered identities and readiness.
- **Rendering.** Compare the descriptor and the templates with what they render,
  in the [YAML layout](../../../specs/api/yaml.md). Render in a copy, so that no
  generated chart gets into the tree. Look up the operator in the
  [knowledge base](../../../knowledge_base/README.md): it may change its own
  objects.
- **External effects.** Pair each action with an observer that only reads. Stop
  the run just before and just after each write, and before its output is stored.
  Say when a repetition is safe, what undo removes and what stays.
- **A new version.** Check it against existing consumers with edited files
  ([a new package version](../../../specs/gitops/git.md#a-new-package-version)).
  Compare a fresh install with a recovered target.

Check each playbook with
`ansible-playbook --syntax-check -i /dev/null <playbook>`, and with
`ansible-lint --offline` when it is there. Use synthetic credentials.

Keep apart in the report what a fixture, a render, a syntax check and a live
service proved. Write assumptions about the vendor into the README of the
package.
