package services

import (
	"cmp"
	"errors"
	"fmt"
	"net/netip"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

func resolverAddresses(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		result = append(result, netip.MustParseAddr(value).String())
	}
	return unique(result)
}

func (d *Managed) configureDNS(s *api.ManagedDNSServer, objects []api.Object) error {
	records, zones, err := api.DNSRecords(objects)
	if err != nil {
		return err
	}
	total := 0
	for _, r := range records {
		total += len(r.Addresses)
	}
	if total == 0 {
		return errors.New("no address records for DNS readiness")
	}
	d.expected = fmt.Sprintf("answers=%d", total)
	d.request["records"] = records
	if len(zones) > 0 {
		d.request["localZones"] = zones
	}
	if len(s.Forwarders) > 0 {
		d.request["forwarders"] = resolverAddresses(s.Forwarders)
	}
	if len(s.ForwardZones) > 0 {
		forward := slices.Clone(s.ForwardZones)
		for i, z := range forward {
			forward[i].Forwarders = resolverAddresses(z.Forwarders)
		}
		slices.SortFunc(forward, func(a, b api.DNSForwardZone) int { return cmp.Compare(a.Domain, b.Domain) })
		d.request["forwardZones"] = forward
	}
	return nil
}
