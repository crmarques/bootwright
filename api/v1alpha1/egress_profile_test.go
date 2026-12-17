package v1alpha1

import "testing"

func TestEgressBypassGrammar(t *testing.T) {
	// Proves: SERVICES-60
	for _, tc := range []struct {
		name  string
		items []string
		ok    bool
	}{
		{"host, suffix, address and CIDR", []string{"registry.example.test", ".example.test", "203.0.113.7", "192.0.2.0/24", "2001:db8::1"}, true},
		{"wildcard domain", []string{"*.example.test"}, true},
		{"lone star", []string{"*"}, true},
		{"host with a port", []string{"registry.example.test:5000"}, false},
		{"address with a port", []string{"203.0.113.7:3128"}, false},
		{"bracketed address with a port", []string{"[2001:db8::1]:3128"}, false},
		{"wildcard in the middle", []string{"a*.example.test"}, false},
		{"wildcard host", []string{"*example.test"}, false},
		{"wildcard without a domain", []string{"*."}, false},
		{"double wildcard", []string{"*.*.example.test"}, false},
		{"trailing wildcard", []string{"example.*"}, false},
		{"the suffix and its wildcard", []string{".example.test", "*.example.test"}, false},
		{"empty", []string{""}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := EgressProfileSpec{ProxyRef: "default", NoProxy: tc.items}.validate()
			if (err == nil) != tc.ok {
				t.Fatalf("%v: %v", tc.items, err)
			}
		})
	}
	if NoProxyEntry("*.example.test") != ".example.test" || NoProxyEntry("*") != "*" || NoProxyEntry(".example.test") != ".example.test" {
		t.Fatal("wildcard translation")
	}
}
