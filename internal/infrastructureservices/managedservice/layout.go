package managedservice

import (
	"maps"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
)

// ForeignListenerReason names the refusal an adapter reports when something
// other than its service already holds a socket the service binds.
const ForeignListenerReason = "foreign-listener"

// ForeignListenerRefusals is the diagnostic each port a service binds is
// refused with when the adapter finds a listener this host's reservations do
// not know of, keyed by the reason and port the adapter names: the service as
// the refused object, the socket it binds and what to change. A resolver and a
// time service keep the one port validation permits, so their remedy offers
// only another bind address.
func ForeignListenerRefusals(kind, service, bindAddress string, ports []int) map[string]error {
	identity := kind + "/" + service
	refusals := map[string]error{}
	for _, port := range ports {
		wildcard := bindAddress == "0.0.0.0" || bindAddress == "::"
		message := "something other than " + identity + " already listens at " + infrastructureservices.HostPort(bindAddress, port) + ", so its unit was not started"
		remedy := "stop what listens there, or choose another bindAddress on " + identity
		if kind != string(api.DNSServer) && kind != string(api.NTPServer) {
			remedy = "stop what listens there, or choose another bindAddress or port on " + identity
		}
		if wildcard {
			remedy += "; the retained run output lists every socket found"
			message = "something other than " + identity + " already listens on port " + infrastructureservices.FormatPort(port) +
				" at an address its wildcard bind " + bindAddress + " covers, so its unit was not started"
		}
		refusals[ForeignListenerReason+"-"+infrastructureservices.FormatPort(port)] = serviceRefusal(serviceForeignListener, message, remedy, kind, service)
	}
	return refusals
}

func serviceRefusal(stop diagnostics.Stop, message, remediation, kind, service string) error {
	failure := stop.Fail(message, remediation).(*diagnostics.Failure)
	failure.Diagnostics[0].Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: kind, Name: service}
	return failure
}

const SocketHeldReason = "socket-held"

func SocketHeldRefusals(stop diagnostics.Stop, kind, service, bindAddress string, ports []int) map[string]error {
	identity := kind + "/" + service
	refusals := map[string]error{}
	for _, port := range ports {
		message := "a socket is still held at " + infrastructureservices.HostPort(bindAddress, port) + " after the removal of " + identity +
			" took back its unit and container, so its host reservation is kept"
		remedy := "stop the process that holds the socket on the placement host, then repeat the destroy; the retained run output lists every socket found"
		refusals[SocketHeldReason+"-"+infrastructureservices.FormatPort(port)] = serviceRefusal(stop, message, remedy, kind, service)
	}
	return refusals
}

const ContainerRuntimeReason = "container-runtime"

func ContainerRuntimeRefusals(kind, service, machine string, ports []int) map[string]error {
	identity := kind + "/" + service
	refusals := map[string]error{}
	for _, port := range ports {
		refusals[ContainerRuntimeReason+"-"+infrastructureservices.FormatPort(port)] = serviceRefusal(serviceContainerRuntimeMissing,
			"Machine/"+machine+" has no working /usr/bin/podman, so "+identity+" cannot run its container; this attempt pulled, published or started nothing",
			"install the podman package on Machine/"+machine+" with its package manager and repeat the apply, or place "+identity+" on a Machine that runs containers", kind, service)
	}
	return refusals
}

func ListenerRefusals(kind, service, bindAddress string, ports []int) map[string]error {
	refusals := ForeignListenerRefusals(kind, service, bindAddress, ports)
	if bindAddress == "0.0.0.0" || bindAddress == "::" {
		return refusals
	}
	for _, port := range ports {
		refusals["unassigned-bind-address-"+infrastructureservices.FormatPort(port)] = serviceRefusal(serviceBindAddressUnassigned,
			"the placement host has no usable local bind address for "+infrastructureservices.HostPort(bindAddress, port)+"; this attempt pulled, published or started nothing",
			"restore the declared address on the placement host, or destroy this context with its original build before importing an assigned bindAddress and matching endpoints and TLS certificate names on "+kind+"/"+service, kind, service)
	}
	return refusals
}

// SocketKeys are the listening sockets one service claims. A wildcard bind
// claims every endpoint address at that port as well, because the socket it
// opens conflicts with each of them. A key covers the port on every transport,
// so a UDP and a TCP listener on one port are the same exclusive claim.
func SocketKeys(bindAddress string, port int, endpoints []Endpoint) []string {
	formatted := infrastructureservices.FormatPort(port)
	keys := []string{infrastructureservices.SocketReservationKey(bindAddress, formatted).String()}
	if bindAddress == "0.0.0.0" || bindAddress == "::" {
		for _, endpoint := range endpoints {
			keys = append(keys, infrastructureservices.SocketReservationKey(endpoint.Address, formatted).String())
		}
	}
	return keys
}

// ReservationKeys are the exclusive host resources a service claims before its
// first effect, so a second context refuses rather than taking them.
func ReservationKeys(unit, contentRoot string, sockets []string) []string {
	keys := append([]string{infrastructureservices.UnitReservationKey(unit).String(), infrastructureservices.PathReservationKey(contentRoot).String()}, sockets...)
	slices.Sort(keys)
	return slices.Compact(keys)
}

// ReadinessRefusals preserves uncertainty only for a silent listener.
func ReadinessRefusals(kind, service, machine, bindAddress string, ports []int) map[string]error {
	refusals := ListenerRefusals(kind, service, bindAddress, ports)
	maps.Copy(refusals, ContainerRuntimeRefusals(kind, service, machine, ports))
	for _, port := range ports {
		reasons := []string{"readiness-timeout", "listener-failed"}
		if kind == string(api.ArtifactServer) {
			reasons = append(reasons, "certificate-mismatch", "readiness-unproved")
		}
		for _, reason := range reasons {
			stop := serviceListenerFailed
			message := "the listener refused or returned an invalid readiness answer"
			if reason == "readiness-timeout" {
				stop = serviceReadinessTimeout
				message = "the listener did not answer within its bounded readiness window"
			}
			if reason == "readiness-unproved" {
				stop = serviceReadinessUnproved
				message = "the listener supplied no usable readiness evidence"
			}
			if reason == "certificate-mismatch" {
				stop = serviceCertificateMismatch
				message = "the listener presented a different certificate than the operation bound"
			}
			refusals[reason+"-"+infrastructureservices.FormatPort(port)] = serviceRefusal(stop, message+" on "+infrastructureservices.HostPort(bindAddress, port), "restore the declared service listener and retry the operation", kind, service)
		}
	}
	return refusals
}
