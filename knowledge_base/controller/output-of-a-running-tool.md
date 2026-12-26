# The log of a running step stays empty, or shows a secret

- **Rules:** CALLS-14, OUTPUT-32
- **Source:** seen in runs of the old code; the buffering tried with CPython
- **Code on main-v3:** `internal/runner/redact.go`, `internal/runner/output.go`

## Nothing appears until the step ends

With standard output on a pipe, CPython and most C programs keep about 4 to 8 KiB in a
buffer. Nothing leaves the program before the buffer is full or the program ends. That
is exactly the time in which an operator wants to read it.

- Start Python with `-u`. `PYTHONUNBUFFERED` has no effect together with `-I`, because
  `-I` ignores every `PYTHON*` variable. In a module, `print(..., flush=True)` does the
  same.
- The reading side must not wait for the next write before it stores what it has.
  Otherwise the last line of a hanging step stays invisible.
- Another tool needs a switch of its own, or `stdbuf -oL`. The reading side cannot
  repair a tool that keeps its output.

## A secret gets through the filter

Four cases that a simple search for the value misses:

- One write ends in the middle of the value and the next one goes on. Hold back the
  longest end of the text that can still be the beginning of a value.
- The value stands there in its JSON form, with `\"` or `\n`.
- One line of a value with several lines stands alone.
- A tool prints a trace with its local variables.

A value with fewer than 8 characters cannot be filtered: too much other text would turn
into stars. The filter is only the last net. The first one is that no secret enters an
argument, an environment variable or a message.
