package v1alpha1

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

type TargetSet struct {
	Kind     Kind           `json:"kind"`
	Names    []string       `json:"names,omitzero"`
	Selector *LabelSelector `json:"selector,omitempty"`
}

// Selection is used when the containing field already fixes the target kind.
type Selection struct {
	Names    []string       `json:"names,omitzero"`
	Selector *LabelSelector `json:"selector,omitempty"`
}

type LabelSelector struct {
	MatchLabels      map[string]string `json:"matchLabels,omitzero"`
	MatchExpressions []LabelExpression `json:"matchExpressions,omitzero"`
}

type LabelExpression struct {
	Key      string   `json:"key"`
	Operator string   `json:"operator" enum:"In,NotIn,Exists,DoesNotExist"`
	Values   []string `json:"values,omitzero"`
}

var (
	dnsLabel  = regexp.MustCompile("^[a-z0-9]([-a-z0-9]*[a-z0-9])?$")
	labelPart = regexp.MustCompile("^[a-zA-Z0-9]([-a-zA-Z0-9_.]*[a-zA-Z0-9])?$")
)

func validName(s string) bool { return len(s) <= 63 && dnsLabel.MatchString(s) }
func validDomain(s string) bool {
	if len(s) > 253 {
		return false
	}
	for label := range strings.SplitSeq(s, ".") {
		if !validName(label) {
			return false
		}
	}
	return true
}

func validKey(key string) bool {
	prefix, name, prefixed := strings.Cut(key, "/")
	if !prefixed {
		name = key
	} else if !validDomain(prefix) || prefix == "bootwright.io" || strings.HasSuffix(prefix, ".bootwright.io") {
		return false
	}
	return len(name) <= 63 && labelPart.MatchString(name)
}
func validValue(s string) bool { return s == "" || (len(s) <= 63 && labelPart.MatchString(s)) }

func validateLabels(labels map[string]string) error {
	for key, val := range labels {
		if !validKey(key) || !validValue(val) {
			return errors.New("invalid or reserved label")
		}
	}
	return nil
}

func (s TargetSet) validate() error {
	if s.Kind.Location() != Input {
		return errors.New("unknown target kind")
	}
	return Selection{s.Names, s.Selector}.validate()
}
func (s Selection) validate() error {
	if !exactlyOne(s.Names != nil, s.Selector != nil) || (s.Names != nil && len(s.Names) == 0) {
		return errors.New("choose a nonempty names list or selector")
	}
	seen := map[string]bool{}
	for _, name := range s.Names {
		if !validName(name) || seen[name] {
			return errors.New("invalid or duplicate target name")
		}
		seen[name] = true
	}
	return nil
}
func (s LabelSelector) validate() error {
	if len(s.MatchLabels)+len(s.MatchExpressions) == 0 {
		return errors.New("selector is empty")
	}
	if err := validateLabels(s.MatchLabels); err != nil {
		return err
	}
	for _, expr := range s.MatchExpressions {
		if !validKey(expr.Key) {
			return errors.New("invalid selector key")
		}
		if expr.Operator == "In" || expr.Operator == "NotIn" {
			if len(expr.Values) == 0 {
				return errors.New("set operator requires values")
			}
		} else if expr.Values != nil {
			return errors.New("existence operator forbids values")
		}
		for _, v := range expr.Values {
			if !validValue(v) {
				return errors.New("invalid selector value")
			}
		}
	}
	return nil
}

// Matches applies all terms. An absent key differs from a present empty value.
func (s LabelSelector) Matches(labels map[string]string) bool {
	if s.validate() != nil {
		return false
	}
	for key, want := range s.MatchLabels {
		if got, ok := labels[key]; !ok || got != want {
			return false
		}
	}
	for _, expr := range s.MatchExpressions {
		v, ok := labels[expr.Key]
		in := ok && slices.Contains(expr.Values, v)
		switch expr.Operator {
		case "In":
			if !in {
				return false
			}
		case "NotIn":
			if in {
				return false
			}
		case "Exists":
			if !ok {
				return false
			}
		case "DoesNotExist":
			if ok {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// Matches requires a kind match even for an explicit target name.
func (s TargetSet) Matches(o Object) bool {
	if o.Kind != s.Kind || s.validate() != nil {
		return false
	}
	if s.Selector != nil {
		return s.Selector.Matches(o.Metadata.Labels)
	}
	return slices.Contains(s.Names, o.Metadata.Name)
}
