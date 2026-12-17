# A fix to a failed or unknown step does not need a destroy

Symptom: an `apply` leaves a step `failed` or `unknown`, the fix is in
`ansible/` or in the planner, and the operator destroys and rebuilds the whole
context (35 minutes for a Ceph fleet) because a moved digest looked like a
reason to retire.

Rule: rebuild, then run the same `apply` with the same command and scope.

- A started operation that ends unfinished continues its recorded plan with the
  same command and scope, under a new invocation id that names the original
  ([APPLY-4](../../specs/lifecycle/apply.md#continuation-and-replanning)). Done
  steps and their evidence stay.
- An `unknown` step is observed before anything is decided, and an observation
  that leaves it `failed` lets the same apply retry it and run its dependents
  ([APPLY-3](../../specs/lifecycle/apply.md#continuation-and-replanning), the
  [apply report](../../specs/lifecycle/apply.md#failure)).
- Planning changes do not change the saved plan. `operation replan --id <op>`
  compares a fresh plan, and replanning never changes a partial step's request,
  retries an unknown effect or reuses consent for a changed sensitive effect
  ([APPLY-6 and APPLY-7](../../specs/lifecycle/apply.md#continuation-and-replanning)).
- A continuation keeps the Secret versions it pinned, except for an access login
  that was rotated meanwhile: it then shows a `trust` effect naming both versions
  and presents the current one only under `--accept`, recording the rebind before
  the first effect
  ([APPLY-26](../../specs/lifecycle/apply.md#continuation-and-replanning),
  [SECRETS-71](../../specs/trust/secrets.md)).
- A request that overlaps an unfinished operation and is not its continuation
  refuses with `apply.replan-required`
  ([APPLY-5](../../specs/lifecycle/apply.md#continuation-and-replanning)).
- Destroy is for ownership. Use it only when the outcome and ownership are
  proved and the operator wants the resources gone.

One exception shapes how a fix must land. A step that wrote an attempt record
before it failed natively keeps refusing as a partial run. The Ceph bootstrap
refuses with `partial-cluster` when its attempt marker exists or daemons run
([`ceph_native_bootstrap.py`](../../ansible/collections/ansible_collections/bootwright/core/plugins/module_utils/ceph_native_bootstrap.py)),
and resumes only under the proof of
[CEPH-73](../../specs/base/ceph.md#interrupted-bootstrap). A fix for such a
step must therefore land before the run that needs it, or the step needs the
interrupted-bootstrap path, not a rebuild. An image pull is different: each
host preparation run makes up to three bounded attempts of its own, so a pull
fix continues after an exhausted journal (see
[the pull broker](ceph-image-pull-broker.md)).

Proposed commands that change a live context are run only when the operator asks.
