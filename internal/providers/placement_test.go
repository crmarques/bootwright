package providers

import (
	"context"
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
	"github.com/crmarques/bootwright/internal/trust"
	"github.com/crmarques/bootwright/internal/workspace"
)

type placementFixture struct{ calls int }

func (f *placementFixture) Remote(_ context.Context, h runner.SSH, bk runner.Book, _ any) ([]byte, error) {
	book := bk.Path
	if h.User != "lifecycle" || !h.Sudo || h.Port != 22 || h.HostKey.Validate() != nil || book != "observation" {
		return nil, runner.InvalidAccess
	}
	f.calls++
	return nil, nil
}

func TestInstalledPlacement(t *testing.T) {
	rt := platformRuntime(t)
	ctx := t.Context()
	store := workspace.Store{Root: t.TempDir(), Account: "tester"}
	active, err := store.Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	rt.active = active
	const name = "ceph-dc1-01"
	const id = "Machine/" + name
	m := rt.index[id].Spec.(*api.MachineSpec)
	host, err := SSHContact(name, m, rt.b.Objects)
	if err != nil {
		t.Fatal(err)
	}
	o := api.Object{Kind: api.NTPServer, Metadata: api.Metadata{Name: "time"}, Spec: &api.NTPServerSpec{Managed: &api.ManagedNTPServer{ManagedService: api.ManagedService{MachineRef: name, BindAddress: host.Address}}}}
	svc, err := services.NewManaged(nil, nil, "test", active.ID, "op", o, rt.b.Objects)
	if err != nil || svc.RemoteMachine() != name {
		t.Fatal(err)
	}
	fixture := &placementFixture{}
	p := placement{fixture, rt, name}
	if _, err = p.Local(ctx, runner.Book{Path: "observation"}, nil); !errors.Is(err, engine.AwaitingInput) {
		t.Fatal(err)
	}
	keys, err := workspace.NewHostKey()
	if err != nil {
		t.Fatal(err)
	}
	key, err := trust.ParseAuthorizedKey(strings.TrimSpace(string(keys["ssh-publickey"])))
	if err != nil {
		t.Fatal(err)
	}
	if err = active.PinInstalledHost(name, host.Address, key); err != nil {
		t.Fatal(err)
	}
	rec := engine.Record{Object: id, Request: rt.steps[id].Request, Identity: "owned", Outcome: "done", Receipts: []engine.Receipt{{Kind: "HostKey", Name: name, Basis: "owned", UID: "wrong"}}}
	state := &engine.State{Last: &engine.Operation{ID: "op-" + strings.Repeat("a", 32), Plan: &plan.Plan{}}, Records: map[string]engine.Record{id: rec}}
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	if _, err = p.Local(ctx, runner.Book{Path: "observation"}, nil); !errors.Is(err, runner.Untrusted) || fixture.calls != 0 {
		t.Fatal(err, fixture.calls)
	}
	rec.Receipts[0].UID = key.Fingerprint()
	if err = active.Save(state); err != nil {
		t.Fatal(err)
	}
	if _, err = p.Local(ctx, runner.Book{Path: "observation"}, nil); err != nil || fixture.calls != 1 {
		t.Fatal(err, fixture.calls)
	}
	m.OS = api.MachineOS{Provided: &struct{}{}}
	m.Access = &api.MachineAccess{SSH: &api.MachineSSH{User: "root"}}
	if _, err = services.NewManaged(nil, nil, "test", active.ID, "op", o, rt.b.Objects); err == nil {
		t.Fatal("allowed a provided remote machine")
	}
}

func TestServiceImagePins(t *testing.T) {
	ctx := t.Context()
	m := &api.MachineSpec{Access: &api.MachineAccess{Local: &struct{}{}}}
	objects := []api.Object{{Kind: api.Machine, Metadata: api.Metadata{Name: "host"}, Spec: m}}
	prepare := func(tag string) (*plan.Plan, map[string]engine.Driver) {
		p := &plan.Plan{}
		drivers := map[string]engine.Driver{}
		for _, name := range []string{"one", "two"} {
			o := api.Object{Kind: api.NTPServer, Metadata: api.Metadata{Name: name}, Spec: &api.NTPServerSpec{Managed: &api.ManagedNTPServer{ManagedService: api.ManagedService{MachineRef: "host", BindAddress: "192.0.2.7", Image: tag}}}}
			svc, err := services.NewManaged(nil, nil, "lab", "owner", "op", o, objects)
			if err != nil {
				t.Fatal(err)
			}
			p.Steps = append(p.Steps, plan.Step{ID: o.Identity()})
			drivers[o.Identity()] = svc
		}
		return p, drivers
	}
	const tag = "registry.example.test:8443/team/time:2"
	count := 0
	sum := "sha256:" + strings.Repeat("a", 64)
	lookup := func(_ runner.RegistryLogin, _ context.Context, ref string) (string, error) {
		if ref != tag {
			t.Fatal(ref)
		}
		count++
		return sum, nil
	}
	state := &engine.State{Records: map[string]engine.Record{}}
	p, drivers := prepare(tag)
	if err := pinServiceImages(ctx, p, drivers, state, true, lookup); err != nil || count != 1 {
		t.Fatal(err, count)
	}
	for _, s := range p.Steps {
		if s.ServiceImage != "registry.example.test:8443/team/time@"+sum || s.ServiceTag != tag || s.Request == "" {
			t.Fatal(s)
		}
		state.Records[s.ID] = engine.Record{ServiceImage: s.ServiceImage, ServiceTag: s.ServiceTag}
	}
	sum = "sha256:" + strings.Repeat("b", 64)
	offline, drivers := prepare(tag)
	if err := pinServiceImages(ctx, offline, drivers, state, false, lookup); err != nil || count != 1 || offline.Steps[0].Request != p.Steps[0].Request {
		t.Fatal(err, count)
	}
	changed, drivers := prepare(tag)
	if err := pinServiceImages(ctx, changed, drivers, state, true, lookup); err != nil || count != 2 || changed.Steps[0].Request == p.Steps[0].Request {
		t.Fatal(err, count)
	}
	changed, drivers = prepare(tag + "1")
	if err := pinServiceImages(ctx, changed, drivers, state, false, lookup); err != nil || count != 2 || changed.Steps[0].ServiceImage != "" {
		t.Fatal("borrowed a pin across tags")
	}

	// SERVICES-5, SERVICES-46. A direct site cannot establish that
	// another site can resolve the same tag through its required proxy.
	const proxy = "http://proxy.example.test:3128"
	m.EgressProfileRef = "site"
	objects = append(objects,
		api.Object{Kind: api.EgressProfile, Metadata: api.Metadata{Name: "site"}, Spec: &api.EgressProfileSpec{ProxyRef: "gateway"}},
		api.Object{Kind: api.Proxy, Metadata: api.Metadata{Name: "gateway"}, Spec: &api.ProxySpec{External: &api.ExternalProxy{HTTPSProxy: proxy}}},
	)
	routed, remote := prepare(tag)
	m.EgressProfileRef = ""
	direct, local := prepare(tag)
	id := routed.Steps[1].ID
	local[id] = remote[id]
	offlineSite := func(r runner.RegistryLogin, ctx context.Context, ref string) (string, error) {
		if r.Proxy == proxy {
			return "", errors.New("unavailable")
		}
		return lookup(r, ctx, ref)
	}
	if err := pinServiceImages(ctx, direct, local, state, true, offlineSite); err == nil {
		t.Fatal("reused direct resolution across an unavailable site proxy")
	}
}
