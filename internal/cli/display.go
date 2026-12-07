package cli

import (
	"io"
	"strings"
)

const (
	displayIndent = "  "
	displayGap    = 2
)

// display records raw facts; the renderer owns escaping, styling, spacing and width.
type display struct {
	blocks []func(*displayRenderer)
	// text preserves ordered native previews, flushed before the next block.
	text strings.Builder
}

type field struct {
	Label, Value string
	Tone, Note   string
}

func (f field) keepsLine() bool {
	return f.Tone == "command" || f.Tone == "path"
}

type step struct {
	Text    string
	Effects []string
}

// tableStyle declares semantic columns independently of resource names and headers.
type tableStyle struct {
	Kind     string
	Identity int
	States   []int
}

type displayRenderer struct {
	options PresentationOptions
	text    strings.Builder
}

func (d *display) flushText() {
	if d.text.Len() == 0 {
		return
	}
	value := d.text.String()
	d.text.Reset()
	d.blocks = append(d.blocks, func(r *displayRenderer) { r.text.WriteString(value) })
}

func (d *display) custom(render func(*displayRenderer)) {
	d.flushText()
	d.blocks = append(d.blocks, render)
}

func (d *display) headline(status, title string) {
	d.custom(func(r *displayRenderer) {
		r.gap()
		if status == "" {
			r.paragraph(title, "  ", "identity")
			return
		}
		mark := "○"
		switch status {
		case "OK", "DONE":
			mark = "✓"
		case "FAIL", "UNKNOWN", "CANCELED":
			mark = "!"
		}
		r.styledParagraph(escapeDisplayLine(title), "  "+styleStatusSymbol(mark, status, r.options)+" ", "plain")
	})
}

func (d *display) section(title string) {
	d.custom(func(r *displayRenderer) {
		r.gap()
		if title != "" {
			r.paragraph(title, "  ", "accent")
		}
	})
}

func (d *display) subsection(title string) {
	d.custom(func(r *displayRenderer) { r.paragraph(title, "    ", "muted") })
}

func (d *display) emphasizedSubsection(title string) {
	d.custom(func(r *displayRenderer) { r.paragraph(title, "    ", "identity") })
}

func (d *display) separate() { d.section("") }

func (d *display) fields(values ...field) {
	copy := append([]field(nil), values...)
	d.custom(func(r *displayRenderer) { r.fields(copy, false, false, 0) })
}

func (d *display) mutedFields(values ...field) {
	d.mutedFieldsAligned(0, values...)
}

func (d *display) mutedFieldsAligned(width int, values ...field) {
	copy := append([]field(nil), values...)
	d.custom(func(r *displayRenderer) { r.fields(copy, true, false, width) })
}

func (d *display) resourceTable(headers []string, rows [][]string, style tableStyle) {
	d.custom(func(r *displayRenderer) { r.table(headers, rows, style) })
}

func (d *display) resourceHeading(kind, name, state string) {
	d.custom(func(r *displayRenderer) { r.resourceHeading(kind, name, state) })
}

func (d *display) steps(items []step) {
	d.custom(func(r *displayRenderer) {
		for _, item := range items {
			r.paragraph(item.Text, "    ○ ", "plain")
			for _, effect := range item.Effects {
				r.paragraph(effect, "      ", "muted")
			}
		}
	})
}

func (d *display) lines(items []string) {
	d.custom(func(r *displayRenderer) {
		for _, item := range items {
			r.paragraph(item, "    ", "plain")
		}
	})
}

func (d *display) mutedVerbatimLines(items []string) {
	d.custom(func(r *displayRenderer) {
		for _, item := range items {
			r.verbatimLine(escapeDisplayLine(item), "      ", "muted")
		}
	})
}

func (d *display) stateRows(rows [][]string, states ...int) {
	d.custom(func(r *displayRenderer) { r.table(nil, rows, tableStyle{Identity: -1, States: states}) })
}

func (d *display) statusLine(value, state string) {
	d.custom(func(r *displayRenderer) {
		r.styledParagraph(presentationStyle(escapeDisplayLine(value), stateStyleCode(state), r.options), "    ", "plain")
	})
}

func (d *display) commands(items []string) {
	d.custom(func(r *displayRenderer) {
		for _, item := range items {
			r.verbatimLine(escapeDisplayLine(item), "    ", "command")
		}
	})
}

func (d *display) commandLines(items []string) {
	d.custom(func(r *displayRenderer) {
		for _, item := range items {
			r.verbatimLine(escapeDisplayLine(item), "      ", "command")
		}
	})
}

func (d *display) verbatimFields(values ...field) {
	copy := append([]field(nil), values...)
	d.custom(func(r *displayRenderer) { r.fields(copy, false, true, 0) })
}

func (d *display) mutedVerbatimFields(values ...field) {
	copy := append([]field(nil), values...)
	d.custom(func(r *displayRenderer) { r.fields(copy, true, true, 0) })
}

func (d *display) mutedLines(items []string) {
	d.custom(func(r *displayRenderer) {
		for _, item := range items {
			r.paragraph(item, "      ", "muted")
		}
	})
}

func displayValue(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func (d *display) writeTo(out io.Writer) error {
	d.flushText()
	r := &displayRenderer{options: presentationFor(out)}
	if r.options.Format != "text" {
		return nil
	}
	for _, render := range d.blocks {
		render(r)
	}
	text := strings.TrimRight(r.text.String(), "\n")
	if text == "" {
		return nil
	}
	text += "\n"
	n, err := io.WriteString(out, text)
	if err == nil && n != len(text) {
		err = io.ErrShortWrite
	}
	return err
}

func (r *displayRenderer) gap() {
	if r.text.Len() > 0 && !strings.HasSuffix(r.text.String(), "\n\n") {
		r.text.WriteByte('\n')
	}
}

func (r *displayRenderer) line(value string) { r.emit(value, true) }

func (r *displayRenderer) wholeLine(value string) { r.emit(value, false) }

func (r *displayRenderer) emit(value string, fit bool) {
	if r.options.ASCII {
		value = presentationASCII(value)
	}
	value = strings.TrimRight(value, " ")
	if fit {
		value = fitDisplayRow(value, r.options.columns())
	}
	r.text.WriteString(value)
	r.text.WriteByte('\n')
}

func (r *displayRenderer) verbatimLine(escaped, indent, tone string) {
	r.wholeLine(indent + r.tone(escaped, tone))
}

func (r *displayRenderer) tone(value, tone string) string {
	switch tone {
	case "muted":
		return styleMuted(value, r.options)
	case "identity":
		return styleIdentity(value, r.options)
	case "accent":
		return styleAccent(value, r.options)
	case "state":
		return styleState(value, r.options)
	case "command":
		return styleCommand(value, r.options)
	case "failure":
		return presentationStyle(value, stateStyleCode("failed"), r.options)
	}
	return value
}

func (r *displayRenderer) paragraph(value, indent, tone string) {
	r.styledParagraph(escapeDisplayLine(value), indent, tone)
}

func (r *displayRenderer) styledParagraph(escaped, indent, tone string) {
	if r.options.ASCII {
		escaped = presentationASCII(escaped)
	}
	width := max(1, r.options.columns()-displayCellWidth(indent))
	for _, line := range wrapDisplayText(escaped, width) {
		r.emit(indent+r.tone(line, tone), displayCellWidth(line) <= width)
		indent = strings.Repeat(" ", displayCellWidth(indent))
	}
}

func (r *displayRenderer) fields(values []field, muted, verbatim bool, labelWidth int) {
	for _, value := range values {
		labelWidth = max(labelWidth, displayCellWidth(escapeDisplayLine(value.Label)))
	}
	for _, value := range values {
		label := escapeDisplayLine(value.Label)
		indent, tone, labelTone := "    ", "plain", "muted"
		if muted {
			indent = "      "
		}
		if value.Tone != "" {
			tone = value.Tone
			if tone == "identity" || tone == "accent" {
				labelTone = "identity"
			}
		}
		escaped := escapeDisplayLine(value.Value)
		note := escapeDisplayLine(value.Note)
		if r.options.ASCII {
			escaped, note = presentationASCII(escaped), presentationASCII(note)
		}
		body := r.tone(escaped, tone)
		if note != "" {
			body += styleMuted(note, r.options)
		}
		prefix := label + strings.Repeat(" ", labelWidth-displayCellWidth(label)+displayGap)
		width := r.options.columns() - displayCellWidth(indent+prefix)
		if width < 12 {
			if verbatim || value.keepsLine() {
				prefix = label + strings.Repeat(" ", displayGap)
				width = r.options.columns() - displayCellWidth(indent+prefix)
			} else {
				switch {
				case label == "":
					r.styledParagraph(body, indent, "plain")
				case value.Tone == "" && value.Note == "":
					r.paragraph(value.Label+": "+value.Value, indent, tone)
				default:
					r.styledParagraph(r.tone(label+": ", labelTone)+body, indent, "plain")
				}
				continue
			}
		}
		lines := []string{body}
		if !verbatim && !value.keepsLine() {
			lines = wrapDisplayText(body, width)
		}
		for n, line := range lines {
			fit := displayCellWidth(line) <= width
			if n == 0 {
				r.emit(indent+r.tone(prefix, labelTone)+line, fit)
			} else {
				r.emit(indent+strings.Repeat(" ", displayCellWidth(prefix))+line, fit)
			}
		}
	}
}

// Wrap at spaces; a token wider than a whole row keeps a line of its own, unsplit.
func wrapDisplayText(value string, width int) []string {
	value = strings.TrimRight(value, " ")
	width = max(1, width)
	var lines []string
	line := ""
	for index, word := range strings.Split(value, " ") {
		separator := ""
		if index > 0 && (line != "" || len(lines) == 0) {
			separator = " "
		}
		if displayCellWidth(line+separator+word) <= width {
			line += separator + word
			continue
		}
		if line != "" {
			lines = append(lines, strings.TrimRight(line, " "))
			line = ""
		}
		line = word
	}
	return append(lines, strings.TrimRight(line, " "))
}

func (r *displayRenderer) resourceHeading(kind, name, state string) {
	prefix := "  ○ "
	if kind != "" {
		prefix += escapeDisplayLine(kind) + " | "
	}
	name = escapeDisplayLine(name)
	if displayCellWidth(prefix+name) > r.options.columns() {
		prefix = "  ○ "
	}
	if r.options.ASCII {
		name = presentationASCII(name)
	}
	line := prefix + styleIdentity(name, r.options)
	if state != "" {
		suffix := styleMuted(" · ", r.options) + styleState(escapeDisplayLine(state), r.options)
		if displayCellWidth(line+suffix) <= r.options.columns() {
			r.line(line + suffix)
			return
		}
		r.wholeLine(line)
		r.styledParagraph(escapeDisplayLine(state), "    ", "state")
		return
	}
	r.wholeLine(line)
}

func (r *displayRenderer) table(headers []string, rows [][]string, style tableStyle) {
	widths := displayWidths(append([][]string{headers}, rows...))
	if r.options.ASCII {
		for _, row := range append([][]string{headers}, rows...) {
			for col, cell := range row {
				widths[col] = max(widths[col], displayCellWidth(presentationASCII(escapeDisplayLine(cell))))
			}
		}
	}
	total := 2 + max(0, len(widths)-1)*3
	for _, width := range widths {
		total += width
	}
	stateColumn := func(column int) bool {
		for _, index := range style.States {
			if index == column {
				return true
			}
		}
		return false
	}
	if total > r.options.columns() {
		if len(headers) != 0 || !r.hangingRows(rows, widths, stateColumn) {
			r.narrowTable(headers, rows, style, stateColumn)
		}
		return
	}
	printRow := func(row []string, heading bool) {
		last := len(row) - 1
		for last >= 0 && row[last] == "" {
			last--
		}
		var line strings.Builder
		line.WriteString("  ")
		for col := 0; col <= last; col++ {
			value := escapeDisplayLine(row[col])
			if r.options.ASCII {
				value = presentationASCII(value)
			}
			styled := value
			if heading {
				styled = styleMuted(value, r.options)
			}
			if !heading && col == style.Identity {
				styled = styleIdentity(value, r.options)
			} else if !heading && stateColumn(col) {
				styled = styleState(value, r.options)
			}
			line.WriteString(styled)
			if col < last {
				line.WriteString(strings.Repeat(" ", widths[col]-displayCellWidth(value)+3))
			}
		}
		r.line(line.String())
	}
	if len(headers) > 0 {
		printRow(headers, true)
	}
	for _, row := range rows {
		printRow(row, false)
	}
}

func (r *displayRenderer) narrowTable(headers []string, rows [][]string, style tableStyle, stateColumn func(int) bool) {
	if len(headers) == 0 {
		for _, row := range rows {
			cells := make([]string, len(row))
			for col, cell := range row {
				cells[col] = escapeDisplayLine(cell)
				if stateColumn(col) {
					cells[col] = styleState(cells[col], r.options)
				}
			}
			r.styledParagraph(strings.Join(cells, "  "), "    ", "plain")
		}
		return
	}
	for n, row := range rows {
		if n > 0 {
			r.gap()
		}
		headedState := -1
		if style.Identity >= 0 && style.Identity < len(row) {
			state := ""
			for _, col := range style.States {
				if col < len(row) {
					state = row[col]
					headedState = col
					break
				}
			}
			r.resourceHeading(style.Kind, row[style.Identity], state)
		}
		var values []field
		for col, value := range row {
			if col >= len(headers) || col == style.Identity || col == headedState {
				continue
			}
			tone := ""
			if stateColumn(col) {
				tone = "state"
			}
			values = append(values, field{Label: headers[col], Value: value, Tone: tone})
		}
		r.fields(values, true, false, 0)
	}
}

// hangingRows aligns every column but the last and wraps the last beneath its
// own start, when the leading columns leave it at least half the width.
func (r *displayRenderer) hangingRows(rows [][]string, widths []int, stateColumn func(int) bool) bool {
	last := len(widths) - 1
	lead := 2
	for _, width := range widths[:max(last, 0)] {
		lead += width + 3
	}
	if last < 1 || lead > r.options.columns()/2 {
		return false
	}
	for _, row := range rows {
		var line strings.Builder
		line.WriteString("  ")
		for col := 0; col < min(len(row), last); col++ {
			value := escapeDisplayLine(row[col])
			styled := value
			if stateColumn(col) {
				styled = styleState(value, r.options)
			}
			line.WriteString(styled)
			if col < len(row)-1 {
				line.WriteString(strings.Repeat(" ", widths[col]-displayCellWidth(value)+3))
			}
		}
		if len(row) <= last {
			r.line(line.String())
			continue
		}
		width := r.options.columns() - lead
		for n, part := range wrapDisplayText(escapeDisplayLine(row[last]), width) {
			if n == 0 {
				r.emit(line.String()+part, displayCellWidth(part) <= width)
				continue
			}
			r.emit(strings.Repeat(" ", lead)+part, displayCellWidth(part) <= width)
		}
	}
	return true
}

func displayWidths(rows [][]string) []int {
	var widths []int
	for _, row := range rows {
		for index, cell := range row {
			for index >= len(widths) {
				widths = append(widths, 0)
			}
			widths[index] = max(widths[index], displayCellWidth(escapeDisplayLine(cell)))
		}
	}
	return widths
}
