package network

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
)

// LastAddress is the last IP in a valid prefix.
func LastAddress(p netip.Prefix) netip.Addr {
	a := p.Masked().Addr()
	b := a.As16()
	bits := p.Bits()
	if a.Is4() {
		bits += 96
	}
	for i := bits; i < 128; i++ {
		b[i/8] |= 1 << uint(7-i%8)
	}
	result := netip.AddrFrom16(b)
	if a.Is4() {
		result = result.Unmap()
	}
	return result
}

var ErrMixedAddressRange = errors.New("reversed or mixed")

// ParseAddressRange reads a canonical CIDR or inclusive first-last address range.
// On a noncanonical input, it returns the spelling to use instead.
func ParseAddressRange(entry string) (netip.Addr, netip.Addr, string, error) {
	if strings.Contains(entry, "/") {
		p, err := netip.ParsePrefix(entry)
		if err != nil || p.Addr().Is4In6() {
			return netip.Addr{}, netip.Addr{}, "", fmt.Errorf("invalid CIDR")
		}
		canonical := p.Masked().String()
		if canonical != entry {
			return netip.Addr{}, netip.Addr{}, canonical, fmt.Errorf("noncanonical")
		}
		return p.Addr(), LastAddress(p), "", nil
	}
	parts := strings.Split(entry, "-")
	if len(parts) != 2 {
		return netip.Addr{}, netip.Addr{}, "", fmt.Errorf("invalid range")
	}
	a, ea := netip.ParseAddr(parts[0])
	b, eb := netip.ParseAddr(parts[1])
	if ea != nil || eb != nil || a.Zone() != "" || b.Zone() != "" || a.Is4In6() || b.Is4In6() {
		return netip.Addr{}, netip.Addr{}, "", fmt.Errorf("invalid range")
	}
	if a.BitLen() != b.BitLen() || a.Compare(b) > 0 {
		return netip.Addr{}, netip.Addr{}, "", ErrMixedAddressRange
	}
	canonical := a.String() + "-" + b.String()
	if canonical != entry {
		return netip.Addr{}, netip.Addr{}, canonical, fmt.Errorf("noncanonical")
	}
	return a, b, "", nil
}
