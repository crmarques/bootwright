---
name: addon-development
description: Design, implement or review Bootwright Addon packages and AddonBinding examples, including Helm, Kustomize, approval checks, Ansible observers and undo.
---

# Add-on development

Start from the [package](../../../specs/gitops/packages.md) and
[binding](../../../specs/gitops/bindings.md) contracts. Trace one real target
from its selector through the ordered steps and delivered capability.

- Trace each input per consumer after overrides. A plain value can seed a
  Git step and remain live for a playbook. Verify unique typed outputs,
  matching Secret parts and public rendering boundaries. Check the owner
  and recovery path for each external dependency.
- For a package that allows direct delivery, test both placements and a
  transfer. Compare grants, rendered identities and readiness checks.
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

## Adding a managed Git service

Follow the [managed service contract](../../../specs/gitops/git.md#the-server).

1. Supply one `gitServer` run. Keep enrollment separate so the service
   can start before the management account exists.
2. Implement the [adapter interfaces](../../../addons/gitserver/contract.go).
   Use scoped custody for one-time responses. Keep approvals, Git transport
   and recovery in the controller.
3. Register the reviewed package name, version and factory in the
   [registry](../../../addons/gitserver/registry/registry.go). Keep native
   driver imports out of the [catalog](../../../addons/servers.go).
   Run `./scripts/go test ./addons/gitserver/registry ./internal/architecture`
   to check factory coverage, digest substitution and package boundaries.
4. Run the [planner tests](../../../internal/plan/plan_test.go). Exercise
   lost replies, namespace and repository substitution, widened grants,
   cross-repository denial, rotation and independent handover. Record
   native API qualification separately from fixture evidence.
