# Harness

- **Area:** `harness` (rules `HARNESS-n`; no codes of its own)
- **Owns:** How a person or a coding agent changes this repository: what to read, where
  a change goes, which checks exist
- **Related:** [README](README.md), [index](index.md),
  [architecture](core/architecture.md), [extensions](core/extensions.md)

## Model

A change stays small when its author reads little, has one place to put it, and gets a
fast answer from a check.

### What to read

1. The [entry file](README.md), always.
2. The one row of the [index](index.md) for the task.
3. For a product: `README.md` and `implementation.yaml` of its extension, then its spec.
4. For a field: the definition of that one kind.
5. For a symptom or the behavior of a product: a note of the
   [knowledge base](../knowledge_base/README.md).

Stop there. Follow a link only when the answer is not in the file.

### Where a change goes

| The change | Goes to | The smallest check |
| --- | --- | --- |
| Holds a product name, a field, a command or a release of a vendor | `extensions/<name>/` or `addons/<name>/` | `python3 -I scripts/test-python.py extensions/<name>` |
| Is true for every product of a type | The core package or the interface of that type | `./scripts/go test ./internal/<package>` |
| Is needed by one product, but looks generic | The extension. It moves to the core when a second product needs it. | As in the first row |
| Adds or changes a field | The definition of the kind, or `config` of the implementation | `./scripts/go test ./internal/definition`, then `validate` of an example |
| Changes what waits for what | The mark on the field, or the table in [build](lifecycle/build.md#order) | `./scripts/go test ./internal/plan` |
| Is a value of one environment | An input file | `bootwright validate --repository <path>` |
| Is a fact about a product, a lesson or a reason | The [knowledge base](../knowledge_base/README.md), never a spec | `make specs` |

If a change of the core needs a product word to be explained, it is in the wrong place.

### The checks

| Command | Fails when |
| --- | --- |
| `make fmt vet lint` | The Go code has another layout, or `go vet` or `staticcheck` finds something |
| `make test` | A Go test fails. The tests load every definition, extension and add-on of the build. |
| `make python` | A test of `runtime/`, an extension or an add-on fails |
| `make specs` | In specs, notes or guides: a file is too large or in no index, an ID or code is defined twice or not at all, a link leads nowhere, or the core holds a product word |
| `make examples` | An example does not pass `validate` |
| `make check` | One of the above fails. This is the gate of every landing. |
| `make race` | A Go test finds a data race. It runs once on the landed branch. |

`make coverage` lists the rules that no test names. It never fails.

### Steps of a change

1. Name the rule that the change serves. If there is none, change the spec first.
2. Write the test that fails, as close to the code as possible. It names the rule in a
   comment: `Proves: BUILD-6`.
3. Write the code in the one place of the table above.
4. Run the smallest check, then `make -j check`.

## Rules

### Specs

- **HARNESS-1** A spec file MUST be at most 16 KB, the entry file 9 KB and the index
  6 KB. A larger one is split by topic.
- **HARNESS-2** A rule MUST hold one obligation that one test can prove, in about 60
  words. A longer list is a table inside the rule.
- **HARNESS-3** Each rule, code and field MUST have one owner file. Others link to it
  and do not repeat it.
- **HARNESS-14** The entry file MUST be enough to know what Bootwright is. The index
  names every other core file, and the README of `specs/extensions/` and of
  `specs/addons/` every file below it.
- **HARNESS-4** A core file MUST explain itself with made-up products, such as
  `demo-store`.

### Tests

- **HARNESS-7** A new or changed rule MUST have a test that names it. For a rule with
  `[hardware]`, the README of the extension lists what is missing under "Not proved
  yet".
- **HARNESS-8** Tests of the core MUST use a made-up extension in their test data, never
  a shipped one. Each of its operations can be told to fail, to hang, to be killed and
  to give each answer of `read`.
- **HARNESS-17** Tests of an extension MUST run against a fake of its product that keeps
  a state and answers like the real one. At least these cases are covered: build, build
  again after a stop at each effect, a thing of others, no answer, removal, and removal
  of what is gone.

### Changes

- **HARNESS-11** A task for an agent MUST name one part of the core or one extension,
  the rules, and the check that ends it.
- **HARNESS-12** Nobody adds an option, a fallback, a retry or a form for older versions
  that no rule asks for.
- **HARNESS-13** When a rule is missing or two contradict each other, stop and propose
  the rule. Never decide the behavior in code.
