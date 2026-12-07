// Package vipprobelocal observes TCP reachability and neighbours on Linux.
package vipprobelocal

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strconv"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/containercluster/vipprobe"
	"golang.org/x/sys/unix"
)

type Probe struct {
	dial   func(context.Context, string, string) (net.Conn, error)
	socket func(int, int, int) (int, error)
	query  func(uint16, uint16, []byte, ...routeAttribute) ([]byte, error)
}

func New() vipprobe.Probe { return Probe{} }

func (p Probe) Reach(ctx context.Context, addr netip.Addr, ports []int) (vipprobe.Answer, vipprobe.Flow, error) {
	dial := p.dial
	if dial == nil {
		dialer := net.Dialer{Timeout: 2 * time.Second}
		dial = dialer.DialContext
	}
	answer := vipprobe.NoRoute
	for _, port := range ports {
		if port < 1 || port > 65535 {
			return vipprobe.ProbeError, vipprobe.Flow{}, errors.New("invalid TCP port " + strconv.Itoa(port))
		}
		target := netip.AddrPortFrom(addr, uint16(port)).String()
		conn, err := dial(ctx, "tcp", target)
		if err == nil {
			flow := connectedFlow(conn)
			_ = conn.Close()
			return vipprobe.Answered, flow, nil
		}
		if ctx.Err() != nil {
			return vipprobe.ProbeError, vipprobe.Flow{}, ctx.Err()
		}
		var timeout interface{ Timeout() bool }
		switch {
		case errors.Is(err, syscall.ENETUNREACH), errors.Is(err, syscall.EHOSTUNREACH):
			continue
		case errors.Is(err, syscall.ECONNREFUSED), errors.Is(err, syscall.ECONNRESET),
			errors.As(err, &timeout) && timeout.Timeout():
			answer = vipprobe.Silent
		default:
			return vipprobe.ProbeError, vipprobe.Flow{}, err
		}
	}
	return answer, vipprobe.Flow{}, nil
}

func connectedFlow(conn net.Conn) vipprobe.Flow {
	local, src := conn.LocalAddr().(*net.TCPAddr)
	remote, dst := conn.RemoteAddr().(*net.TCPAddr)
	socket, ok := conn.(syscall.Conn)
	if !src || !dst || !ok {
		return vipprobe.Flow{}
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return vipprobe.Flow{}
	}
	source, target := local.AddrPort(), remote.AddrPort()
	if source.Addr().Zone() != "" || target.Addr().Zone() != "" {
		return vipprobe.Flow{}
	}
	flow := vipprobe.Flow{
		Source:      netip.AddrPortFrom(source.Addr().Unmap(), source.Port()),
		Destination: netip.AddrPortFrom(target.Addr().Unmap(), target.Port()),
	}
	level, opt := unix.IPPROTO_IPV6, unix.IPV6_TCLASS
	if flow.Destination.Addr().Is4() {
		level, opt = unix.IPPROTO_IP, unix.IP_TOS
	}
	var flagsRead bool
	err = raw.Control(func(fd uintptr) {
		mark, markErr := unix.GetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_MARK)
		tos, tosErr := unix.GetsockoptInt(int(fd), level, opt)
		device, deviceErr := unix.GetsockoptString(int(fd), unix.SOL_SOCKET, unix.SO_BINDTODEVICE)
		if markErr == nil && tosErr == nil && deviceErr == nil && device == "" {
			flagsRead = true
			flow.Mark, flow.TrafficClass = uint32(mark), byte(tos)
		}
	})
	if err != nil || !flagsRead {
		return vipprobe.Flow{}
	}
	return flow
}
