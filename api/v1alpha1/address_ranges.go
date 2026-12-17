package v1alpha1

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"
)

// Each claim is one input after merging the overrides for one target.
type rangeClaim struct {
	network string
	// A pool of an addressPools input. It names the claim, and a pool that
	// lists interfaces may lie outside the machine networks.
	pool       string
	interfaced bool
	field      string
	binding    string
	target     Object
	values     []any
}

type addressInterval struct{ first, last netip.Addr }

func parseInterval(s string) (addressInterval, bool) {
	if p, err := netip.ParsePrefix(s); err == nil && p.Masked() == p {
		// Set only the host bits, without enumerating a potentially large
		// IPv6 subnet.
		b := p.Addr().AsSlice()
		for bit := p.Bits(); bit < len(b)*8; bit++ {
			b[bit/8] |= 1 << (7 - bit%8)
		}
		last, _ := netip.AddrFromSlice(b)
		return addressInterval{p.Addr(), last}, usableIP(p.Addr()) && usableIP(last)
	}
	lo, hi, ok := strings.Cut(s, "-")
	first, err1 := netip.ParseAddr(lo)
	last, err2 := netip.ParseAddr(hi)
	valid := ok && err1 == nil && err2 == nil && usableIP(first) && usableIP(last) && first.BitLen() == last.BitLen() && !last.Less(first)
	return addressInterval{first, last}, valid
}

func (r addressInterval) contains(ip netip.Addr) bool {
	return !ip.Less(r.first) && !r.last.Less(ip)
}

func (g *infrastructure) validateAddressRanges(claims []rangeClaim) error {
	reserved := make(map[string][]addressInterval)
	var problems []error
	for _, c := range claims {
		if err := g.checkRangeClaim(c, reserved); err != nil {
			problems = append(problems, &ObjectProblem{Identity: "AddonBinding/" + c.binding, Code: "bindings.invalid", Field: c.field, Cause: err})
		}
	}
	return errors.Join(problems...)
}

func (g *infrastructure) checkRangeClaim(c rangeClaim, reserved map[string][]addressInterval) error {
	nets := g.clusterNetworks[c.target.Metadata.Name]
	if c.network != "" {
		nets = []string{c.network}
	}
	if c.target.Kind != OpenShiftCluster || len(nets) == 0 || len(c.values) == 0 {
		return errors.New("addressRanges requires a nonempty list and a target with reachable machine networks")
	}
	for i, v := range c.values {
		label := fmt.Sprintf("%s on %s addressRanges[%d]", c.binding, c.target.Identity(), i)
		if c.pool != "" {
			label = fmt.Sprintf("%s on %s pool %s addresses[%d]", c.binding, c.target.Identity(), c.pool, i)
		}
		s, _ := v.(string)
		r, ok := parseInterval(s)
		if !ok {
			return fmt.Errorf("%s: expected a CIDR or ordered first-last range", label)
		}
		var network string
		for _, n := range g.networks {
			if slices.Contains(nets, n.name) && n.contains(r.first) && n.contains(r.last) {
				if network != "" {
					return fmt.Errorf("%s: range is ambiguous across Networks", label)
				}
				network = n.name
			}
		}
		if network == "" {
			if c.network != "" {
				return fmt.Errorf("%s: range is outside Network/%s", label, c.network)
			}
			return fmt.Errorf("%s: range is outside the target's reachable machine networks", label)
		}
		if c.pool != "" && !slices.Contains(g.clusterNetworks[c.target.Metadata.Name], network) {
			if !c.interfaced {
				return fmt.Errorf("%s: Network/%s is no machine network of the cluster, so the pool must list interfaces", label, network)
			}
			if machine := g.nodeWithoutAddress(c.target, network); machine != "" {
				return fmt.Errorf("%s: Machine/%s declares no address in Network/%s", label, machine, network)
			}
		}
		for key := range g.claims {
			if key.network == network && r.contains(key.ip) {
				return fmt.Errorf("%s: range contains a reserved address", label)
			}
		}
		for key := range g.externalVIPs {
			if key.network == network && r.contains(key.ip) {
				return fmt.Errorf("%s: range contains an external virtual IP", label)
			}
		}
		for _, prior := range reserved[network] {
			if !r.last.Less(prior.first) && !prior.last.Less(r.first) {
				return fmt.Errorf("%s: range overlaps another effective range", label)
			}
		}
		reserved[network] = append(reserved[network], r)
	}
	return nil
}

func (g *infrastructure) nodeWithoutAddress(target Object, network string) string {
	cluster, _ := target.Spec.(*OpenShiftClusterSpec)
	if cluster == nil {
		return ""
	}
	for _, node := range cluster.Nodes {
		held := false
		for key, owner := range g.claims {
			held = held || key.network == network && owner == "Machine/"+node.MachineRef
		}
		if !held {
			return node.MachineRef
		}
	}
	return ""
}
