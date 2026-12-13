package v1alpha1

import (
	"errors"
	"regexp"
	"strings"
)

var term = regexp.MustCompile(`^([^\s!,=()]+)\s*(?:(==|!=|=)\s*([^\s,()]*)|\s+(in|notin)\s*\(([^()]*)\))?$`)

// ParseSelector turns the command-line expression into the same typed
// selector used for a binding. Commas inside an "in" clause separate values.
func ParseSelector(raw string) (*LabelSelector, error) {
	var s LabelSelector
	invalid := errors.New("invalid label selector")
	start, depth := 0, 0
	for i, c := range raw + "," {
		switch c {
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth != 0 {
				continue
			}
			text := strings.TrimSpace(raw[start:i])
			start = i + 1
			neg := strings.HasPrefix(text, "!")
			m := term.FindStringSubmatch(strings.TrimSpace(strings.TrimPrefix(text, "!")))
			if m == nil || neg && (m[2] != "" || m[4] != "") {
				return nil, invalid
			}
			e := LabelExpression{Key: m[1], Operator: "Exists"}
			switch {
			case neg:
				e.Operator = "DoesNotExist"
			case m[2] != "":
				e.Operator = "In"
				if m[2] == "!=" {
					e.Operator = "NotIn"
				}
				e.Values = []string{m[3]}
			case m[4] != "":
				e.Operator = "In"
				if m[4] == "notin" {
					e.Operator = "NotIn"
				}
				for v := range strings.SplitSeq(m[5], ",") {
					e.Values = append(e.Values, strings.TrimSpace(v))
				}
			}
			s.MatchExpressions = append(s.MatchExpressions, e)
		}
		if depth < 0 || depth > 1 {
			return nil, invalid
		}
	}
	if depth != 0 {
		return nil, invalid
	}
	return &s, s.validate()
}
