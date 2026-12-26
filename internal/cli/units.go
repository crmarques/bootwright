package cli

import (
	"strings"

	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/plan"
)

var short = input.Short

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
	known, err := unitNames(model)
	if err != nil {
		return nil, err
	}
	return pick(s.get(flag), known)
}

// unitNames gives the units of an input in the order of a build.
func unitNames(model *input.Model) (names []string, err error) {
	p, err := plan.Make(model, nil, nil)
	if err != nil {
		return nil, err
	}
	for _, u := range p.Units {
		names = append(names, u.ID)
	}
	return names, nil
}
