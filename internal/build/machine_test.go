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
	machine := s.model.Object("Machine", "store-01")
	change := func(fields in) { w.Change(thing, fields) }
	power := func(on bool) error { return b.Power(t.Context(), s.model, machine, on) }
	eject := func() error { return b.Eject(t.Context(), s.model, machine) }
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
	facts, err := b.Inspect(t.Context(), s.model, machine)
	expect("inspect", err, "")
	want := []Fact{
		{"MAC addresses", "02:00:00:00:01:01", "02:00:00:00:01:01", false, false},
		{"UUID", "", text(w.Thing(thing)["nativeID"]), false, false},
		{"power", "", "off", false, false},
		{"medium", "", "empty", false, false},
		{"root disk", "serialNumber DISK-STORE-01, sizeBytes 480103981056", "serialNumber DISK-STORE-01, sizeBytes 480103981056", false, false},
		{"data disk", "serialNumber DATA-STORE-01, sizeBytes 1000000000000", "serialNumber DATA-STORE-01, sizeBytes 5", true, false},
		{"other disk", "", "Disk 2 NVMe serialNumber MORE", false, false},
	}
	if !reflect.DeepEqual(facts, want) {
		t.Errorf("inspect shows %+v", facts)
	}
	change(in{"disks": []in{{"kind": "drive", "serialNumber": "DISK-STORE-01", "sizeBytes": 480000000000}, {"kind": "drive", "serialNumber": "DATA-STORE-01", "sizeBytes": 980000000000}}})
	facts, err = b.Inspect(t.Context(), s.model, machine)
	expect("inspect of rounded sizes", err, "")
	if root, data := facts[4], facts[5]; !root.Rounded || root.Differs || !strings.HasSuffix(root.Reported, "sizeBytes 480000000000") || data.Rounded || !data.Differs {
		t.Errorf("inspect shows rounded sizes as %+v", facts[4:])
	}
	change(in{"disks": []in{{"kind": "drive", "serialNumber": "DATA-STORE-01", "sizeBytes": 1001000000000}}})
	facts, err = b.Inspect(t.Context(), s.model, machine)
	expect("inspect of two whole sizes", err, "")
	if data := facts[5]; data.Rounded || !data.Differs {
		t.Errorf("inspect shows another whole size as %+v", data)
	}
	// A person can also declare a rounded size, and the installer refuses that later.
	change(in{"disks": []in{{"kind": "drive", "serialNumber": "DISK-STORE-01", "sizeBytes": 480559942144}, {"kind": "drive", "serialNumber": "DATA-STORE-01", "sizeBytes": 1000204886016}}})
	facts, err = b.Inspect(t.Context(), s.model, machine)
	expect("inspect of exact sizes", err, "")
	for _, fact := range facts[4:6] {
		if fact.Rounded || !fact.Differs {
			t.Errorf("inspect shows a wrong declared size as %+v", fact)
		}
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
	facts, err = b.Inspect(t.Context(), s.model, machine)
	expect("inspect of another machine", err, "")
	if len(facts) == 0 || !facts[1].Differs {
		t.Errorf("inspect names no difference: %+v", facts)
	}
	b.records[unit] = store.Record{Unit: unit, State: store.Done, Outputs: in{"nativeID": w.Thing(thing)["nativeID"]}}
	change(in{"power": "on", "medium": in{"owner": b.mark(unit), "from": "url"}})
	expect("eject after the install", eject(), "", "eject: eject")
	expect("power of a machine of others", b.Power(t.Context(), s.model, s.model.Object("Machine", "controller"), false), "machines.refused")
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
		if _, err := b.Login(s.model, s.model.Object("Machine", machine)); fail.Code(err) != code {
			t.Errorf("the login of %s ends with %v, not with `%s`", machine, err, code)
		}
	}
	expect("controller", "")
	expect("store-01", "calls.host-key")
	expect("hub-01", "calls.host-key")
	b.records["Machine/store-01"] = store.Record{Outputs: in{"hostKey": "ssh-ed25519 AAAA"}}
	expect("store-01", "secrets.value-missing")
	b.ring[keyring.Name("login")] = keyring.Value{Type: "sshKeyPair", Parts: map[string][]byte{"ssh-privatekey": []byte("a key")}}
	login, err := b.Login(s.model, s.model.Object("Machine", "store-01"))
	if err != nil || login.HostKey != "ssh-ed25519 AAAA" || login.User != "lifecycle" || !strings.HasPrefix(login.Address, "192.0.2.") {
		t.Errorf("the login is %+v: %v", login, err)
	}
}

// A member of a storage cluster is lost and forgotten, and nobody knows a host key of it until it is built again. The other
// one is still asked. When nobody can be asked, no call starts.
//
// Proves: CALLS-20
func TestAMemberWithoutAHostKey(t *testing.T) {
	t.Parallel()
	const cluster, user, one, lost = "StorageCluster/store", "ObjectUser/user", "Machine/store-01", "Machine/store-02"
	w := newWorld(t)
	w.second()
	w.input(edit{"input-files/storage/store.yaml", "    - machineRef: store-01\n", "    - machineRef: store-01\n    - machineRef: store-02\n"})
	w.build(one, lost, cluster, user)
	w.forget(lost)
	put := func(key any) {
		r := w.record(one)
		r.Outputs["hostKey"] = key
		w.Write(func(writer *store.Writer) error { return writer.Put(r) })
	}
	known := w.record(one).Outputs["hostKey"]
	put("")
	w.refused("calls.host-key", "destroy", user)
	put(known)
	if r := w.run(t.Context(), "destroy", user); r.failures() != "" {
		t.Error(r.failures())
	}
}
