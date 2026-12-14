package cli

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os/user"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

type policyGrant struct {
	Name     string               `json:"name"`
	Subjects []api.SessionSubject `json:"subjects"`
	Machines []string             `json:"machines"`
}

func validateGrants(spec *api.SessionAccessPolicySpec, objects []api.Object) ([]policyGrant, error) {
	machines := map[string]*api.MachineSpec{}
	for _, o := range objects {
		if m, ok := o.Spec.(*api.MachineSpec); ok {
			machines[o.Metadata.Name] = m
		}
	}
	grants := []policyGrant{}
	for _, g := range spec.Grants {
		invalid := fmt.Errorf("access.policy-invalid: check subjects and targets of grant %s", g.Name)
		for _, s := range g.Subjects {
			if s.User != "" {
				if _, err := user.Lookup(s.User); err != nil {
					return nil, invalid
				}
			} else if _, err := user.LookupGroup(s.Group); err != nil {
				return nil, invalid
			}
		}
		names := map[string]bool{}
		for _, t := range g.Targets {
			matched := 0
			for _, o := range objects {
				if !t.Matches(o) {
					continue
				}
				matched++
				switch m := o.Spec.(type) {
				case *api.MachineSpec:
					if m.Access != nil && m.Access.Local != nil {
						if len(t.Names) > 0 {
							return nil, invalid
						}
						continue
					}
					names[o.Metadata.Name] = true
				case *api.OpenShiftClusterSpec:
					for _, n := range m.Nodes {
						names[n.MachineRef] = true
					}
				case *api.CephClusterSpec:
					for _, h := range m.Topology.Hosts {
						names[h.MachineRef] = true
					}
				}
			}
			if len(t.Names) > 0 && matched != len(t.Names) {
				return nil, invalid
			}
		}
		for n := range names {
			m := machines[n]
			if m == nil {
				return nil, invalid
			}
			if m.Access != nil && m.Access.Local != nil {
				delete(names, n)
			}
		}
		grants = append(grants, policyGrant{g.Name, g.Subjects, slices.Sorted(maps.Keys(names))})
	}
	return grants, nil
}

func (c *command) policy(ctx context.Context) error {
	active, err := c.Store.Open(c.context)
	if err != nil {
		return err
	}
	c.context = active.Name
	if c.path == "access show" {
		doc, err := c.Store.Policy(active)
		if err != nil {
			return err
		}
		if d := c.delegate; d != nil {
			if doc.Kind != "" {
				doc, err = d.filter(doc)
				if err != nil {
					return err
				}
			}
			if err = d.audit(ctx, c.path, "", "", "admitted"); err != nil {
				return denied
			}
			d.admitted = true
		}
		if doc.Kind != "" {
			c.result = doc
		}
		return nil
	}
	unlock, err := active.Maintenance()
	if err != nil {
		return err
	}
	defer unlock()
	if c.path == "access delete" {
		if err = c.authorize(map[string]any{"deletePolicy": active.Name, "contextID": active.ID}); err != nil || c.dry {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		return c.Store.ReplacePolicy(active, nil)
	}
	if c.file == "" {
		return invalid("specify --from-file")
	}
	data, err := c.Reader.ReadFile(ctx, c.file, 1<<20)
	if err != nil {
		return err
	}
	docs, err := api.Decode(data)
	if err != nil || len(docs) != 1 || docs[0].Kind != api.SessionAccessPolicy {
		return errors.New("access.policy-invalid: expected one SessionAccessPolicy")
	}
	doc := docs[0]
	b, head, err := c.load(ctx)
	if err != nil {
		return err
	}
	grants, err := validateGrants(doc.Spec.(*api.SessionAccessPolicySpec), b.Objects)
	if err != nil {
		return err
	}
	if err = c.authorize(map[string]any{"commit": head, "contextID": active.ID, "policy": doc, "resolved": grants}); err != nil || c.dry {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return c.Store.ReplacePolicy(active, &doc)
}
