package workspace

import (
	"slices"
	"sync"
	"testing"
)

func TestPhysicalClaims(t *testing.T) {
	s := Store{Root: t.TempDir()}
	p := MachineClaim{Context: "a", Machine: "m1", Endpoint: "https://example.test/redfish/v1/Systems/1", UUID: "123", Serial: "example", Addresses: []string{"00:00:5e:00:53:01"}}
	if exists, err := s.CheckClaim(p); exists || err != nil {
		t.Fatal(exists, err)
	}
	other := p
	other.Context = "b"
	other.Endpoint = "https://other.example.test/redfish/v1/Systems/1"
	var wg sync.WaitGroup
	results := make([]error, 2)
	for i, c := range []MachineClaim{p, other} {
		wg.Go(func() { results[i] = s.TakeClaim(c) })
	}
	wg.Wait()
	if (results[0] == nil) == (results[1] == nil) {
		t.Fatal(results)
	}
	if results[1] == nil {
		p, other = other, p
	}
	if err := s.TakeClaim(p); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CheckClaim(other); err == nil {
		t.Fatal("reused UUID")
	}
	other.UUID = "456"
	other.Endpoint = p.Endpoint
	if err := s.TakeClaim(other); err == nil {
		t.Fatal("reused BMC")
	}
	other = p
	other.Addresses = slices.Clone(p.Addresses)
	other.Addresses[0] = "00:00:5e:00:53:02"
	if err := s.TakeClaim(other); err == nil {
		t.Fatal("accepted replaced hardware")
	}
	if err := s.ReleaseClaim(other); err == nil {
		t.Fatal("released wrong identity")
	}
	if err := s.ReleaseClaim(p); err != nil {
		t.Fatal(err)
	}
	if exists, err := s.CheckClaim(p); exists || err != nil {
		t.Fatal(exists, err)
	}
}
