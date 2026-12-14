package workspace

import (
	"context"
	"fmt"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

const (
	appliedRef    = "refs/bootwright/applied"
	compatibleRef = "refs/bootwright/compatible"
)

// Applied and compatible are display marks. Neither can select a revision
// for an operation or authorize a branch change.
func (c Context) Marks(ctx context.Context) (applied, compatible string, err error) {
	raw, err := c.oid(ctx, nil, "for-each-ref", "--format=%(refname) %(objectname)", appliedRef, compatibleRef)
	if err != nil {
		return "", "", err
	}
	for _, line := range strings.Split(raw, "\n") {
		ref, id, _ := strings.Cut(line, " ")
		switch ref {
		case appliedRef:
			applied = id
		case compatibleRef:
			compatible = id
		}
	}
	return
}

func (c Context) MarkApplied(ctx context.Context, pins map[string]string) error {
	copies, err := c.repositories()
	if err != nil {
		return err
	}
	for name, id := range pins {
		copy, ok := copies[name]
		if !ok || copy.FastForward(ctx, "", id) != nil {
			return Diverged
		}
	}
	for name, id := range pins {
		if _, err = copies[name].git(ctx, nil, "update-ref", appliedRef, id); err != nil {
			return err
		}
	}
	return nil
}

// MarkCompatible verifies the branch still holds the tree that was checked.
// An empty mark invalidates previous evidence after a dependency change.
func (c Context) MarkCompatible(ctx context.Context, name string, s BranchStatus) error {
	if name == api.Blueprint || !commitID.MatchString(s.Head) {
		return Diverged
	}
	tx := fmt.Sprintf("verify HEAD %s\n", s.Head)
	if s.Compatible == "" {
		tx += "delete " + compatibleRef + "\n"
	} else {
		if s.Checked[name] != s.Compatible || c.FastForward(ctx, s.Compatible, s.Head) != nil {
			return Diverged
		}
		tx += fmt.Sprintf("update %s %s\n", compatibleRef, s.Compatible)
	}
	if _, err := c.git(ctx, []byte(tx), "update-ref", "--stdin"); err != nil {
		return Diverged
	}
	return nil
}

// CompatibilityCurrent ties a prior check to every other checked copy.
// A change to this branch alone leaves the older passing mark informative.
func (c Context) CompatibilityCurrent(ctx context.Context, name string, s BranchStatus) bool {
	if name == api.Blueprint || s.Compatible == "" || s.Checked[name] != s.Compatible || s.Checked[api.Blueprint] == "" {
		return false
	}
	copies, err := c.repositories()
	if err != nil {
		return false
	}
	return compatibleWith(name, s, func(other string) (string, error) {
		copy, ok := copies[other]
		if !ok {
			return "", nil
		}
		return copy.Head(ctx)
	})
}

func compatibleWith(name string, s BranchStatus, lookup func(string) (string, error)) bool {
	if name == api.Blueprint || s.Compatible == "" || s.Checked[name] != s.Compatible || s.Checked[api.Blueprint] == "" {
		return false
	}
	for other, id := range s.Checked {
		if other == name {
			continue
		}
		if actual, err := lookup(other); err != nil || actual != id {
			return false
		}
	}
	return true
}
