---
name: extension-development
description: Add, change or review support for a product in Bootwright as an extension, such as a machine provider, operating system, cluster, storage, Git server or GitOps engine. Not for content that is installed on a target, which is an add-on.
---

# Extension development

Everything with a product name is an extension. The core does not change.

## Build, smallest first

1. Read [calls](../../../specs/core/calls.md), the file of the interface in
   `apis/core/interfaces/`, and [the runtime](../../../runtime/README.md). Search the
   [knowledge base](../../../knowledge_base/README.md) for the product.
2. Write its spec: what it makes, in which order, what proves it, what each error
   means. Name the documented tool or API of the vendor for each effect (CALLS-6).
3. Write `extension.yaml`, and `implementation.yaml` for each interface: the schema of
   `config`, `tools`, `produces`, `keeps`, `reads`, limits.
4. Write a fake of the product in `tests/`. Make `read` pass first: it judges every
   other operation.
5. Write `main.py`, one function per operation. Pure parts, such as the text of a
   configuration file, are functions of their own with tests of their output.
6. Use it in an example. A missing order is a missing mark in a definition, never a
   special case in code.

## Try to break it

- The product does not answer. `read` says `unknown`, never `absent`.
- Another owner has a thing with the same name.
- The process is killed right after the product accepted a request. The next `apply`
  ends well and nothing exists twice.
- A Secret value stands in an error text, an argument, an event or the log.
- The answer of the product is empty, cut or in another form than the documents say.

## Move code from an older line

The specs here decide, not the old code. Take only what a rule needs, and keep what a
real run taught. Put what you learn into the knowledge base. Report which evidence came
from a fake and which from a live product.
