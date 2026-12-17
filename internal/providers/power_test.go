package providers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

type powerBMC struct {
	*controller
	power, media string
	writes       int
}

func (f *powerBMC) Local(ctx context.Context, bk runner.Book, vars any) ([]byte, error) {
	book := bk.Path
	if strings.HasPrefix(book, "substrate/") {
		return f.controller.Local(ctx, bk, vars)
	}
	v := vars.(object)
	prefix := "bootwright_machine_power_"
	if book == "machine/power_read.yml" {
		prefix += "read_"
	} else if book != "machine/power.yml" {
		f.t.Fatal(book)
	}
	values := v[prefix+"values"].(object)
	if values["pinnedUUIDBase64"] == nil || values["pinnedSerialBase64"] == nil || values["expectedMACsBase64"] == nil {
		f.t.Fatal("no proof")
	}
	req := v[prefix+"request"].(object)
	e := object{"request": v[prefix+"digest"]}
	if req["verb"] == nil {
		media := "none"
		if f.media != "" {
			media = "present"
		}
		e["machines"] = []MachineState{{Name: "node", Power: f.power, Media: media, MediaDigest: f.media}}
	} else {
		f.writes++
		e["machine"] = "node"
		e["previous"] = f.power
		switch req["verb"] {
		case "stop":
			f.power = "off"
		case "start", "restart":
			f.power = "on"
		case "restart-bmc":
		case "eject-media":
			if f.media == "" || req["mediaIdentity"] != f.media {
				f.t.Fatal("unbound eject")
			}
			f.media = ""
			e["media"] = "none"
		default:
			f.t.Fatal(req["verb"])
		}
		e["power"] = f.power
		e["postcondition"] = true
	}
	return json.Marshal(object{"evidence": e})
}

// Proves: MACHINES-41, MACHINES-42, MACHINES-44, MACHINES-45, MACHINES-63, MACHINES-64, SAFETY-13, SAFETY-16
func TestPowerHardwareBeforeInstall(t *testing.T) {
	ctx := t.Context()
	store := workspace.Store{Root: t.TempDir(), Account: "operator"}
	active, err := store.Init(ctx, "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &powerBMC{controller: &controller{t: t, uuid: "11111111-1111-1111-1111-111111111111", mac: "00:00:5e:00:53:01"}, power: "on"}
	host := &api.BareMetalHostSpec{BMC: api.MachineBMC{Address: "https://bmc.example.test/redfish/v1/Systems/1", CredentialsRef: "login", TLS: &api.BMCTLS{TrustBundleRef: "ca"}}, NICs: []api.PhysicalNIC{{Name: "eth0", MACAddress: c.mac}}}
	spec := &api.MachineSpec{Hardware: &api.MachineHardware{HostRef: "host"}}
	step := plan.Step{ID: "Machine/node", Object: "Machine/node", Request: strings.Repeat("a", 64)}
	run := engine.Execution{Operation: &engine.Operation{Plan: &plan.Plan{Steps: []plan.Step{step}}}, State: &engine.State{Records: map[string]engine.Record{}}}
	target, err := PhysicalControl(store, active, "node", spec, host, c, run)
	if err != nil {
		t.Fatal(err)
	}
	d := target.driver.(*physical)
	d.read = func(string, string) (map[string][]byte, map[string][]byte, error) {
		return map[string][]byte{"username": []byte("operator"), "password": []byte("fake")}, map[string][]byte{"ca.crt": []byte("fixture")}, nil
	}
	d.identity = func() (controllerIdentity, error) {
		return controllerIdentity{uuid: "44444444-4444-4444-4444-444444444444", addresses: []string{"00:00:5e:00:53:02"}}, nil
	}
	target.BindMedia(active, run.State)
	seen, err := target.Check(ctx, "check")
	if err != nil || seen.Power != "on" || seen.Identity == "" || c.writes != 0 {
		t.Fatal(seen, err)
	}
	claim, ok := target.Reservation()
	if !ok || store.RequireReservation(claim) == nil {
		t.Fatal("read reserved hardware")
	}
	if _, err = target.Change(ctx, "stop", true, seen); err == nil || c.writes != 0 {
		t.Fatal("missing reservation")
	}
	if err = store.ReserveHardware([]workspace.MachineClaim{claim}); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"stop", "start", "restart", "restart-bmc", "eject-media"} {
		if verb == "eject-media" {
			c.media = strings.Repeat("a", 64)
		}
		before, err := target.Check(ctx, verb)
		if err != nil || before.Unrecorded != (verb == "eject-media") {
			t.Fatal(verb, before, err)
		}
		if _, err = target.Change(ctx, verb, verb == "stop", before); err != nil {
			t.Fatal(verb, err)
		}
	}
	if c.writes != 5 || len(run.State.Records) != 0 {
		t.Fatal("unexpected effects")
	}
	// A later command reviews a new insertion with a new control.
	next := *target
	next.mediaID = ""
	target = &next
	c.media = strings.Repeat("b", 64)
	if _, err = target.Check(ctx, "restart-bmc"); err == nil {
		t.Fatal("occupied media")
	}
	target.media = func() (string, error) { return strings.Repeat("a", 64), nil }
	if _, err = target.Check(ctx, "eject-media"); err == nil {
		t.Fatal("ignored receipt mismatch")
	}
	target.media = func() (string, error) { return c.media, nil }
	if before, err := target.Check(ctx, "eject-media"); err != nil || before.Unrecorded {
		t.Fatal("recorded media", err)
	}
	c.uuid = "22222222-2222-2222-2222-222222222222"
	if _, err = target.Check(ctx, "stop"); !errors.Is(err, diagnostics.ErrIdentityMismatch) {
		t.Fatal(err)
	}
	c.uuid = "44444444-4444-4444-4444-444444444444"
	if _, err = target.Check(ctx, "stop"); !errors.Is(err, controllerTarget) {
		t.Fatal(err)
	}
	run.State.Records[step.ID] = engine.Record{Object: step.ID, Request: "stale", Outcome: "done"}
	if _, err = PhysicalControl(store, active, "node", spec, host, c, run); !errors.Is(err, powerRefused) {
		t.Fatal("ignored stale record")
	}
}

// Proves: SAFETY-38
func TestSharedBMCResource(t *testing.T) {
	a := BMCResource("https://rack.example.test/redfish/v1/Systems/A")
	b := BMCResource("https://RACK.example.test:443/redfish/v1/Systems/B")
	if a == "" || a != b || a == BMCResource("https://other.example.test/redfish/v1/Systems/A") {
		t.Fatal(a, b)
	}
}
