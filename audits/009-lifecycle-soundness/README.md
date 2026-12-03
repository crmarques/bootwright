# Lifecycle soundness audit 009

[Audit directory format](../README.md)

- [Claude Fable report: the apply and destroy flows, the specifications that own them and the state history and revision structure audited for soundness, coherence, operator experience and engineering practice, with seven target designs and a plan](report-fable.md)
- [Follow-up 001, Claude Opus, 2026-12-02. Each finding's place in audit 010's plan, and a pack of three phases, window additions and package additions for what audit 010 does not carry.](follow-up/001/report-opus.md)

Claude Fable 5.2 assessed `c35280a67` on 2026-11-30, orchestrating Claude
Opus 5.5 and Claude Sonnet 5.5 agents, each given an explicit model and
effort. Scope: everything `bootwright apply` and `bootwright destroy` do at
that commit, read for soundness and coherence where audit 006 read for
failure points; the durable state behind them (operation records and their
links, the apply invocation ledger, input revisions and their selection
history, mutation evidence, the context store); the specifications that own
them; the operator's side (flags, output, JSON, status, history, logs and the
guide); the capabilities, read for the contract of each step and its
inverse; and the engineering around them (packages, tests, concurrency,
security, builds and versions), with a comparison against the tools of the
field.

The report records 333 verified findings (5 High, 112 Medium, 216 Low) and 2
refuted candidates, a measured baseline, fourteen findings reproduced by a
test, seven target designs, a plan of 64 work packages in six phases and 34
decisions that only the owner can take. It changes no product code, contract,
specification or milestone state, and authorizes no implementation or live
run.

Reading order: section 1 for the verdict, what to keep, what to change and
the ten actions that matter most; section 9 for the plan and section 10 for
the owner's decisions in plain words; sections 3 to 7 for one part of the
request each (the state, history and revision structure; the apply and
destroy flow; the specifications; the operator's experience; architecture
and engineering practice); section 8 for the seven target designs; section 2
for the measured baseline; section 11 for the method and its limits; section
12 for the catalog of every finding, with the package of the plan that
resolves it; Appendix A for each finding's record; Appendix B for the
working tables of the lanes; Appendix C for the lane summaries; Appendix D
for the probes.

Fifty-four lanes read the frozen tree and returned 432 findings. Every
finding was re-read at the source by a verifier who had not written it, and
every finding reported High by two: 89 were confirmed as written, 341
narrowed and 2 refuted; of 53 reported High, 8 stood at High, which are 5
after duplicates were merged. The title of each narrowed finding was
rewritten to what the verifiers established. After the owner allowed
commands that gather information, fourteen findings (thirteen defects and
one design weakness) were each given a throwaway test of the production code
in an isolated worktree, and all fourteen reproduced; the tests were deleted
and their sources are in Appendix D. Apart from those probes and one run of the reconciliation and
workspace test suites, every finding rests on reading code and specs: no
Bootwright command ran against a host.

Seven panels of three designers and two judges produced the target designs.
Three planners, two judges and a critic ordered the work, and the
orchestrator merged the 98 slices of the panels into the program of section
9. Three independent reviewers then checked the hand-written sections
against the verified data and the frozen tree, and their 114 corrections
were applied. Main moved by one commit while the audit ran (`0cd6df92f`, a
fix in the managed OS role), which was not audited; every citation refers to
`c35280a67`.
