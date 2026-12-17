package privilege

import (
	"slices"
	"strings"
)

// Logging is what the sudo policy of the invoking account records. Without
// sudo metadata every field is empty and Listed is true.
type Logging struct {
	Input, Output string
	Listed        bool
}

// InputLogged reports the option that records a secret read from the
// terminal or standard input, or "unlisted" when sudo did not list its policy.
func (l Logging) InputLogged() string {
	if !l.Listed {
		return "unlisted"
	}
	return l.Input
}

func (l Logging) OutputLogged() string {
	if !l.Listed {
		return "unlisted"
	}
	return l.Output
}

// ParseLogging reads a `sudo -ll` report. A bound Defaults line prints its
// members before its first option with only blanks between them, so an option
// is the last word of its comma field. A negated option and another containing
// the word name nothing. An unbalanced list leaves the policy unlisted.
func ParseLogging(report []byte) Logging {
	var lists [][]string
	for _, list := range optionLists(string(report)) {
		fields, valid := defaultFields(list)
		if !valid {
			return Logging{}
		}
		lists = append(lists, fields)
	}
	return Logging{
		Input:  loggingOption(lists, "log_input", "log_ttyin", "log_stdin"),
		Output: loggingOption(lists, "log_output", "log_ttyout", "log_stdout"),
		Listed: true,
	}
}

func loggingOption(lists [][]string, options ...string) string {
	for _, fields := range lists {
		for _, field := range fields {
			words := strings.Fields(field)
			if len(words) == 0 {
				continue
			}
			if option := words[len(words)-1]; slices.Contains(options, option) {
				return option
			}
		}
	}
	return ""
}

func optionLists(text string) []string {
	var lists []string
	if start := strings.Index(text, "Matching Defaults entries for "); start >= 0 {
		if colon := strings.Index(text[start:], ":\n"); colon >= 0 {
			block := text[start+colon+2:]
			if end := strings.Index(block, "\n\n"); end >= 0 {
				block = block[:end]
			}
			lists = append(lists, block)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case trimmed != line && strings.HasPrefix(trimmed, "Defaults"):
			lists = append(lists, trimmed)
		case strings.HasPrefix(trimmed, "Options:"):
			lists = append(lists, strings.TrimPrefix(trimmed, "Options:"))
		}
	}
	return lists
}

// Commas inside a quoted option value are not Defaults separators.
func defaultFields(text string) ([]string, bool) {
	var fields []string
	start := 0
	quoted, escaped := false, false
	for index, char := range text {
		if escaped {
			escaped = false
			continue
		}
		if char == '\\' {
			escaped = true
			continue
		}
		if char == '"' {
			quoted = !quoted
			continue
		}
		if char == ',' && !quoted {
			fields = append(fields, text[start:index])
			start = index + 1
		}
	}
	if quoted || escaped {
		return nil, false
	}
	return append(fields, text[start:]), true
}

func listableAccount(name string) bool {
	if name == "" || len(name) > 64 || name[0] == '-' {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '.' || r == '-' || r == '$') {
			return false
		}
	}
	return true
}
