package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"

	"github.com/rivo/uniseg"
	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/internal/yamlformat"
)

const (
	identity  = "1;97"
	muted     = "38;5;245"
	accent    = "1;38;5;69"
	success   = "38;5;35"
	attention = "38;5;214"
	failure   = "1;31"
)

func gap(b *strings.Builder) {
	if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n\n") {
		b.WriteByte('\n')
	}
}

// Headings reserve their body gap as they are written. A final heading
// (for example a dry-run summary) ends with just the command terminator.
func blockText(b *strings.Builder) string {
	text := strings.Trim(b.String(), "\n")
	if text == "" {
		return ""
	}
	return text + "\n"
}

func (c *command) section(b *strings.Builder, label string) {
	gap(b)
	fmt.Fprintf(b, "  %s\n\n", c.title(label))
}

func (c *command) headline(b *strings.Builder, label string, code int) {
	mark, color := "✓", success
	switch code {
	case 0:
	case 4:
		mark, color = "○", attention
	default:
		mark, color = "!", failure
	}
	gap(b)
	fmt.Fprintf(b, "  %s %s\n\n", c.style(c.Out, color, mark), c.style(c.Out, identity, label))
}

func yesNo(ok bool) string {
	if ok {
		return "yes"
	}
	return "no"
}

type field struct{ label, value string }

func (c *command) fields(b *strings.Builder, indent int, fields ...field) {
	c.writeFields(b, c.Out, indent, fields)
}

func (c *command) writeFields(w, stream io.Writer, indent int, fields []field) {
	width := 0
	for _, f := range fields {
		width = max(width, uniseg.StringWidth(f.label))
	}
	for _, f := range fields {
		pad := strings.Repeat(" ", width-uniseg.StringWidth(f.label)+2)
		value := f.value
		if value == "" {
			value = "—"
		}
		fmt.Fprintf(w, "%*s%s%s%s\n", indent, "", c.style(stream, muted, f.label), pad, value)
	}
}

func (c *command) next(b *strings.Builder, command string) {
	c.fields(b, 4, field{"Next", c.style(c.Out, "1", command)})
}

// Measure escaped text before styling. A nil result selects stacked rows.
func tableWidths(headers []string, rows [][]string, available int) []int {
	widths := make([]int, len(headers))
	for i, h := range headers {
		widths[i] = uniseg.StringWidth(strings.ToUpper(h))
	}
	for _, row := range rows {
		for i, v := range row {
			widths[i] = max(widths[i], uniseg.StringWidth(plain(v)))
		}
	}
	total := 2 + 3*(len(headers)-1)
	for _, n := range widths {
		total += n
	}
	if total > available {
		return nil
	}
	return widths
}

// Column roles are explicit so a resource named "failed" is still an identity.
func (c *command) table(b *strings.Builder, headers []string, rows [][]string, states ...int) {
	var widths []int
	if !c.detailed {
		widths = tableWidths(headers, rows, terminalWidth(c.Out))
	}
	stacked := widths == nil
	if !stacked {
		b.WriteString("  ")
		for i, h := range headers {
			label := strings.ToUpper(h)
			b.WriteString(c.style(c.Out, muted, label))
			if i < len(headers)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-uniseg.StringWidth(label)+3))
			}
		}
		b.WriteByte('\n')
	}
	for r, row := range rows {
		if stacked && r > 0 {
			gap(b)
		}
		var fields []field
		b.WriteString("  ")
		for i, v := range row {
			val := plain(v)
			if val == "" {
				val = "—"
			}
			n := uniseg.StringWidth(val)
			switch {
			case i == 0:
				val = c.style(c.Out, identity, val)
			case v != "" && slices.Contains(states, i):
				val = c.outcomeLabel(v)
			}
			if stacked && i > 0 {
				fields = append(fields, field{headers[i], val})
				continue
			}
			b.WriteString(val)
			if !stacked && i < len(headers)-1 {
				b.WriteString(strings.Repeat(" ", widths[i]-n+3))
			}
		}
		b.WriteByte('\n')
		if r < len(c.rowFields) {
			fields = append(fields, c.rowFields[r]...)
		}
		c.fields(b, 4, fields...)
	}
}

// Friendly labels apply to known report fields. Preserve arbitrary map keys
// (repository names, object references, file paths and API attributes).
func fieldLabel(key string) string {
	switch key {
	case "id":
		return "ID"
	case "sha256":
		return "SHA-256"
	case "api":
		return "API"
	case "apiInternal":
		return "API internal"
	case "nfs":
		return "NFS"
	case "sshAuthentication":
		return "SSH authentication"
	case "apiVersion":
		return "API version"
	}
	var b strings.Builder
	for i, r := range key {
		if i == 0 {
			r = unicode.ToUpper(r)
		} else if unicode.IsUpper(r) {
			b.WriteByte(' ')
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Reuse the ordered, redacted document tree without serializing YAML or
// parsing strings as data. Nested list entries retain their boundaries.
func (c *command) details(b *strings.Builder, value any) error {
	node, err := yamlformat.Node(value)
	if err != nil {
		return err
	}
	c.detailNode(b, node, 4, true)
	return nil
}

func scalar(n *yaml.Node) string {
	switch n.Tag {
	case "!!null":
		return "—"
	case "!!bool":
		return yesNo(n.Value == "true")
	}
	if n.Kind != yaml.ScalarNode {
		return "none"
	}
	if n.Value == "" {
		return `""`
	}
	return plain(n.Value)
}

func (c *command) detailNode(b *strings.Builder, n *yaml.Node, indent int, top bool) {
	if len(n.Content) == 0 {
		fmt.Fprintf(b, "%*s%s\n", indent, "", scalar(n))
		return
	}
	if n.Kind == yaml.SequenceNode {
		for i, item := range n.Content {
			if len(item.Content) == 0 {
				fmt.Fprintf(b, "%*s• %s\n", indent, "", scalar(item))
				continue
			}
			if i > 0 {
				gap(b)
			}
			fmt.Fprintf(b, "%*s%s\n", indent, "", c.title(fmt.Sprintf("%d.", i+1)))
			c.detailNode(b, item, indent+2, false)
		}
		return
	}
	var fields []field
	var groups []int
	for i := 0; i < len(n.Content); i += 2 {
		v := n.Content[i+1]
		if len(v.Content) > 0 {
			groups = append(groups, i)
			continue
		}
		key := n.Content[i].Value
		if top {
			key = fieldLabel(key)
		}
		fields = append(fields, field{plain(key), scalar(v)})
	}
	c.fields(b, indent, fields...)
	for _, i := range groups {
		label := n.Content[i].Value
		if top {
			c.section(b, plain(fieldLabel(label)))
		} else {
			gap(b)
			fmt.Fprintf(b, "%*s%s\n\n", indent, "", c.title(plain(label)))
		}
		childIndent := indent + 2
		if top {
			childIndent = indent
		}
		c.detailNode(b, n.Content[i+1], childIndent, false)
	}
}
