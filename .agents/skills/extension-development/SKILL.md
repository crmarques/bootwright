---
name: extension-development
description: Add, change, review or move support for a product in Bootwright as an extension, such as a machine provider, hardware vendor, operating system, cluster, storage, managed service, Git server, GitOps engine or gate. Not for content that is installed on a target, which is an add-on.
---

# Extension development

Everything with a product name is an extension. The core does not change.

## Choose

1. Take the first row of [Adding product
   support](../../../specs/core/extensions.md#adding-product-support) that fits,
   and read what that section and the row name, nothing else. If none fits, stop
   and propose the interface. It needs a second product (INTERFACES-9).
2. For the interface file, see [how to read
   it](../../../specs/core/interfaces.md#reading-an-interface-file).
3. An extension brings no kind. What only its product has goes into the `config`
   of the native kind that it serves, or is a type of `StorageResource`.
4. Search the [knowledge base](../../../knowledge_base/README.md) for the
   product before you rely on how it behaves.

## Build, smallest first

1. Before any code, write the table of effects in its `specs/`: each effect, the
   documented tool of the vendor and the link (EXTENSIONS-24). It shows early
   where the vendor offers no way.
2. Write `extension.yaml` with its `words`, and for each interface an
   `implementation.yaml` with only the features that the product has. Mark each
   reference, login and shared thing in the `config` schema.
3. Write a fake of the product and `tests/conformance.yaml` (HARNESS-9,
   HARNESS-10). Make `observe` pass first: it judges every other operation.
4. State only the rights that an operation needs (PROTOCOL-12). Write one
   playbook or program per operation. With `extends`, write only the ones that
   differ.
5. Add an example of its input and read the needs that its plan gets. A missing
   one is a missing mark in the definition, never an order in code.
6. Copy the folder out of the repository. It must still pass (EXTENSIONS-16).

Different interfaces of one product can be separate tasks as soon as steps 1 and
2 stand. Two products are always separate tasks.

## Try to break it

- The product does not answer. `observe` says `unknown`, never `absent`.
- Another owner has a thing with the same name. Its native identity decides.
- `act` stops after the product accepted the request. The next run finds that
  work by the id of the `prepared` record and starts nothing twice.
- A Secret value stands in an error text, an argument or a record.
- Your code cannot observe a fact. Declare it in `confirmations`
  ([consent](../../../specs/lifecycle/consent.md)). Never guess it, and never ask
  for what the product can show.
- `act` meets its own half-made work with a new request. Declare
  `converges: true` only when it then reaches that request (APPLY-32).
- The input asks for a feature that the product lacks. The plan is refused
  before the first change.

For a Git server, add lost replies, widened rights, access across repositories,
rotation and [handover](../../../specs/lifecycle/handover.md).

## Move a product from `main`

One product per task. The specs here decide, not the old code. Before you write
the new code, record what the old one answers for the same input. Where the two
differ, name the rule that wants the difference, or stop and ask. Take only what
a rule here needs, and put what you learn into the knowledge base.

Report which evidence came from the fake and which from a live product.
