# A bootstrap daemon shows up as an unmanaged service nobody applied

`ceph orch ls` describes discovered daemons even when the specification store
has no entry for their service. cephadm synthesizes an unmanaged ServiceSpec
for the bootstrap monitor and manager. `ceph orch ls --export` includes those
descriptions beside stored intent. Comparing every exported value with the
desired document conflates the two.

The full description keeps status metadata that export drops, such as the
creation time of a stored specification. Neither an absent timestamp nor the
unmanaged flag alone proves ownership. Combine the exact inferred shape with
the bootstrap ownership proof, daemon proof and transport proof
([CEPH-73 to CEPH-74](../../specs/base/ceph.md#interrupted-bootstrap)).

How to test it:

- Make the fake orchestrator independent of submitted input. A fixture that
  starts empty and echoes the applied input cannot show the inferred entries.
- Carry bootstrap and enrollment state into service reconciliation with both
  inferred entries present, then run normal apply, a lost response and an
  unchanged continuation.
- Refuse a stored lookalike, foreign entries, malformed metadata and drift of a
  completed service. Never erase specifications or write an ownership marker to
  make a fixture pass.

An automation fix may continue the same owned partial operation, but it does
not authorize restarting an attempted bootstrap or ignoring a contradictory
native read. See [continuation after a fix](continuation-after-a-fix.md).
