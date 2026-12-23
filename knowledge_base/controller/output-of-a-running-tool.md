# The output file of a running step stays empty until the step ends

- **Rules:** OUTPUT-34, PROTOCOL-9
- **Source:** seen in runs of main; the cause read in `display.py` of
  ansible-core
- **Code on main:** `internal/adapterprotocol/process_linux_amd64.go`

Symptom: `apply` sits on one `[RUNNING]` row for minutes, and the retained
output of the step shows nothing. Finished steps hold their whole Ansible
transcript, so the capture works. Only a run in flight is invisible, which is
when an operator wants to read it.

Cause: `display.py` of ansible-core writes the callback line without a flush; a
comment there says that the last flush happens at shutdown. With standard
output on a pipe, CPython holds about 8 KiB in its block buffer. So nothing
leaves the child until the buffer is full or the child exits. A writer on the
reading side that publishes only when its own buffer is full adds a second
delay of the same size.

What to do:

- Start the interpreter with `-u`. It is no style flag.
- `PYTHONUNBUFFERED` cannot stand in when the command line has `-I`: `-I`
  implies `-E`, which ignores every `PYTHON*` variable, `PYTHONPATH` too. A line
  printed before a sleep appears at once under `-u -I`, and not at all under
  `-I`, with or without the variable.
- The reading side also publishes what it holds without waiting for the next
  write. A batching writer whose only trigger is another write keeps the last
  line of a stuck step. Give it a short timer, and stop the timer when the
  output closes.
- A tool that is not Python needs its own equivalent. The reading side cannot
  make up for a tool that keeps its output until it exits.
