# Lifecycle coherence audit 010

[Audit directory format](../README.md)

- [Claude Fable report: the apply and destroy flows of every component audited against the general rules the specs state, under the environment-ha template, with the dependency graph measured, every related unsolved backlog item evaluated, nine target designs and one plan](report-fable.md)
- [Audit 009 follow-up 001](../009-lifecycle-soundness/follow-up/001/report-opus.md): the audit 009 findings this plan does not carry, packed to run between its phases and inside its windows.

Claude Fable 5.2 assessed `b98fa0e18` on 2026-12-02, orchestrating Claude
Opus 5.5, Claude Sonnet 5.5 and Claude Haiku 5.5 agents and, for one final
arbitration, a Claude Fable 5.2 agent, each given an explicit model and
effort. Scope: everything `bootwright apply` and
`bootwright destroy` do at that commit, component by component (twenty
component groups over the 49 capability bindings), each read
against the 45 general rules the specs state; the same flows under a
complex input, the owner's environment-ha template, rendered with example
values only; the dependency graph the engine plans for every tracked example
and for the template, and the removal graph a destroy derives from it; and
every unsolved backlog item that touches these flows, each with its
recommended solution. Audit 009 read the flows for soundness; this audit
reads them for coherence across components, and its plan absorbs audit
009's program of 64 packages, which was never started.

The report records 307 verified findings (11 High,
97 Medium, 199 Low) in 91 root problems and
45 refuted candidates, a matrix of 900 cells (twenty
components against 45 checks), the measured dependency graph of
41 inputs, 8 findings reproduced by a test, the
evaluation of 274 unsolved backlog items in 36
clusters, nine target designs, a plan of 258 work packages in
nine phases and 101 decisions that only the owner can
take. It changes no product code, contract, specification or milestone
state, and authorizes no implementation or live run.

Reading order: section 1 for the answer to each part of the request, what
is strong, what must change first, the plan in brief and the first
decisions; section 9 for the plan and section 10 for the owner's decisions
in plain words; sections
3 to 7 for one part of the request each (the rules and their coherence;
every component's apply and destroy; the environment-ha template; the
dependency graph; the unsolved backlog); section 8 for the nine target
designs and how they fit together; section 2 for the measured baseline;
section 11 for the method and its limits; section 12 for the catalog of
every finding, with the package of the plan that resolves it; Appendix A
for the full matrix; Appendix B for the 45 checks; Appendix C for
one record per backlog item; Appendix D for the acceptance owed; Appendix E
for what future scope demands; Appendix F for the refuted candidates;
Appendix G for audit 009's program in this plan; Appendix H for the project's
open questions against the plan; Appendix I for the probes.

Rule readers extracted 760 rule statements and folded them into
45 checks; component readers answered every check for every
component, and an independent reading re-checked 563 of the
900 cells and changed 45. Four probes ran the
engine's own planner and removal path in throwaway tests in isolated
worktrees: they ran the planner on every tracked example and on both
renders of the template (41 of the 42 inputs gave a plan:
one tracked example, `multidc-platform`, is refused at compile by design,
and two inputs planned only after the probe worked around a defect the
report records), fed the engine wrong graphs, tried every partial plan and every
staged destroy floor, and walked the destroy entry gates; their sources are
in Appendix I. The lanes returned 507 findings; 65 repeated a
finding another lane had reported and were folded into it. Each of the
other 442 was re-read at the source by a verifier who had not
written it, and every
finding reported High, every Medium defect or risk and every refutation by
two:
78 were confirmed as written, 319 narrowed and
45 refuted; 133 severities were lowered and none raised.
Apart from the probes, every finding rests on reading code and specs: no
Bootwright command ran against a host.

Nine panels of three designers, two judges and an adversary produced the
target designs, and a further reading made them one design. Three planners,
two judges, a synthesis and a critic ordered the work. Three checks then
tested what the plan rested on: where a stored format moves, how each such
change is delivered, and the project's own open questions. The plan was
repaired with their results and read again by a critic; two more repairs
and readings followed, until the last reading listed nothing more to
repair. Independent reviewers then checked the written sections against the
verified data and the frozen tree, and 137 corrections were
applied. Main moved by two commits while the audit ran (`a08179481` and
`fdf808fca`, fixes of the Ceph manager stop on a physical host), which were
not audited; every citation refers to `b98fa0e18`.
