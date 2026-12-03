package capability

import "slices"

type Use string

const (
	Boot    Use = "boot"
	Placed  Use = "placed"
	Listens Use = "listens"
)

func KnownUse(use Use) bool {
	return slices.Contains([]Use{Boot, Placed, Listens}, use)
}

type HostUse struct {
	Machine string
	Use     Use
}

func Machines(uses []HostUse) []string {
	machines := make([]string, 0, len(uses))
	for _, use := range uses {
		if !slices.Contains(machines, use.Machine) {
			machines = append(machines, use.Machine)
		}
	}
	return machines
}
