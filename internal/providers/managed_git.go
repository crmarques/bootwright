package providers

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/addons/gitserver"
	"github.com/crmarques/bootwright/addons/gitserver/registry"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

var grantRefused = gitserver.Refused

type grantState = gitserver.State

// The native ID is stable across management token renewal. Each grant generation
// has separate encrypted read and write slots, so a fetch never opens a writer.
type managedGrants struct {
	store        workspace.Context
	key, version string
}

func (g gitServer) grants() managedGrants {
	m := g.spec.Managed
	return g.generation(g.op.SecretVersions[m.ManagementTokenRef])
}

func (g gitServer) managedBase() (gitAccess, error) {
	m := g.spec.Managed
	for _, binding := range g.b.Bindings {
		if binding.BindingRef != m.AddonBindingRef {
			continue
		}
		run := g.b.Runs[binding.ID()]
		if g.gitAdapter(g.b.Packages[run.Binding.Addon]) == nil {
			return gitAccess{}, grantRefused
		}
		endpoint, err := url.Parse(m.URL)
		if err != nil {
			return gitAccess{}, grantRefused
		}
		host, _, err := delivery.ResolveInput(g.b, run, "host")
		if err != nil || host != endpoint.Hostname() {
			return gitAccess{}, grantRefused
		}
		_, trust, err := delivery.ResolveInput(g.b, run, "trustBundle")
		if err != nil || trust == "" || g.op.SecretVersions[trust] == "" || g.op.SecretVersions[m.ManagementTokenRef] == "" {
			return gitAccess{}, engine.AwaitingInput
		}
		ca, err := g.secret(trust)
		if err != nil {
			return gitAccess{}, err
		}
		a := gitAccess{base: m.URL, namespace: m.Namespace, pins: map[string]string{trust: g.op.SecretVersions[trust], m.ManagementTokenRef: g.op.SecretVersions[m.ManagementTokenRef]}}
		a.reader.CA = ca["ca.crt"]
		if len(a.reader.CA) == 0 {
			return gitAccess{}, grantRefused
		}
		return a, nil
	}
	return gitAccess{}, grantRefused
}

// gitAdapters selects the factory for a package. A nil value uses the
// trusted registry; tests inject one to run against a Fake.
type gitAdapters func(addons.Package) gitserver.Factory

func (p *runtime) gitAdapter(pkg addons.Package) gitserver.Factory {
	if p.adapters != nil {
		return p.adapters(pkg)
	}
	return registry.Lookup(pkg)
}

func (g gitServer) adapter() (api.AddonRef, gitserver.Factory) {
	for _, binding := range g.b.Bindings {
		if binding.BindingRef == g.spec.Managed.AddonBindingRef {
			ref := g.b.Runs[binding.ID()].Binding.Addon
			return ref, g.gitAdapter(g.b.Packages[ref])
		}
	}
	return api.AddonRef{}, nil
}

type managedServer struct {
	gitserver.Server
	namespaceID int64
}

func (g gitServer) management(a gitAccess) (managedServer, error) {
	_, factory := g.adapter()
	if factory == nil {
		return managedServer{}, grantRefused
	}
	parts, err := g.secret(g.spec.Managed.ManagementTokenRef)
	if err != nil {
		return managedServer{}, err
	}
	if len(parts["token"]) == 0 {
		return managedServer{}, grantRefused
	}
	grants := g.grants()
	saved, err := grants.store.Outputs(grants.key, "namespace")
	if err != nil {
		return managedServer{}, err
	}
	var id int64
	if len(saved) > 0 {
		id, err = strconv.ParseInt(string(saved["id"]), 10, 64)
		if err != nil || id <= 0 {
			return managedServer{}, grantRefused
		}
	}
	config := gitserver.Config{URL: a.base, CA: a.reader.CA, Namespace: a.namespace, NamespaceID: id, Token: string(parts["token"]), Marker: "GitOps automation " + grants.key}
	for _, binding := range g.b.Bindings {
		if binding.BindingRef == g.spec.Managed.AddonBindingRef {
			cfg, err := addons.AutomaticManagement(g.b.Runs[binding.ID()])
			if err != nil {
				return managedServer{}, err
			}
			if cfg != nil {
				config.OwnerUsername = cfg.Account.Username
			}
		}
	}
	return managedServer{factory(config), id}, nil
}

func (p managedGrants) SaveNamespace(id int64) error {
	if id <= 0 {
		return grantRefused
	}
	return p.store.SaveOutputs(p.key, "namespace", map[string][]byte{"id": []byte(fmt.Sprint(id))})
}
func (p managedGrants) Load(role string) (map[string][]byte, error) {
	if role != "reader" && role != "writer" {
		return nil, grantRefused
	}
	return p.store.Outputs(p.key+"/"+role, p.version)
}
func (p managedGrants) Save(role string, parts map[string][]byte) error {
	if role != "reader" && role != "writer" {
		return grantRefused
	}
	return p.store.SaveOutputs(p.key+"/"+role, p.version, parts)
}
func (p managedGrants) reconcile(ctx context.Context, server managedServer, write bool) (gitserver.Status, error) {
	return server.Reconcile(ctx, p, p.version, write)
}

type managedProject struct {
	gitserver.Repository
	access gitAccess
	name   string
}

func (d publication) projectAPI(ctx context.Context, a gitAccess, step string) (managedProject, error) {
	return d.projectFor(ctx, a, step, "")
}
func (d publication) projectFor(ctx context.Context, a gitAccess, step, operation string) (managedProject, error) {
	if err := ctx.Err(); err != nil {
		return managedProject{}, err
	}
	server, err := d.management(a)
	if err != nil || server.namespaceID <= 0 {
		return managedProject{}, grantRefused
	}
	name := "bw-" + digest([]string{d.active.ID, step})[:32]
	if operation == "" {
		operation = name + "-admin"
	}
	p := gitserver.Project{Path: api.GitProjectPath(d.repo.Project), Branch: a.reader.Branch, Marker: "Bootwright " + digest([]string{d.active.ID, d.name}), ReaderName: name, Operation: operation}
	return managedProject{server.Repository(p), a, name}, nil
}
func (p managedProject) verifyProtected(ctx context.Context, project string) error {
	state, err := p.Inspect(ctx)
	if err != nil || state.NamespaceID <= 0 || !state.Protected || state.Project <= 0 || fmt.Sprint(state.Project) != project || state.Pending != 0 {
		return grantRefused
	}
	return nil
}

func (p managedGrants) login(role string, ca []byte) (workspace.HTTPSRemote, error) {
	parts, err := p.store.Outputs(p.key+"/"+role, p.version)
	if err != nil {
		return workspace.HTTPSRemote{}, err
	}
	if len(parts) == 0 {
		return workspace.HTTPSRemote{}, engine.AwaitingInput
	}
	grant, err := gitserver.DecodeControllerGrant(parts)
	if err != nil {
		return workspace.HTTPSRemote{}, err
	}
	if _, err := grant.Expiry(); err != nil {
		return workspace.HTTPSRemote{}, err
	}
	return gitLogin(parts, ca)
}

func (g gitServer) configure(ctx context.Context, write bool) (engine.Observation, error) {
	a, err := g.managedBase()
	if err != nil {
		return engine.Observation{}, err
	}
	server, err := g.management(a)
	if err != nil {
		return engine.Observation{}, err
	}
	p := g.grants()
	status, err := p.reconcile(ctx, server, write)
	if err != nil {
		return engine.Observation{}, err
	}
	o := engine.Observation{Pin: digest(a.pins), State: "absent", Stopped: true, RetrySafe: true}
	if status.Ready {
		o.State, o.Verified, o.Refresh, o.Identity = "present", true, true, a.base
		o.Note = "Private Git namespace and separate controller grants verified."
	}
	if status.Expiring {
		o.Note = "secrets.expires-soon"
	}
	return o, nil
}

func (g gitServer) TrustSource() string {
	if m := g.spec.Managed; m != nil {
		ref, _ := g.adapter()
		return ref.Name + " " + ref.Version + " at " + strings.TrimSuffix(m.URL, "/") + "/" + m.Namespace + " private namespace and controller grants via " + m.ManagementTokenRef
	}
	return ""
}
