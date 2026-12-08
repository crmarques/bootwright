package reconciliation

import (
	"cmp"
	"encoding/hex"
	"slices"
	"strings"
)

type Remains []RemainsTarget

type RemainsTarget struct {
	Machine string
	Place   string
	Lines   []RemainsLine
}

type RemainsLine struct {
	Object, Location, Why string
}

const (
	RemainsCleared      = "cleared, not sanitized"
	RemainsClearImpact  = "metadata-clear"
	RemainsRootDisk     = "root disk"
	RemainsRelaxedClear = " (relaxed from logical-overwrite)"
)

var remainsWhy = map[string]string{
	RetainedReleasedMachine: "released, left as it is",
	RetainedOperatorHost:    "your host; Bootwright did not install it",
	RetainedSharedSoftware:  "shared host software",
	RetainedSetOnly:         "a setting no removal reverts",
	RetainedOutlivesContext: "outlives this context",
	RetainedOperatorWaiver:  "kept by <relaxed>",
	RetainedAbandonment:     "left by <relaxed>",
	RetainedUnprovedOwner:   "its apply records do not prove this context owns it",
	RetainedNotRead:         "its removal never reads it, so nothing proves it gone",
	RetainedOutlivedService: "still uses a service this destroy removes",
}

func RemainsWhy(reason string, relaxed ...string) (string, bool) {
	why, known := remainsWhy[reason]
	if !known {
		return "", false
	}
	method := map[string]string{RetainedOperatorWaiver: "erase=%s:" + RelaxRetain, RetainedAbandonment: RelaxAbandon + "=%s"}[reason]
	if method == "" {
		return why, true
	}
	if len(relaxed) == 0 {
		relaxed = []string{"<machine>"}
	}
	named := make([]string, 0, len(relaxed))
	for _, machine := range relaxed {
		named = append(named, strings.ReplaceAll(method, "%s", machine))
	}
	return strings.ReplaceAll(why, "<relaxed>", strings.Join(named, " and ")), true
}

func (r Remains) Machines() int {
	count := 0
	for _, target := range r {
		if target.Machine != "" {
			count++
		}
	}
	return count
}

type remainsEntry struct {
	machine, place, class string
	line                  RemainsLine
}

func RemainsOf(plans ...Plan) Remains { return RemainsKeeping(nil, plans...) }

func RemainsKeeping(kept []Block, plans ...Plan) Remains {
	var order []string
	latest := map[string]Block{}
	for _, plan := range plans {
		for _, block := range plan.Blocks {
			if _, seen := latest[block.ID]; !seen {
				order = append(order, block.ID)
			}
			latest[block.ID] = block
		}
	}
	nodes, keptNodes := map[string][]string{}, map[string]bool{}
	owning := func(block Block, held bool) {
		if block.Kind != "Machine" {
			return
		}
		for _, cluster := range block.ClusterOwners {
			if !slices.Contains(nodes[cluster], block.Object) {
				nodes[cluster] = append(nodes[cluster], block.Object)
			}
		}
		if held {
			keptNodes[block.Object] = true
		}
	}
	relaxed := map[string][]string{}
	relax := func(machine, method string) {
		reason := map[string]string{RelaxRetain: RetainedOperatorWaiver, RelaxAbandon: RetainedAbandonment}[method]
		if reason != "" && !slices.Contains(relaxed[reason], machine) {
			relaxed[reason] = append(relaxed[reason], machine)
			slices.Sort(relaxed[reason])
		}
	}
	for _, id := range order {
		block := latest[id]
		owning(block, false)
		if block.Kind == "Machine" {
			relax(block.Object, block.Relaxation)
		}
		if block.Inverse != nil {
			for _, locus := range block.Inverse.Relaxed {
				relax(locus.Machine, locus.Method)
			}
		}
	}
	for _, block := range kept {
		owning(block, true)
	}
	var entries []remainsEntry
	for _, id := range order {
		block := latest[id]
		if block.Kind == "Machine" {
			entries = append(entries, clearedOf(block)...)
		}
		if block.Inverse == nil {
			continue
		}
		for _, effect := range block.Inverse.Effects {
			if effect.Disposition.Kind != DispositionRetained {
				continue
			}
			entries = append(entries, retainedOf(effect, nodes, keptNodes, relaxed[effect.Disposition.Reason])...)
		}
	}
	return groupRemains(entries)
}

func clearedOf(block Block) []remainsEntry {
	var entries []remainsEntry
	if block.Inverse != nil && block.Inverse.Covers == CoverageRootCleared {
		entries = append(entries, remainsEntry{machine: block.Object, class: EffectDiskOverwrite, line: RemainsLine{Object: RemainsRootDisk, Location: RootOf(block.Object), Why: RemainsCleared}})
	}
	for _, impact := range block.Impacts {
		fields := strings.Fields(strings.TrimSuffix(impact, RemainsRelaxedClear))
		if len(fields) != 2 || fields[0] != RemainsClearImpact {
			continue
		}
		location := clearedLocation(block, fields[1])
		if location == RootOf(block.Object) && block.Inverse != nil && block.Inverse.Covers == CoverageRootCleared {
			continue
		}
		entries = append(entries, remainsEntry{machine: block.Object, class: EffectDiskOverwrite, line: RemainsLine{Object: fields[1], Location: location, Why: RemainsCleared}})
	}
	return entries
}

func clearedLocation(block Block, disk string) string {
	if block.Inverse != nil {
		for _, effect := range block.Inverse.Effects {
			if effect.Class == EffectDiskOverwrite && strings.HasSuffix(effect.Object, " of "+disk) {
				return effect.Location
			}
		}
	}
	location := LocationMachine + "/" + block.Object + "/" + MachineDisk + "/"
	if _, err := ParseLocation(location + disk); err == nil {
		return location + disk
	}
	return location + "hex:" + hex.EncodeToString([]byte(disk))
}

func retainedOf(effect LocatedEffect, nodes map[string][]string, keptNodes map[string]bool, relaxed []string) []remainsEntry {
	location, err := ParseLocation(effect.Location)
	if err != nil {
		return []remainsEntry{{place: effect.Location, class: effect.Class, line: RemainsLine{Object: effect.Object, Location: effect.Location, Why: whyOf(effect.Disposition.Reason, relaxed...)}}}
	}
	switch location.Scope {
	case LocationMachine:
		return []remainsEntry{{machine: location.Machine, class: effect.Class, line: RemainsLine{Object: effect.Object, Location: effect.Location, Why: whyOf(effect.Disposition.Reason, location.Machine)}}}
	case LocationCluster:
		machines := nodes[location.Name]
		if len(machines) == 0 {
			break
		}
		stays := !slices.ContainsFunc(machines, func(machine string) bool { return !keptNodes[machine] })
		var entries []remainsEntry
		for _, machine := range machines {
			why := whyOf(effect.Disposition.Reason, machine)
			if stays {
				why = "stays on " + location.Name + ", which this destroy keeps"
			}
			entries = append(entries, remainsEntry{machine: machine, class: effect.Class, line: RemainsLine{Object: effect.Object, Location: effect.Location, Why: why}})
		}
		return entries
	}
	return []remainsEntry{{place: effect.Location, class: effect.Class, line: RemainsLine{Object: effect.Object, Location: effect.Location, Why: whyOf(effect.Disposition.Reason, relaxed...)}}}
}

func whyOf(reason string, relaxed ...string) string {
	if why, known := RemainsWhy(reason, relaxed...); known {
		return why
	}
	return "kept"
}

func groupRemains(entries []remainsEntry) Remains {
	slices.SortStableFunc(entries, func(a, b remainsEntry) int {
		return cmp.Or(
			cmp.Compare(placed(a), placed(b)), strings.Compare(a.machine, b.machine), strings.Compare(a.place, b.place),
			CompareEffects(LocatedEffect{Class: a.class, Location: a.line.Location, Object: a.line.Object}, LocatedEffect{Class: b.class, Location: b.line.Location, Object: b.line.Object}),
			strings.Compare(a.line.Why, b.line.Why))
	})
	var remains Remains
	for _, entry := range entries {
		at := len(remains) - 1
		if at < 0 || remains[at].Machine != entry.machine || remains[at].Place != entry.place {
			remains = append(remains, RemainsTarget{Machine: entry.machine, Place: entry.place})
			at++
		}
		if lines := remains[at].Lines; len(lines) != 0 && lines[len(lines)-1] == entry.line {
			continue
		}
		remains[at].Lines = append(remains[at].Lines, entry.line)
	}
	return remains
}

func placed(entry remainsEntry) int {
	if entry.machine == "" {
		return 1
	}
	return 0
}
