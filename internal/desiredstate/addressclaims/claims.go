// Package addressclaims checks the addresses objects hold in an effective catalog.
package addressclaims

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/network"
	"github.com/crmarques/bootwright/internal/substrate"
)

type class uint8

const (
	hostAddress class = iota
	nextHop
	clusterEndpoint
	serviceVIP
	loadBalancerBind
	serviceBind
	pool
)

type claim struct {
	holder       api.Object
	field        string
	class        class
	first, last  netip.Addr
	scope        string
	physicalHost string
	source       api.Value
	onHostIP     bool
	providedBind bool
}

// Validate reports overlaps on the later holder in canonical identity order.
func Validate(object api.Object, catalog api.Catalog) []api.Issue {
	networks := network.CIDRs(catalog)
	current := claimsOf(object, catalog, networks)
	if len(current) == 0 {
		return nil
	}
	objects := catalog.Objects()
	slices.SortStableFunc(objects, func(a, b api.Object) int {
		return strings.Compare(a.Identity(), b.Identity())
	})
	var issues []api.Issue
	for _, other := range objects {
		if other.Identity() >= object.Identity() {
			break
		}
		for _, held := range claimsOf(other, catalog, networks) {
			for _, candidate := range current {
				if !candidate.overlaps(held) || permitsSharing(candidate, held) || checkedByPoolAdmission(candidate, held, catalog) || checkedByPoolAdmission(held, candidate, catalog) {
					continue
				}
				address := candidate.first
				if address.Compare(held.first) < 0 {
					address = held.first
				}
				issues = append(issues, api.Issue{
					Code:        "api.invariant",
					Field:       "$." + candidate.field,
					Message:     fmt.Sprintf("address %s held by %s at %s is also held by %s at %s", address, candidate.holder.Identity(), candidate.field, held.holder.Identity(), held.field),
					Remediation: "choose a distinct address or an address range that excludes " + address.String(),
				})
				if len(issues) == api.MaxIssues {
					return issues
				}
			}
		}
	}
	return issues
}

func (c claim) overlaps(other claim) bool {
	return c.first.BitLen() == other.first.BitLen() &&
		c.first.Compare(other.last) <= 0 && other.first.Compare(c.last) <= 0
}

func claimsOf(holder api.Object, catalog api.Catalog, networks []network.Held) []claim {
	var claims []claim
	location := claimLocation(holder, catalog)
	addRange := func(field string, kind class, first, last netip.Addr, source api.Value) {
		c := claim{holder: holder, field: field, class: kind, first: first, last: last, source: source}
		c.scope = location.scope(first, last, networks)
		if location.host.Name() != "" && (kind == hostAddress || kind == serviceBind) {
			c.physicalHost = location.host.Identity()
			c.onHostIP = kind == hostAddress || location.hostHolds(first, catalog)
			c.providedBind = field == "spec.bindAddress" && api.MachineProvided(location.host)
		}
		if first.IsLoopback() && c.physicalHost != "" {
			c.scope = c.physicalHost
		}
		claims = append(claims, c)
	}
	add := func(field string, kind class, raw string, source api.Value) {
		if address, ok := parseAddress(raw); ok {
			addRange(field, kind, address, address, source)
		}
	}
	spec := holder.Spec()
	switch holder.Kind() {
	case api.OpenShiftCluster:
		for _, slot := range []string{"api", "api-int", "ingress"} {
			endpoint := spec.Get("install", "endpoints", slot)
			field := "spec.install.endpoints." + slot + ".address"
			source := endpoint.Get("source")
			if kind := source.Get("type").Text(); kind == "node" || kind == "loadBalancer" {
				field = "spec.install.endpoints." + slot + ".source"
			}
			add(field, clusterEndpoint, endpoint.Get("address").Text(), source)
		}
	case api.Machine:
		for i, entry := range spec.Get("network", "addresses").Items() {
			add(fmt.Sprintf("spec.network.addresses[%d].address", i), hostAddress, entry.Get("address").Text(), api.Value{})
		}
		claimNextHops("spec.network.inline.nmstate", spec.Get("network", "inline", "nmstate"), add)
		claimNextHops("spec.network.overrides", spec.Get("network", "overrides"), add)
	case api.NetworkConfig:
		claimNextHops("spec.nmstate", spec.Get("nmstate"), add)
	case api.CephCluster:
		for i, service := range spec.Get("services").Items() {
			switch service.Get("service_type").Text() {
			case "ingress", "nfs", "mgmt-gateway":
				add(fmt.Sprintf("spec.services[%d].spec.virtual_ip", i), serviceVIP, service.Get("spec", "virtual_ip").Text(), api.Value{})
			}
		}
	case api.CephSMBResource:
		for i, entry := range spec.Get("native", "public_addrs").Items() {
			add(fmt.Sprintf("spec.native.public_addrs[%d].address", i), serviceVIP, entry.Get("address").Text(), api.Value{})
		}
	case api.InfraProvider, api.Network:
		for _, held := range substrate.AddressClaims(holder) {
			add(held.Path, hostAddress, held.Address, api.Value{})
		}
	case api.LoadBalancer:
		for i, entry := range spec.Get("bindAddresses").Items() {
			add(fmt.Sprintf("spec.bindAddresses[%d].address", i), loadBalancerBind, entry.Get("address").Text(), entry.Get("name"))
		}
	case api.DNSServer, api.NTPServer, api.Proxy, api.ArtifactServer, api.Registry:
		if spec.Get("management").Text() != "managed" {
			break
		}
		add("spec.bindAddress", serviceBind, spec.Get("bindAddress").Text(), api.Value{})
		for i, entry := range spec.Get("endpoints").Items() {
			add(fmt.Sprintf("spec.endpoints[%d].address", i), serviceBind, entry.Get("address").Text(), api.Value{})
			if address, found := infrastructureservices.AddressOf(location.host, entry.Get("addressRef").Text()); found {
				add(fmt.Sprintf("spec.endpoints[%d].addressRef", i), serviceBind, address, api.Value{})
			}
		}
	case api.ClusterAddonBinding:
		for i, item := range spec.Get("packages", "metallb", "pools").Items() {
			for j, raw := range item.Get("addresses").Items() {
				first, last, _, err := network.ParseAddressRange(raw.Text())
				if err == nil {
					addRange(fmt.Sprintf("spec.packages.metallb.pools[%d].addresses[%d]", i, j), pool, first, last, api.Value{})
				}
			}
		}
	}
	return claims
}

func parseAddress(raw string) (netip.Addr, bool) {
	address, err := netip.ParseAddr(raw)
	if err != nil {
		prefix, prefixErr := netip.ParsePrefix(raw)
		if prefixErr != nil {
			return netip.Addr{}, false
		}
		address = prefix.Addr()
	}
	address = address.Unmap()
	return address, !address.IsUnspecified()
}

func claimNextHops(field string, native api.Value, add func(string, class, string, api.Value)) {
	for i, route := range native.Get("routes", "config").Items() {
		if route.Get("state").Text() != "absent" {
			add(fmt.Sprintf("%s.routes.config[%d].next-hop-address", field, i), nextHop, route.Get("next-hop-address").Text(), api.Value{})
		}
	}
}
