package cli

import (
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
)

// short gives the name of a unit as the operator types it: `AddonBinding/storage@west` for
// `AddonBinding/storage on KubernetesCluster/west`.
func short(unit string) string {
	object, target, two := strings.Cut(unit, " on ")
	if !two {
		return unit
	}
	_, name, _ := strings.Cut(target, "/")
	return object + "@" + name
}

func shortNames(units []string) []string {
	names := make([]string, len(units))
	for i, unit := range units {
		names[i] = short(unit)
	}
	return names
}

// pick finds the units that the operator named, with commas between them. A name can be the full one, the short one, or
// `<binding>@<cluster>`.
func pick(names string, known []string) ([]string, error) {
	var units []string
	var problems fail.List
	for name := range strings.SplitSeq(names, ",") {
		var found []string
		for _, unit := range known {
			if name == unit || name == short(unit) || "AddonBinding/"+name == short(unit) {
				found = append(found, unit)
			}
		}
		switch len(found) {
		case 0:
			problems = append(problems, fail.All(unknown("unit", name, shortNames(known)))...)
		case 1:
			units = append(units, found[0])
		default:
			e := usage("the name %s fits several units: give one of the full names in quotes", name)
			e.Detail = found
			problems = append(problems, e)
		}
	}
	return units, problems.Err()
}

// units gives the declared units that a flag names, or none without the flag.
func (s *session) units(flag string, model *input.Model) ([]string, error) {
	if !s.has(flag) {
		return nil, nil
	}
	all, err := plan.Make(model, nil, nil)
	if err != nil {
		return nil, err
	}
	var known []string
	for _, u := range all.Units {
		known = append(known, u.ID)
	}
	return pick(s.get(flag), known)
}

// planRecords gives what the package plan needs to know of the records.
func planRecords(records map[string]store.Record) map[string]plan.Record {
	known := map[string]plan.Record{}
	for id, r := range records {
		source := r.Known
		if source.Commit == "" {
			source = r.Built
		}
		known[id] = plan.Record{Done: r.State == store.Done, Commit: source.Commit, Digest: source.Digest, Needs: r.Needs, HandedOver: !r.HandedOver.IsZero()}
	}
	return known
}
