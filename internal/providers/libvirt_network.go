package providers

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/plan"
)

func (h *hypervisor) connectionID(name string) string {
	return libvirtID("bootwright.substrate.libvirt.connection-v1\x00"+h.active.Name, h.active.ID, name)
}

// The provider owns the host-wide packet filter and shared trunks. Each
// Network has a separate virsh definition, UUID and lifecycle record.
func (h *hypervisor) networkLayout() error {
	h.managed = map[string]object{}
	h.attachments = slices.Clone(h.spec.NetworkAttachments)
	var legs, trunks, routed []object
	bridges, devices := map[string]bool{}, map[string]bool{}
	nat, kept, refused := map[string]bool{}, map[string]bool{}, map[string]bool{}
	pairs := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(h.index)) {
		n, ok := h.index[id].Spec.(*api.NetworkSpec)
		if !ok || n.Libvirt == nil || n.Libvirt.ProviderRef != h.name {
			continue
		}
		l := n.Libvirt
		name := strings.TrimPrefix(id, "Network/")
		var host, subnet string
		if n.Addressless() {
			if n.IPv4 == nil {
				return hostNotReady
			}
			subnet = n.IPv4.CIDR
		} else {
			address, cidr := n.LibvirtAddress()
			prefix, err := netip.ParsePrefix(cidr)
			if err != nil || !prefix.Contains(address) {
				return hostNotReady
			}
			host, subnet = netip.PrefixFrom(address, prefix.Bits()).String(), cidr
		}
		native := "bootwright-" + h.active.Name + "-" + name
		forward := cmp.Or(l.Forward, "nat")
		req := object{"name": native, "uuid": libvirtID(h.active.ID, "network", name), "bridge": l.Bridge, "managed": true, "address": host, "mtu": orDefault(n.MTU, 1500), "forward": forward}
		h.managed[name] = req
		h.attachments = append(h.attachments, api.LibvirtAttachment{Bridge: l.Bridge, NetworkAttachment: api.NetworkAttachment{Name: name, UntaggedNetworkRef: name, TaggedNetworkRefs: l.TaggedNetworkRefs}})
		for _, ref := range l.TaggedNetworkRefs {
			other, ok := h.index["Network/"+ref].Spec.(*api.NetworkSpec)
			if !ok {
				return hostNotReady
			}
			if other.IPv4 != nil {
				refused[other.IPv4.CIDR] = true
			}
			if other.IPv6 != nil {
				refused[other.IPv6.CIDR] = true
			}
		}
		devices[l.Bridge] = true
		if n.IPv4 != nil {
			kept[n.IPv4.CIDR] = true
		}
		if n.VLAN == nil {
			bridges[l.Bridge] = true
			continue
		}
		req["forward"] = "bridge"
		delete(req, "address")
		delete(req, "mtu")
		if !slices.ContainsFunc(trunks, func(t object) bool { return t["bridge"] == l.Bridge }) {
			trunk := "bootwright-" + h.active.Name + "-" + h.name + "-trunk-" + l.Bridge
			mac := derivedMAC(h.active.ID, "trunk/"+h.name, l.Bridge)
			trunks = append(trunks, object{"bridge": l.Bridge, "name": trunk, "uuid": h.connectionID(trunk), "mac": mac})
		}
		device := fmt.Sprintf("%s.%d", l.Bridge, *n.VLAN)
		devices[device] = true
		leg := object{"name": native, "network": name, "uuid": h.connectionID(native), "trunk": l.Bridge, "device": device, "vlan": *n.VLAN, "forward": forward, "cidr": subnet}
		if host != "" {
			leg["address"] = host
		}
		legs = append(legs, leg)
		if forward == "nat" {
			nat[subnet] = true
		}
		for _, ref := range l.RoutedNetworkRefs {
			other, ok := h.index["Network/"+ref].Spec.(*api.NetworkSpec)
			if !ok || other.Libvirt == nil || other.VLAN == nil || other.Libvirt.ProviderRef != h.name {
				return hostNotReady
			}
			peer := fmt.Sprintf("%s.%d", other.Libvirt.Bridge, *other.VLAN)
			pairs[device+"/"+peer], pairs[peer+"/"+device] = true, true
		}
	}
	if len(h.managed) == 0 {
		return nil
	}
	for _, key := range slices.Sorted(maps.Keys(pairs)) {
		from, to, _ := strings.Cut(key, "/")
		routed = append(routed, object{"from": from, "to": to})
	}
	if len(trunks) > 0 {
		h.request["trunks"], h.request["legs"] = trunks, legs
	}
	if len(refused) > 0 {
		h.request["refusedPrefixes"] = canonicalSubnets(refused)
	}
	routing := object{"forwarding": len(routed)+len(nat) > 0, "managedDevices": slices.Sorted(maps.Keys(devices))}
	if len(routed) > 0 {
		routing["routed"] = routed
	}
	if len(nat) > 0 {
		routing["natPrefixes"] = canonicalSubnets(nat)
	}
	if len(kept) > 0 {
		routing["keptPrefixes"] = canonicalSubnets(kept)
	}
	if len(bridges) > 0 {
		routing["bridges"] = slices.Sorted(maps.Keys(bridges))
	}
	h.request["routing"] = routing
	return nil
}

func canonicalSubnets(values map[string]bool) []string {
	return slices.SortedFunc(maps.Keys(values), func(a, b string) int {
		left, right := netip.MustParsePrefix(a), netip.MustParsePrefix(b)
		return cmp.Or(left.Addr().Compare(right.Addr()), cmp.Compare(left.Bits(), right.Bits()))
	})
}

type libvirtNetwork struct {
	*hypervisor
	network object
}

func (n libvirtNetwork) requestForNetwork() object {
	return object{"provider": n.request, "network": n.network}
}

func (n libvirtNetwork) Observe(ctx context.Context, s plan.Step, r engine.Record) (engine.Observation, error) {
	if err := n.ready(); err != nil {
		return engine.Observation{}, err
	}
	req := n.requestForNetwork()
	e, err := n.call(ctx, "network", "observe", req, r)
	if err != nil {
		return engine.Observation{}, err
	}
	if !e.Answered {
		return engine.Observation{}, hostNotReady
	}
	id := textField(n.network, "uuid")
	if e.Absent && e.Postcondition && e.System == "" && !e.Owned {
		return engine.Observation{State: "absent", Stopped: true, Pin: id, RetrySafe: r.Identity == "" && r.ApprovedPin == id}, nil
	}
	if e.Absent || !e.Owned || r.Creator == "" || e.System != id {
		return engine.Observation{State: "foreign"}, nil
	}
	if !e.Postcondition {
		// A partial definition may be activated only under its original
		// creator. A drifted definition never passes the native read.
		return engine.Observation{State: "partial", Stopped: true, RetrySafe: r.Identity == "" && r.ApprovedPin == id, Pin: id}, nil
	}
	receipt := engine.Receipt{Kind: "LibvirtNetwork", Name: textField(n.network, "name"), UID: id, Basis: digest(req)}
	if r.Identity != "" && !slices.Equal(r.Receipts, []engine.Receipt{receipt}) {
		return engine.Observation{State: "foreign"}, nil
	}
	return engine.Observation{State: "present", Verified: true, Identity: id, Pin: id, Receipts: []engine.Receipt{receipt}}, nil
}

func (n libvirtNetwork) Act(ctx context.Context, s plan.Step, r engine.Record) error {
	if err := n.ready(); err != nil {
		return err
	}
	return n.effect(ctx, s, r, "network", n.requestForNetwork(), "apply")
}
func (n libvirtNetwork) Remove(ctx context.Context, s plan.Step, r engine.Record) error {
	if err := n.ready(); err != nil {
		return err
	}
	return n.effect(ctx, s, r, "network", n.requestForNetwork(), "destroy")
}

func (h *hypervisor) receipts() []engine.Receipt {
	basis := digest(h.request)
	ids := []engine.Receipt{{Kind: "LibvirtPool", Name: textField(h.request, "poolName"), UID: textField(h.request, "poolUUID"), Basis: basis}}
	for _, field := range []string{"trunks", "legs"} {
		connections, _ := h.request[field].([]object)
		for _, conn := range connections {
			ids = append(ids, engine.Receipt{Kind: "NetworkManagerConnection", Name: textField(conn, "name"), UID: textField(conn, "uuid"), Basis: basis})
		}
	}
	return ids
}
func (h *hypervisor) ready() error {
	state, err := h.active.Records()
	if err != nil {
		return err
	}
	host := state.Records["MachineProvider/"+h.name]
	if host.Outcome != "done" {
		return engine.AwaitingInput
	}
	if host.Identity != h.request["poolUUID"] || !slices.Equal(host.Receipts, h.receipts()) {
		return hostNotReady
	}
	return nil
}
