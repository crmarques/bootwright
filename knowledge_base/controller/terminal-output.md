# A live progress area grows lines, overwrites text or leaves a stale row

- **Rules:** OUTPUT-41, OUTPUT-42, OUTPUT-43
- **Source:** seen with the progress display of main
- **Code on main:** `internal/cli/progress.go`, `internal/cli/progress_frame.go`

The live area sits below a saved cursor position of the text above it. Each
fault below is one wrong count of physical lines.

| Symptom | Cause | What to do |
| --- | --- | --- |
| One identical `[RUNNING]` row per second, each cut at the terminal width | A redrawn row is its text after a carriage return. A row wider than the window has wrapped, so the next refresh starts on the second physical line and leaves one more copy of the first. | Cut every row to the width. Leave the last column free, so that a terminal that wraps as soon as a line is full cannot start a second line. |
| Rows smear, or a block lands in the middle of itself | Moving back up counts rows, and one wrapped row makes the block higher than the count. | The width bound and the cursor movement are one mechanism. Keep both. |
| A double-width glyph overruns the row | The width is counted in bytes or code points. | Count the display width by grapheme (in Go, `uniseg.StringWidth`). |
| A frame that grows near the bottom overwrites the text above | Cursor-down stops at the last line. | Reserve the lines with newlines first, then move up that many. Do it whenever the size or the row count changes, and clear the old area from where the text above ends. |
| A resize leaves old rows | The size was read once. | Read the size at every update (in Go, `term.GetSize`). On a new width or height, drop the live area and reserve it again. |
| A prompt or a result overwrites a row | The cursor was left inside the area. | Save the cursor before drawing and restore it after, so that the next write lands on the first free line. |
| A stale meter above settled rows after an Enter typed during a run | The terminal echoes the newline onto the live area, so the next cursor movement stops one row short and the erase leaves the first row. | Turn echo off only on the shared foreground terminal. Restore the saved flags when the display is paused or closed. |

Nothing else may print to the terminal while the area is drawn. A step that
changes its label costs one line in the text above, so report the targets of
one phase as parts of one step.

A test needs a terminal that plays the control codes back: a short window, a
resize, a stable frame between two heartbeats and a hand-over to a prompt. A
pipe keeps every row whole and uncut, so it shows none of these faults.
