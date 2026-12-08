package libvirt

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func hostRequest(t *testing.T) HostRequest {
	t.Helper()
	requests, err := HostRequests(labCatalog(), "controller", testContext)
	if err != nil {
		t.Fatal(err)
	}
	return requests[0]
}

func machineRequest(t *testing.T) MachineRequest {
	t.Helper()
	requests, err := MachineRequests(labCatalog(), "controller", testContext)
	if err != nil {
		t.Fatal(err)
	}
	return requests[0]
}

func encode(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// Presence is accepted only when every part of the frozen request is proved.
// Each case below removes exactly one proof.
func TestHostPresenceRequiresEveryProof(t *testing.T) {
	request := hostRequest(t)
	complete := func() HostEvidence {
		var evidence HostEvidence
		if err := json.Unmarshal(hostEvidence(request, "digest"), &evidence); err != nil {
			t.Fatal(err)
		}
		return evidence
	}
	if err := ValidateHostPresence(encode(t, complete()), request, "digest"); err != nil {
		t.Fatalf("complete evidence was refused: %v", err)
	}
	for name, damage := range map[string]func(*HostEvidence){
		"no hypervisor":     func(e *HostEvidence) { e.Hypervisor = false },
		"daemon inactive":   func(e *HostEvidence) { e.Services[0].State = "failed" },
		"daemon not booted": func(e *HostEvidence) { e.Services[0].Enabled = false },
		"daemon dropped":    func(e *HostEvidence) { e.Services = e.Services[1:] },
		"daemon renamed":    func(e *HostEvidence) { e.Services[0].Name = "libvirtd.service" },
		"uri silent":        func(e *HostEvidence) { e.URI = false },
		"pool inactive":     func(e *HostEvidence) { e.Pool = "" },
		"pool unanswered":   func(e *HostEvidence) { e.PoolAnswered = false },
		"network silent":    func(e *HostEvidence) { e.Networks[0].Answered = false },
		"no postcondition":  func(e *HostEvidence) { e.Postcondition = false },
		"network inactive": func(e *HostEvidence) {
			e.Postcondition, e.Networks[0].State, e.Networks[0].Bridge = false, "inactive", false
		},
		"network unowned":   func(e *HostEvidence) { e.Networks[0].Owned = false },
		"network drifted":   func(e *HostEvidence) { e.Networks[0].Definition = false },
		"bridge missing":    func(e *HostEvidence) { e.Networks[0].Bridge = false },
		"network dropped":   func(e *HostEvidence) { e.Networks = nil },
		"another request":   func(e *HostEvidence) { e.Request = "other" },
		"reported as gone":  func(e *HostEvidence) { e.Absent = true },
		"renamed a network": func(e *HostEvidence) { e.Networks[0].Name = "bootwright-other" },
	} {
		t.Run(name, func(t *testing.T) {
			evidence := complete()
			damage(&evidence)
			err := ValidateHostPresence(encode(t, evidence), request, "digest")
			if err == nil {
				t.Fatal("incomplete evidence was accepted")
			}
			if name == "network inactive" {
				want := "managed libvirt network " + evidence.Networks[0].Name + " is not active"
				if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Message != want {
					t.Fatalf("inactive network reported %+v, want %q", reported, want)
				}
			}
		})
	}
}

// A removal took nothing back only while an observation that answered for
// each of them shows everything it takes back, for this request and in the
// form an observation publishes; nothing else it lacks is read as untouched.
func TestHostUnremovedRequiresAnAnswerForEverythingTheRemovalTakesBack(t *testing.T) {
	request := hostRequest(t)
	for name, damage := range map[string]func(*HostEvidence){
		"reported as gone":  func(e *HostEvidence) { e.Absent = true },
		"uri silent":        func(e *HostEvidence) { e.URI = false },
		"pool unanswered":   func(e *HostEvidence) { e.PoolAnswered = false },
		"directory unread":  func(e *HostEvidence) { e.Directory = nil },
		"network silent":    func(e *HostEvidence) { e.Networks[0].Answered = false },
		"network dropped":   func(e *HostEvidence) { e.Networks = nil },
		"renamed a network": func(e *HostEvidence) { e.Networks[0].Name = "bootwright-other" },
		"another request":   func(e *HostEvidence) { e.Request = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			var evidence HostEvidence
			if err := json.Unmarshal(hostEvidence(request, "digest"), &evidence); err != nil {
				t.Fatal(err)
			}
			if err := ValidateHostUnremoved(encode(t, evidence), request, "digest"); err != nil {
				t.Fatalf("a host holding everything its removal takes back was refused: %v", err)
			}
			damage(&evidence)
			if err := ValidateHostUnremoved(encode(t, evidence), request, "digest"); err == nil {
				t.Fatal("evidence that does not prove everything still held was accepted")
			}
		})
	}
}

// A removal is unfinished while an observation reports part of what it takes
// back and not the whole, whatever postcondition the adapter's presence form
// carries: that is the apply's, and it leaves the pool directory out. Nothing
// this context owns, a foreign network, the whole still held, the removal's
// own form and another request's evidence are never read as unfinished.
func TestHostRemovalUnfinishedReadsWhatRemainsNotThePostcondition(t *testing.T) {
	request := hostRequest(t)
	for name, test := range map[string]struct {
		damage     func(*HostEvidence)
		unfinished bool
	}{
		"directory gone, all else proved": {func(e *HostEvidence) { e.Directory = observed(false) }, true},
		"pool stopped":                    {func(e *HostEvidence) { e.Pool, e.Postcondition = "inactive", false }, true},
		"network undefined":               {func(e *HostEvidence) { e.Networks[0].State, e.Networks[0].Owned, e.Postcondition = "", false, false }, true},
		"directory alone": {func(e *HostEvidence) {
			*e = HostEvidence{Directory: observed(true), PoolAnswered: true, Request: "digest", URI: true}
		}, true},
		"everything held":        {func(*HostEvidence) {}, false},
		"everything held, drift": {func(e *HostEvidence) { e.Networks[0].Definition, e.Postcondition = false, false }, false},
		"nothing owned": {func(e *HostEvidence) {
			*e = HostEvidence{Directory: observed(false), PoolAnswered: true, Request: "digest", URI: true}
		}, false},
		"foreign network": {func(e *HostEvidence) { e.Directory, e.Networks[0].Owned = observed(false), false }, false},
		"removal form":    {func(e *HostEvidence) { e.Directory, e.Absent = observed(false), true }, false},
		"another request": {func(e *HostEvidence) { e.Directory, e.Request = observed(false), "other" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			var evidence HostEvidence
			if err := json.Unmarshal(hostEvidence(request, "digest"), &evidence); err != nil {
				t.Fatal(err)
			}
			test.damage(&evidence)
			err := ValidateHostRemovalUnfinished(encode(t, evidence), request, "digest")
			if test.unfinished && err != nil {
				t.Fatalf("a host holding part of what its removal takes back was refused: %v", err)
			}
			if !test.unfinished && err == nil {
				t.Fatal("evidence that proves no unfinished removal was accepted")
			}
		})
	}
}

func observed(value bool) *bool { return &value }

// A managed network and the pool that do not start with the host are gone
// after it restarts, and a same-named pool targeting another directory is not
// this provider's, so presence refuses each with its own diagnostic, and a pool
// that is not this provider's proves neither a partial realization nor a
// removal that took nothing back.
func TestHostPresenceRequiresAutostartAndItsOwnPool(t *testing.T) {
	request := hostRequest(t)
	complete := func() HostEvidence {
		var evidence HostEvidence
		if err := json.Unmarshal(hostEvidence(request, "digest"), &evidence); err != nil {
			t.Fatal(err)
		}
		return evidence
	}
	for name, test := range map[string]struct {
		damage func(*HostEvidence)
		want   string
	}{
		"network autostart off": {func(e *HostEvidence) { e.Networks[0].Autostart = false }, "a managed libvirt network does not start with the host"},
		"pool autostart off":    {func(e *HostEvidence) { e.PoolAutostart = false }, "the provider's virtual-media pool does not start with the host"},
		"pool foreign":          {func(e *HostEvidence) { e.PoolOwned = false }, "the provider's virtual-media pool does not target its frozen directory"},
	} {
		t.Run(name, func(t *testing.T) {
			evidence := complete()
			test.damage(&evidence)
			if got := refusedWith(ValidateHostPresence(encode(t, evidence), request, "digest")); got != test.want {
				t.Fatalf("presence read %q, want %q", got, test.want)
			}
		})
	}
	foreign := HostEvidence{Request: "digest", Pool: "active", Directory: observed(true)}
	if got := refusedWith(ValidateHostPartial(encode(t, foreign), "digest")); got != "a virtual-media pool of the same name targets another directory than this provider's" {
		t.Fatalf("a foreign pool read as partial: %q", got)
	}
	unowned := complete()
	unowned.PoolOwned = false
	if err := ValidateHostUnremoved(encode(t, unowned), request, "digest"); err == nil {
		t.Fatal("a foreign pool read as a removal that took nothing back")
	}
}

func refusedWith(err error) string {
	reported := diagnostics.Of(err)
	if err == nil || len(reported) == 0 {
		return ""
	}
	return reported[0].Message
}

// Removal is accepted only when it positively proves the owned objects are
// gone, never merely that they were not observed: the networks and pool
// through a URI that answered and the driver that owns each, and the pool
// directory by its path.
func TestHostAbsenceRequiresPositiveRemoval(t *testing.T) {
	forgotten := []NetworkEvidence{{Answered: true, Managed: true, Name: "n"}}
	for name, gone := range map[string]HostEvidence{
		"nothing left":   {CarrierPolicy: CarrierPolicyEvidence{Answered: true}, Absent: true, ConnectionsAnswered: true, FirewallReady: FirewallReadyEvidence{Answered: true}, Directory: observed(false), PoolAnswered: true, Postcondition: true, Request: "digest", URI: true},
		"network forgot": {CarrierPolicy: CarrierPolicyEvidence{Answered: true}, Absent: true, ConnectionsAnswered: true, FirewallReady: FirewallReadyEvidence{Answered: true}, Directory: observed(false), Networks: forgotten, PoolAnswered: true, Postcondition: true, Request: "digest", URI: true},
	} {
		if err := ValidateHostAbsence(encode(t, gone), "digest"); err != nil {
			t.Fatalf("%s: removal evidence was refused: %v", name, err)
		}
	}
	answered := func(damage func(*HostEvidence)) HostEvidence {
		evidence := HostEvidence{CarrierPolicy: CarrierPolicyEvidence{Answered: true}, Absent: true, ConnectionsAnswered: true, FirewallReady: FirewallReadyEvidence{Answered: true}, Directory: observed(false), PoolAnswered: true, Postcondition: true, Request: "digest", URI: true}
		damage(&evidence)
		return evidence
	}
	for name, evidence := range map[string]HostEvidence{
		"not absent":           answered(func(e *HostEvidence) { e.Absent = false }),
		"no postcondition":     answered(func(e *HostEvidence) { e.Postcondition = false }),
		"uri silent":           answered(func(e *HostEvidence) { e.URI = false }),
		"directory remains":    answered(func(e *HostEvidence) { e.Directory = observed(true) }),
		"directory unreported": answered(func(e *HostEvidence) { e.Directory = nil }),
		"pool remains":         answered(func(e *HostEvidence) { e.Pool = "active" }),
		"pool unanswered":      answered(func(e *HostEvidence) { e.PoolAnswered = false }),
		"network still defined": answered(func(e *HostEvidence) {
			e.Networks = []NetworkEvidence{{Answered: true, Managed: true, Name: "n", State: "inactive"}}
		}),
		"network still owned": answered(func(e *HostEvidence) {
			e.Networks = []NetworkEvidence{{Answered: true, Managed: true, Name: "n", Owned: true}}
		}),
		"network unanswered":                  answered(func(e *HostEvidence) { e.Networks = []NetworkEvidence{{Managed: true, Name: "n"}} }),
		"prior forwarding not a sysctl value": answered(func(e *HostEvidence) { e.PriorForwarding = "2" }),
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateHostAbsence(encode(t, evidence), "digest"); err == nil {
				t.Fatal("incomplete removal evidence was accepted")
			}
		})
	}
}

// The absence form published before the host observation reported whether its
// URI answered and its pool directory carried neither, which is exactly what a
// connection that did not answer published too. Neither it nor the same form
// with an answering URI but no directory proves the removal.
func TestHostEvidenceWithoutAnAnswerOrItsDirectoryProvesNoRemoval(t *testing.T) {
	for name, recorded := range map[string]string{
		"the earlier absence form": `{"absent":true,"hypervisor":false,"networks":[],"pool":"","postcondition":true,` +
			`"request":"digest","services":[],"uri":false}`,
		"answered without directory": `{"absent":true,"hypervisor":false,"networks":[],"pool":"","postcondition":true,` +
			`"request":"digest","services":[],"uri":true}`,
	} {
		if err := ValidateHostAbsence([]byte(recorded), "digest"); err == nil {
			t.Fatalf("%s: removal evidence that proves no answer or no directory was accepted", name)
		}
	}
}

func TestMachinePresenceRequiresEveryProof(t *testing.T) {
	request := machineRequest(t)
	complete := func() MachineEvidence {
		var evidence MachineEvidence
		if err := json.Unmarshal(machineEvidence(request, "digest"), &evidence); err != nil {
			t.Fatal(err)
		}
		return evidence
	}
	if err := ValidateMachinePresence(encode(t, complete()), request, "digest"); err != nil {
		t.Fatalf("complete evidence was refused: %v", err)
	}
	for name, damage := range map[string]func(*MachineEvidence){
		"another domain":   func(e *MachineEvidence) { e.Domain = "bootwright-other" },
		"foreign domain":   func(e *MachineEvidence) { e.Owned = false },
		"unit inactive":    func(e *MachineEvidence) { e.Unit = "failed" },
		"another image":    func(e *MachineEvidence) { e.Controller = "docker.io/other@sha256:0" },
		"another system":   func(e *MachineEvidence) { e.System = "00000000-0000-0000-0000-000000000000" },
		"no power state":   func(e *MachineEvidence) { e.Power = "" },
		"disk missing":     func(e *MachineEvidence) { e.Disks[0].Present = false },
		"disk resized":     func(e *MachineEvidence) { e.Disks[0].SizeGiB = 10 },
		"disk dropped":     func(e *MachineEvidence) { e.Disks = nil },
		"no postcondition": func(e *MachineEvidence) { e.Postcondition = false },
	} {
		t.Run(name, func(t *testing.T) {
			evidence := complete()
			damage(&evidence)
			if err := ValidateMachinePresence(encode(t, evidence), request, "digest"); err == nil {
				t.Fatal("incomplete evidence was accepted")
			}
		})
	}
}

func TestMachineObservationDistinguishesDefinitionDriftFromAnUnknownReading(t *testing.T) {
	request := machineRequest(t)
	const digest = "digest"
	fields := []struct {
		name string
		edit func(*MachineEvidence)
		want reconciliation.EffectState
	}{
		{"unchanged", func(*MachineEvidence) {}, reconciliation.EffectCompleted},
		{"memory", func(e *MachineEvidence) { e.Definition.MemoryBytes += 1024 }, reconciliation.EffectPartial},
		{"vCPU", func(e *MachineEvidence) { e.Definition.VCPU++ }, reconciliation.EffectPartial},
		{"startup vCPU", func(e *MachineEvidence) { e.Definition.CurrentVCPU-- }, reconciliation.EffectPartial},
		{"startup memory", func(e *MachineEvidence) { e.Definition.CurrentMemoryBytes -= 1024 }, reconciliation.EffectPartial},
		{"MAC", func(e *MachineEvidence) { e.Definition.Interfaces[0].MAC = "52:54:00:ff:ff:ff" }, reconciliation.EffectPartial},
		{"network", func(e *MachineEvidence) { e.Definition.Interfaces[0].Network = "foreign" }, reconciliation.EffectPartial},
		{"TPM", func(e *MachineEvidence) { e.Definition.TPM = new(DefinitionName("tpm-tis")) }, reconciliation.EffectPartial},
		{"boot order", func(e *MachineEvidence) { e.Definition.BootOrder = []BootDevice{"cdrom", "hd"} }, reconciliation.EffectPartial},
		{"device order", func(e *MachineEvidence) {
			e.Definition.DeviceBootOrder = []DeviceBoot{{Order: 1, Type: "disk", Target: "vda"}}
		}, reconciliation.EffectPartial},
		{"unreadable", func(e *MachineEvidence) { e.Definition = nil }, reconciliation.EffectUnknown},
		{"bad boot device", func(e *MachineEvidence) { e.Definition.BootOrder = []BootDevice{"unexpected"} }, reconciliation.EffectUnknown},
		{"resize and memory drift", func(e *MachineEvidence) { e.Disks[0].SizeGiB++; e.Definition.MemoryBytes++ }, reconciliation.EffectUnknown},
		{"another system and memory drift", func(e *MachineEvidence) { e.System = "another"; e.Definition.MemoryBytes++ }, reconciliation.EffectUnknown},
	}
	for _, field := range fields {
		t.Run(field.name, func(t *testing.T) {
			var evidence MachineEvidence
			if err := json.Unmarshal(machineEvidence(request, digest), &evidence); err != nil {
				t.Fatal(err)
			}
			field.edit(&evidence)
			got, err := lifecycle.ReadEffect(machineReading(request, digest), reconciliation.Apply, encode(t, evidence))
			if got != field.want {
				t.Fatalf("effect %s, want %s (%v)", got, field.want, err)
			}
		})
	}
}

func TestMachineDefinitionKeepsAllInterfacesInRequestOrderWithinTheEvidenceBudget(t *testing.T) {
	request := machineRequest(t)
	request.Interfaces = nil
	for index := range 33 {
		request.Interfaces = append(request.Interfaces, Interface{MACAddress: fmt.Sprintf("52:54:00:00:00:%02x", index), Network: "guests"})
	}
	definition := definitionForTest(request)
	if _, err := request.Canonical(); err != nil || !validDefinition(*definition) || !matchesMachineDefinition(definition, request) {
		t.Fatalf("33 interfaces did not round trip: %v", err)
	}
	definition.Interfaces[0], definition.Interfaces[1] = definition.Interfaces[1], definition.Interfaces[0]
	if matchesMachineDefinition(definition, request) {
		t.Fatal("the definition still matches after two interfaces change device order")
	}
	request.Interfaces = make([]Interface, 200)
	for index := range request.Interfaces {
		request.Interfaces[index] = Interface{MACAddress: fmt.Sprintf("52:54:00:00:00:%02x", index), Network: strings.Repeat("n", 250)}
	}
	if _, err := request.Canonical(); err == nil {
		t.Fatal("a frozen definition exceeding the interface evidence budget was accepted")
	}
}

// A hypervisor that did not answer reports no domain either, so only evidence
// that says it answered proves the domain gone, and the controller's socket is
// released only once nothing listens on it.
func TestMachineAbsenceRequiresPositiveRemoval(t *testing.T) {
	gone := MachineEvidence{Absent: true, Answered: true, Listener: observed(false), Postcondition: true, Request: "digest"}
	if err := ValidateMachineAbsence(encode(t, gone), "digest"); err != nil {
		t.Fatalf("removal evidence was refused: %v", err)
	}
	free := observed(false)
	for name, evidence := range map[string]MachineEvidence{
		"domain remains":      {Absent: true, Answered: true, Listener: free, Postcondition: true, Domain: "bootwright-lab-rhel-01", Request: "digest"},
		"unit remains":        {Absent: true, Answered: true, Listener: free, Postcondition: true, Unit: "active", Request: "digest"},
		"power reported":      {Absent: true, Answered: true, Listener: free, Postcondition: true, Power: "Off", Request: "digest"},
		"disk remains":        {Absent: true, Answered: true, Listener: free, Postcondition: true, Request: "digest", Disks: []DiskEvidence{{Name: "root", Present: true}}},
		"hypervisor silent":   {Absent: true, Listener: free, Postcondition: true, Request: "digest"},
		"socket held":         {Absent: true, Answered: true, Listener: observed(true), Postcondition: true, Request: "digest"},
		"socket not reported": {Absent: true, Answered: true, Postcondition: true, Request: "digest"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateMachineAbsence(encode(t, evidence), "digest"); err == nil {
				t.Fatal("incomplete removal evidence was accepted")
			}
		})
	}
}

// A machine removal took nothing back only while an observation from a
// hypervisor that answered shows everything it takes back, for this request
// and in the form an observation publishes; nothing else it lacks is read as
// untouched.
func TestMachineUnremovedRequiresAnAnswerForEverythingTheRemovalTakesBack(t *testing.T) {
	request := machineRequest(t)
	for name, damage := range map[string]func(*MachineEvidence){
		"reported as gone":  func(e *MachineEvidence) { e.Absent = true },
		"hypervisor silent": func(e *MachineEvidence) { e.Answered = false },
		"another domain":    func(e *MachineEvidence) { e.Domain = "bootwright-other" },
		"foreign domain":    func(e *MachineEvidence) { e.Owned = false },
		"unit stopping":     func(e *MachineEvidence) { e.Unit = "deactivating" },
		"container gone":    func(e *MachineEvidence) { e.Controller = "" },
		"disk missing":      func(e *MachineEvidence) { e.Disks[0].Present = false },
		"disk renamed":      func(e *MachineEvidence) { e.Disks[0].Name = "other" },
		"disk dropped":      func(e *MachineEvidence) { e.Disks = nil },
		"another request":   func(e *MachineEvidence) { e.Request = "other" },
	} {
		t.Run(name, func(t *testing.T) {
			var evidence MachineEvidence
			if err := json.Unmarshal(machineEvidence(request, "digest"), &evidence); err != nil {
				t.Fatal(err)
			}
			if err := ValidateMachineUnremoved(encode(t, evidence), request, "digest"); err != nil {
				t.Fatalf("a machine holding everything its removal takes back was refused: %v", err)
			}
			damage(&evidence)
			if err := ValidateMachineUnremoved(encode(t, evidence), request, "digest"); err == nil {
				t.Fatal("evidence that does not prove everything still held was accepted")
			}
		})
	}
}

// A machine removal is unfinished while an observation reports part of what
// it takes back and not the whole, whatever postcondition the adapter's
// presence form carries, because that is the apply's. Nothing this context
// owns, a foreign domain, the whole still held however drifted, the removal's
// own form and another request's evidence are never read as unfinished.
func TestMachineRemovalUnfinishedReadsWhatRemainsNotThePostcondition(t *testing.T) {
	request := machineRequest(t)
	for name, test := range map[string]struct {
		damage     func(*MachineEvidence)
		unfinished bool
	}{
		"unit stopped, all else held": {func(e *MachineEvidence) { e.Unit = "inactive" }, true},
		"domain undefined":            {func(e *MachineEvidence) { e.Domain, e.Owned, e.System, e.Postcondition = "", false, "", false }, true},
		"disk alone": {func(e *MachineEvidence) {
			*e = MachineEvidence{Answered: true, Disks: []DiskEvidence{{Name: "root", Present: true}}, Request: "digest"}
		}, true},
		"everything held":        {func(*MachineEvidence) {}, false},
		"everything held, drift": {func(e *MachineEvidence) { e.Controller, e.Disks[0].SizeGiB = "docker.io/other@sha256:0", 1 }, false},
		"bmc silent":             {func(e *MachineEvidence) { e.Power, e.Postcondition = "", false }, false},
		"nothing owned": {func(e *MachineEvidence) {
			*e = MachineEvidence{Answered: true, Listener: observed(true), Request: "digest"}
		}, false},
		"foreign domain":  {func(e *MachineEvidence) { e.Unit, e.Owned = "inactive", false }, false},
		"removal form":    {func(e *MachineEvidence) { e.Unit, e.Absent = "inactive", true }, false},
		"another request": {func(e *MachineEvidence) { e.Unit, e.Request = "inactive", "other" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			var evidence MachineEvidence
			if err := json.Unmarshal(machineEvidence(request, "digest"), &evidence); err != nil {
				t.Fatal(err)
			}
			test.damage(&evidence)
			err := ValidateMachineRemovalUnfinished(encode(t, evidence), request, "digest")
			if test.unfinished && err != nil {
				t.Fatalf("a machine holding part of what its removal takes back was refused: %v", err)
			}
			if !test.unfinished && err == nil {
				t.Fatal("evidence that proves no unfinished removal was accepted")
			}
		})
	}
}

// A partial realization is what an interrupted effect usually leaves. It is
// accepted only for what this context owns, because a foreign object is never
// converged and the hypervisor closure is shared software this block never
// removes.
func TestHostPartialRequiresSomethingThisContextOwns(t *testing.T) {
	for name, evidence := range map[string]HostEvidence{
		"pool alone":                  {Request: "digest", Pool: "active", PoolOwned: true},
		"owned network":               {Request: "digest", Networks: []NetworkEvidence{{Managed: true, Name: "n", Owned: true, State: "inactive"}}},
		"network and pool":            {Request: "digest", Pool: "inactive", PoolOwned: true, Networks: []NetworkEvidence{{Managed: true, Name: "n", Owned: true, State: "active"}}},
		"directory alone":             {Request: "digest", URI: true, Directory: observed(true)},
		"silent uri with a directory": {Request: "digest", Directory: observed(true)},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateHostPartial(encode(t, evidence), "digest"); err != nil {
				t.Fatalf("partial evidence was refused: %v", err)
			}
		})
	}
	for name, evidence := range map[string]HostEvidence{
		"nothing owned":    {Request: "digest"},
		"directory gone":   {Request: "digest", URI: true, Directory: observed(false)},
		"hypervisor alone": {Request: "digest", Hypervisor: true},
		"foreign network":  {Request: "digest", Networks: []NetworkEvidence{{Managed: true, Name: "n", State: "active"}}},
		"external bridge":  {Request: "digest", Networks: []NetworkEvidence{{Name: "n", Bridge: true}}},
		"already complete": {Request: "digest", Postcondition: true, Pool: "active"},
		"already absent":   {Request: "digest", Absent: true},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateHostPartial(encode(t, evidence), "digest"); err == nil {
				t.Fatal("evidence that proves no partial realization was accepted")
			}
		})
	}
}

func TestMachinePartialRequiresSomethingThisContextOwns(t *testing.T) {
	request := machineRequest(t)
	for name, evidence := range map[string]MachineEvidence{
		"owned domain":    {Request: "digest", Domain: "bootwright-lab-rhel-01", Owned: true},
		"controller only": {Request: "digest", Unit: "active"},
		"disk only":       {Request: "digest", Disks: []DiskEvidence{{Name: "root", Present: true, SizeGiB: request.Disks[0].SizeGiB}}},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateMachinePartial(encode(t, evidence), request, "digest"); err != nil {
				t.Fatalf("partial evidence was refused: %v", err)
			}
		})
	}
	for name, evidence := range map[string]MachineEvidence{
		"nothing present":  {Request: "digest"},
		"foreign domain":   {Request: "digest", Domain: "bootwright-lab-rhel-01"},
		"already complete": {Request: "digest", Postcondition: true, Domain: "bootwright-lab-rhel-01", Owned: true},
		"already absent":   {Request: "digest", Absent: true},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateMachinePartial(encode(t, evidence), request, "digest"); err == nil {
				t.Fatal("evidence that proves no partial realization was accepted")
			}
		})
	}
}

// An adapter cannot widen the result shape: unknown fields, trailing data and
// an unbounded payload are refused before anything is read from them.
func TestEvidenceIsBoundedAndStrictlyShaped(t *testing.T) {
	for name, data := range map[string][]byte{
		"empty":         {},
		"unknown field": []byte(`{"request":"digest","invented":true}`),
		"trailing":      []byte(`{"request":"digest"}{}`),
		"not an object": []byte(`"digest"`),
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateHostAbsence(data, "digest"); err == nil {
				t.Fatal("malformed evidence was accepted")
			}
			if err := ValidateMachineAbsence(data, "digest"); err == nil {
				t.Fatal("malformed evidence was accepted")
			}
		})
	}
	host := encode(t, HostEvidence{CarrierPolicy: CarrierPolicyEvidence{Answered: true}, Absent: true, ConnectionsAnswered: true, FirewallReady: FirewallReadyEvidence{Answered: true}, Directory: observed(false), PoolAnswered: true, Postcondition: true, Request: "digest", URI: true})
	machine := encode(t, MachineEvidence{Absent: true, Answered: true, Listener: observed(false), Postcondition: true, Request: "digest"})
	for _, closer := range []string{"}", "]"} {
		if err := ValidateHostAbsence([]byte(string(host)+closer), "digest"); err == nil {
			t.Errorf("host evidence followed by %s was accepted", closer)
		}
		if err := ValidateMachineAbsence([]byte(string(machine)+closer), "digest"); err == nil {
			t.Errorf("machine evidence followed by %s was accepted", closer)
		}
	}
	oversized := make([]byte, maxEvidenceBytes+1)
	for index := range oversized {
		oversized[index] = ' '
	}
	if err := ValidateMachineAbsence(oversized, "digest"); err == nil {
		t.Fatal("unbounded evidence was accepted")
	}
}

// Evidence an adapter published before it reported whether its hypervisor
// answered has no such key. It decodes as silent, so it never proves removal.
func TestMachineEvidenceWithoutAnAnswerDecodesAsSilent(t *testing.T) {
	recorded := []byte(`{"absent":true,"controller":"","disks":[],"domain":"","owned":false,"postcondition":true,` +
		`"power":"","request":"digest","state":"","system":"","unit":""}`)
	if err := ValidateMachineAbsence(recorded, "digest"); err == nil {
		t.Fatal("removal evidence that never said the hypervisor answered was accepted")
	}
}

// A bridge MTU the host did not read publishes as zero, which is unknown, not
// another MTU: it refuses saying so, and a different MTU refuses as a mismatch.
func TestABridgeMTUTheHostDidNotReadRefusesAsUnanswered(t *testing.T) {
	frozen := []Network{{Bridge: "br-storage", MTU: 9000, Name: "storage"}}
	for observed, want := range map[int]string{
		0:    "the provider host did not answer for a declared network bridge's MTU",
		1500: "a declared network bridge does not carry its frozen MTU",
		9000: "",
	} {
		err := matchNetworks([]NetworkEvidence{{Bridge: true, MTU: observed, Name: "storage"}}, frozen)
		if want == "" {
			if err != nil {
				t.Fatalf("MTU %d: %v", observed, diagnostics.Of(err))
			}
			continue
		}
		if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Message != want {
			t.Fatalf("MTU %d: %v", observed, reported)
		}
	}
}

// A postcondition rests on reads the host answered; evidence claiming one
// without an answer is refused whatever else it carries.
func TestMachineEvidenceClaimingAPostconditionWithoutAnAnswerIsRefused(t *testing.T) {
	answered, err := decodeMachineEvidence([]byte(`{"answered":true,"postcondition":true,"request":"digest","disks":[]}`), "digest")
	if err != nil || !answered.Postcondition {
		t.Fatalf("answered evidence: %v", diagnostics.Of(err))
	}
	contradictory := []byte(`{"answered":false,"postcondition":true,"request":"digest","disks":[]}`)
	err = ValidateMachineAbsence(contradictory, "digest")
	if reported := diagnostics.Of(err); len(reported) != 1 || reported[0].Code != libvirtHostSilent.Code || !strings.Contains(reported[0].Message, "claims its postcondition") {
		t.Fatalf("contradictory evidence was not refused as silent: %v", reported)
	}
	stored, err := decodeMachineEvidence(contradictory, "digest")
	if err != nil || stored.Postcondition {
		t.Fatalf("evidence an earlier build stored reads %+v (%v), want it kept without its postcondition", stored, diagnostics.Of(err))
	}
}

func TestHostAbsenceReportsTheForwardingValueItsRecordHeld(t *testing.T) {
	for _, prior := range []string{"", "0", "1"} {
		evidence := HostEvidence{CarrierPolicy: CarrierPolicyEvidence{Answered: true}, Absent: true, ConnectionsAnswered: true, FirewallReady: FirewallReadyEvidence{Answered: true}, Directory: observed(false), PoolAnswered: true, Postcondition: true, Request: "digest", URI: true, PriorForwarding: prior}
		if err := ValidateHostAbsence(encode(t, evidence), "digest"); err != nil {
			t.Fatalf("prior %q: %v", prior, err)
		}
	}
}
