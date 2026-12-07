package vipprobelocal

import (
	"context"
	"encoding/binary"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"syscall"
	"testing"

	"github.com/crmarques/bootwright/internal/containercluster/vipprobe"
	"golang.org/x/sys/unix"
)

func TestVIPFreeRunsUnprivileged(t *testing.T) {
	target := netip.MustParseAddr("2001:db8::9")
	p := Probe{
		dial: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if network != "tcp" || addr != "[2001:db8::9]:6443" {
				t.Fatalf("unexpected dial %s %s", network, addr)
			}
			return nil, syscall.ECONNREFUSED
		},
		socket: func(family, mode, proto int) (int, error) {
			if family != unix.AF_NETLINK || mode != unix.SOCK_DGRAM|unix.SOCK_CLOEXEC || proto != unix.NETLINK_ROUTE {
				t.Fatalf("unexpected socket %d/%d/%d", family, mode, proto)
			}
			return -1, syscall.EACCES
		},
	}
	if reply, _, err := p.Reach(t.Context(), target, []int{6443}); reply != vipprobe.Silent || err != nil {
		t.Fatalf("a reset or refused connection counts as silence: %v, %v", reply, err)
	}
	flow := vipprobe.Flow{Source: netip.MustParseAddrPort("[2001:db8::13]:20000"), Destination: netip.AddrPortFrom(target, 6443)}
	if _, found, err := p.Neighbour(flow); found || err != syscall.EACCES {
		t.Fatalf("a blocked neighbour read must stay unavailable: %t, %v", found, err)
	}
}

func TestVIPFreeLocalConnectAnswers(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	port := listener.Addr().(*net.TCPAddr).Port
	answer, flow, err := (Probe{}).Reach(t.Context(), netip.MustParseAddr("127.0.0.1"), []int{port})
	if err != nil || answer != vipprobe.Answered || !flow.Source.IsValid() {
		t.Fatalf("connect to the local socket = %v, %v, %v", answer, flow, err)
	}
	if _, found, err := (Probe{}).Neighbour(flow); err != nil || found {
		t.Fatalf("a local route cannot establish a remote neighbour: %t, %v", found, err)
	}
}

func TestVIPFreeConnectDistinguishesRouteFailure(t *testing.T) {
	p := Probe{dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, fmt.Errorf("wrapped connect: %w", syscall.EHOSTUNREACH)
	}}
	if outcome, _, err := p.Reach(t.Context(), netip.MustParseAddr("192.0.2.9"), []int{6443}); outcome != vipprobe.NoRoute || err != nil {
		t.Fatalf("unreachable route yielded %v, %v", outcome, err)
	}
}

func TestVIPFreeNeighbourUsesTheConnectedRoute(t *testing.T) {
	flow := vipprobe.Flow{Source: netip.MustParseAddrPort("192.0.2.13:20000"),
		Destination: netip.MustParseAddrPort("192.0.2.105:6443"), Mark: 79, TrafficClass: 0x10}
	vip := flow.Destination.Addr().AsSlice()
	mac := []byte{0x02, 0x10, 0x45, 0x02, 0x00, 0x09}
	iface := binary.NativeEndian.AppendUint32(nil, 55)
	for _, tc := range []struct {
		name string
		via  bool
		nd   uint16
		want bool
	}{
		{"direct and reachable", false, unix.NUD_REACHABLE, true},
		{"gateway", true, unix.NUD_REACHABLE, false},
		{"stale entry", false, unix.NUD_STALE, false},
		{"probe underway", false, unix.NUD_PROBE, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			p := Probe{query: func(_ uint16, response uint16, body []byte, attrs ...routeAttribute) ([]byte, error) {
				calls++
				if response == unix.RTM_NEWROUTE {
					if body[0] != unix.AF_INET || body[1] != 32 || body[2] != 32 || body[3] != flow.TrafficClass {
						t.Fatalf("route header lost the flow: %v", body)
					}
					got := map[uint16][]byte{}
					for _, attr := range attrs {
						got[attr.kind] = attr.value
					}
					want := map[uint16][]byte{
						unix.RTA_SRC: flow.Source.Addr().AsSlice(), unix.RTA_DST: vip,
						unix.RTA_SPORT:    binary.BigEndian.AppendUint16(nil, flow.Source.Port()),
						unix.RTA_DPORT:    binary.BigEndian.AppendUint16(nil, flow.Destination.Port()),
						unix.RTA_MARK:     binary.NativeEndian.AppendUint32(nil, flow.Mark),
						unix.RTA_IP_PROTO: {unix.IPPROTO_TCP},
					}
					for kind, expected := range want {
						if !slices.Equal(got[kind], expected) {
							t.Fatalf("attribute %d = %v, wanted %v", kind, got[kind], expected)
						}
					}
					route := make([]byte, unix.SizeofRtMsg)
					route[0], route[7] = unix.AF_INET, unix.RTN_UNICAST
					if tc.via {
						route = appendAttribute(route, routeAttribute{unix.RTA_GATEWAY, []byte{192, 0, 2, 1}})
					}
					return appendAttribute(route, routeAttribute{unix.RTA_OIF, iface}), nil
				}
				if response != unix.RTM_NEWNEIGH || !slices.Equal(body[4:8], iface) ||
					len(attrs) != 1 || attrs[0].kind != unix.NDA_DST || !slices.Equal(attrs[0].value, vip) || tc.via {
					t.Fatalf("lookup did not select the local VIP and interface: %d %v %v", response, body, attrs)
				}
				entry := make([]byte, unix.SizeofNdMsg)
				entry[0] = unix.AF_INET
				copy(entry[4:8], iface)
				binary.NativeEndian.PutUint16(entry[8:10], tc.nd)
				entry = appendAttribute(entry, routeAttribute{unix.NDA_DST, vip})
				return appendAttribute(entry, routeAttribute{unix.NDA_LLADDR, mac}), nil
			}}
			got, found, err := p.Neighbour(flow)
			if err != nil || found != tc.want || found && !slices.Equal(got, mac) || calls < 1 {
				t.Fatalf("neighbour = %s %t, calls %d, error %v", got, found, calls, err)
			}
		})
	}
}
