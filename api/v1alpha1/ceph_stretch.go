package v1alpha1

import (
	"fmt"
	"maps"
	"slices"
)

// A stretch cluster realizes the services its consumers need. Every daemon
// choice that cephadm can make for a manager, MDS or gateway must leave one
// daemon at each data site, and a front door must survive the loss of a site.
func (c *cephInventory) stretchAdmission(stretch *CephStretch, capacity map[string]int64) error {
	sites := stretch.DataSiteRefs
	for _, key := range slices.Sorted(maps.Keys(c.services)) {
		svc := c.services[key]
		switch svc.kind {
		case "nfs", "nvmeof":
			return fmt.Errorf("spec.orchestration.services %s is unsupported in stretch mode", key)
		case "mgr", "mds", "rgw":
			if err := c.reachesBothSites(key, svc, sites); err != nil {
				return err
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(c.services)) {
		if c.services[key].kind != "rgw" {
			continue
		}
		if err := c.frontDoors(key, sites); err != nil {
			return err
		}
	}
	if capacity[sites[0]] <= 0 || capacity[sites[0]] != capacity[sites[1]] {
		return fmt.Errorf("spec.topology.stretch.dataSiteRefs requires equal, declared OSD data disk capacity at both data sites")
	}
	return nil
}

// A count without count_per_host that exceeds the hosts of each data site
// leaves cephadm no choice that skips a site.
func (c *cephInventory) reachesBothSites(key string, svc cephService, sites []string) error {
	for _, site := range sites {
		if c.sited[key][site] == 0 {
			return fmt.Errorf("spec.orchestration.services %s must place a host at each data site of the stretch cluster", key)
		}
	}
	raw, counted := svc.placement["count"]
	if _, perHost := svc.placement["count_per_host"]; !counted || perHost {
		return nil
	}
	count, _ := raw.(int)
	for _, site := range sites {
		if count <= c.sited[key][site] {
			return fmt.Errorf("spec.orchestration.services %s placement.count must exceed its hosts at each data site", key)
		}
	}
	return nil
}

// A gateway is reached directly or through one ingress over both data sites.
// The gateway units serve one ingress per gateway, so a pair of ingress
// services, one per site, is not admitted.
func (c *cephInventory) frontDoors(gateway string, sites []string) error {
	var doors []string
	for _, key := range slices.Sorted(maps.Keys(c.services)) {
		if svc := c.services[key]; svc.kind == "ingress" && svc.backend == gateway {
			doors = append(doors, key)
		}
	}
	if len(doors) > 1 {
		return fmt.Errorf("spec.orchestration.services %s has more than one ingress service, which a stretch cluster does not support", gateway)
	}
	for _, key := range doors {
		if c.sited[key][sites[0]] == 0 || c.sited[key][sites[1]] == 0 {
			return fmt.Errorf("spec.orchestration.services %s must place hosts at both data sites, because a front door at one site is lost with it", key)
		}
		if raw, ok := c.services[key].placement["count"]; ok && raw != c.sited[key][sites[0]]+c.sited[key][sites[1]] {
			return fmt.Errorf("spec.orchestration.services %s placement.count must equal its host count over both data sites", key)
		}
	}
	return nil
}
