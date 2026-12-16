package workspace

import (
	"os"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/synctest"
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

// Proves: SAFETY-13, SAFETY-14, MACHINES-63, MACHINES-64
func TestHardwareReservations(t *testing.T) {
	s := Store{Root: t.TempDir()}
	a := MachineClaim{Context: "trial", Machine: "Machine/a", Endpoint: "a", UUID: "u"}
	b := MachineClaim{Context: "trial", Machine: "Machine/b", Endpoint: "b", UUID: "u"}
	if s.ReserveHardware([]MachineClaim{a, b}) == nil {
		t.Fatal("duplicate hardware")
	}
	b.Context = "other"
	if err := s.ReserveHardware([]MachineClaim{b}); err != nil {
		t.Fatal("partial reservation", err)
	}
	if err := s.TakeClaim(a); err == nil {
		t.Fatal("ignored other context")
	}
	if err := s.releaseReservations(b.Context, map[string]string{b.Machine: a.Identity()}); err == nil || s.RequireReservation(b) != nil {
		t.Fatal("released an unreviewed reservation")
	}
	if err := s.releaseReservations(b.Context, map[string]string{b.Machine: b.Identity()}); err != nil {
		t.Fatal(err)
	}
	if err := s.ReserveHardware([]MachineClaim{a}); err != nil {
		t.Fatal(err)
	}
	if held, err := s.CheckClaim(a); err != nil || held {
		t.Fatal("reservation looked installed", err)
	}
	if err := s.TakeClaim(a); err != nil {
		t.Fatal(err)
	}
	if err := s.releaseReservations(a.Context, map[string]string{a.Machine: a.Identity()}); err == nil {
		t.Fatal("accepted a promoted reservation")
	}
	if held, err := s.CheckClaim(a); err != nil || !held {
		t.Fatal("lost regular claim", err)
	}
}

// Proves: MACHINES-63, MACHINES-64.
func TestBusyClaimStore(t *testing.T) {
	s := Store{Root: t.TempDir()}
	root, err := os.Open(s.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err = syscall.Flock(int(root.Fd()), syscall.LOCK_SH); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		err := s.ReserveHardware([]MachineClaim{{Context: "trial", Machine: "Machine/a", UUID: "u", Endpoint: "a"}})
		if err == nil || !strings.HasPrefix(err.Error(), "safety.object-busy") {
			t.Fatal(err)
		}
	})
}
