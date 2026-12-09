package preflightlocal

import (
	"encoding/xml"
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/crmarques/bootwright/internal/storage/preflight"
	"github.com/crmarques/bootwright/internal/substrate"
)

const domainProofBound = 1 << 20

type domainXML struct {
	Name   string `xml:"name"`
	UUID   string `xml:"uuid"`
	VCPU   int64  `xml:"vcpu"`
	Memory []struct {
		Unit string `xml:"unit,attr"`
		Size string `xml:",chardata"`
	} `xml:"memory"`
	Owners []struct {
		XMLName xml.Name
	} `xml:"metadata>owner"`
	configuredMemory int64
	memoryKnown      bool
	marked           bool
	Disks            []struct {
		Type   string `xml:"type,attr"`
		Device string `xml:"device,attr"`
		Source struct {
			File string `xml:"file,attr"`
		} `xml:"source"`
	} `xml:"devices>disk"`
}

func parseMemory(data []byte) (int64, bool) { return parseMemoryKey(data, "MemAvailable:") }
func parseMemoryKey(data []byte, key string) (int64, bool) {
	var available int64
	found := false
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || fields[0] != key {
			continue
		}
		if found || len(fields) != 3 || fields[2] != "kB" {
			return 0, false
		}
		number, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || number < 0 || number > math.MaxInt64/1024 {
			return 0, false
		}
		available = number * 1024
		found = true
	}
	return available, found
}
func inventoryReason(err error) string {
	cause := err.Error()
	if len(cause) > 160 {
		cause = strings.ToValidUTF8(cause[:160], "")
	}
	return "the libvirt domain inventory could not be read: " + cause
}
func inventoryDomain(data []byte) (domainXML, error) {
	var value struct {
		XMLName xml.Name
		domainXML
		Domain domainXML `xml:"domain"`
	}
	if err := xml.Unmarshal(data, &value); err != nil {
		return domainXML{}, err
	}
	domain := value.domainXML
	switch value.XMLName.Local {
	case "domain":
	case "domstatus":
		domain = value.Domain
	default:
		return domainXML{}, errors.New("unrecognized libvirt domain inventory")
	}
	if domain.Name == "" || domain.UUID == "" || domain.VCPU <= 0 {
		return domainXML{}, errors.New("libvirt inventory omits domain identity or CPU budget")
	}
	if len(domain.Memory) == 1 {
		domain.configuredMemory, domain.memoryKnown = domainMemory(domain.Memory[0].Size, domain.Memory[0].Unit)
	}
	for _, owner := range domain.Owners {
		domain.marked = domain.marked || owner.XMLName.Space == substrate.OwnershipNamespace
	}
	if domain.marked && !domain.memoryKnown {
		return domainXML{}, errors.New("marked libvirt domain has an unproved configured memory budget")
	}
	return domain, nil
}
func domainMemory(size, unit string) (int64, bool) {
	var multiplier int64
	switch strings.ToLower(unit) {
	case "b", "bytes":
		multiplier = 1
	case "", "kib":
		multiplier = 1 << 10
	case "mib":
		multiplier = 1 << 20
	case "gib":
		multiplier = 1 << 30
	default:
		return 0, false
	}
	number, err := strconv.ParseInt(strings.TrimSpace(size), 10, 64)
	if err != nil || number <= 0 || number > math.MaxInt64/multiplier {
		return 0, false
	}
	return number * multiplier, true
}

func foreignBudget(domains map[string]domainXML, allocations []preflight.Allocation) (preflight.Quantities, error) {
	wanted := map[string]preflight.Allocation{}
	for _, allocation := range allocations {
		if allocation.UUID == "" || allocation.Domain == "" {
			return preflight.Quantities{}, errors.New("projected domain identity is missing")
		}
		if allocation.Quantities.Memory < 0 {
			return preflight.Quantities{}, errors.New("projected domain memory is invalid")
		}
		wanted[allocation.UUID] = allocation
	}
	var total preflight.Quantities
	for uuid, domain := range domains {
		cpus, memory := domain.VCPU, int64(0)
		if domain.marked {
			memory = domain.configuredMemory
		}
		if allocation, found := wanted[uuid]; found {
			if allocation.Domain != domain.Name {
				return preflight.Quantities{}, errors.New("a foreign domain holds the projected UUID")
			}
			cpus = 0
			memory = max(0, memory-allocation.Quantities.Memory)
		}
		if domain.VCPU <= 0 || total.CPU > math.MaxInt64-cpus || total.Memory > math.MaxInt64-memory {
			return preflight.Quantities{}, errors.New("configured libvirt capacity budget is invalid or overflows")
		}
		total.CPU += cpus
		total.Memory += memory
	}
	return total, nil
}

func observeDomainBudget(facts *preflight.Facts, meminfo []byte, charged preflight.Quantities) {
	if facts.CPUKnown {
		facts.Available.CPU = max(0, facts.Available.CPU-charged.CPU)
	}
	if !facts.MemoryKnown {
		return
	}
	total, known := parseMemoryKey(meminfo, "MemTotal:")
	if !known || total < facts.Available.Memory {
		facts.MemoryKnown = false
		return
	}
	limit := max(0, total-charged.Memory)
	facts.MemoryLimit = &limit
}

func mergeDomain(domains map[string]domainXML, data []byte) error {
	domain, err := inventoryDomain(data)
	if err != nil {
		return err
	}
	if old, found := domains[domain.UUID]; found {
		if old.Name != domain.Name {
			return errors.New("libvirt inventory contradicts domain identity")
		}
		domain.VCPU = max(old.VCPU, domain.VCPU)
		domain.configuredMemory = max(old.configuredMemory, domain.configuredMemory)
		domain.marked = old.marked || domain.marked
		domain.memoryKnown = old.memoryKnown && domain.memoryKnown
		if domain.marked && !domain.memoryKnown {
			return errors.New("marked libvirt domain has an unproved configured or active memory budget")
		}
	}
	domains[domain.UUID] = domain
	return nil
}
