package libvirt

import (
	"context"
	"strings"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

// HostGuests is the provider host's unrecorded quiescence probe, never evidence.
type HostGuests struct {
	NetworkGuests []GuestListing `json:"networkGuests"`
	Postcondition bool           `json:"postcondition"`
	Request       string         `json:"request"`
	Trunks        []GuestListing `json:"trunks"`
}

type GuestListing struct {
	Foreign        []string `json:"foreign"`
	GuestsAnswered bool     `json:"guestsAnswered"`
	More           bool     `json:"more"`
	Name           string   `json:"name"`
}

func decodeHostGuests(data []byte, digest string) (HostGuests, error) {
	guests, err := reconciliation.DecodeEvidence[HostGuests](data, maxEvidenceBytes, "provider host guests")
	if err != nil {
		return HostGuests{}, err
	}
	if guests.Request != digest {
		return HostGuests{}, libvirtEvidenceMismatch.Fail("the provider host guests name another request", "")
	}
	return guests, nil
}

// Quiescent refuses a foreign domain on an owned network or trunk before a
// removal registers; the destroy role asserts the same again at run time.
func (c HostCapability) Quiescent(ctx context.Context, probe lifecycle.Probe) (lifecycle.Quiescence, error) {
	execution := probe.Execution()
	request, err := c.prepare(ctx, execution)
	if err != nil {
		return lifecycle.Quiescence{}, err
	}
	canonical, err := request.Canonical()
	if err != nil {
		return lifecycle.Quiescence{}, err
	}
	unproved := lifecycle.Quiescence{State: lifecycle.Unproved, Reason: "the provider host did not prove which domains its networks and trunks carry",
		Remedy: "restore libvirt on the provider host"}
	result, err := c.runner.Run(ctx, lifecycle.RunFor(execution, lifecycle.Invocation{
		Implementation: HostImplementation, Operation: "observe", Variable: hostVariable,
		Canonical: canonical, Placement: request.Placement, Values: map[string]string{"quiescence": "true", "creator": probe.ApplyOperation, "machines": strings.Join(probe.Machines, ",")},
	}))
	if err != nil {
		return unproved, ctx.Err()
	}
	guests, err := decodeHostGuests(result.Evidence, execution.Block.RequestDigest)
	if err != nil {
		return unproved, nil
	}
	unanswered := false
	for _, listed := range []struct {
		kind     string
		listings []GuestListing
	}{{"network", guests.NetworkGuests}, {"trunk", guests.Trunks}} {
		for _, listing := range listed.listings {
			if len(listing.Foreign) != 0 {
				domain := "domain " + listing.Foreign[0]
				if strings.HasPrefix(listing.Foreign[0], "Machine ") {
					domain = "the domain of " + listing.Foreign[0] + ", which this removal does not remove,"
				}
				reason := listed.kind + " " + listing.Name + " carries " + domain
				if listing.More {
					reason = listed.kind + " " + listing.Name + " carries more domains than the probe lists, among them " + domain
				}
				return lifecycle.Quiescence{State: lifecycle.Live, Reason: strings.TrimSuffix(reason, ","),
					Remedy: "stop " + domain + " or detach it from " + listed.kind + " " + listing.Name + " on the provider host"}, nil
			}
			unanswered = unanswered || !listing.GuestsAnswered
		}
	}
	if unanswered {
		unproved.Unanswered = true
		return unproved, nil
	}
	return lifecycle.Quiescence{State: lifecycle.Quiescent, Reason: "no other domain is plugged into its networks or trunks"}, nil
}
