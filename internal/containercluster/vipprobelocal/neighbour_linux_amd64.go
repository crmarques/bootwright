package vipprobelocal

import (
	"encoding/binary"
	"errors"
	"net"
	"net/netip"
	"syscall"

	"github.com/crmarques/bootwright/internal/containercluster/vipprobe"
	"golang.org/x/sys/unix"
)

const netlinkSequence = 1
const rtaNextHopID = 30 // RTA_NH_ID in the Linux rtnetlink UAPI.

// Neighbour attributes an answer only to the neighbour of a directly routed
// VIP. The MAC of a gateway or an unrelated interface is not VIP evidence.
func (p Probe) Neighbour(flow vipprobe.Flow) (net.HardwareAddr, bool, error) {
	address, source := flow.Destination.Addr(), flow.Source.Addr()
	if !address.IsValid() || !source.IsValid() || address.BitLen() != source.BitLen() ||
		flow.Destination.Port() == 0 || flow.Source.Port() == 0 {
		return nil, false, nil
	}
	family := byte(unix.AF_INET6)
	if address.Is4() {
		family = unix.AF_INET
	}
	routeRequest := make([]byte, unix.SizeofRtMsg)
	routeRequest[0], routeRequest[1], routeRequest[2], routeRequest[3] = family, byte(address.BitLen()), byte(source.BitLen()), flow.TrafficClass
	query := p.query
	if query == nil {
		query = p.lookup
	}
	route, err := query(unix.RTM_GETROUTE, unix.RTM_NEWROUTE, routeRequest,
		routeAttribute{unix.RTA_DST, address.AsSlice()},
		routeAttribute{unix.RTA_SRC, source.AsSlice()},
		routeAttribute{unix.RTA_IP_PROTO, []byte{unix.IPPROTO_TCP}},
		routeAttribute{unix.RTA_SPORT, binary.BigEndian.AppendUint16(nil, flow.Source.Port())},
		routeAttribute{unix.RTA_DPORT, binary.BigEndian.AppendUint16(nil, flow.Destination.Port())},
		routeAttribute{unix.RTA_MARK, binary.NativeEndian.AppendUint32(nil, flow.Mark)},
	)
	if err != nil {
		return nil, false, err
	}
	if len(route) < unix.SizeofRtMsg || route[0] != family || route[7] != unix.RTN_UNICAST {
		return nil, false, nil
	}
	attrs := route[unix.SizeofRtMsg:]
	if indirectRoute(attrs) {
		return nil, false, nil
	}
	iface := attribute(attrs, unix.RTA_OIF)
	if len(iface) != 4 || binary.NativeEndian.Uint32(iface) == 0 {
		return nil, false, nil
	}

	neighbourRequest := make([]byte, unix.SizeofNdMsg)
	neighbourRequest[0] = family
	copy(neighbourRequest[4:8], iface)
	neighbour, err := query(unix.RTM_GETNEIGH, unix.RTM_NEWNEIGH, neighbourRequest, routeAttribute{unix.NDA_DST, address.AsSlice()})
	if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ESRCH) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if len(neighbour) < unix.SizeofNdMsg || neighbour[0] != family ||
		binary.NativeEndian.Uint32(neighbour[4:8]) != binary.NativeEndian.Uint32(iface) {
		return nil, false, nil
	}
	state := binary.NativeEndian.Uint16(neighbour[8:10])
	const knownState = unix.NUD_REACHABLE | unix.NUD_PERMANENT
	if state&knownState == 0 {
		return nil, false, nil
	}
	attrs = neighbour[unix.SizeofNdMsg:]
	dst, parsed := netip.AddrFromSlice(attribute(attrs, unix.NDA_DST))
	mac := net.HardwareAddr(attribute(attrs, unix.NDA_LLADDR))
	if !parsed || dst.Unmap() != address || len(mac) != 6 || mac[0]&1 != 0 {
		return nil, false, nil
	}
	allZero := true
	for _, part := range mac {
		allZero = allZero && part == 0
	}
	return mac, !allZero, nil
}

func indirectRoute(attrs []byte) bool {
	return attribute(attrs, unix.RTA_GATEWAY) != nil || attribute(attrs, unix.RTA_VIA) != nil ||
		attribute(attrs, unix.RTA_MULTIPATH) != nil || attribute(attrs, rtaNextHopID) != nil ||
		attribute(attrs, unix.RTA_ENCAP_TYPE) != nil
}

type routeAttribute struct {
	kind  uint16
	value []byte
}

// lookup sends one route or neighbour query on its own bounded datagram socket.
func (p Probe) lookup(request, response uint16, body []byte, attrs ...routeAttribute) ([]byte, error) {
	socket := p.socket
	if socket == nil {
		socket = unix.Socket
	}
	fd, err := socket(unix.AF_NETLINK, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, unix.NETLINK_ROUTE)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	timeout := unix.Timeval{Usec: 250000}
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_RCVTIMEO, &timeout); err != nil {
		return nil, err
	}
	if err := unix.SetsockoptTimeval(fd, unix.SOL_SOCKET, unix.SO_SNDTIMEO, &timeout); err != nil {
		return nil, err
	}

	msg := make([]byte, unix.NLMSG_HDRLEN, unix.NLMSG_HDRLEN+len(body)+64)
	msg = append(msg, body...)
	for _, attr := range attrs {
		msg = appendAttribute(msg, attr)
	}
	binary.NativeEndian.PutUint32(msg, uint32(len(msg)))
	binary.NativeEndian.PutUint16(msg[4:], request)
	binary.NativeEndian.PutUint16(msg[6:], unix.NLM_F_REQUEST)
	binary.NativeEndian.PutUint32(msg[8:], netlinkSequence)

	if err := unix.Sendto(fd, msg, 0, &unix.SockaddrNetlink{Family: unix.AF_NETLINK}); err != nil {
		return nil, err
	}
	buf := make([]byte, 32768)
	n, from, err := unix.Recvfrom(fd, buf, unix.MSG_TRUNC)
	if err != nil {
		return nil, err
	}
	sender, ok := from.(*unix.SockaddrNetlink)
	if !ok || sender.Pid != 0 || n > len(buf) {
		return nil, errors.New("incomplete kernel route reply")
	}
	replies, err := syscall.ParseNetlinkMessage(buf[:n])
	if err != nil {
		return nil, err
	}
	for _, reply := range replies {
		if reply.Header.Seq != netlinkSequence {
			continue
		}
		switch reply.Header.Type {
		case response:
			return reply.Data, nil
		case unix.NLMSG_ERROR:
			if len(reply.Data) >= 4 {
				code := int32(binary.NativeEndian.Uint32(reply.Data))
				if code < 0 {
					return nil, syscall.Errno(-code)
				}
			}
		}
	}
	return nil, errors.New("missing kernel route reply")
}

func appendAttribute(msg []byte, attr routeAttribute) []byte {
	size := unix.NLA_HDRLEN + len(attr.value)
	offset := len(msg)
	msg = append(msg, make([]byte, (size+3)&^3)...)
	binary.NativeEndian.PutUint16(msg[offset:], uint16(size))
	binary.NativeEndian.PutUint16(msg[offset+2:], attr.kind)
	copy(msg[offset+unix.NLA_HDRLEN:], attr.value)
	return msg
}

func attribute(attrs []byte, kind uint16) []byte {
	for len(attrs) >= unix.NLA_HDRLEN {
		size := int(binary.NativeEndian.Uint16(attrs))
		if size < unix.NLA_HDRLEN || size > len(attrs) {
			return nil
		}
		if binary.NativeEndian.Uint16(attrs[2:]) == kind {
			return attrs[unix.NLA_HDRLEN:size]
		}
		aligned := (size + 3) &^ 3
		if aligned > len(attrs) {
			return nil
		}
		attrs = attrs[aligned:]
	}
	return nil
}
