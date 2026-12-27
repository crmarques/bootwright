---
name: addon-development
description: Design, implement or review Bootwright add-ons and bindings, including Helm, Kustomize, program steps, approval of operators, ready checks and capabilities. For a new way to manage a product, use extension-development.
---

# Add-on development

An add-on is content for a target that already works. Start from
[add-ons](../../../specs/gitops/addons.md) and
[bindings](../../../specs/gitops/bindings.md). Follow one real target from its
selector through the steps to the capability that it gets.

- **Inputs.** Follow each one to its reader, after overrides. What a rendered file
  holds is public: it goes to Git.
- **Order.** Ask for a function with a capability, never for an add-on by its name.
- **Rendering.** Write a case with values and the wanted objects into
  `tests/render.yaml` of the add-on, also for values that must be refused. The tests of
  `internal/addon` render each one. Look up the operator in the
  [knowledge base](../../../knowledge_base/README.md): it may change its own objects.
- **Ready.** A check proves the function, not that an object exists. An operator can
  report success before its API answers.
- **Programs.** Each one reads before it writes and can run again. Stop it just before
  and just after each write.
- **Hand-over.** The engine renders the same text from Git. No hooks, no Secret, no
  random value in a template.

Use synthetic credentials. Say in the README under "Not proved yet" what only a render
or a fake has shown.
