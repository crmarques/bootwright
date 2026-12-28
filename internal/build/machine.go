package build

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
)

// This file is for the commands `machine` and `ssh`. They take the input of today, and need no record.

// Fact is one line of `machine inspect`. Declared is empty when nothing says how it should be, and Reported when the
// provider does not say how it is. Rounded: only the size of a disk differs, by less than 1%, and it is in whole GB.
type Fact struct {
	Name, Declared, Reported string
	Differs, Rounded         bool
}

// command works on the hardware of one Machine. Its call gets every output of the record, when there is one.
func (b *Builder) command(ctx context.Context, model *input.Model, machine *input.Object, work func(service) error) error {
	t := b.try(&source{model: model}, &plan.Unit{ID: machine.ID(), Object: machine})
	r, _ := b.record(t.ID)
	for output := range r.Outputs {
		t.given[output] = true
	}
	s := t.service("MachineProvider", machine)
	if s.with == nil { // MACHINES-41, SAFETY-28
		return machine.Wrong("spec.os.provided", "machines.refused", "others provide this machine, so Bootwright does nothing with its hardware")
	}
	return caused(ctx, about(s.ID, work(s)).Err())
}

// Inspect gives what the provider of a Machine reports beside what is declared (MACHINES-110). When this is not the
// declared machine, or nobody can tell, a note says why.
func (b *Builder) Inspect(ctx context.Context, model *input.Model, machine *input.Object) (facts []Fact, err error) {
	err = b.command(ctx, model, machine, func(s service) error {
		found, err := s.call(ctx, "read", nil)
		if err != nil {
			return err
		}
		if len(found.Outputs) == 0 {
			return notPresent(found)
		}
		if found.Reason != nil {
			s.note(found.Reason)
		}
		facts = s.facing(found.Outputs)
		return nil
	})
	return facts, err
}

// facing puts what a provider reports beside the input and the record.
func (s service) facing(found in) []Fact {
	var facts []Fact
	add := func(name, declared, reported string) {
		facts = append(facts, Fact{Name: name, Declared: declared, Reported: reported, Differs: declared != "" && declared != reported})
	}
	macs := s.output("macAddresses")
	if host := s.model.Object("BareMetalHost", s.object.Text("spec.hardware.hostRef")); host != nil {
		macs = host.Get("spec.nics")
	}
	add("MAC addresses", macList(macs), macList(found["macAddresses"]))
	add("UUID", text(s.output("nativeID")), text(found["nativeID"]))
	add("power", "", text(found["power"]))
	add("medium", "", text(found["medium"]))

	// A hardware controller can write a WWN in another way than the operating system.
	plain := func(value any) string { return strings.TrimPrefix(strings.ToLower(text(value)), "0x") }
	disks, _ := found["disks"].([]any)
	disks = slices.Clone(disks)
	beside := func(name string, disk in) {
		if disk == nil || disk["discover"] != nil { // only its installer finds that one
			return
		}
		reported, i := in{}, slices.IndexFunc(disks, func(one any) bool {
			wwn, serial := asMap(one)["wwn"], asMap(one)["serialNumber"]
			return disk["wwn"] != nil && plain(disk["wwn"]) == plain(wwn) || disk["serialNumber"] != nil && disk["serialNumber"] == serial
		})
		if i >= 0 {
			for field, value := range disk {
				if reported[field] = asMap(disks[i])[field]; plain(value) == plain(reported[field]) {
					reported[field] = value
				}
			}
			disks = slices.Delete(disks, i, i+1)
		}
		add(name, plan.DiskName(disk), plan.DiskName(reported))
		// Some controllers round a size. The serial number or the WWN already says that it is this disk.
		wanted, _ := strconv.Atoi(text(disk["sizeBytes"]))
		size, _ := strconv.Atoi(text(reported["sizeBytes"]))
		whole := func(size int) bool { return size%1e9 == 0 || size%(1<<30) == 0 }
		if fact := &facts[len(facts)-1]; fact.Differs && max(wanted-size, size-wanted) < wanted/100 && whole(size) && !whole(wanted) {
			reported["sizeBytes"] = disk["sizeBytes"]
			fact.Rounded = plan.DiskName(disk) == plan.DiskName(reported)
			fact.Differs = !fact.Rounded
		}
	}
	beside("root disk", asMap(s.object.Get("spec.hardware.rootDisk")))
	data, _ := s.object.Get("spec.hardware.dataDisks").([]any)
	for _, one := range data {
		beside("data disk", asMap(one))
	}
	for _, one := range disks {
		words := []string{text(asMap(one)["name"]), text(asMap(one)["model"]), plan.DiskName(asMap(one)), text(asMap(one)["problem"])}
		add("other disk", "", strings.Join(slices.DeleteFunc(words, func(word string) bool { return word == "" }), " "))
	}
	return facts
}

func text(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

// macList gives MAC addresses, or those of NICs, in one order.
func macList(value any) string {
	var all []string
	list, _ := value.([]any)
	for _, one := range list {
		if nic := asMap(one); nic != nil {
			one = nic["macAddress"]
		}
		all = append(all, text(one))
	}
	slices.Sort(all)
	return strings.Join(all, ", ")
}

// Power turns a machine on or off, and proves that it is (MACHINES-42). For off it asks the system first, and cuts the
// power when that does not end in time (MACHINES-111). The question to the operator said so.
func (b *Builder) Power(ctx context.Context, model *input.Model, machine *input.Object, on bool) error {
	state, ways := "off", []in{{"state": "stop", "proved": true}, {"state": "off", "proved": true}}
	if on {
		state, ways = "on", []in{{"state": "on"}}
	}
	return b.command(ctx, model, machine, func(s service) (err error) {
		for i := 0; ; i++ {
			found, wrong := s.stands(ctx)
			switch {
			case wrong != nil:
				return errors.Join(err, wrong)
			case found.Outputs["power"] == state:
				return nil
			case i < len(ways):
				err = s.do(ctx, "power", ways[i])
			case err == nil:
				return fail.New("build.failed", "The machine is still `%v`.", found.Outputs["power"])
			default:
				return err
			}
		}
	})
}

// Eject takes a medium of this context out of a machine (MACHINES-112).
func (b *Builder) Eject(ctx context.Context, model *input.Model, machine *input.Object) error {
	return b.command(ctx, model, machine, func(s service) error {
		found, err := s.stands(ctx)
		if err != nil {
			return err
		}
		user := s.ID // whose flow turns the machine on: its own, or that of its cluster
		for _, cluster := range model.Objects("KubernetesCluster") {
			if slices.Contains(plan.Members(model, cluster), s.object) {
				user = cluster.ID()
			}
		}
		switch {
		case found.Outputs["medium"] == "foreign":
			return fail.New("safety.foreign", "The medium in the machine belongs to others.")
		case found.Outputs["medium"] != "ours":
			return nil
		case found.Outputs["power"] != "off" && !b.done(user):
			return fail.New("machines.refused", "The machine is on, and %s is not finished. So its installer may still read the medium.", user)
		}
		if err := s.do(ctx, "eject", nil); err != nil {
			return err
		}
		return s.idle(ctx, false)
	})
}

// Login says how to reach a Machine, for `bootwright ssh`. Its host key is the declared one or that of its record, and
// never one that the machine shows (TRUST-36).
func (b *Builder) Login(model *input.Model, machine *input.Object) (call.Host, error) {
	host := b.try(&source{model: model}, &plan.Unit{}).host(machine)
	if err := reachable(machine.Name, host); err != nil {
		return call.Host{}, err
	}
	if !host.Local && host.Key.Value == nil {
		return call.Host{}, machine.Wrong("spec", "secrets.value-missing", "the keyring has no private key for the login")
	}
	return host, nil
}

// reachable refuses a login on a machine that cannot prove who it is.
func reachable(machine string, h call.Host) error {
	if h.Local || h.HostKey != "" {
		return nil
	}
	e := fail.New("calls.host-key", "Bootwright knows no host key of this machine, so nothing would prove who answers.")
	e.Object = "Machine/" + machine
	e.Next = "Build the machine first. One that a cluster installed is reached with the tools of this cluster."
	return e
}

// stands is proved for a machine that must be there.
func (s service) stands(ctx context.Context) (*call.Result, error) {
	found, err := s.proved(ctx)
	if err == nil && found.Answer == "absent" {
		err = about(s.unit, notPresent(found))
	}
	return found, err
}
