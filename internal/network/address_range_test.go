package network

import (
	"errors"
	"testing"
)

func TestParseAddressRangeAcceptsCanonicalIPv4AndIPv6(t *testing.T) {
	for _, tc := range []struct{ input, first, last string }{
		{"192.0.2.4/30", "192.0.2.4", "192.0.2.7"},
		{"192.0.2.4/32", "192.0.2.4", "192.0.2.4"},
		{"2001:db8::/126", "2001:db8::", "2001:db8::3"},
		{"2001:db8::1-2001:db8::3", "2001:db8::1", "2001:db8::3"},
		{"192.0.2.7-192.0.2.7", "192.0.2.7", "192.0.2.7"},
	} {
		t.Run(tc.input, func(t *testing.T) {
			first, last, canonical, err := ParseAddressRange(tc.input)
			if err != nil || canonical != "" || first.String() != tc.first || last.String() != tc.last {
				t.Fatalf("range = %s to %s, canonical %q (%v)", first, last, canonical, err)
			}
		})
	}
}

func TestParseAddressRangeRefusesAmbiguousOrNoncanonicalInput(t *testing.T) {
	for _, tc := range []struct {
		input, canonical string
		mixed            bool
	}{
		{input: "192.0.2.5/30", canonical: "192.0.2.4/30"},
		{input: "2001:0db8::1-2001:0db8::3", canonical: "2001:db8::1-2001:db8::3"},
		{input: "192.0.2.1/33"},
		{input: "::ffff:192.0.2.0/120"},
		{input: "192.0.2.1"},
		{input: "fe80::1%test-fe80::2"},
		{input: "192.0.2.1-::ffff:192.0.2.2"},
		{input: "192.0.2.1-2001:db8::1", mixed: true},
		{input: "192.0.2.9-192.0.2.1", mixed: true},
	} {
		t.Run(tc.input, func(t *testing.T) {
			first, last, canonical, err := ParseAddressRange(tc.input)
			if err == nil || first.IsValid() || last.IsValid() || canonical != tc.canonical || errors.Is(err, ErrMixedAddressRange) != tc.mixed {
				t.Fatalf("refusal = %s to %s, canonical %q (%v)", first, last, canonical, err)
			}
		})
	}
}
