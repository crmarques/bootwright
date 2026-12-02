package lifecycle

import (
	"context"
	"reflect"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

// keyedCapability names fixed key roles and access credentials for every
// block, as a frozen request would.
type keyedCapability struct {
	Capability
	roles  []secrets.KeyReference
	access []string
}

func (c keyedCapability) KeyRoles(reconciliation.Block) ([]secrets.KeyReference, error) {
	return c.roles, nil
}

func (c keyedCapability) SecretClasses(reconciliation.Block) (secrets.Classes, error) {
	return secrets.Classes{}.Add(secrets.AccessCredential, c.access...), nil
}

// The pairs a bind compares come from the blocks' key roles and the role
// table: a host key differs from every key and the fleet key from every access
// key, while two Machine access keys may be one key.
func TestDistinctKeysFollowTheRoleTable(t *testing.T) {
	install := CapabilityBinding{Kind: "Machine", Implementation: "install"}
	provided := CapabilityBinding{Kind: "Machine", Implementation: "provided"}
	service := Service{capabilities: boundResolver{
		install:  keyedCapability{roles: []secrets.KeyReference{{Name: "fleet", Role: api.FleetKeyRole}, {Name: "host", Role: api.HostKeyRole}}, access: []string{"hypervisor"}},
		provided: keyedCapability{access: []string{"operator", "hypervisor"}},
	}}
	block := func(id, implementation string) reconciliation.Block {
		return reconciliation.Block{BlockDefinition: reconciliation.BlockDefinition{ID: id, Kind: "Machine", Implementation: implementation}}
	}
	blocks := []reconciliation.Block{block("install", "install"), block("provided", "provided"), block("unknown", "absent")}
	distinct, err := service.distinctKeys(blocks, []string{"fleet", "host", "hypervisor", "operator"})
	if unbound, _ := service.distinctKeys(blocks, []string{"fleet", "operator"}); len(unbound) != 1 {
		t.Fatalf("a Secret this operation binds nowhere was paired: %+v", unbound)
	}
	key := func(name string, role api.KeyRole) secrets.KeyReference {
		return secrets.KeyReference{Name: name, Role: role}
	}
	want := []secrets.DistinctKeys{
		{First: key("fleet", api.FleetKeyRole), Second: key("host", api.HostKeyRole)},
		{First: key("fleet", api.FleetKeyRole), Second: key("hypervisor", api.MachineAccessKeyRole)},
		{First: key("fleet", api.FleetKeyRole), Second: key("operator", api.MachineAccessKeyRole)},
		{First: key("host", api.HostKeyRole), Second: key("hypervisor", api.MachineAccessKeyRole)},
		{First: key("host", api.HostKeyRole), Second: key("operator", api.MachineAccessKeyRole)},
	}
	if err != nil || !reflect.DeepEqual(distinct, want) {
		t.Fatalf("distinct keys = %+v, %v, want %+v", distinct, err, want)
	}
}

// A fresh apply hands its bind the pairs its blocks' roles require to differ,
// and a staged destroy's rebind of an access credential hands its rebind the
// pairs that credential is in, so custody compares the keys in both.
func TestBindAndRebindCarryTheDistinctKeyPairs(t *testing.T) {
	t.Parallel()
	h := newHarness(t, "a")
	h.capability.secrets = []string{"artifact-server-tls", "fleet-key", "host-key"}
	h.binder.material["fleet-key"], h.binder.material["host-key"] = secrets.NewMaterial(nil), secrets.NewMaterial(nil)
	h.capability.keyRoles = map[string][]secrets.KeyReference{"a": {{Name: "fleet-key", Role: api.FleetKeyRole}, {Name: "host-key", Role: api.HostKeyRole}}}
	if _, err := h.service.Apply(context.Background(), ApplyRequest{ContextName: testContextName, SkipConfirmation: true}); err != nil {
		t.Fatalf("the apply: %+v", diagnostics.Of(err))
	}
	fleetAndHost := secrets.DistinctKeys{First: secrets.KeyReference{Name: "fleet-key", Role: api.FleetKeyRole}, Second: secrets.KeyReference{Name: "host-key", Role: api.HostKeyRole}}
	if len(h.binder.binds) != 1 || !reflect.DeepEqual(h.binder.binds[0].Distinct, []secrets.DistinctKeys{fleetAndHost}) {
		t.Fatalf("the bind received %+v", h.binder.binds)
	}

	rebound := reboundAdminHarness(t)
	rebound.capability.keyRoles = map[string][]secrets.KeyReference{"cluster": {{Name: "unbound-key", Role: api.FleetKeyRole}}}
	reboundAndRestored(t, rebound)
	if len(rebound.binder.rebinds) == 0 || len(rebound.binder.rebinds[0].Distinct) != 0 || !reflect.DeepEqual(rebound.binder.rebinds[0].Rotating, []string{"bmc"}) {
		t.Fatalf("the rebind received %+v", rebound.binder.rebinds)
	}
	if restored := rebound.binder.binds[len(rebound.binder.binds)-1]; len(rebound.binder.binds) < 2 || len(restored.Kept) == 0 {
		t.Fatalf("the restoring apply's bind named no kept binding to compare with: %+v", rebound.binder.binds)
	}
}
