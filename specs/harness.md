# Harness

- **Area:** `harness` (rules `HARNESS-n`)
- **Owns:** What keeps a person or a coding agent inside the intent: what to
  load, where a change goes, and the checks that fail when it leaves
- **Related:** [README](README.md), [index](index.md),
  [architecture](core/architecture.md), [extensions](core/extensions.md)

## Model

A change stays small when its author reads little, has one place to put it,
and gets a fast answer from a check. Prose asks; a check decides. So each
intent of the [entry file](README.md) has a check below.

### What to load

1. The entry file, always.
2. The one domain file that the [index](index.md) names for the task.
3. For a product: the `extension.yaml` and `README.md` of one extension, then
   one of its spec files.
4. For a field: the definition of that one kind.
5. The scenario file, only to write or change a test.
6. A note of the [knowledge base](../knowledge_base/README.md), only for a
   symptom that you see or a product that you work on.

Stop there. Follow a link only when the answer is not in the file. Do not
load a second domain to be sure. For one name, such as `PLAN-6`,
`apply.step-failed`, `owner mark` or `Machine.hardware`, the script `lookup`
prints only what defines it.

### Where a change goes

| The change | Goes to | The smallest check that can fail |
| --- | --- | --- |
| Holds a product name, a vendor field, a vendor command or a release number | `extensions/<name>/` | The suite of the interface, for this implementation |
| Is true for every product of a type | The core file or interface of that type | The suite with `fake`, with one refusal |
| Is needed by one product only, but looks generic | The extension. Move it to the core when a second product needs it (INTERFACES-9). | As in the first row |
| Adds or changes a field | The definition of that kind or `config` | `check-apis`, with one valid and one refused object |
| Changes what a step waits for | The definition or the flow that gives the need, never a list in code | `check-plan` against the recorded plans |
| Changes an interface or the protocol | Its file in `apis/core/interfaces/` | `check-apis`, then the suite with `fake` and with two unlike implementations |
| Changes an add-on | Its own folder | One binding: a missing requirement, the observer, the removal |
| Is a value of one environment | An input file | `validate --from-dir` |
| Is a fact about a product, a lesson or a reason | The [knowledge base](../knowledge_base/README.md), never a spec | None: say where the fact comes from |

If a core change needs a product word to be explained, it is in the wrong
place.

### Steps of a change

1. Name the rule that the change serves. If none does, change the spec first.
2. Write the test that fails: a scenario of that rule, at the narrowest
   level. For an implementation, start with the conformance suite.
3. Write the code in the one place that the table above gives.
4. Run `make focus`. The last task of a session runs `make verify`.

## Rules

### Size

- **HARNESS-1** A spec file MUST stay within its budget: 9 KB for the entry
  file, 6 KB for the index, 24 KB for any other. A larger file is split by
  topic, never by number of lines.
- **HARNESS-14** The entry file MUST explain the objective, the range of use,
  the main flow, the parts and the difference between an extension and an
  add-on, so that a person needs no other file to know what Bootwright is. It
  holds no rule but the `CORE` rules, and no detail that another file owns. The
  index MUST name every other core spec file, and
  `extensions/README.md` every spec file of an extension.
- **HARNESS-2** A rule MUST hold one obligation that one test can prove, in at
  most about 80 words. A longer procedure is a table that the rule names.
- **HARNESS-3** Each definition, rule and diagnostic MUST have one owner file.
  Another file links to it and does not repeat it.
- **HARNESS-4** A core spec file MUST explain itself with generic examples or
  with the fake products. An example with a real product goes to the spec of
  its extension.

### Checks

- **HARNESS-5** Each check of this table MUST fail the build, not warn.

  | Check | Fails when | Holds |
  | --- | --- | --- |
  | Product words | A core file has a word of any extension's `words`. | CORE-1, ARCHITECTURE-22 |
  | Imports | The core imports an extension, or an extension imports the core or another extension that `requires` does not name. | CORE-3, ARCHITECTURE-24 |
  | Protocol | A real call to an implementation gets more than its rights, or ends in another way than its rules say. Or the runner misses a fault that `fake` makes on purpose. Until the core has a runner, `check-protocol` brings a small one. Then the same cases run through that of the core. | PROTOCOL-12, PROTOCOL-16, EXTENSIONS-8 |
  | Core alone | The core does not build or pass its tests with `extensions/` absent. | EXTENSIONS-16 |
  | Loaded from outside | An extension packed from a temporary folder and added to a fresh catalog does not validate, plan and run with an unchanged binary. | EXTENSIONS-16 |
  | Conformance | An implementation fails the suite of its interface. | INTERFACES-10 |
  | Definitions | A field has no description, no change class or an unmarked reference; an interface or protocol file does not fit its flows, facts or codes; an extension clashes with another one, or names something that does not exist; or an example does not validate. | DEFINITIONS-4, INTERFACES-14, EXTENSIONS-3, EXTENSIONS-6 |
  | Go types | A type of the core accepts or refuses another document than its definition or interface file. | DEFINITIONS-9 |
  | Order | The definitions alone do not give exactly the recorded steps and direct needs of an example. | PLAN-22, PLAN-79, INTERFACES-11 |
  | Runbook | The [runbook](lifecycle/runbook.md) of an example lacks a step of its recorded plan, has one twice, uses a value that nothing before it gives, shows a value outside the start page, or differs from the one that the example keeps. | RUNBOOK-5, RUNBOOK-11, RUNBOOK-26, RUNBOOK-37 |
  | Specs | A file is over its budget or in no index, an ID is defined twice, a link or an ID leads nowhere, or a scenario proves no rule. | HARNESS-1, HARNESS-3, HARNESS-14 |
  | Knowledge | A note is in no index or over its budget, or names a rule, a decision or a file that does not exist. Or the specs, definitions or notes hold a name that this clone lists as private. | HARNESS-3, HARNESS-14 |
  | Vendor table | The spec of an extension names an effect without the vendor's tool and document, or has no such table. | EXTENSIONS-24, CORE-14 |
  | Evidence | A rule that changed has no test that names it. | HARNESS-7 |

- **HARNESS-15** Each check that reads files MUST have planted faults
  (`test-checks`). A fault counts as found only when the message names it: a
  check that fails for another reason has found nothing. `test-checks` also
  moves each extension with its definitions and specs to another folder, one
  at a time. Every check must still pass.
- **HARNESS-7** A changed or new rule MUST have a test that names it, unless
  the rule is marked `[hardware]`. Then the change names the live evidence
  that is missing.
- **HARNESS-16** Before the code of a product moves to this branch, the limits
  of PROTOCOL-12 MUST be proved on a real controller host, with the system that
  DEC-183 names and SELinux in enforcing mode: the cases of `check-protocol` as
  root and `bootwright-call`, one playbook over SSH, one client program that
  unpacks an image, one call with the right `root`, and one start by a service
  of the system. The knowledge base records the release, the result of each case
  and what the host needed. While one fails, no product moves.

### Fakes

- **HARNESS-8** The core tests MUST use the extension `fake` in `tests/fake`,
  which is packed like any other and never shipped. It starts with a network,
  which talks to an API with a program, and a clock, which serves `NTPServer` on
  a machine with playbooks. Each part of the core that calls another interface
  adds an implementation of it to `fake`: at the end one of every interface.
  Each can be told to fail, stop or answer `foreign`.
- **HARNESS-9** Each conformance suite MUST be a part of `sdk`, so that an
  extension in another repository runs the same suite. Its
  `tests/conformance.yaml` ([Conformance](api/kinds.md)) names per
  interface the input files, the object and the changes to try, and the
  command that starts the fake product. That command also says which fake
  machine stands for each group of `hosts` (PROTOCOL-15). An operation with
  the right `root` does not run in a suite: the result names it as not
  covered. Until `sdk` exists, `check-protocol` runs the cases of HARNESS-10
  for both runtimes, with an empty inventory (PROTOCOL-19).
- **HARNESS-10** Each suite MUST cover at least: create, repeat without
  change, a changed `live` field, a changed field that no step reads, a part
  that the declaration drops (DESTROY-5), a produced value that is lost
  (DATAFLOW-6), the rotation of one that fills a Secret (SECRETS-98), an
  interrupted `act`, a foreign object, no answer, removal, a wrong output, and
  a missing feature. With the feature `runbook` also: a program follows the
  instructions on an empty fake product, and `observe` then gives the same as
  after `act`; the same for a changed `live` field and for `undo`. For the thing of
  another owner, each page stops and changes nothing (RUNBOOK-43). A request with
  other values gives the same instructions (RUNBOOK-38). An instruction of work by
  hand is named as not covered.

### Agents

- **HARNESS-11** A task given to an agent MUST name one domain or one
  extension, the rule or scenario to satisfy, and the check that ends it. Work
  that needs two domains is two tasks, in the order core first.
- **HARNESS-12** An agent MUST NOT add an option, a fallback, a retry or a
  compatibility path that no rule asks for.
- **HARNESS-13** An agent that finds a missing or contradictory rule MUST stop
  and propose the rule. It never decides the behavior in code.
