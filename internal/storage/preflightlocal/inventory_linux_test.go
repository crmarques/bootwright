package preflightlocal

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/storage/preflight"
	"github.com/crmarques/bootwright/internal/substrate"
)

func TestForeignDomainCPUReservationsExcludeOnlyExactProjectedOwners(t *testing.T) {
	domains := map[string]domainXML{"ours": {Name: "owned", UUID: "ours", VCPU: 4}, "foreign": {Name: "another", UUID: "foreign", VCPU: 3}}
	count, err := foreignBudget(domains, []preflight.Allocation{{Domain: "owned", UUID: "ours"}})
	if err != nil || count != (preflight.Quantities{CPU: 3}) {
		t.Fatalf("%+v %v", count, err)
	}
	if _, err := foreignBudget(domains, []preflight.Allocation{{Domain: "wrong", UUID: "ours"}}); err == nil {
		t.Fatal("credited foreign UUID holder")
	}
}
func TestInventoryReadsConfiguredAndLiveDomainShapes(t *testing.T) {
	domain := `<domain><name>owned</name><uuid>ours</uuid><vcpu>4</vcpu></domain>`
	for _, data := range []string{domain, `<domstatus pid="123">` + domain + `</domstatus>`} {
		got, err := inventoryDomain([]byte(data))
		if err != nil || got.Name != "owned" || got.UUID != "ours" || got.VCPU != 4 {
			t.Fatalf("%+v %v", got, err)
		}
	}
	for _, data := range []string{`<domain/>`, `<domain><name>x</name><uuid>x</uuid><vcpu>0</vcpu></domain>`, `<unrelated/>`} {
		if _, err := inventoryDomain([]byte(data)); err == nil {
			t.Fatal("unproved inventory admitted")
		}
	}
}
func TestDomainDirectoryReadsAFileOfOneHundredKiB(t *testing.T) {
	directory := t.TempDir()
	body := `<domain><name>big</name><uuid>u1</uuid><vcpu>2</vcpu><metadata>` + strings.Repeat("x", 100<<10) + `</metadata></domain>`
	if err := os.WriteFile(filepath.Join(directory, "big.xml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	domains := map[string]domainXML{}
	if err := readDomainDirectory(context.Background(), directory, readSafe, domains); err != nil || domains["u1"].VCPU != 2 {
		t.Fatalf("%+v %v", domains, err)
	}
}
func TestDomainDirectoryRefusalNamesTheFile(t *testing.T) {
	directory := t.TempDir()
	if err := os.WriteFile(filepath.Join(directory, "network.xml"), []byte(`<network/>`), 0o600); err != nil {
		t.Fatal(err)
	}
	err := readDomainDirectory(context.Background(), directory, readSafe, map[string]domainXML{})
	if err == nil || !strings.Contains(err.Error(), "network.xml") {
		t.Fatalf("%v", err)
	}
	reason := inventoryReason(err)
	if !strings.HasPrefix(reason, "the libvirt domain inventory could not be read: network.xml: ") {
		t.Fatal(reason)
	}
	if long := inventoryReason(os.ErrInvalid); len(long) > 220 {
		t.Fatal(long)
	}
}
func TestDomainDirectoryBoundIsTheSharedProofBound(t *testing.T) {
	directory := t.TempDir()
	body := `<domain><name>big</name><uuid>u1</uuid><vcpu>2</vcpu><metadata>` + strings.Repeat("x", domainProofBound) + `</metadata></domain>`
	if err := os.WriteFile(filepath.Join(directory, "big.xml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	err := readDomainDirectory(context.Background(), directory, readSafe, map[string]domainXML{})
	if err == nil || !strings.Contains(err.Error(), "big.xml") {
		t.Fatalf("%v", err)
	}
}
func TestUnreadReasonNamesTheInventoryOnlyWhenItIsTheOnlyUnreadFact(t *testing.T) {
	inventory := inventoryReason(errors.New("network.xml: unrecognized libvirt domain inventory"))
	if got := unreadReason(preflight.Facts{MemoryKnown: true, DiskKnown: true}, inventory); got != inventory {
		t.Fatal(got)
	}
	if got := unreadReason(preflight.Facts{}, inventory); !strings.Contains(got, "kernel capacity facts") {
		t.Fatal(got)
	}
	if got := unreadReason(preflight.Facts{CPUKnown: true, MemoryKnown: true, DiskKnown: true}, ""); got != "" {
		t.Fatal(got)
	}
}

func TestMarkedDomainCapacityUsesTheLargerLiveOrConfiguredBudget(t *testing.T) {
	domain := func(unit, value string) string {
		return `<domain><name>guest</name><uuid>test-uuid</uuid><vcpu>4</vcpu><memory unit="` + unit + `">` + value +
			`</memory><metadata><owner xmlns="` + substrate.OwnershipNamespace + `"/></metadata></domain>`
	}
	domains := map[string]domainXML{}
	for _, record := range []string{domain("MiB", "512"), `<domstatus>` + domain("GiB", "1") + `</domstatus>`} {
		if err := mergeDomain(domains, []byte(record)); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name   string
		wanted []preflight.Allocation
		budget preflight.Quantities
	}{
		{"all reservations", nil, preflight.Quantities{CPU: 4, Memory: 1 << 30}},
		{"only uncredited memory", []preflight.Allocation{{Domain: "guest", UUID: "test-uuid", Quantities: preflight.Quantities{Memory: 512 << 20}}}, preflight.Quantities{Memory: 512 << 20}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := foreignBudget(domains, tc.wanted)
			if err != nil || got != tc.budget {
				t.Fatalf("foreign budget = %+v (%v), want %+v", got, err, tc.budget)
			}
		})
	}
	for _, record := range []string{domain("unsupported", "512"), domain("GiB", "9223372036854775807")} {
		if _, err := inventoryDomain([]byte(record)); err == nil {
			t.Fatal("unproved memory of a marked domain was admitted")
		}
	}
	unmarked := domainFile("guest", "test-uuid", "4")
	if err := mergeDomain(domains, []byte(unmarked)); err == nil {
		t.Fatal("an incomplete live record retained the marked configured budget as proof")
	}
}

func TestDomainCapacityRefusesInvalidOrOverflowingReservations(t *testing.T) {
	for _, allocation := range []preflight.Allocation{{UUID: "test"}, {Domain: "guest"}, {Domain: "guest", UUID: "test", Quantities: preflight.Quantities{Memory: -1}}} {
		if _, err := foreignBudget(nil, []preflight.Allocation{allocation}); err == nil {
			t.Fatalf("invalid projection admitted: %+v", allocation)
		}
	}
	domains := map[string]domainXML{
		"a": {Name: "one", UUID: "a", VCPU: math.MaxInt64},
		"b": {Name: "two", UUID: "b", VCPU: 1},
	}
	if _, err := foreignBudget(domains, nil); err == nil {
		t.Fatal("overflowing CPU reservations were admitted")
	}
}

func TestDomainCapacityRequiresAProvedTotalMemory(t *testing.T) {
	for _, info := range []string{"MemAvailable: 2048 kB", "MemTotal: 1024 kB\nMemAvailable: 2048 kB"} {
		facts := preflight.Facts{MemoryKnown: true, Available: preflight.Quantities{Memory: 2048 << 10}}
		observeDomainBudget(&facts, []byte(info), preflight.Quantities{Memory: 64 << 10})
		if facts.MemoryKnown || facts.MemoryLimit != nil {
			t.Fatalf("an unproved limit yielded %+v", facts)
		}
	}
}
