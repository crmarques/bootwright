package infrastructureservices

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
)

// MaxReservationKeys is the most keys one host reservation holds, as the
// controller record stores them (specs/contexts/controller-record.md, Bounds).
const MaxReservationKeys = 64

const MaxPublishedReservationKeys = 2 * MaxReservationKeys

const MaxReservationKeyBytes = 256

const (
	ClusterMediaReservation = "cluster-media"
	OSInstallReservation    = "os-install"
)

// HostReservation records the host resources one context's locally hosted
// service claims. Workspace stores the keys and compares them through
// Conflicts, which reads no key beyond its class, a socket's address and port,
// and a prefix; only the owning capability knows what a key means. Setup
// reserves nothing. ObjectKind is the API kind of the object a claim names.
// A shared claim is held by any number of contexts at once and conflicts with
// nothing; it records that a resource is still in use rather than who owns it.
type HostReservation struct {
	Context    string   `json:"context"`
	Kind       string   `json:"kind"`
	Service    string   `json:"service"`
	ObjectKind string   `json:"objectKind,omitempty"`
	Keys       []string `json:"keys"`
	Shared     bool     `json:"shared,omitempty"`
	Releasing  bool     `json:"releasing,omitempty"`
}

// Conflict is one exclusive key another context holds and the key of this
// context's claim it conflicts with.
type Conflict struct {
	Held, Wanted       HostReservation
	HeldKey, WantedKey string
	Releasing          bool
}

// Conflicts lists every exclusive key in held that conflicts with an exclusive
// key in wanted, in stored order, each paired with the first wanted key it
// conflicts with. Two keys conflict when they are equal; when both are socket
// keys at one port and either binds a wildcard address, which holds its port
// on every address; and when both are managed network prefixes that overlap,
// identical or nested, since the host routes each prefix to its own bridge. A
// shared and an exclusive claim of one bmc: key conflict, in either order.
func Conflicts(held, wanted []HostReservation) []Conflict {
	var found []Conflict
	reported := map[[6]string]bool{}
	for _, holder := range held {
		for _, heldKey := range holder.Keys {
			conflict, ok := firstConflict(holder, heldKey, wanted)
			if !ok {
				continue
			}
			identity := [6]string{holder.Context, holder.Kind, holder.Service, reportedKey(conflict.HeldKey), conflict.Wanted.Kind + "/" + conflict.Wanted.Service, reportedKey(conflict.WantedKey)}
			if !reported[identity] {
				reported[identity] = true
				found = append(found, conflict)
			}
		}
	}
	return found
}

func reportedKey(key string) string {
	_, claim := unqualified(key)
	if strings.HasPrefix(claim, "bmc-mac:") {
		return "bmc-mac:"
	}
	return claim
}

func firstConflict(holder HostReservation, heldKey string, wanted []HostReservation) (Conflict, bool) {
	guard, guardShared := "", false
	if holder.Releasing {
		guard, guardShared = releaseGuard(heldKey, holder.Shared)
	}
	for _, claim := range wanted {
		for _, wantedKey := range claim.Keys {
			if guard != "" && wantedKey == guard && claim.Shared == guardShared {
				return Conflict{Held: holder, Wanted: claim, HeldKey: heldKey, WantedKey: wantedKey, Releasing: true}, true
			}
			sameBMC := strings.HasPrefix(wantedKey, "bmc:") && wantedKey == heldKey
			if holder.Shared && (holder.Releasing || claim.Shared || !sameBMC) || claim.Shared && !sameBMC {
				continue
			}
			if keysConflict(heldKey, wantedKey) {
				return Conflict{Held: holder, Wanted: claim, HeldKey: heldKey, WantedKey: wantedKey}, true
			}
		}
	}
	return Conflict{}, false
}

func UseConflicts(held []HostReservation, use HostReservation) []Conflict {
	var found []Conflict
	reported := map[[4]string]bool{}
	for _, holder := range held {
		if holder.Context == use.Context || holder.Shared && use.Shared {
			continue
		}
		for _, heldKey := range holder.Keys {
			index := slices.IndexFunc(use.Keys, func(wanted string) bool { return keysConflict(heldKey, wanted) })
			identity := [4]string{holder.Context, holder.Kind, holder.Service, reportedKey(heldKey)}
			if index < 0 || reported[identity] {
				continue
			}
			reported[identity] = true
			found = append(found, Conflict{Held: holder, Wanted: use, HeldKey: heldKey, WantedKey: use.Keys[index]})
		}
	}
	return found
}

func UseDiagnostic(c Conflict) diagnostics.Diagnostic {
	held, _ := ParseKey(c.HeldKey)
	class := held.Class
	object := conflictObject(c.Wanted)
	used := map[string]string{
		"bmc":        "the management controller endpoint " + object + " is driven through",
		"bmc-media":  "the management controller's shared media and verification settings " + object + " uses",
		"bmc-system": "the system UUID " + object + "'s pin records",
		"bmc-mac":    "a MAC address " + object + " declares",
	}[class]
	if used == "" {
		used = describeKey(c.HeldKey) + " that " + object + " uses"
	}
	message := "context " + c.Held.Context + " holds " + used + ", for " + conflictObject(c.Held) +
		", so this context may not drive that machine and nothing was sent to it"
	remediation := "act on the machine through context " + c.Held.Context + ", or run bootwright destroy --context " + c.Held.Context + " first" + conflictField(c.Wanted, class)
	diagnostic := diagnostics.Diagnostic{Severity: "error", Code: "controller.conflict", Message: message, Remediation: remediation}
	if kind, ok := ClaimObjectKind(c.Wanted); ok {
		diagnostic.Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: kind, Name: c.Wanted.Service}
	}
	return diagnostic
}

func unqualified(key string) (string, string) {
	for _, form := range []string{"ssh/", "sshkey/"} {
		rest, found := strings.CutPrefix(key, form)
		if !found {
			continue
		}
		host, unqualifiedKey, found := strings.Cut(rest, "/")
		if !found {
			return "", key
		}
		return form + host + "/", unqualifiedKey
	}
	return "", key
}

func keysConflict(first, second string) bool {
	if first == second {
		return true
	}
	firstHost, first := unqualified(first)
	secondHost, second := unqualified(second)
	if firstHost != secondHost {
		return false
	}
	if ours, ok := socketKey(first); ok {
		theirs, ok := socketKey(second)
		return ok && ours.port == theirs.port && (ours.wildcard || theirs.wildcard)
	}
	ours, ok := prefixKey(first)
	if !ok {
		return false
	}
	theirs, ok := prefixKey(second)
	return ok && ours.Overlaps(theirs)
}

// prefixKey reads a `prefix:<masked prefix>` key.
func prefixKey(key string) (netip.Prefix, bool) {
	rest, found := strings.CutPrefix(key, "prefix:")
	if !found {
		return netip.Prefix{}, false
	}
	prefix, err := netip.ParsePrefix(rest)
	return prefix, err == nil
}

// conflictKinds are the API kinds of the claim kinds a diagnostic names as
// objects.
var conflictKinds = map[string]api.Kind{
	"substrate-host":        api.InfraProvider,
	"substrate-host-use":    api.InfraProvider,
	"substrate-machine":     api.Machine,
	"substrate-machine-bmc": api.Machine,
	"substrate-machine-use": api.Machine,
	"substrate-physical":    api.Machine,
	"machine-hardware":      api.Machine,
	"os-install":            api.Machine,
	"proxy":                 api.Proxy,
	"dns":                   api.DNSServer,
	"ntp":                   api.NTPServer,
	"registry":              api.Registry,
	"artifact-server":       api.ArtifactServer,
}

func ClaimKindNamesObject(kind string) bool {
	_, named := conflictKinds[kind]
	return named
}

func ClaimedMachine(claim HostReservation) (string, bool) {
	kind, ok := ClaimObjectKind(claim)
	return claim.Service, ok && kind == string(api.Machine)
}

func ClaimObjectKind(claim HostReservation) (string, bool) {
	if claim.ObjectKind != "" {
		return claim.ObjectKind, true
	}
	kind, ok := conflictKinds[claim.Kind]
	return string(kind), ok
}

// ConflictDiagnostic names the holding context, the key it holds, the holder's
// object and this context's claiming object. It prints a socket, a bridge or a
// prefix, and only the class of any other key, because a path, unit, libvirt
// or BMC key may carry a private value. Only a completed destroy releases a
// held key, so the remedy is that destroy or the field that chooses the key.
// It is a function rather than a method so Conflict stays a plain value.
func ConflictDiagnostic(c Conflict) diagnostics.Diagnostic {
	if c.Releasing {
		return releasingDiagnostic(c)
	}
	held, _ := ParseKey(c.HeldKey)
	class := held.Class
	wantedPart := "the same " + class + " reservation"
	switch class {
	case "socket", "bridge", "prefix":
		wantedPart = describeKey(c.WantedKey)
	}
	message := "context " + c.Held.Context + " holds " + describeKey(c.HeldKey) + " for " + conflictObject(c.Held) +
		", which conflicts with " + wantedPart + " that " + conflictObject(c.Wanted) + " of this context claims"
	remediation := "run bootwright destroy --context " + c.Held.Context + " first" + conflictField(c.Wanted, class)
	if host, _ := unqualified(c.HeldKey); strings.HasPrefix(host, "sshkey/") {
		remediation += "; if the two contexts reach two hosts, give each its own SSH host key, since a pinned host key names one host"
	}
	diagnostic := diagnostics.Diagnostic{Severity: "error", Code: "controller.conflict", Message: message, Remediation: remediation}
	if kind, ok := ClaimObjectKind(c.Wanted); ok {
		diagnostic.Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: kind, Name: c.Wanted.Service}
	}
	return diagnostic
}

func releasingDiagnostic(c Conflict) diagnostics.Diagnostic {
	message := "context " + c.Held.Context + " is removing " + releasedResource(c.HeldKey) + " that " + conflictObject(c.Held) +
		" holds, so " + conflictObject(c.Wanted) + " of this context cannot claim it until that removal completes"
	remediation := "complete that removal with bootwright destroy --context " + c.Held.Context + ", then repeat this operation"
	diagnostic := diagnostics.Diagnostic{Severity: "error", Code: "controller.conflict", Message: message, Remediation: remediation}
	if kind, ok := ClaimObjectKind(c.Wanted); ok {
		diagnostic.Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: kind, Name: c.Wanted.Service}
	}
	return diagnostic
}

func releasedResource(key string) string {
	if host, rest := unqualified(key); strings.HasPrefix(rest, "bmc:") {
		return "the management controller endpoint" + onHost(host)
	}
	return describeKey(key)
}

func conflictObject(claim HostReservation) string {
	if kind, ok := ClaimObjectKind(claim); ok {
		return kind + "/" + claim.Service
	}
	return claim.Kind + " " + claim.Service
}

func onHost(host string) string {
	if fingerprint, found := strings.CutPrefix(host, "sshkey/"); found {
		return " on the SSH host whose pinned host key is " + strings.NewReplacer("-", "+", "_", "/").Replace(strings.TrimSuffix(fingerprint, "/"))
	}
	if host == "" {
		return ""
	}
	endpoint := strings.TrimSuffix(strings.TrimPrefix(host, "ssh/"), "/")
	if separator := strings.LastIndexByte(endpoint, ':'); strings.Count(endpoint, ":") > 1 {
		endpoint = "[" + endpoint[:separator] + "]" + endpoint[separator:]
	}
	return " on the SSH host " + endpoint
}

func describeKey(key string) string {
	host, key := unqualified(key)
	on := onHost(host)
	class, value, _ := strings.Cut(key, ":")
	switch class {
	case "socket":
		if socket, ok := socketKey(key); ok {
			return "socket " + socket.text() + on
		}
	case "bridge":
		return "bridge " + value + on
	case "prefix":
		return "managed network prefix " + value + on
	}
	return "a " + class + " reservation" + on
}

// conflictField names the field that chooses a key of this context's claim,
// for the claims whose declaration chooses it.
func conflictField(wanted HostReservation, class string) string {
	object := conflictObject(wanted)
	switch {
	case class == "socket" && (wanted.Kind == "proxy" || wanted.Kind == "dns" || wanted.Kind == "ntp" || wanted.Kind == "registry"):
		return ", or change spec.bindAddress or spec.port on " + object
	case class == "socket" && wanted.Kind == "artifact-server":
		return ", or change spec.bindAddress or a spec.listeners[].port on " + object
	case class == "socket" && wanted.Kind == "substrate-machine":
		return ", or change spec.libvirt.bmcEmulation.bindAddress or spec.libvirt.bmcEmulation.port on the InfraProvider of " + object
	case class == "bridge" && wanted.Kind == "substrate-host":
		return ", or change spec.libvirt.bridge on the managed Network that " + object + " defines"
	case class == "bmc" && wanted.Kind == "substrate-physical":
		return ", or change spec.hardware.bmc.address on " + object
	case class == SSHIngressClass:
		return ", or remove spec.firewall.ssh from " + object
	case class == "prefix" && wanted.Kind == "substrate-host":
		return ", or change spec.ipv4.cidr, spec.ipv6.cidr or spec.libvirt.hostAddress on the managed Network that " + object + " defines"
	}
	return ""
}

// SocketConflict is two of one context's own exclusive claims whose sockets
// could never both listen, with the socket each claims as address and port.
type SocketConflict struct {
	First, Second             HostReservation
	FirstSocket, SecondSocket string
}

// ConflictingSockets finds the first two of one context's own exclusive claims
// whose sockets conflict under the rule Conflicts applies between
// contexts. A claim never conflicts with itself, since a wildcard bind's
// endpoint keys are that one socket, and only sockets are compared, because
// one context's claims may share another key by design, such as the path of a
// package tree two installations of one profile publish together.
func ConflictingSockets(reservations []HostReservation) (SocketConflict, bool) {
	for later, second := range reservations {
		if second.Shared {
			continue
		}
		for _, first := range reservations[:later] {
			if first.Shared {
				continue
			}
			for _, wanted := range second.Keys {
				theirs, ok := socketKey(wanted)
				if !ok {
					continue
				}
				for _, held := range first.Keys {
					ours, ok := socketKey(held)
					if ok && ours.port == theirs.port && (held == wanted || ours.wildcard || theirs.wildcard) {
						return SocketConflict{First: first, Second: second, FirstSocket: ours.text(), SecondSocket: theirs.text()}, true
					}
				}
			}
		}
	}
	return SocketConflict{}, false
}

type socket struct {
	address  string
	port     uint16
	wildcard bool
}

func (s socket) text() string {
	port := strconv.FormatUint(uint64(s.port), 10)
	if strings.Contains(s.address, ":") {
		return "[" + s.address + "]:" + port
	}
	return s.address + ":" + port
}

// socketKey reads a `socket:<address>:<port>` key. The port follows the last
// colon, so an unbracketed IPv6 address still reads whole.
func socketKey(key string) (socket, bool) {
	rest, found := strings.CutPrefix(key, "socket:")
	separator := strings.LastIndexByte(rest, ':')
	if !found || separator < 0 {
		return socket{}, false
	}
	port, err := strconv.ParseUint(rest[separator+1:], 10, 16)
	if err != nil {
		return socket{}, false
	}
	read := socket{address: rest[:separator], port: uint16(port)}
	if address, err := netip.ParseAddr(read.address); err == nil {
		read.wildcard = address.Unmap().IsUnspecified()
	}
	return read, true
}

func ReleaseConflicts(held []HostReservation, contextName string) []Conflict {
	var found []Conflict
	for _, ours := range held {
		if ours.Context != contextName {
			continue
		}
		for _, key := range ours.Keys {
			guarding, shared := releaseGuard(key, ours.Shared)
			if guarding == "" {
				continue
			}
			for _, theirs := range held {
				if theirs.Context != contextName && theirs.Shared == shared && slices.Contains(theirs.Keys, guarding) {
					found = append(found, Conflict{Held: theirs, Wanted: ours, HeldKey: guarding, WantedKey: key})
				}
			}
		}
	}
	return found
}

func releaseGuard(key string, shared bool) (string, bool) {
	host, key := unqualified(key)
	if bridge, found := strings.CutPrefix(key, "bridge:"); found && !shared {
		return host + "bridge-use:" + bridge, true
	}
	if strings.HasPrefix(key, "bmc:") && shared {
		return key, false
	}
	return "", false
}

func Releases(reservation HostReservation, kind, object string) bool {
	return releasedBy(reservation, kind, object) && slices.ContainsFunc(reservation.Keys, func(key string) bool {
		guard, _ := releaseGuard(key, reservation.Shared)
		return guard != ""
	})
}

func NamesObject(reservation HostReservation, kind, object string) bool {
	return kind != "" && releasedBy(reservation, kind, object)
}

func releasedBy(reservation HostReservation, kind, object string) bool {
	claimed, _ := ClaimObjectKind(reservation)
	return kind == "" || claimed == kind && reservation.Service == object
}

func ReleaseFailure(held []HostReservation, contextName, kind, object string) error {
	var found []diagnostics.Diagnostic
	for _, conflict := range ReleaseConflicts(held, contextName) {
		if !releasedBy(conflict.Wanted, kind, object) {
			continue
		}
		diagnostic := ReleaseDiagnostic(conflict)
		if floor := releasingFloor(held, conflict.Held.Context, conflict.HeldKey); floor != "" {
			diagnostic.Remediation = "run bootwright destroy --context " + conflict.Held.Context + " --from-stage " + floor +
				" first, which takes back what holds that use, or bootwright destroy --context " + conflict.Held.Context
		}
		if usesBack(held, conflict.Held.Context, contextName) {
			diagnostic.Remediation = "context " + conflict.Held.Context + " also uses what this context holds, so neither destroy can go first; " +
				"delete one of the two with bootwright context delete --name " + conflict.Held.Context + " --purge --allow-orphans or bootwright context delete --name " + contextName +
				" --purge --allow-orphans, which abandons everything that context owns and releases what it holds, then destroy the other"
		}
		found = append(found, diagnostic)
	}
	if len(found) == 0 {
		return nil
	}
	return &diagnostics.Failure{Diagnostics: found}
}

var useFloors = []struct{ kind, floor string }{{"substrate-host-use", "substrates"}, {"substrate-machine-use", "machines"}}

func releasingFloor(held []HostReservation, holder, key string) string {
	for _, use := range useFloors {
		if slices.ContainsFunc(held, func(theirs HostReservation) bool {
			return theirs.Context == holder && theirs.Kind == use.kind && slices.Contains(theirs.Keys, key)
		}) {
			return use.floor
		}
	}
	return ""
}

func usesBack(held []HostReservation, other, contextName string) bool {
	return slices.ContainsFunc(ReleaseConflicts(held, other), func(conflict Conflict) bool { return conflict.Held.Context == contextName })
}

func ReleaseDiagnostic(c Conflict) diagnostics.Diagnostic {
	used := describeKey(c.WantedKey)
	if strings.HasPrefix(c.WantedKey, "bmc:") {
		used = "the management controller endpoint"
	}
	message := "context " + c.Held.Context + " still uses " + used + " that " + conflictObject(c.Wanted) +
		" of this context holds, through " + conflictObject(c.Held) + ", so this removal would take it from under that context"
	diagnostic := diagnostics.Diagnostic{Severity: "error", Code: "controller.conflict", Message: message,
		Remediation: "run bootwright destroy --context " + c.Held.Context + " first"}
	if kind, ok := ClaimObjectKind(c.Wanted); ok {
		diagnostic.Object = &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: kind, Name: c.Wanted.Service}
	}
	return diagnostic
}
