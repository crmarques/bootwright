# A running step's output file stays empty until the step ends

Symptom: `apply` sits on one `[RUNNING]` row for minutes, and following the
step's retained `attempt-NNNNNN.output` shows nothing. Finished steps hold
their whole Ansible transcript, so the plumbing works; only a run still in
flight is invisible, which is when an operator wants to read it
([OUTPUT-34](../../specs/cli/output.md#retained-output)).

Cause: ansible-core's `display.py` writes the callback line without flushing,
leaving a comment that the final flush happens at shutdown. With standard output
on a pipe, CPython block-buffers about eight kilobytes, so nothing leaves the
child until it fills a buffer or exits. A Go-side buffer that publishes only
when it fills adds a second delay of the same size.

Rule: launch the interpreter with `-u`
([`process_linux_amd64.go`](../../internal/adapterprotocol/process_linux_amd64.go),
`compose`). `PYTHONUNBUFFERED` cannot stand in, because the same command line
passes `-I`, which implies `-E` and ignores every `PYTHON*` variable. A line
printed before a sleep appears at once under `-u -I` and not at all under `-I`,
with or without the variable. The argument test in
[`run_linux_amd64_test.go`](../../internal/adapterprotocol/run_linux_amd64_test.go)
asserts `-u`, `-I` and `-B`. Do not drop `-u` as a stylistic flag.

A writer on the Go side must also publish what it holds without waiting for the
next write. A batching writer whose only trigger is another write leaves a wedged
step's last line buffered; give it a short timer, and stop the timer when the
output closes. Any future adapter that is not Python needs its own equivalent,
since this side cannot compensate for a tool that withholds output until it
exits.

The log root is private to root, so reading a live step takes the log command or
an elevated tail. Live progress never relays this output
([OUTPUT-32](../../specs/cli/output.md#text-output-of-a-lifecycle-command)).
