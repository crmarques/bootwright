# The live progress area grows lines, overwrites the transcript or leaves a stale row

[Live progress (OUTPUT-32)](../../specs/cli/output.md#text-output-of-a-lifecycle-command)
is drawn by [`progress.go`](../../internal/cli/progress.go) and
[`progress_frame.go`](../../internal/cli/progress_frame.go). The live area sits
below a saved transcript cursor, and each failure below is one physical-line
miscount.

| Symptom | Cause | Rule |
| --- | --- | --- |
| One identical `[RUNNING]` row printed per second, each cut at the terminal width | A redrawn row is its text after a carriage return. A row wider than the window has already wrapped, so the next refresh starts on the second physical line and leaves one more copy of the first. | Bound every row to the width. `line` reserves the last column and `fitProgress` elides the text from the right, so a terminal that wraps as soon as a line fills cannot start a second line. |
| Rows smear, or a block lands in the middle of itself | Moving back up counts rows, and one wrapped row makes the physical height larger than the count. | The width bound and the cursor movement are one mechanism. Keep both. |
| A double-width glyph overruns the row | Width counted in bytes or code points | Count display width by grapheme (`uniseg.StringWidth`). |
| Growing the frame near the bottom overwrites the transcript | Cursor-down clamps at the last line. | Reserve the lines with newlines first, and move up that many. `update` does this whenever geometry or the row count changes, and clears the old live area from the transcript boundary. |
| A resize leaves old rows | The size was read once. | Read the size at every update (`term.GetSize`). A changed width or height discards the live area and reserves it again. |
| A prompt or a result overwrites a row | The cursor was left inside the area. | Save the cursor before drawing and restore it after, so the next write lands on the first free line. |
| A stale meter above settled rows after an Enter typed during a run | The terminal echoes the newline onto the live area, so the next cursor movement stops a row short and the erase leaves the first row behind. | Open gap: the presenter does not turn terminal echo off while it holds rows, and it cannot see another writer on the terminal. Do not print to the terminal from another source while the area is drawn. |

When a phase iterates over targets, report them as sub-steps of one step. A
changed step label costs a line in the transcript.

Tests need terminal playback: short windows, resize, a stable heartbeat frame and a
prompt handoff ([`progress_test.go`](../../internal/cli/progress_test.go)). A pipe
keeps every row whole and unelided.
