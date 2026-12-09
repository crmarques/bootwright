package hostfirewall

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

const (
	firewallSession         = 300 * time.Second
	firewallInspection      = 120 * time.Second
	firewallDeadline        = firewallSession + 5*time.Minute
	FirewallFamily          = machineref.FirewallFamily
	FirewallImplementation  = "os-host-firewall-v1"
	FirewallEvidenceVersion = "os-host-firewall-evidence-v1"
	FirewallServiceRoot     = "/etc/firewalld/services"
	FirewallPolicyRoot      = "/etc/firewalld/policies"
	FirewallIPSetRoot       = "/etc/firewalld/ipsets"
	firewallVariable        = "bootwright_os_firewall"
	firewallServicePrefix   = "bootwright-"
	firewallMarkPrefix      = "bootwright-host-firewall"
	maxFirewallServices     = 64
	maxFirewallNetworks     = 16
	maxFirewallAddresses    = 64
	maxFirewallPorts        = 64
	maxFirewallProtocols    = 16
	maxFirewallName         = 63
	firewallNameHashDigits  = 16
	restrictionPrefix       = "bw-"
	restrictionHashDigits   = 12
	restrictionPriority     = "-100"
	maxFirewallRestrictions = 64
	sshPort                 = 22
)

var (
	firewallProtocol  = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	firewallPublisher = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{0,62}$`)
	firewallName      = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
)

type FirewallIdentity struct {
	Block   string `json:"block"`
	Context string `json:"context"`
	Object  string `json:"object"`
}

type FirewallPort struct {
	Number    int    `json:"number"`
	Transport string `json:"transport"`
}

type FirewallService struct {
	Addresses []string       `json:"addresses,omitempty"`
	Name      string         `json:"name"`
	Networks  []string       `json:"networks"`
	Ports     []FirewallPort `json:"ports"`
	Protocols []string       `json:"protocols"`
	Publisher string         `json:"publisher"`
}

type FirewallRestriction struct {
	Destination string         `json:"destination,omitempty"`
	Name        string         `json:"name"`
	Ports       []FirewallPort `json:"ports"`
	Publisher   string         `json:"publisher"`
	Sources     []string       `json:"sources"`
}

type FirewallBudgets struct {
	Inspection int `json:"inspection"`
	Session    int `json:"session"`
}

type FirewallRequest struct {
	Address      string                `json:"address"`
	Budgets      FirewallBudgets       `json:"budgets"`
	Direct       bool                  `json:"direct"`
	FleetKeyRef  string                `json:"fleetKeyRef"`
	Identity     FirewallIdentity      `json:"identity"`
	Placement    machineref.Placement  `json:"placement"`
	Preparation  bool                  `json:"preparation"`
	Restrictions []FirewallRestriction `json:"restrictions,omitempty"`
	Services     []FirewallService     `json:"services"`
	SSHSources   []string              `json:"sshSources,omitempty"`
	User         string                `json:"user"`
	Version      string                `json:"version"`
}

func firewallBudgets() FirewallBudgets {
	return FirewallBudgets{Inspection: int(firewallInspection / time.Second), Session: int(firewallSession / time.Second)}
}

func (r FirewallRequest) Canonical() ([]byte, error) {
	return reconciliation.Freeze(r, "host firewall")
}

func (r FirewallRequest) SecretReferences() []string {
	return lifecycle.SecretNames(append(r.Placement.SecretReferences(), r.FleetKeyRef)...)
}

func DecodeFirewallRequest(data []byte) (FirewallRequest, error) {
	request, err := reconciliation.ThawVersion[FirewallRequest](data, "host firewall", FirewallImplementation)
	if err != nil {
		return FirewallRequest{}, err
	}
	if err := validFirewallRequest(request); err != nil {
		return FirewallRequest{}, err
	}
	return request, nil
}

func FirewallContentDigest() string {
	mark := FirewallMark("context", FirewallBlockID("machine"), "operation")
	name := FirewallServiceName("context", "publisher")
	sample := sha256.Sum256([]byte(FirewallServiceContent(FirewallService{
		Name: name, Networks: []string{"192.0.2.10/32", "192.0.2.0/24"}, Ports: []FirewallPort{{Number: 443, Transport: "tcp"}, {Number: 53, Transport: "udp"}},
		Protocols: []string{"vrrp"}, Publisher: "publisher",
	}, mark)))
	restriction := FirewallRestriction{Name: FirewallRestrictionName("context", "publisher"), Ports: []FirewallPort{{Number: 8443, Transport: "tcp"}},
		Publisher: "publisher", Sources: []string{"192.0.2.0/24", "2001:db8::/64"}}
	policy := sha256.Sum256([]byte(FirewallPolicyContent(restriction, mark)))
	sets := sha256.Sum256([]byte(FirewallIPSetContent(restriction, 4, mark) + FirewallIPSetContent(restriction, 6, mark)))
	return reconciliation.ContentDigestOf(
		"bootwright.managedos.host-firewall-v1", FirewallImplementation, FirewallEvidenceVersion, FirewallServiceRoot,
		mark, name, hex.EncodeToString(sample[:]), "power-cycled-guest-removal", "nftables-systemd-ssh-ingress",
		FirewallPolicyRoot, FirewallIPSetRoot, restriction.Name, hex.EncodeToString(policy[:]), hex.EncodeToString(sets[:]), "firewalld-policy-source-restriction",
		"provided-signed-packages-v1", "host-control-destination-policy-v1",
	)
}

func FirewallBlockID(machine string) string {
	return machineref.FirewallBlockID(machine)
}

func FirewallPreparationBlockID(machine string) string {
	return reconciliation.BlockIdentity("os-firewall-prepare-", machine)
}

func firewallRequestBlockID(request FirewallRequest) string {
	if request.Preparation {
		return FirewallPreparationBlockID(request.Identity.Object)
	}
	return FirewallBlockID(request.Identity.Object)
}

func FirewallServiceName(contextName, publisher string) string {
	raw := firewallServicePrefix + contextName + "-" + publisher
	if firewallName.MatchString(raw) {
		return reconciliation.BlockIdentity("bootwright-", contextName+"-"+publisher)
	}
	safe := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			return r
		}
		return '-'
	}, raw)
	sum := sha256.Sum256([]byte(raw))
	head := strings.Trim(safe[:min(len(safe), maxFirewallName-firewallNameHashDigits-1)], "-")
	return head + "-" + hex.EncodeToString(sum[:])[:firewallNameHashDigits]
}

func FirewallMark(contextName, block, applyOperation string) string {
	return firewallMarkPrefix + " context=" + contextName + " block=" + block + " apply=" + applyOperation
}

func FirewallServiceContent(service FirewallService, mark string) string {
	var content strings.Builder
	content.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<service>\n")
	content.WriteString("  <short>" + service.Name + "</short>\n")
	content.WriteString("  <description>" + mark + "</description>\n")
	for _, port := range service.Ports {
		content.WriteString("  <port protocol=\"" + port.Transport + "\" port=\"" + strconv.Itoa(port.Number) + "\"/>\n")
	}
	for _, protocol := range service.Protocols {
		content.WriteString("  <protocol value=\"" + protocol + "\"/>\n")
	}
	content.WriteString("</service>\n")
	return content.String()
}

func FirewallRestrictionName(contextName, publisher string) string {
	sum := sha256.Sum256([]byte(contextName + "/" + publisher))
	return restrictionPrefix + hex.EncodeToString(sum[:])[:restrictionHashDigits]
}

func FirewallPolicyContent(restriction FirewallRestriction, mark string) string {
	var content strings.Builder
	content.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<policy priority=\"" + restrictionPriority + "\" target=\"CONTINUE\">\n")
	content.WriteString("  <short>" + restriction.Name + "</short>\n")
	content.WriteString("  <description>" + mark + "</description>\n")
	content.WriteString("  <ingress-zone name=\"ANY\"/>\n  <egress-zone name=\"HOST\"/>\n")
	for _, port := range restriction.Ports {
		if restriction.Destination != "" {
			writeControlRules(&content, restriction, port)
			continue
		}
		for _, family := range []string{"4", "6"} {
			content.WriteString("  <rule family=\"ipv" + family + "\">\n")
			content.WriteString("    <source ipset=\"" + restriction.Name + "-" + family + "\" invert=\"True\"/>\n")
			content.WriteString("    <port port=\"" + strconv.Itoa(port.Number) + "\" protocol=\"" + port.Transport + "\"/>\n")
			content.WriteString("    <drop/>\n  </rule>\n")
		}
	}
	content.WriteString("</policy>\n")
	return content.String()
}

func writeControlRules(content *strings.Builder, restriction FirewallRestriction, port FirewallPort) {
	family := "4"
	if netip.MustParseAddr(restriction.Destination).Is6() {
		family = "6"
	}
	for _, allowed := range []bool{false, true} {
		content.WriteString("  <rule family=\"ipv" + family + "\">\n")
		content.WriteString("    <source ipset=\"" + restriction.Name + "-" + family + "\"")
		if !allowed {
			content.WriteString(" invert=\"True\"")
		}
		content.WriteString("/>\n    <destination address=\"" + restriction.Destination + "\"/>\n")
		content.WriteString("    <port port=\"" + strconv.Itoa(port.Number) + "\" protocol=\"" + port.Transport + "\"/>\n")
		if allowed {
			content.WriteString("    <accept/>\n")
		} else {
			content.WriteString("    <drop/>\n")
		}
		content.WriteString("  </rule>\n")
	}
}

func FirewallIPSetContent(restriction FirewallRestriction, family int, mark string) string {
	var content strings.Builder
	option := map[int]string{4: "inet", 6: "inet6"}[family]
	content.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n<ipset type=\"hash:net\">\n")
	content.WriteString("  <short>" + restriction.Name + "-" + strconv.Itoa(family) + "</short>\n")
	content.WriteString("  <description>" + mark + "</description>\n")
	content.WriteString("  <option name=\"family\" value=\"" + option + "\"/>\n")
	for _, source := range restriction.Sources {
		if prefix := netip.MustParsePrefix(source); prefix.Addr().Is4() == (family == 4) {
			content.WriteString("  <entry>" + source + "</entry>\n")
		}
	}
	content.WriteString("</ipset>\n")
	return content.String()
}

func FirewallRequests(catalog api.Catalog, controllerMachine, contextName string, requirements []HostPortRequirement) ([]FirewallRequest, error) {
	byMachine := map[string][]HostPortRequirement{}
	for _, requirement := range requirements {
		if err := validRequirement(requirement); err != nil {
			return nil, err
		}
		if err := AdmitListenerRestriction(catalog, requirement); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(byMachine[requirement.Machine], func(other HostPortRequirement) bool { return other.Publisher == requirement.Publisher }) {
			return nil, firewallRequestInvalid.Fail("two host port requirements of "+requirement.Publisher+" name Machine/"+requirement.Machine, "")
		}
		byMachine[requirement.Machine] = append(byMachine[requirement.Machine], requirement)
	}
	for _, object := range catalog.OfKind(api.Machine) {
		if object.Spec().Get("firewall", "management").Text() == "managed" && api.MachineProvided(object) || object.Spec().Has("firewall", "ssh") {
			if _, found := byMachine[object.Name()]; !found {
				byMachine[object.Name()] = nil
			}
		}
	}
	var machines []string
	for machine := range byMachine {
		if object, _ := catalog.Find(api.Machine, machine); RealizesHostPorts(catalog, machine) || object.Spec().Has("firewall", "ssh") {
			machines = append(machines, machine)
		}
	}
	if len(machines) == 0 {
		return nil, nil
	}
	slices.Sort(machines)
	installs, _, err := installation.IntentRequests(catalog, controllerMachine, contextName)
	if err != nil {
		return nil, err
	}
	var requests []FirewallRequest
	for _, machine := range machines {
		at := slices.IndexFunc(installs, func(install installation.Request) bool { return install.Identity.Object == machine })
		install := installation.Request{Identity: installation.Identity{Object: machine}}
		if at >= 0 {
			install = installs[at]
		}
		object, _ := catalog.Find(api.Machine, machine)
		sources, issue := machineref.SSHSourcePrefixes(object, catalog)
		if issue != nil {
			return nil, firewallRequestInvalid.Fail("Machine/"+machine+" has invalid SSH sources", "")
		}
		requirements := byMachine[machine]
		if !RealizesHostPorts(catalog, machine) {
			requirements = nil
		}
		request, err := firewallRequestFor(install, contextName, requirements, sources)
		if at < 0 {
			placement, placementErr := machineref.PlacementFor(object, controllerMachine)
			if placementErr != nil {
				return nil, placementErr
			}
			request.Direct, request.Placement = true, placement
			err = validFirewallRequest(request)
		}
		if err != nil {
			return nil, err
		}
		if request.Direct {
			preparation := request
			preparation.Preparation, preparation.Services, preparation.SSHSources, preparation.Restrictions = true, []FirewallService{}, nil, nil
			preparation.Identity.Block = FirewallPreparationBlockID(machine)
			requests = append(requests, preparation)
			if len(request.Services) == 0 && len(request.SSHSources) == 0 && len(request.Restrictions) == 0 {
				continue
			}
		}
		requests = append(requests, request)
	}
	return requests, nil
}

func firewallRequestFor(install installation.Request, contextName string, requirements []HostPortRequirement, sources []string) (FirewallRequest, error) {
	machine := install.Identity.Object
	if len(requirements) > maxFirewallServices {
		return FirewallRequest{}, firewallRequestInvalid.Fail("Machine/"+machine+" holds more than "+strconv.Itoa(maxFirewallServices)+" host port requirements", "")
	}
	slices.SortFunc(requirements, func(a, b HostPortRequirement) int { return strings.Compare(a.Publisher, b.Publisher) })
	request := FirewallRequest{
		Address: install.Address, Budgets: firewallBudgets(), FleetKeyRef: install.FleetKeyRef, Placement: install.Placement, User: install.User, Version: FirewallImplementation,
		Identity: FirewallIdentity{Block: FirewallBlockID(machine), Context: contextName, Object: machine},
		Services: []FirewallService{}, SSHSources: sources,
	}
	for _, requirement := range requirements {
		ports := make([]FirewallPort, 0, len(requirement.Ports))
		for _, port := range requirement.Ports {
			ports = append(ports, FirewallPort{Number: port.Number, Transport: port.Transport})
		}
		slices.SortFunc(ports, func(a, b FirewallPort) int {
			return cmp.Or(strings.Compare(a.Transport, b.Transport), cmp.Compare(a.Number, b.Number))
		})
		if requirement.Exposure == machineref.ExposureAuthBypass || requirement.Exposure == machineref.ExposureHostControl {
			destination := ""
			if requirement.Exposure == machineref.ExposureHostControl {
				destination = requirement.Addresses[0]
			}
			request.Restrictions = append(request.Restrictions, FirewallRestriction{
				Destination: destination, Name: FirewallRestrictionName(contextName, requirement.Publisher), Ports: slices.Compact(ports), Publisher: requirement.Publisher, Sources: outermost(requirement.Sources),
			})
			continue
		}
		if len(requirement.Sources) != 0 {
			return FirewallRequest{}, firewallRequestInvalid.Fail("the "+string(requirement.Exposure)+" listener of "+requirement.Publisher+" on Machine/"+machine+" names sources this build does not restrict", "")
		}
		protocols := slices.Clone(requirement.Protocols)
		slices.Sort(protocols)
		request.Services = append(request.Services, FirewallService{
			Addresses: slices.Clone(requirement.Addresses), Name: FirewallServiceName(contextName, requirement.Publisher), Networks: slices.Clone(requirement.Networks),
			Ports: slices.Compact(ports), Protocols: slices.Compact(protocols), Publisher: requirement.Publisher,
		})
	}
	return request, validFirewallRequest(request)
}

func outermost(sources []string) []string {
	prefixes := make([]netip.Prefix, 0, len(sources))
	for _, source := range sources {
		prefixes = append(prefixes, netip.MustParsePrefix(source))
	}
	kept := []string{}
	for _, prefix := range prefixes {
		if !slices.ContainsFunc(prefixes, func(other netip.Prefix) bool { return other.Bits() < prefix.Bits() && other.Contains(prefix.Addr()) }) {
			kept = append(kept, prefix.String())
		}
	}
	return slices.Compact(kept)
}

func validListener(requirement HostPortRequirement, subject string) error {
	canonical, valid := machineref.ListenerSources(requirement.Sources)
	switch {
	case !requirement.Exposure.Valid():
		return firewallRequestInvalid.Fail(subject+" names no listener exposure class", "")
	case len(requirement.Sources) == 0 && requirement.Open == "":
		return firewallRequestInvalid.Fail(subject+" names neither its client sources nor why it is open to every client", "")
	case len(requirement.Sources) != 0 && requirement.Open != "":
		return firewallRequestInvalid.Fail(subject+" names client sources and is also open to every client", "")
	case requirement.Open != "" && (requirement.Exposure != machineref.ExposureService || !requirement.Open.Valid()):
		return firewallRequestInvalid.Fail(subject+" is open to every client outside the service class or for an unknown reason", "")
	case len(requirement.Sources) != 0 && (!valid || !slices.Equal(canonical, requirement.Sources)):
		return firewallRequestInvalid.Fail(subject+" names client sources that are not sorted canonical prefixes within their bound", "")
	}
	return nil
}

func validRequirement(requirement HostPortRequirement) error {
	subject := "the host port requirement of " + requirement.Publisher + " on Machine/" + requirement.Machine
	if requirement.Machine == "" || !firewallPublisher.MatchString(requirement.Publisher) {
		return firewallRequestInvalid.Fail("a host port requirement names no Machine or publishing block", "")
	}
	if err := validListener(requirement, subject); err != nil {
		return err
	}
	if requirement.Exposure == machineref.ExposureHostControl {
		if len(requirement.Addresses) != 1 || len(requirement.Networks)+len(requirement.Protocols) != 0 ||
			len(requirement.Ports) != 1 || requirement.Ports[0].Transport != "tcp" || !validControlDestination(requirement.Addresses[0], requirement.Sources) {
			return firewallRequestInvalid.Fail(subject+" does not name one host-control socket and matching client addresses", "")
		}
		return nil
	}
	if requirement.Exposure == machineref.ExposureAuthBypass {
		if len(requirement.Addresses)+len(requirement.Networks)+len(requirement.Protocols) != 0 || len(requirement.Ports) == 0 || len(requirement.Ports) > maxFirewallPorts {
			return firewallRequestInvalid.Fail(subject+" restricts no port, more than its bound, or names addresses, networks or protocols a source restriction cannot hold", "")
		}
		return nil
	}
	switch {
	case len(requirement.Addresses) == 0 && len(requirement.Networks) == 0 || len(requirement.Networks) > maxFirewallNetworks || len(requirement.Addresses) > maxFirewallAddresses:
		return firewallRequestInvalid.Fail(subject+" names no network or more than "+strconv.Itoa(maxFirewallNetworks), "")
	case len(requirement.Networks) != 0 && !singleHost(requirement.Networks[0]):
		return firewallRequestInvalid.Fail(subject+" does not name its virtual address as a single-host prefix first", "")
	case len(requirement.Ports)+len(requirement.Protocols) == 0 || len(requirement.Ports) > maxFirewallPorts || len(requirement.Protocols) > maxFirewallProtocols:
		return firewallRequestInvalid.Fail(subject+" admits nothing or more than its bound", "")
	}
	return nil
}

func validFirewallRequest(request FirewallRequest) error {
	invalid := func(message string) error {
		return firewallRequestInvalid.Fail("the host firewall request of Machine/"+request.Identity.Object+" "+message, "")
	}
	if request.Version != FirewallImplementation || request.Identity.Block != firewallRequestBlockID(request) || !api.ValidLexical(api.LexicalName, request.Identity.Context) {
		return invalid("names another block or version")
	}
	if request.Budgets != firewallBudgets() {
		return invalid("freezes another worker session budget")
	}
	if request.Preparation && (!request.Direct || len(request.Services) != 0 || len(request.SSHSources) != 0 || len(request.Restrictions) != 0) {
		return invalid("has an invalid daemon preparation")
	}
	if request.Direct {
		placement := request.Placement
		if placement.Machine != request.Identity.Object || request.Address != "" || request.User != "" || request.FleetKeyRef != "" {
			return invalid("mixes direct placement with an installation session")
		}
		switch placement.Connection {
		case machineref.ConnectionLocal:
			if placement != (machineref.Placement{Connection: machineref.ConnectionLocal, Machine: request.Identity.Object}) {
				return invalid("has unexpected local access fields")
			}
		case machineref.ConnectionSSH:
			if !placement.PinnedSSH() {
				return invalid("has no pinned lifecycle SSH placement")
			}
		default:
			return invalid("has an unsupported direct placement")
		}
	}
	if _, err := netip.ParseAddr(request.Address); !request.Direct && (err != nil || request.User == "" || request.FleetKeyRef == "") {
		return invalid("names no guest address, account or fleet key")
	}
	if !request.Direct && len(request.Services) == 0 && len(request.SSHSources) == 0 && len(request.Restrictions) == 0 || len(request.Services) > maxFirewallServices {
		return invalid("holds no service or more than its bound")
	}
	if err := validRestrictions(request.Identity.Context, request.Restrictions); err != nil {
		return invalid(err.Error())
	}
	if !validSSHSources(request.SSHSources) {
		return invalid("holds too many SSH sources or an invalid SSH source prefix")
	}
	names := map[string]bool{}
	for _, service := range request.Services {
		if !firewallName.MatchString(service.Name) || names[service.Name] || service.Name != FirewallServiceName(request.Identity.Context, service.Publisher) {
			return invalid("holds a service whose name is not derived from its context and publisher, or a repeated one")
		}
		names[service.Name] = true
		if err := validService(service); err != nil {
			return invalid(err.Error())
		}
	}
	return nil
}

func validControlDestination(destination string, sources []string) bool {
	if !substrate.NameableListener(destination) || !machineref.FirewallGrantAddress(destination) {
		return false
	}
	bind := netip.MustParseAddr(destination)
	for _, source := range sources {
		prefix, err := netip.ParsePrefix(source)
		if err != nil || prefix.Bits() != bind.BitLen() || prefix.Addr().BitLen() != bind.BitLen() || !prefix.Addr().IsGlobalUnicast() {
			return false
		}
	}
	return len(sources) != 0
}

func validRestrictions(contextName string, restrictions []FirewallRestriction) error {
	if len(restrictions) > maxFirewallRestrictions {
		return firewallRequestInvalid.Fail("holds more source restrictions than its bound", "")
	}
	for index, restriction := range restrictions {
		if !firewallPublisher.MatchString(restriction.Publisher) || restriction.Name != FirewallRestrictionName(contextName, restriction.Publisher) ||
			index > 0 && restrictions[index-1].Publisher >= restriction.Publisher {
			return firewallRequestInvalid.Fail("holds a source restriction whose name is not derived from its context and publisher, or out of order", "")
		}
		if len(restriction.Ports) == 0 || len(restriction.Ports) > maxFirewallPorts || validService(FirewallService{Networks: []string{"192.0.2.1/32"}, Ports: restriction.Ports}) != nil ||
			slices.Contains(restriction.Ports, FirewallPort{Number: sshPort, Transport: "tcp"}) {
			return firewallRequestInvalid.Fail("restricts no port, more than its bound, an unsorted port or the SSH port", "")
		}
		if restriction.Destination != "" && (len(restriction.Ports) != 1 || restriction.Ports[0].Transport != "tcp" ||
			!validControlDestination(restriction.Destination, restriction.Sources)) {
			return firewallRequestInvalid.Fail("holds a host-control restriction with an invalid socket or client addresses", "")
		}
		if canonical, valid := machineref.ListenerSources(restriction.Sources); !valid || !slices.Equal(canonical, restriction.Sources) || !slices.Equal(outermost(canonical), canonical) {
			return firewallRequestInvalid.Fail("restricts to sources that are not sorted, disjoint canonical prefixes within their bound", "")
		}
	}
	return nil
}

func validSSHSources(sources []string) bool {
	if len(sources) > machineref.MaxSSHSources {
		return false
	}
	for index, source := range sources {
		prefix, err := netip.ParsePrefix(source)
		if err != nil || prefix != prefix.Masked() || prefix.String() != source || prefix.Addr().Is4In6() ||
			index > 0 && sources[index-1] >= source {
			return false
		}
	}
	return true
}

func validService(service FirewallService) error {
	if len(service.Networks) == 0 && len(service.Addresses) == 0 || len(service.Networks) > maxFirewallNetworks || len(service.Addresses) > maxFirewallAddresses || len(service.Ports)+len(service.Protocols) == 0 ||
		len(service.Ports) > maxFirewallPorts || len(service.Protocols) > maxFirewallProtocols {
		return firewallRequestInvalid.Fail("holds a service outside its bounds", "")
	}
	if len(service.Networks) > 0 && !singleHost(service.Networks[0]) {
		return firewallRequestInvalid.Fail("does not name its virtual address as a single-host prefix first", "")
	}
	if len(service.Addresses) != 0 && len(service.Networks) != 0 {
		return firewallRequestInvalid.Fail("a firewall service mixes exact addresses and interface networks", "")
	}
	for _, address := range service.Addresses {
		if !api.ValidLexical(api.LexicalHost, address) {
			return firewallRequestInvalid.Fail("a firewall service names an invalid listener address", "")
		}
	}
	seen := map[string]bool{}
	for _, network := range service.Networks {
		prefix, err := netip.ParsePrefix(network)
		if err != nil || prefix.Masked() != prefix || prefix.String() != network || seen[network] {
			return firewallRequestInvalid.Fail("names a network that is not one canonical CIDR", "")
		}
		seen[network] = true
	}
	for index, port := range service.Ports {
		if port.Number < 1 || port.Number > 65535 || port.Transport != "tcp" && port.Transport != "udp" ||
			index > 0 && cmp.Or(strings.Compare(service.Ports[index-1].Transport, port.Transport), cmp.Compare(service.Ports[index-1].Number, port.Number)) >= 0 {
			return firewallRequestInvalid.Fail("names a port that is not a sorted TCP or UDP port", "")
		}
	}
	for index, protocol := range service.Protocols {
		if !firewallProtocol.MatchString(protocol) || index > 0 && service.Protocols[index-1] >= protocol {
			return firewallRequestInvalid.Fail("names a protocol that is not a sorted IP protocol name", "")
		}
	}
	return nil
}

func singleHost(network string) bool {
	prefix, err := netip.ParsePrefix(network)
	return err == nil && prefix.IsSingleIP() && prefix.String() == network
}
