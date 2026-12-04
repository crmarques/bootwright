package lifecycle

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/secrets"
)

// refuseOwnSocketConflicts compares the sockets this context's own blocks claim
// on one host as another context's are compared on the controller, so two of
// them that could never both listen refuse before the plan exists. A claim is
// qualified by the host its block is placed on: the controller, or the host its
// SSH placement reaches, named by address and port rather than by Machine, so
// two Machines reaching one host share it and one reaching the controller
// shares the controller's. The controller is compared first, then each SSH
// host in the name order of the first Machine reaching it.
func refuseOwnSocketConflicts(catalog api.Catalog, controller string, reservations []infrastructureservices.HostReservation, placed []SSHReservation) error {
	own, _ := catalog.Find(api.Machine, controller)
	local := &hostClaims{claims: slices.Clone(reservations), through: make([]string, len(reservations))}
	remote := map[string]*hostClaims{}
	for _, claim := range placed {
		host := local
		if !machine.ReachesController(own, claim.Address, claim.Port) {
			endpoint := machine.SSHHost(claim.Address, claim.Port)
			if host = remote[endpoint]; host == nil {
				host = &hostClaims{endpoint: endpoint}
				remote[endpoint] = host
			}
		}
		host.claims = append(host.claims, claim.Reservation)
		host.through = append(host.through, claim.Machine)
	}
	ordered := slices.SortedFunc(maps.Values(remote), func(first, second *hostClaims) int {
		return strings.Compare(slices.Min(first.through), slices.Min(second.through))
	})
	for _, host := range append([]*hostClaims{local}, ordered...) {
		if conflict, found := infrastructureservices.ConflictingSockets(host.claims); found {
			return socketConflict(conflict, host.name(conflict))
		}
	}
	return nil
}

type hostKeyedClaim struct {
	reservation   int
	keys          []string
	machine       string
	address       string
	port          int
	knownHostsRef string
	controller    string
	declared      []string
}

// publishedSSHClaims qualifies each SSH-placed claim's keys by its host unless that host is the controller (Q96).
func publishedSSHClaims(catalog api.Catalog, controller string, placed []SSHReservation) ([]infrastructureservices.HostReservation, []hostKeyedClaim, error) {
	own, _ := catalog.Find(api.Machine, controller)
	published := make([]infrastructureservices.HostReservation, 0, len(placed))
	var keyed []hostKeyedClaim
	for _, claim := range placed {
		reservation := claim.Reservation
		reservation.Keys = slices.Clone(reservation.Keys)
		if machine.ReachesController(own, claim.Address, claim.Port) {
			published = append(published, reservation)
			continue
		}
		claimed := slices.Clone(reservation.Keys)
		reservation.Keys = infrastructureservices.QualifiedKeys(infrastructureservices.SSHReservationQualifier(claim.Address, claim.Port), reservation.Keys)
		if slices.ContainsFunc(reservation.Keys, func(key string) bool { return len(key) > infrastructureservices.MaxReservationKeyBytes }) {
			return nil, nil, planReservationKeyTooLong.Fail(
				"the SSH address "+claim.Address+" of Machine/"+claim.Machine+" is too long to qualify the host reservations "+
					reservation.Kind+" "+reservation.Service+" publishes, which hold at most "+strconv.Itoa(infrastructureservices.MaxReservationKeyBytes)+" bytes each",
				"reach Machine/"+claim.Machine+" by a shorter address")
		}
		if slices.ContainsFunc(claimed, func(key string) bool {
			return len(key)+infrastructureservices.SSHHostKeyQualifierBytes > infrastructureservices.MaxReservationKeyBytes
		}) {
			return nil, nil, planReservationKeyTooLong.Fail(
				"a host reservation key of "+reservation.Kind+" "+reservation.Service+", placed on Machine/"+claim.Machine+
					", is too long to be keyed by that host's SSH host key as well, within the "+strconv.Itoa(infrastructureservices.MaxReservationKeyBytes)+" bytes each key holds",
				"place "+reservation.Kind+" "+reservation.Service+" on the controller Machine, or give it a shorter name")
		}
		if claim.Installed {
			published = append(published, reservation)
			continue
		}
		if claim.KnownHostsRef == "" {
			return nil, nil, planHostKeyUnbound.Fail("lifecycle placement requires a bound SSH host key",
				"author access.ssh.knownHostsRef on Machine/"+claim.Machine)
		}
		keyed = append(keyed, hostKeyedClaim{reservation: len(published), keys: claimed,
			machine: claim.Machine, address: claim.Address, port: claim.Port, knownHostsRef: claim.KnownHostsRef,
			controller: controller, declared: machine.DeclaredAddresses(own)})
		published = append(published, reservation)
	}
	return published, keyed, nil
}

func hostKeyedReservations(binding capabilityBinding, material func(hostKeyedClaim) map[string]secrets.Material, controllerKeys []infrastructureservices.Qualifier) ([]infrastructureservices.HostReservation, error) {
	reservations := slices.Clone(binding.reservations)
	for _, claim := range binding.hostKeyed {
		held := material(claim)
		qualifier, err := pinnedHostQualifier(claim, held)
		clear(held)
		if err != nil {
			reservation := reservations[claim.reservation]
			return nil, planHostKeyUnreadable.Fail(
				"the SSH host key Secret "+claim.knownHostsRef+" of Machine/"+claim.machine+" binds no readable host key ("+firstMessage(err)+
					"), so the host reservations "+reservation.Kind+" "+reservation.Service+" publishes there cannot name the host it pins",
				"author access.ssh.knownHostsRef on Machine/"+claim.machine+" as one known-hosts entry for "+machine.SSHHost(claim.address, claim.port))
		}
		if slices.Contains(controllerKeys, qualifier) {
			return nil, undeclaredControllerAddress(claim)
		}
		reservation := reservations[claim.reservation]
		reservation.Keys = append(slices.Clone(reservation.Keys), infrastructureservices.QualifiedKeys(qualifier, claim.keys)...)
		reservations[claim.reservation] = reservation
	}
	return canonicalReservations(reservations)
}

func undeclaredControllerAddress(claim hostKeyedClaim) error {
	declared := "it declares no address"
	if len(claim.declared) != 0 {
		declared = "it declares " + strings.Join(claim.declared, ", ")
	}
	remediation := "reach Machine/" + claim.controller + " at port 22 on an address it declares, "
	if claim.port == 22 {
		remediation += "declare " + claim.address + " on Machine/" + claim.controller + ", "
	}
	return planHostKeyUnbound.Fail(
		"Machine/"+claim.machine+" reaches the controller, whose SSH host key its access.ssh.knownHostsRef pins, at "+machine.SSHHost(claim.address, claim.port)+
			", which is not port 22 at an address the controller Machine/"+claim.controller+" declares ("+declared+
			"), so its claims would not meet the controller's own",
		remediation+"place the work on Machine/"+claim.controller+", or give Machine/"+claim.machine+" its own SSH host keys")
}

func controllerKeyQualifiers(ctx context.Context, keys ControllerHostKeys) ([]infrastructureservices.Qualifier, error) {
	if keys == nil {
		return nil, nil
	}
	found, err := keys.SSHHostKeys(ctx)
	if err != nil {
		return nil, err
	}
	var qualifiers []infrastructureservices.Qualifier
	for _, key := range found {
		if qualifier, ok := infrastructureservices.HostKeyQualifier(key.Fingerprint()); ok {
			qualifiers = append(qualifiers, qualifier)
		}
	}
	return qualifiers, nil
}

// hostKeysOf reads a claim its own steps make from its own binding, a kept claim from its Machine's.
func hostKeysOf(plan, own reconciliation.Plan, material stepMaterial) func(hostKeyedClaim) map[string]secrets.Material {
	return func(claim hostKeyedClaim) map[string]secrets.Material {
		if slices.ContainsFunc(own.Blocks, func(block reconciliation.Block) bool {
			return block.Kind == string(api.Machine) && block.Object == claim.machine
		}) {
			return material.lendHostKey(material.base, claim.knownHostsRef)
		}
		for _, block := range plan.Blocks {
			if block.Kind != string(api.Machine) || block.Object != claim.machine {
				continue
			}
			if held := material.lendHostKey(material.presents(block.ID), claim.knownHostsRef); len(held) != 0 {
				return held
			}
		}
		return material.lendHostKey(material.base, claim.knownHostsRef)
	}
}

func pinnedHostQualifier(claim hostKeyedClaim, material map[string]secrets.Material) (infrastructureservices.Qualifier, error) {
	bound, found := material[claim.knownHostsRef]
	if !found {
		return infrastructureservices.Qualifier{}, planHostKeyUnreadable.Fail("the Secret is not bound", "")
	}
	value, found := bound.Part(secrets.ValuePart)
	if !found || len(value) == 0 {
		return infrastructureservices.Qualifier{}, planHostKeyUnreadable.Fail("the Secret carries no material", "")
	}
	defer clear(value)
	return machine.SSHHostKeyQualifier(string(value), claim.address, claim.port)
}

// hostClaims is every socket claim this context places on one host: through
// names the Machine each claim reaches it by over SSH, empty for a claim placed
// on the controller, and endpoint is where an SSH host is reached.
type hostClaims struct {
	endpoint string
	claims   []infrastructureservices.HostReservation
	through  []string
}

// name is how a refusal names the host two conflicting claims share: the
// controller, or an SSH host by its Machine, and each Machine through which
// either claim reaches that host over SSH when it is not the host's own name,
// so an operator sees why two Machines' services meet. A claim is found by the
// kind and service the refusal names it by.
func (h *hostClaims) name(conflict infrastructureservices.SocketConflict) string {
	var machines []string
	for _, claim := range []infrastructureservices.HostReservation{conflict.First, conflict.Second} {
		index := slices.IndexFunc(h.claims, func(held infrastructureservices.HostReservation) bool {
			return held.Kind == claim.Kind && held.Service == claim.Service
		})
		name := string(api.Machine) + "/" + h.through[index]
		if h.through[index] != "" && !slices.Contains(machines, name) {
			machines = append(machines, name)
		}
	}
	slices.Sort(machines)
	switch {
	case h.endpoint == "" && len(machines) == 0:
		return "the controller"
	case h.endpoint == "" && len(machines) == 1:
		return "the controller, which " + machines[0] + " reaches over SSH"
	case h.endpoint == "":
		return "the controller, which " + strings.Join(machines, " and ") + " both reach over SSH"
	case len(machines) == 1:
		return "the SSH host " + machines[0]
	}
	return "the SSH host at " + h.endpoint + ", which " + strings.Join(machines, " and ") + " both reach"
}

func socketConflict(conflict infrastructureservices.SocketConflict, host string) error {
	return planSocketConflict.Fail(
		"this context's "+conflict.First.Kind+" "+conflict.First.Service+" at "+conflict.FirstSocket+" and "+
			conflict.Second.Kind+" "+conflict.Second.Service+" at "+conflict.SecondSocket+" cannot both listen on "+host,
		"")
}
