---
name: milestones-and-knowledge
description: Record Bootwright delivery state and lessons, such as adding, moving, splitting or closing a milestone item, writing a delivered record or decision, adding a Not yet met line, or adding or retiring a knowledge page.
---

# Milestones And Knowledge

Use [code-implementation](../code-implementation/SKILL.md) for the commit.
[Milestones](../../../specs/milestones.md) owns status, scope rules and
[identifiers](../../../specs/milestones.md#identifiers); the
[knowledge index](../../knowledge/index.md) owns its conventions in its closing
paragraphs. Recording is a tracked edit: in a review-only task, report the
proposed record instead of writing it.

## Read narrowly

Read the Status table, the item's row and its `### B<n>` section. Search
`specs/milestones/delivered.md` and `specs/milestones/backlog.md` by ID; never
read them whole.

## Items

- Number, place, move, split, drop and complete items as the identifiers and
  scope rules say, and fill every column the Items table header names.
- Before moving, splitting or closing an item, search specs for every link to
  it. Check that each Not yet met paragraph names an outcome the item still
  owns; re-point, re-scope or delete the paragraph with the item change.
- Item detail holds the bounded outcome, a link to the owning spec section,
  exit evidence and any deferral reason. Never restate a spec rule in an item.
- When an item moves to `awaiting operator acceptance`, end its section with
  the `**Live acceptance:**` line of the
  [acceptance track](../../../docs/acceptance.md#acceptance-track): environment,
  batch and origin, the phase whose package delivered it. `make acceptance-report`
  counts it.

## Not yet met

A spec paragraph in the exact form the
[conventions](../../../specs/index.md#conventions) give, linking one open item and ending at its link.
It states what code does not yet do. It never links a delivered record and
never holds acceptance or baseline state; those belong on the milestone page.
The linked item's outcome is the paragraph's unmet rule.
Delete the paragraph, or re-scope it to the part still undone, in the commit that
moves its item to `awaiting operator acceptance`: the item's in-tree code is
delivered, and the operator residue stays on the item. `make docs-check` fails
a paragraph whose item is `completed` or awaiting acceptance.
When an item's outcome makes a present-tense rule of its linked spec section
false, add the paragraph to that section in the commit that opens the item. The
item's section links that spec section, and `make docs-check` holds that link
for each paragraph.

## Decisions and delivered records

- A decision is appended only when the owner decides; a clause a session takes
  is marked as pending the owner's review. A program authorization lists the
  slice ids it covers.
- An entry holds the status token and date, the owner's quoted words, the
  decision in one or two sentences, the reason, the alternatives rejected, the
  owning spec anchors, the slice ids it authorizes, and the entries it
  supersedes or that supersede it. It restates no spec rule and records no
  delivery evidence; those go to the owning spec and to `delivered.md`.
- An entry's text is never rewritten. A later decision's effect on it is one
  appended pointer line in the earlier entry, `Superseded in part: (n) by
  D<m>` or `Revised by D<m>`, linking that entry, and the Open session clauses
  line names the clauses that still stand.
- A delivered record names the slice, items, commits, gates with results,
  the finding-to-item map of an audit it remediates and any limitation; it
  links the spec clause instead of restating the rule, and holds no test
  inventory or narrative of how the work went. Records are dated: the
  cited-test check does not read them, so a test named there keeps the name it
  had when the slice was delivered.

## Knowledge pages

One page per durable lesson, as the knowledge index's closing paragraphs say:
the observation, the decision it informs, the applicable implementation or
version, links to code and evidence, and a link to the owning spec. Index it by
searchable symptom, symbol or error text. Retire a page when its basis changes.

## Check

`make docs-check` holds milestone structure, Not yet met links and index links.
