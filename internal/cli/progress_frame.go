package cli

import (
	"fmt"
	"slices"
	"strings"
)

// progressFrame owns the terminal area below the transcript cursor. Each
// update restores that cursor so a prompt or result can continue the transcript.
type progressFrame struct {
	rows          []string
	width, height int
}

const (
	saveProgressCursor    = "\x1b7"
	restoreProgressCursor = "\x1b8"
	clearProgressArea     = "\x1b[J"
	clearProgressLineTail = "\x1b[K"
)

func (frame *progressFrame) clear(out *strings.Builder) {
	if len(frame.rows) != 0 {
		out.WriteString(clearProgressArea)
		*frame = progressFrame{}
	}
}

func (frame *progressFrame) update(rows []string, width, height int) string {
	var out strings.Builder
	// A changed geometry can reflow old rows or move the footer. Discard
	// the live area from its transcript boundary and reserve its new height.
	if frame.width != width || frame.height != height || len(frame.rows) != len(rows) {
		frame.clear(&out)
		if below := len(rows) - 1; below > 0 {
			// Newlines scroll only as far as needed to make room. Using
			// cursor-down here would clamp at the bottom over the transcript.
			out.WriteString(strings.Repeat("\n", below))
			fmt.Fprintf(&out, "\x1b[%dA", below)
		}
	}
	if slices.Equal(frame.rows, rows) {
		return out.String()
	}
	out.WriteString(saveProgressCursor)
	previous := 0
	for index, row := range rows {
		if index < len(frame.rows) && frame.rows[index] == row {
			continue
		}
		if height > 0 {
			fmt.Fprintf(&out, "\x1b[%d;1H", height-len(rows)+index+1)
		} else if index > previous {
			fmt.Fprintf(&out, "\x1b[%dB", index-previous)
		}
		out.WriteString("\r")
		out.WriteString(row)
		out.WriteString(clearProgressLineTail)
		previous = index
	}
	out.WriteString(restoreProgressCursor)
	frame.rows, frame.width, frame.height = rows, width, height
	return out.String()
}
