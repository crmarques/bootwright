// Package vipprobe interprets pre-install TCP reachability of declared VIPs.
package vipprobe

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/containercluster/openshift"
	"github.com/crmarques/bootwright/internal/substrate"
)

const CheckID = "vip-free"

type Answer uint8

const (
	ProbeError Answer = iota
	Silent
	Answered
	NoRoute
)

type Probe interface {
	Reach(context.Context, netip.Addr, []int) (Answer, Flow, error)
	Neighbour(Flow) (net.HardwareAddr, bool, error)
}

// Flow identifies the successful TCP socket for neighbour attribution.
type Flow struct {
	Source, Destination netip.AddrPort
	Mark                uint32
	TrafficClass        byte
}

type Row struct {
	Address string
	Slot    string
	Status  string
	Summary string
	Remedy  string
}

func RefusalRemedy(cluster, slot, address string) string {
	return fmt.Sprintf("free %s or change spec.install.endpoints.%s.address of OpenShiftCluster/%s, then repeat the command", address, slot, cluster)
}

func DeclaredNodeMACs(catalog api.Catalog, contextName string, cluster api.Object) map[string]string {
	return DeclaredNodeMACsForContext(catalog, substrate.LibvirtIdentity{Context: contextName}, cluster)
}

func DeclaredNodeMACsForContext(catalog api.Catalog, identity substrate.LibvirtIdentity, cluster api.Object) map[string]string {
	nodes := map[string]bool{}
	for _, name := range api.ClusterNodeMachines(cluster) {
		nodes[name] = true
	}
	macs := map[string]string{}
	for _, claim := range identity.GuestMACClaims(catalog) {
		if nodes[claim.Machine] && claim.MAC != "" {
			macs[strings.ToLower(claim.MAC)] = claim.Machine
		}
	}
	return macs
}

type target struct {
	address netip.Addr
	port    int
}

type observation struct {
	answer Answer
	mac    net.HardwareAddr
}

func Rows(ctx context.Context, probe Probe, cluster string, vips []openshift.VirtualIP, declared map[string]string) []Row {
	var rows []Row
	observed := map[target]observation{}
	for _, vip := range vips {
		address, err := netip.ParseAddr(vip.Address)
		port := 6443
		if vip.Slot == "ingress" {
			port = 443
		}
		point := target{address.Unmap(), port}
		row := Row{Address: vip.Address, Slot: vip.Slot, Status: "deferred"}
		label := fmt.Sprintf("OpenShiftCluster/%s %s VIP %s: ", cluster, vip.Slot, vip.Address)
		if err != nil || address.IsUnspecified() || probe == nil {
			row.Summary = label + "the TCP probe is unavailable"
			rows = append(rows, row)
			continue
		}
		result, found := observed[point]
		if !found {
			result = observe(ctx, probe, point)
			observed[point] = result
		}
		switch result.answer {
		case Silent:
			row.Status, row.Summary = "passed", label+"no host answered a TCP connect"
		case NoRoute:
			row.Summary = label + "no route from the controller"
		case Answered:
			switch mac := result.mac.String(); {
			case len(result.mac) == 0:
				row.Summary = label + "a host answered without a proved local neighbour MAC"
			case declared[mac] != "":
				row.Summary = label + "the neighbour MAC belongs to Machine/" + declared[mac]
			default:
				row.Status, row.Summary = "failed", label+"a TCP connect was answered by neighbour "+mac
				row.Remedy = RefusalRemedy(cluster, vip.Slot, vip.Address)
			}
		default:
			row.Summary = label + "the controller's TCP probe could not complete"
		}
		rows = append(rows, row)
	}
	return rows
}

func observe(ctx context.Context, probe Probe, point target) observation {
	answer, flow, err := probe.Reach(ctx, point.address, []int{point.port})
	if err != nil {
		return observation{answer: ProbeError}
	}
	if answer != Answered {
		return observation{answer: answer}
	}
	if !flow.Source.IsValid() || flow.Destination != netip.AddrPortFrom(point.address, uint16(point.port)) {
		return observation{answer: Answered}
	}
	mac, found, err := probe.Neighbour(flow)
	if err != nil || !found || len(mac) != 6 {
		return observation{answer: Answered}
	}
	return observation{answer: Answered, mac: mac}
}
