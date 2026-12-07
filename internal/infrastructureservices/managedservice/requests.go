package managedservice

import (
	"net/netip"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/containercluster"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/network"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

// Record is one name this service answers with, and the addresses it answers.
// A subtree record answers for every name beneath it as well, which is what an
// ingress wildcard means; every other record answers its exact name alone.
type Record struct {
	Addresses []string `json:"addresses"`
	Name      string   `json:"name"`
	Subtree   bool     `json:"subtree,omitempty"`
}

type ForwardZone struct {
	Domain     string   `json:"domain"`
	Forwarders []string `json:"forwarders"`
}

// Request is the complete frozen intent for one managed network service. Its
// fields are declared in the canonical key order the plan digest requires, and
// it carries no secret value. The kind-specific arrays are omitted when the
// kind does not use them, so a request means exactly one thing.
type Request struct {
	BindAddress    string            `json:"bindAddress"`
	Clients        []string          `json:"clients,omitempty"`
	ContentRoot    string            `json:"contentRoot"`
	CredentialsRef string            `json:"credentialsRef,omitempty"`
	Destinations   []Destination     `json:"destinations,omitempty"`
	Egress         Egress            `json:"egress"`
	Endpoints      []Endpoint        `json:"endpoints"`
	ForwardZones   []ForwardZone     `json:"forwardZones,omitempty"`
	Forwarders     []string          `json:"forwarders,omitempty"`
	Identity       Identity          `json:"identity"`
	Image          string            `json:"image"`
	ImageSource    *ImageSource      `json:"imageSource,omitempty"`
	Implementation string            `json:"implementation"`
	IngressHosts   []string          `json:"ingressHosts,omitempty"`
	Kind           string            `json:"kind"`
	LabelLevel     string            `json:"labelLevel,omitempty"`
	LocalZones     []string          `json:"localZones,omitempty"`
	Placement      machine.Placement `json:"placement"`
	Port           int               `json:"port"`
	Records        []Record          `json:"records,omitempty"`
	Sources        []string          `json:"sources,omitempty"`
	TLS            *TLS              `json:"tls,omitempty"`
	Unit           string            `json:"unit"`
	Version        string            `json:"version"`
}

// Canonical encodes the request exactly as the plan digest and the adapter
// both consume it. It refuses anything a reader could interpret differently.
func (r Request) Canonical() ([]byte, error) {
	return reconciliation.Freeze(r, "managed service")
}

func DecodeRequest(data []byte, version string) (Request, error) {
	return reconciliation.ThawVersion[Request](data, "managed service", version)
}

// VerifyDerived refuses a frozen request whose identity is not a safe context
// and service, or whose content root or unit is not the one that identity
// derives under the kind's slugs, so a decoded path or unit is always the
// service's own.
func VerifyDerived(frame Frame, rootSlug, unitSlug, noun string) error {
	identity := frame.Identity
	if !reconciliation.ValidContextOwnershipID(identity.OwnershipID) {
		return serviceRequestInvalid.Fail("the frozen "+noun+" request has no valid context ownership identity", "")
	}
	if !ValidContextName(identity.Context) || !SafeSegment(identity.Service) ||
		frame.ContentRoot != ContentRoot(identity.Context, rootSlug, identity.Service) || frame.Unit != UnitName(identity.Context, unitSlug, identity.Service) {
		return serviceRequestInvalid.Fail("the frozen "+noun+" request names a content root or unit that its identity does not derive", "")
	}
	return nil
}

func (r Request) SecretReferences() []string {
	references := append(r.Placement.SecretReferences(), r.ImageSource.SecretReferences()...)
	if r.TLS != nil {
		references = append(references, r.TLS.Secret)
	}
	if r.CredentialsRef != "" {
		references = append(references, r.CredentialsRef)
	}
	slices.Sort(references)
	return slices.Compact(references)
}

func (r Request) ServedAddresses() []string {
	addresses := make([]string, 0, len(r.Endpoints))
	for _, endpoint := range r.Endpoints {
		addresses = append(addresses, endpoint.Address)
	}
	slices.Sort(addresses)
	return slices.Compact(addresses)
}

// ReservationKeys are the exclusive host resources this request claims.
func (r Request) ReservationKeys() []string {
	return ReservationKeys(r.Unit, r.ContentRoot, SocketKeys(r.BindAddress, r.Port, r.Endpoints))
}

// ProbeTargets is every address readiness must answer on. A wildcard bind is
// proved through each declared endpoint, because that is what a consumer uses.
func (r Request) ProbeTargets() []string {
	if r.BindAddress != "0.0.0.0" && r.BindAddress != "::" {
		return []string{r.BindAddress}
	}
	addresses := make([]string, 0, len(r.Endpoints))
	for _, endpoint := range r.Endpoints {
		if !slices.Contains(addresses, endpoint.Address) {
			addresses = append(addresses, endpoint.Address)
		}
	}
	slices.Sort(addresses)
	return addresses
}

// Clients is the deterministic set of addresses a managed service answers.
// Loopback is always permitted; everything else is the subnet of each Network
// that holds the installation address of a retained Machine, and each address
// the retained Machines declare as a single host.
func Clients(catalog api.Catalog) []string {
	clients := []string{"127.0.0.1/32", "::1/128"}
	for _, bound := range catalog.OfKind(api.Machine) {
		if selected, issues := machine.InstallAddress(bound, catalog); len(issues) == 0 && selected.Present() {
			if held, ok := machine.AssignedNetwork(bound, catalog, selected); ok {
				clients = append(clients, held.Prefix.String())
			}
		}
		for _, address := range bound.Spec().Get("network", "addresses").Items() {
			if cidr := hostPrefix(address.Get("address").Text()); cidr != "" {
				clients = append(clients, cidr)
			}
		}
	}
	slices.Sort(clients)
	return slices.Compact(clients)
}

// MachineRecords names every retained Machine by its effective fully qualified
// name and the addresses routed reports its clients can reach, so a managed
// resolver answers the graph it was planned from.
func MachineRecords(catalog api.Catalog) []Record {
	var records []Record
	for _, bound := range catalog.OfKind(api.Machine) {
		name, addresses := "", []string{}
		install, _ := machine.InstallAddress(bound, catalog)
		for _, address := range bound.Spec().Get("network", "addresses").Items() {
			value := address.Get("address").Text()
			if address.Get("name").Text() == "fqdn" {
				name = value
				continue
			}
			if !routed(bound, catalog, address, install) {
				continue
			}
			if host := hostAddress(value); host != "" && !slices.Contains(addresses, host) {
				addresses = append(addresses, host)
			}
		}
		if name == "" || len(addresses) == 0 {
			continue
		}
		slices.Sort(addresses)
		records = append(records, Record{Addresses: addresses, Name: name})
	}
	return sortRecords(records)
}

// routed admits an address no Network holds, one on a Network with a gateway
// of its family, and the installation address wherever it lies.
func routed(bound api.Object, catalog api.Catalog, address, install api.Value) bool {
	held, ok := machine.AssignedNetwork(bound, catalog, address)
	if !ok {
		return true
	}
	if install.Present() && address.Get("name").Equal(install.Get("name")) {
		return true
	}
	parsed, err := netip.ParseAddr(address.Get("address").Text())
	if err != nil {
		return true
	}
	_, gateway := network.Gateway(held.Network, network.Family(parsed))
	return gateway
}

// ClusterRecords names every container cluster the graph selects: the two API
// names its own installer polls and its consumers reach it at, the
// applications name every route answers beneath, and each declared node. A
// cluster is named under the container-cluster zone, so the resolver a Machine
// uses and the installer that polls the cluster agree by construction. An
// endpoint that resolved no address contributes no record rather than one
// pointing nowhere.
func ClusterRecords(catalog api.Catalog) []Record {
	var records []Record
	for _, cluster := range catalog.OfCategory(api.ContainerClusterCategory) {
		facts, _ := containercluster.FactsOf(cluster.Kind())
		for _, endpoint := range facts.Endpoints(catalog, cluster) {
			if address := hostAddress(endpoint.Address); address != "" {
				records = append(records, Record{Addresses: []string{address}, Name: endpoint.Name, Subtree: endpoint.Subtree})
			}
		}
		for _, node := range facts.NodeNames(cluster) {
			address := nodeAddress(catalog, node.Machine)
			if node.Name == "" || address == "" {
				continue
			}
			records = append(records, Record{Addresses: []string{address}, Name: node.Name})
		}
	}
	return sortRecords(records)
}

// nodeAddress is the address a cluster node answers at, which is the same
// installation address its own installer configures.
func nodeAddress(catalog api.Catalog, reference string) string {
	bound, found := catalog.Find(api.Machine, reference)
	if !found {
		return ""
	}
	selected, issues := machine.InstallAddress(bound, catalog)
	if len(issues) != 0 {
		return ""
	}
	return hostAddress(selected.Get("address").Text())
}

func sortRecords(records []Record) []Record {
	slices.SortFunc(records, func(x, y Record) int {
		switch {
		case x.Name < y.Name:
			return -1
		case x.Name > y.Name:
			return 1
		}
		return 0
	})
	return records
}
