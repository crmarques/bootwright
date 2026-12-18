package providers

import (
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/plan"
)

// PACKAGES-58: only binding values and pinned Secret versions reach the
// effect, never Secret content or host output.
func (d *playStep) inputTrust(s plan.Step) (object, error) {
	if d.step.Ansible == nil || d.step.Ansible.Trust == nil {
		return nil, nil
	}
	t := d.step.Ansible.Trust
	set, _, err := delivery.ResolveInput(d.b, d.run, t.InputRef)
	if err != nil {
		return nil, err
	}
	switch v := set.(type) {
	case string:
		if v == "" {
			return nil, nil
		}
	case bool:
		if !v {
			return nil, nil
		}
	default:
		return nil, nil
	}
	inputs := object{t.InputRef: set}
	for _, name := range t.Shows {
		if inputs[name], _, err = delivery.ResolveInput(d.b, d.run, name); err != nil {
			return nil, err
		}
	}
	effect := object{"class": "trust", "action": t.Action, "object": string(d.binding.TargetKind) + "/" + d.binding.TargetName,
		"binding": d.binding.BindingRef, "step": s.ID, "request": s.Request, "inputs": inputs}
	secrets := object{}
	for _, name := range d.step.Ansible.Secrets {
		_, ref, err := delivery.ResolveInput(d.b, d.run, name)
		if err != nil {
			return nil, err
		}
		if ref == "" {
			continue
		}
		version := ""
		if d.op != nil {
			version = d.op.SecretVersions[ref]
		}
		secrets[name] = object{"secret": ref, "version": version}
	}
	if len(secrets) > 0 {
		effect["secrets"] = secrets
	}
	return effect, nil
}
