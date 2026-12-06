package main

import (
	"encoding/json"

	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate/libvirt"
)

// hostGuests answers the provider host's quiescence probe, which the observe
// role publishes in place of its evidence when the run asks for it, with the
// given domains foreign to the context plugged into its one network.
func hostGuests(request lifecycle.RunRequest, foreign ...string) (lifecycle.RunResult, bool) {
	if request.MaterialValues["quiescence"] != "true" {
		return lifecycle.RunResult{}, false
	}
	data, err := json.Marshal(libvirt.HostGuests{Request: request.Digest, Trunks: []libvirt.GuestListing{},
		NetworkGuests: []libvirt.GuestListing{{Name: "lab", GuestsAnswered: true, Foreign: append([]string{}, foreign...)}}})
	if err != nil {
		panic(err)
	}
	return lifecycle.RunResult{Outcome: reconciliation.OutcomeUnchanged, Evidence: data}, true
}
