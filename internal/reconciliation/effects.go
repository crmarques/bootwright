package reconciliation

import (
	"cmp"
	"slices"
	"strings"
)

// LocatedEffect is one thing a block's apply leaves at one location, and what
// its removal does about it (state-reconciliation.md "Removal dispositions").
type LocatedEffect struct {
	Class       string      `json:"class"`
	Location    string      `json:"location"`
	Object      string      `json:"object"`
	Disposition Disposition `json:"disposition"`
}

type Disposition struct {
	Kind   string   `json:"kind"`
	Blocks []string `json:"blocks,omitempty"`
	Reason string   `json:"reason,omitempty"`
	Exit   string   `json:"exit,omitempty"`
}

func (d Disposition) Equal(other Disposition) bool {
	return d.Kind == other.Kind && d.Reason == other.Reason && d.Exit == other.Exit && slices.Equal(d.Blocks, other.Blocks)
}

func (e LocatedEffect) Equal(other LocatedEffect) bool {
	return CompareEffects(e, other) == 0 && e.Disposition.Equal(other.Disposition)
}

func CloneEffects(effects []LocatedEffect) []LocatedEffect {
	cloned := slices.Clone(effects)
	for index := range cloned {
		cloned[index].Disposition.Blocks = slices.Clone(cloned[index].Disposition.Blocks)
	}
	return cloned
}

const (
	EffectConfiguration     = "configuration"
	EffectHostSetting       = "host-setting"
	EffectRegenerable       = "regenerable-content"
	EffectData              = "data"
	EffectCredential        = "credential"
	EffectDiskOverwrite     = "disk-overwrite"
	DispositionRemoved      = "removed"
	DispositionLeavesWith   = "leaves-with"
	DispositionRetained     = "retained"
	DispositionTakenBackBy  = "taken-back-by"
	RetainedSharedSoftware  = "shared-host-software"
	RetainedOperatorHost    = "operator-owned-host"
	RetainedSetOnly         = "set-only-setting"
	RetainedOutlivesContext = "outlives-context"
	RetainedOperatorWaiver  = "operator-waiver"
	RetainedAbandonment     = "operator-abandonment"
	RetainedReleasedMachine = "released-machine"
	RetainedUnprovedOwner   = "unproved-owner"
	RetainedNotRead         = "not-read"
	BasisDeclared           = "declared"
)

const (
	LocationMachine    = "machine"
	LocationCluster    = "cluster"
	LocationService    = "service"
	LocationController = "controller"
	LocationProvider   = "provider"
	LocationExternal   = "external"
	MachineRoot        = "root"
	MachineDisk        = "disk"
	MachineBMC         = "bmc"
	MachineFirmware    = "firmware"
)

func KnownEffectClass(class string) bool {
	return slices.Contains([]string{EffectConfiguration, EffectHostSetting, EffectRegenerable, EffectData, EffectCredential, EffectDiskOverwrite}, class)
}

func KnownRetainedReason(reason string) bool {
	return slices.Contains([]string{RetainedSharedSoftware, RetainedOperatorHost, RetainedSetOnly, RetainedOutlivesContext, RetainedOperatorWaiver, RetainedAbandonment, RetainedReleasedMachine, RetainedUnprovedOwner, RetainedNotRead}, reason)
}

type Location struct {
	Scope, Machine, Part, Disk, Service, Name string
}

func ParseLocation(location string) (Location, error) {
	parts := strings.Split(location, "/")
	refused := planError("lifecycle effect location " + quoted(location) + " is outside the location grammar")
	switch {
	case len(parts) == 1 && parts[0] == LocationController:
		return Location{Scope: LocationController}, nil
	case len(parts) == 3 && parts[0] == LocationMachine && ValidSegment(parts[1]) && slices.Contains([]string{MachineRoot, MachineBMC, MachineFirmware}, parts[2]):
		return Location{Scope: LocationMachine, Machine: parts[1], Part: parts[2]}, nil
	case len(parts) == 4 && parts[0] == LocationMachine && ValidSegment(parts[1]) && parts[2] == MachineDisk && referencePart(parts[3]):
		return Location{Scope: LocationMachine, Machine: parts[1], Part: MachineDisk, Disk: parts[3]}, nil
	case len(parts) == 2 && parts[0] == LocationCluster && ValidSegment(parts[1]):
		return Location{Scope: LocationCluster, Name: parts[1]}, nil
	case len(parts) == 3 && parts[0] == LocationService && kindPart(parts[1]) && ValidSegment(parts[2]):
		return Location{Scope: LocationService, Service: parts[1], Name: parts[2]}, nil
	case len(parts) == 2 && (parts[0] == LocationProvider || parts[0] == LocationExternal) && referencePart(parts[1]):
		return Location{Scope: parts[0], Name: parts[1]}, nil
	}
	return Location{}, refused
}

func quoted(value string) string {
	if !safeDescription(value) {
		return "(unprintable)"
	}
	return "\"" + value + "\""
}

func kindPart(value string) bool {
	return value != "" && len(value) <= maxIdentifier && !strings.ContainsFunc(value, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9')
	})
}

func referencePart(value string) bool {
	return value != "" && len(value) <= maxDescription && !strings.ContainsFunc(value, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && !strings.ContainsRune("._:-", c)
	})
}

func CompareEffects(a, b LocatedEffect) int {
	return cmp.Or(strings.Compare(a.Location, b.Location), strings.Compare(a.Class, b.Class), strings.Compare(a.Object, b.Object))
}

func (e LocatedEffect) Line() string {
	line := e.Class + " " + e.Location + " \"" + e.Object + "\" " + e.Disposition.Kind
	if len(e.Disposition.Blocks) != 0 {
		line += " " + strings.Join(e.Disposition.Blocks, " ")
	}
	if e.Disposition.Reason != "" {
		line += " " + e.Disposition.Reason
	}
	if e.Disposition.Exit != "" {
		line += " exit \"" + e.Disposition.Exit + "\""
	}
	return line
}

func (e LocatedEffect) ValidClaim() bool {
	if !KnownEffectClass(e.Class) || !safeDescription(e.Object) || len(e.Disposition.Blocks) != 0 || e.Disposition.Exit != "" && (e.Disposition.Kind != DispositionRetained || !safeDescription(e.Disposition.Exit)) {
		return false
	}
	if _, err := ParseLocation(e.Location); err != nil {
		return false
	}
	switch e.Disposition.Kind {
	case "", DispositionRemoved, DispositionAbsent:
		return e.Disposition.Reason == ""
	case DispositionRetained:
		return KnownRetainedReason(e.Disposition.Reason)
	case DispositionTakenBackBy:
		location, _ := ParseLocation(e.Location)
		return e.Disposition.Reason == "" && location.Scope == LocationService
	}
	return false
}

func (i *Inverse) Takers() []string {
	var takers []string
	if i == nil {
		return nil
	}
	for _, effect := range i.Effects {
		if effect.Disposition.Kind == DispositionTakenBackBy {
			for _, block := range effect.Disposition.Blocks {
				if !slices.Contains(takers, block) {
					takers = append(takers, block)
				}
			}
		}
	}
	return takers
}

func validEffects(definition BlockDefinition) error {
	inverse := definition.Inverse
	if len(inverse.Effects) > MaxImpacts || !slices.IsSortedFunc(inverse.Effects, CompareEffects) {
		return planError("lifecycle block effects must be bounded and ordered")
	}
	removes := false
	for index, effect := range inverse.Effects {
		if index != 0 && CompareEffects(inverse.Effects[index-1], effect) == 0 {
			return planError("lifecycle block effects must be unique")
		}
		disposition := effect.Disposition
		claim := effect
		claim.Disposition = Disposition{}
		if !claim.ValidClaim() {
			return planError("lifecycle block effect must hold a known class, a location of the grammar and a safe object")
		}
		if disposition.Kind == DispositionRemoved {
			removes = true
		}
		if err := validDisposition(definition, effect.Location, disposition); err != nil {
			return err
		}
	}
	if err := validRecorded(definition); err != nil {
		return err
	}
	switch inverse.Basis {
	case "":
		return nil
	case BasisDeclared:
		if len(definition.Impacts) != 0 || definition.Relaxation != "" || removes {
			return planError("lifecycle block settled by declaration performs, relaxes or removes an effect")
		}
		return nil
	}
	return planError("lifecycle block removal basis is outside the closed set")
}

func validDisposition(definition BlockDefinition, place string, disposition Disposition) error {
	inverse := definition.Inverse
	switch disposition.Kind {
	case DispositionRemoved:
		if len(disposition.Blocks) != 0 || disposition.Reason != "" || disposition.Exit != "" {
			return planError("lifecycle block effect it removes names no block and no reason")
		}
	case DispositionLeavesWith:
		if disposition.Reason != "" || disposition.Exit != "" || len(disposition.Blocks) == 0 || !uniqueSorted(disposition.Blocks) || slices.ContainsFunc(disposition.Blocks, func(block string) bool {
			return block == definition.ID || len(inverse.LeavesWith) != 0 && !slices.Contains(inverse.LeavesWith, block)
		}) {
			return planError("lifecycle block effect leaves with a block the step does not leave with")
		}
	case DispositionRetained:
		if len(disposition.Blocks) != 0 || !KnownRetainedReason(disposition.Reason) || disposition.Exit != "" && !safeDescription(disposition.Exit) {
			return planError("lifecycle block effect it retains names a reason of the closed set, no block and a safe exit")
		}
	case DispositionAbsent:
		if len(disposition.Blocks) != 0 || disposition.Reason != "" || disposition.Exit != "" {
			return planError("lifecycle block effect its records prove absent names no block and no reason")
		}
	case DispositionTakenBackBy:
		if location, err := ParseLocation(place); err != nil || location.Scope != LocationService {
			return planError("lifecycle block effect another step takes back sits in a service location")
		}
		if disposition.Reason != "" || disposition.Exit != "" || len(disposition.Blocks) != 1 || !ValidSegment(disposition.Blocks[0]) || disposition.Blocks[0] == definition.ID {
			return planError("lifecycle block effect another step takes back names that step and no reason")
		}
	default:
		return planError("lifecycle block effect has no disposition of the closed set")
	}
	return nil
}

func (i *Inverse) Kept() []string {
	if i == nil {
		return nil
	}
	var kept []string
	for _, effect := range i.Effects {
		if effect.Disposition.Kind == DispositionRetained {
			kept = append(kept, effect.Object)
		}
	}
	return kept
}

func (i *Inverse) Leaving() []string {
	if i == nil {
		return nil
	}
	leaving := slices.Clone(i.LeavesWith)
	for _, effect := range i.Effects {
		if effect.Disposition.Kind == DispositionLeavesWith {
			leaving = append(leaving, effect.Disposition.Blocks...)
		}
	}
	slices.Sort(leaving)
	return slices.Compact(leaving)
}

func RootOf(machine string) string {
	return LocationMachine + "/" + machine + "/" + MachineRoot
}

func ServiceOf(kind, name string) string {
	return LocationService + "/" + kind + "/" + name
}

func RemovedEffect(class, location, object string) LocatedEffect {
	return LocatedEffect{Class: class, Location: location, Object: object, Disposition: Disposition{Kind: DispositionRemoved}}
}

func LeftEffect(class, location, object string) LocatedEffect {
	return LocatedEffect{Class: class, Location: location, Object: object}
}

func RetainedEffect(class, location, object, reason string) LocatedEffect {
	return LocatedEffect{Class: class, Location: location, Object: object, Disposition: Disposition{Kind: DispositionRetained, Reason: reason}}
}

func ExternalOf(reference string) string {
	return LocationExternal + "/" + reference
}
