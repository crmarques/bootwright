package toolpolicy

import (
	"maps"
	"slices"
	"strings"
)

// Clone returns a copy of p that shares no map or slice with it, for a
// command that edits the policy it read.
func (p Policy) Clone() Policy {
	c := Policy{
		Signers:        maps.Clone(p.Signers),
		RunningClients: maps.Clone(p.RunningClients),
		Virtualization: maps.Clone(p.Virtualization),
		Downloads:      maps.Clone(p.Downloads),
		ReleaseImages:  maps.Clone(p.ReleaseImages),
		Revoked:        slices.Clone(p.Revoked),
	}
	for name, s := range c.Signers {
		s.Tools, s.Origins = slices.Clone(s.Tools), slices.Clone(s.Origins)
		c.Signers[name] = s
	}
	return c
}

// Approval is a change of a signer that CONTROLLER-49 calls a new approval:
// a new signer, key, layout or set of origins, or an added family.
type Approval struct {
	Field string `json:"field"`
	Old   any    `json:"old,omitempty"`
	New   any    `json:"new"`
}

// LayoutValue is the declared layout of s as tools.json spells it.
func (s Signer) LayoutValue() map[string]any {
	switch {
	case s.SignedList != nil:
		return map[string]any{LayoutSignedList: *s.SignedList}
	case s.ChecksumList != nil:
		return map[string]any{LayoutChecksumList: *s.ChecksumList}
	case s.PerFile != nil:
		return map[string]any{LayoutPerFile: *s.PerFile}
	}
	return nil
}

// ExtraOrigins lists the origins that are not the fixed host of a family in
// tools: hosts that a redirect may end on (CONTROLLER-47).
func (s Signer) ExtraOrigins() []string {
	var out []string
	for _, host := range s.Origins {
		if !slices.ContainsFunc(s.Tools, func(family string) bool { return Origin(family) == host }) {
			out = append(out, host)
		}
	}
	return out
}

// NewApprovals lists the changes from old to next that approve something
// the old policy did not. Removing families alone approves nothing.
func NewApprovals(old, next Policy) []Approval {
	var out []Approval
	for _, name := range slices.Sorted(maps.Keys(next.Signers)) {
		s := next.Signers[name]
		field := "signers." + name
		before, ok := old.Signers[name]
		if !ok {
			out = append(out, Approval{Field: field, New: s.Fingerprint})
			if extra := s.ExtraOrigins(); len(extra) > 0 {
				out = append(out, Approval{Field: field + ".origins", New: extra})
			}
			continue
		}
		if before.Fingerprint != s.Fingerprint {
			out = append(out, Approval{Field: field + ".fingerprint", Old: before.Fingerprint, New: s.Fingerprint})
		}
		if !maps.EqualFunc(before.LayoutValue(), s.LayoutValue(), func(a, b any) bool { return a == b }) {
			out = append(out, Approval{Field: field + ".layout", Old: before.LayoutValue(), New: s.LayoutValue()})
		}
		if !slices.Equal(slices.Sorted(slices.Values(before.Origins)), slices.Sorted(slices.Values(s.Origins))) {
			out = append(out, Approval{Field: field + ".origins", Old: before.Origins, New: s.Origins})
		}
		var added []string
		for _, family := range s.Tools {
			if !slices.Contains(before.Tools, family) {
				added = append(added, family)
			}
		}
		if len(added) > 0 {
			out = append(out, Approval{Field: field + ".tools", Old: before.Tools, New: s.Tools})
		}
	}
	return out
}

// Diff returns the line changes from old to next: each changed line marked
// "- " or "+ ", with up to three unchanged lines around it marked "  ", and
// "..." where unchanged lines are left out.
func Diff(old, next []byte) []string {
	a, b := lines(old), lines(next)
	ops := script(a, b)
	const around = 3
	keep := make([]bool, len(ops))
	for i, op := range ops {
		if op[0] != ' ' {
			for j := max(0, i-around); j <= min(len(ops)-1, i+around); j++ {
				keep[j] = true
			}
		}
	}
	var out []string
	skipped := false
	for i, op := range ops {
		if !keep[i] {
			skipped = true
			continue
		}
		if skipped {
			out = append(out, "...")
		}
		skipped = false
		out = append(out, op)
	}
	return out
}

func lines(data []byte) []string {
	text := strings.TrimSuffix(string(data), "\n")
	if text == "" {
		return nil
	}
	return strings.Split(text, "\n")
}

// script is a longest-common-subsequence edit script. tools.json is at most
// 1 MiB; past a bound it shows every old line removed and every new one added.
func script(a, b []string) []string {
	if len(a)*len(b) > 1<<20 {
		var out []string
		for _, l := range a {
			out = append(out, "- "+l)
		}
		for _, l := range b {
			out = append(out, "+ "+l)
		}
		return out
	}
	lcs := make([][]int, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			out = append(out, "  "+a[i])
			i, j = i+1, j+1
		case i < len(a) && (j == len(b) || lcs[i+1][j] >= lcs[i][j+1]):
			out = append(out, "- "+a[i])
			i++
		default:
			out = append(out, "+ "+b[j])
			j++
		}
	}
	return out
}
