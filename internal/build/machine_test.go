package build

import (
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// The commands `machine` work before the first `apply`, and with the record afterwards. They write none.
//
// Proves: MACHINES-41, MACHINES-42, MACHINES-110, MACHINES-111, MACHINES-112, SAFETY-1, SAFETY-28
func TestTheCommandsForAMachine(t *testing.T) {
	t.Parallel()
	const thing, unit = "machine/host-store-01", "Machine/store-01"
	w := newWorld(t)
	w.must(os.WriteFile(w.path("by-hand"), nil, 0o600))
	b, end, err := w.open("machine")
	w.must(err)
	defer end()
	s, err := present(t.Context(), b)
	w.must(err)
	change := func(fields in) { w.change(thing, fields) }
	power := func(on bool) error { return b.Power(t.Context(), s.model, "store-01", on) }
	eject := func() error { return b.Eject(t.Context(), s.model, "store-01") }
	expect := func(what string, err error, code string, effects ...string) {
		t.Helper()
		if fail.Code(err) != code {
			t.Errorf("%s ends with %v, not with `%s`", what, err, code)
		}
		for i := range effects {
			effects[i] = unit + " " + effects[i]
		}
		if got := w.fresh("effects"); !slices.Equal(got, effects) {
			t.Errorf("%s does %v, not %v", what, got, effects)
		}
	}

	change(in{"disks": []in{{"kind": "drive", "name": "Disk 0", "serialNumber": "DISK-STORE-01", "wwn": "5000C500A1B2C3D4", "sizeBytes": 480103981056},
		{"kind": "drive", "name": "Disk 1", "serialNumber": "DATA-STORE-01", "wwn": "not reported", "sizeBytes": 5}, {"kind": "drive", "name": "Disk 2", "model": "NVMe", "serialNumber": "MORE"}}})
	facts, err := b.Inspect(t.Context(), s.model, "store-01")
	expect("inspect", err, "")
	want := []Fact{
		{"MAC addresses", "02:00:00:00:01:01", "02:00:00:00:01:01", false},
		{"UUID", "", text(w.thing(thing)["nativeID"]), false},
		{"power", "", "off", false},
		{"medium", "", "empty", false},
		{"root disk", "serialNumber DISK-STORE-01, sizeBytes 480103981056", "serialNumber DISK-STORE-01, sizeBytes 480103981056", false},
		{"data disk", "serialNumber DATA-STORE-01, sizeBytes 1000000000000", "serialNumber DATA-STORE-01, sizeBytes 5", true},
		{"other disk", "", "Disk 2 NVMe serialNumber MORE", false},
	}
	if !reflect.DeepEqual(facts, want) {
		t.Errorf("inspect shows %+v", facts)
	}
	expect("power on", power(true), "", "power: power on")
	expect("power on again", power(true), "")
	expect("power off", power(false), "", "power: power off")
	change(in{"power": "on", "deaf": true})
	expect("power off of a system that does not stop", power(false), "", "power: stop", "power: power off")
	change(in{"power": "on", "medium": in{"owner": "somebody", "from": "url"}})
	expect("eject of others", eject(), "safety.foreign")
	change(in{"medium": in{"owner": b.mark(unit), "from": "url"}})
	expect("eject while an installer can read it", eject(), "machines.refused")
	change(in{"power": "off"})
	expect("eject", eject(), "", "eject: eject")
	expect("eject of nothing", eject(), "")
	if r := w.record(unit); r.State != "" {
		t.Errorf("there is a record: %+v", r)
	}

	b.records[unit] = store.Record{Unit: unit, State: store.Done, Outputs: in{"nativeID": "another"}}
	expect("power on of another machine", power(true), "safety.foreign")
	facts, err = b.Inspect(t.Context(), s.model, "store-01")
	expect("inspect of another machine", err, "")
	if len(facts) == 0 || !facts[1].Differs {
		t.Errorf("inspect names no difference: %+v", facts)
	}
	b.records[unit] = store.Record{Unit: unit, State: store.Done, Outputs: in{"nativeID": w.thing(thing)["nativeID"]}}
	change(in{"power": "on", "medium": in{"owner": b.mark(unit), "from": "url"}})
	expect("eject after the install", eject(), "", "eject: eject")
	expect("power of a machine of others", b.Power(t.Context(), s.model, "controller", false), "machines.refused")
	expect("power of no machine", b.Power(t.Context(), s.model, "nobody", false), "machines.refused")
}

// Proves: TRUST-36
func TestTheLoginOfAMachine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	b, end, err := w.open("ssh")
	w.must(err)
	defer end()
	s, err := present(t.Context(), b)
	w.must(err)
	expect := func(machine, code string) {
		t.Helper()
		if _, err := b.Login(s.model, machine); fail.Code(err) != code {
			t.Errorf("the login of %s ends with %v, not with `%s`", machine, err, code)
		}
	}
	expect("nobody", "machines.refused")
	expect("controller", "")
	expect("store-01", "calls.host-key")
	expect("hub-01", "calls.host-key")
	b.records["Machine/store-01"] = store.Record{Outputs: in{"hostKey": "ssh-ed25519 AAAA"}}
	expect("store-01", "secrets.value-missing")
	b.ring[keyring.Name("login")] = keyring.Value{Type: "sshKeyPair", Parts: map[string][]byte{"ssh-privatekey": []byte("a key")}}
	login, err := b.Login(s.model, "store-01")
	if err != nil || login.HostKey != "ssh-ed25519 AAAA" || login.User != "lifecycle" || !strings.HasPrefix(login.Address, "192.0.2.") {
		t.Errorf("the login is %+v: %v", login, err)
	}
}
