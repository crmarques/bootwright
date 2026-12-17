package providers

import (
	"cmp"
	"context"
	"errors"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// SSHContact resolves only the public dial target. Discovery must work
// without a keyring and cannot authenticate.
func SSHContact(name string, m *api.MachineSpec, objects []api.Object) (runner.SSH, error) {
	if m.OS.Install != nil || m.OS.ClusterInstalled != nil {
		host := runner.SSH{User: "lifecycle", Port: 22, Sudo: true}
		if m.OS.ClusterInstalled != nil {
			host.User = "core"
		}
		if n := m.Network; n != nil {
			for _, addr := range n.Addresses {
				if addr.Name == n.InstallAddressRef || len(n.Addresses) == 1 && n.InstallAddressRef == "" {
					host.Address = addr.Address
					return host, nil
				}
			}
		}
		return host, runner.InvalidAccess
	}
	if m.OS.Provided == nil || m.Access == nil || m.Access.SSH == nil {
		return runner.SSH{}, errors.New("access.not-applicable")
	}
	a := m.Access.SSH
	target := runner.SSH{Port: 22, User: a.User, Sudo: a.Privilege != "root"}
	if a.Port != nil {
		target.Port = *a.Port
	}
	contacts := map[string]string{}
	for _, o := range objects {
		if env, ok := o.Spec.(*api.EnvironmentSpec); ok {
			contacts["fqdn"] = name + "." + cmp.Or(env.Domains.Machines, env.Domains.Base)
		}
	}
	if m.Network != nil {
		for _, c := range m.Network.Contacts {
			contacts[c.Name] = c.Address
		}
	}
	ref := a.AddressRef
	if ref == "" {
		ref = "ssh"
		if contacts[ref] == "" {
			ref = "fqdn"
		}
	}
	target.Address = contacts[ref]
	if target.Address == "" {
		return target, diagnostics.ErrAccessNotReady
	}
	return target, nil
}

type remoteAccess struct{ host runner.SSH }

func remote(active workspace.Context, pins map[string]string, name string, m *api.MachineSpec, objects []api.Object) (remoteAccess, error) {
	h, err := SSHContact(name, m, objects)
	if err != nil {
		return remoteAccess{}, err
	}
	hosts, err := active.Hosts()
	if err != nil {
		return remoteAccess{}, err
	}
	if pin, ok := hosts.Find(name); ok && pin.Address == h.Address && pin.Port == h.Port {
		h.HostKey = pin.HostKey()
	}
	h.PrivateKey = func() ([]byte, error) {
		ref := loginKey(name, m, objects)
		if ref == "" {
			return nil, runner.InvalidAccess
		}
		key, _, err := credentials(active, pins)(ref, "")
		if err != nil {
			return nil, err
		}
		return key["ssh-privatekey"], nil
	}
	return remoteAccess{h}, nil
}

func (d remoteAccess) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	if err := d.host.Check(ctx); err != nil {
		return engine.Observation{}, err
	}
	id := d.host.HostKey.Fingerprint()
	return engine.Observation{State: "present", Identity: id, Pin: id, Verified: true, Refresh: true}, nil
}
func (remoteAccess) Act(context.Context, plan.Step, engine.Record) error {
	return errors.New("provided machine cannot be created")
}

type remoteRunner interface {
	Remote(context.Context, runner.SSH, runner.Book, any) ([]byte, error)
}
type placement struct {
	runner  remoteRunner
	runtime *runtime
	name    string
}

func (p placement) Local(ctx context.Context, book runner.Book, variables any) ([]byte, error) {
	// A service may be planned before its host exists. Resolve the
	// installed login only after a completed installation has pinned it.
	id := "Machine/" + p.name
	state, err := p.runtime.active.Records()
	if err != nil {
		return nil, err
	}
	rec := state.Records[id]
	if rec.Outcome != "done" {
		return nil, engine.AwaitingInput
	}
	if rec.Object != id || rec.Identity == "" || rec.Request != p.runtime.steps[id].Request {
		return nil, installUnverified
	}
	host, err := p.runtime.machine(p.name)
	if err != nil {
		return nil, err
	}
	proof := engine.Receipt{Kind: "HostKey", Name: p.name, UID: host.HostKey.Fingerprint(), Basis: rec.Identity}
	if !slices.Contains(rec.Receipts, proof) {
		return nil, runner.Untrusted
	}
	return p.runner.Remote(ctx, host, book, variables)
}
