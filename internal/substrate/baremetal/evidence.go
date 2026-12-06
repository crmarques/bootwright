package baremetal

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	machineref "github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

const maxEvidenceBytes = 64 << 10

// maxIdentityCharacters bounds a reported UUID and serial, counted in
// characters once their surrounding space is trimmed, as the adapter that
// publishes them bounds them.
const maxIdentityCharacters = 128

// Evidence is the only result shape this adapter may return. It records what
// the controller said the machine is, so a later operation can compare the
// machine it finds with the machine this block proved, and nothing secret.
type Evidence struct {
	Absent bool `json:"absent"`
	// Addresses is the complete hardware inventory the controller reported. An
	// inventory it could not read in full is reported as no inventory at all,
	// because a partial one cannot prove this is the declared machine.
	Addresses     []string                   `json:"addresses"`
	Manufacturer  string                     `json:"manufacturer"`
	Model         string                     `json:"model"`
	Postcondition bool                       `json:"postcondition"`
	Power         string                     `json:"power"`
	Request       string                     `json:"request"`
	RootVolume    *substrate.RootVolumeProof `json:"rootVolume,omitempty"`
	Serial        string                     `json:"serial"`
	UUID          string                     `json:"uuid"`
}

// ValidatePresence accepts evidence only when it proves the exact machine the
// request names answered: its controller reachable with the bound credential,
// an identity recorded, a power state read, and a complete inventory reporting
// exactly the declared addresses.
func ValidatePresence(data []byte, request Request, digest string) error {
	_, err := validatePresence(data, request, digest, false)
	return err
}

// validatePresence can describe a differing address set to the live observer.
// A proof's recorded diagnostic is independent of that live inventory detail.
func validatePresence(data []byte, request Request, digest string, live bool) (string, error) {
	evidence, err := decodeEvidence(data, digest)
	if err != nil {
		return "", err
	}
	if !evidence.Postcondition || evidence.Absent {
		return "", baremetalPostconditionUnproved.Fail("the machine adapter did not prove its postcondition", "")
	}
	proved, fault := reportedIdentity(evidence)
	if fault != "" {
		return "", baremetalControllerReport.Fail("the management controller at "+request.Controller.Endpoint+" reported "+fault, "")
	}
	if !proved.Present() {
		return "", baremetalControllerReport.Fail("the management controller reported no identity for this machine", "")
	}
	if evidence.Power == "" {
		return "", baremetalControllerReport.Fail("the management controller reported no power state", "")
	}
	wanted := request.Addresses()
	reported := slices.Compact(slices.Sorted(slices.Values(evidence.Addresses)))
	if !slices.Equal(reported, wanted) {
		detail := ""
		if live {
			detail = machineref.DescribeMACDifference(wanted, reported)
		}
		return detail, baremetalInventoryMismatch.Fail("the machine does not report exactly the hardware addresses this Machine declares", "")
	}
	if len(wanted) == 0 {
		return "", baremetalAddressesUndeclared.Fail("the machine request declares no hardware address to prove it by", "")
	}
	if request.RootVolumeRef != nil && (evidence.RootVolume == nil || !request.RootVolumeRef.Matches(*evidence.RootVolume)) || request.RootVolumeRef == nil && evidence.RootVolume != nil {
		return "", baremetalInventoryMismatch.Fail("the machine proof does not identify the requested logical root volume", "")
	}
	return "", nil
}

// ValidateAbsence accepts evidence only when the removal proved it took its
// claim back. This block created nothing on the machine, so there is nothing
// on it to observe gone: what the inverse proves is that it removed nothing,
// and the machine and its installed system are retained exactly as they were.
func ValidateAbsence(data []byte, digest string) error {
	evidence, err := decodeEvidence(data, digest)
	if err != nil {
		return err
	}
	if !evidence.Postcondition || !evidence.Absent {
		return baremetalPostconditionUnproved.Fail("the machine adapter did not prove its removal", "")
	}
	if evidence.RootVolume != nil || len(evidence.Addresses) != 0 || evidence.UUID != "" || evidence.Serial != "" {
		return baremetalInventoryMismatch.Fail("a removal that retains the machine reports nothing about it", "")
	}
	return nil
}

// ProvedIdentity reads the identity one presence proof recorded. It reads the
// evidence as strictly as the proof accepted it, without the request digest
// the proof was bound to, and refuses anything that is not a proof of a
// present machine with an identity the evidence may carry.
func ProvedIdentity(data []byte) (machineref.HardwareIdentity, error) {
	identity, fault, err := provedIdentity(data)
	if fault != "" {
		return machineref.HardwareIdentity{}, baremetalIdentityUnproved.Fail("the machine evidence records "+fault, "")
	}
	return identity, err
}

// provedIdentity is ProvedIdentity with a recorded identity the evidence may
// not carry named apart, so a reader can say which field it refused.
func provedIdentity(data []byte) (machineref.HardwareIdentity, string, error) {
	evidence, err := decodeStrict(data)
	if err != nil {
		return machineref.HardwareIdentity{}, "", err
	}
	if !evidence.Postcondition || evidence.Absent {
		return machineref.HardwareIdentity{}, "", baremetalIdentityUnproved.Fail("the machine evidence proves no identity", "")
	}
	identity, fault := reportedIdentity(evidence)
	if fault != "" {
		return machineref.HardwareIdentity{}, fault, nil
	}
	if !identity.Present() {
		return machineref.HardwareIdentity{}, "", baremetalIdentityUnproved.Fail("the machine evidence proves no identity", "")
	}
	return identity, "", nil
}

// reportedIdentity is the UUID and serial a proof carries, each without its
// surrounding space. Both are what a management controller reported, and a pin
// carries them into every later comparison and refusal, so a value longer than
// the bound or holding any character that is not printable is refused, named by
// its Redfish property and never by its value.
func reportedIdentity(evidence Evidence) (machineref.HardwareIdentity, string) {
	identity := machineref.HardwareIdentity{UUID: strings.TrimSpace(evidence.UUID), Serial: strings.TrimSpace(evidence.Serial)}
	for _, field := range []struct{ property, value string }{{"UUID", identity.UUID}, {"SerialNumber", identity.Serial}} {
		if utf8.RuneCountInString(field.value) > maxIdentityCharacters {
			return machineref.HardwareIdentity{}, "a " + field.property + " longer than " + strconv.Itoa(maxIdentityCharacters) + " characters"
		}
		if strings.IndexFunc(field.value, notPrintable) >= 0 {
			return machineref.HardwareIdentity{}, "a " + field.property + " holding a character that is not printable"
		}
	}
	if evidence.RootVolume != nil {
		if !evidence.RootVolume.Valid() {
			return machineref.HardwareIdentity{}, "an invalid root-volume proof"
		}
		identity.RootVolume = *evidence.RootVolume
	}
	return identity, ""
}

func notPrintable(r rune) bool { return !unicode.IsPrint(r) }

const reprove = "destroy and apply this context so the machine is proved again"

// PinnedIdentity is the identity the context's current apply proved for one
// Machine: the evidence of its done bare-metal block, recorded by the attempt
// or the resolution that proved it. A done block that carries no evidence,
// and a Machine this capability never proved, pin nothing.
func PinnedIdentity(machine string, blocks []lifecycle.BlockEvidence) (machineref.HardwareIdentity, bool, error) {
	for _, block := range blocks {
		if block.Implementation != Implementation || block.Verb != reconciliation.Apply || block.State != reconciliation.BlockDone {
			continue
		}
		if len(block.Evidence) == 0 || bytes.Equal(block.Evidence, []byte("null")) {
			return machineref.HardwareIdentity{}, false, nil
		}
		identity, fault, err := provedIdentity(block.Evidence)
		switch {
		case fault != "":
			return machineref.HardwareIdentity{}, false, baremetalIdentityUnproved.Fail(
				"the proof that pins Machine/"+machine+" records "+fault, reprove)
		case err != nil:
			return machineref.HardwareIdentity{}, false, baremetalIdentityUnproved.Fail(
				"the proof that pins Machine/"+machine+" cannot be read", reprove)
		}
		return identity, true, nil
	}
	return machineref.HardwareIdentity{}, false, nil
}

func decodeEvidence(data []byte, digest string) (Evidence, error) {
	evidence, err := decodeStrict(data)
	if err != nil {
		return Evidence{}, err
	}
	if evidence.Request != digest {
		return Evidence{}, baremetalEvidenceMismatch.Fail("the machine evidence names another request", "")
	}
	return evidence, nil
}

func decodeStrict(data []byte) (Evidence, error) {
	return reconciliation.DecodeEvidence[Evidence](data, maxEvidenceBytes, "machine")
}
