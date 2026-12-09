package ceph

import (
	"errors"
	"regexp"
	"slices"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const leaseArea = "/run/bootwright/lease"

var leaseHost = regexp.MustCompile(`^native-refusal:(?:remote-run-active|lease-unsafe)@([A-Za-z0-9][A-Za-z0-9.-]{0,252})$`)

type heldLease struct {
	host string
	error
}

func (h heldLease) Unwrap() error { return h.error }

type nativeOSDIntent struct{ error }

func (r nativeOSDIntent) Unwrap() error { return r.error }

func leaseRefusals() map[string]error {
	return map[string]error{
		"remote-run-active": lifecycle.DetailRefusal{Render: func(detail string) error {
			host := leaseHostOf(detail)
			return heldLease{host, lifecycle.RemoteRunActive.Fail("a remote Ceph worker of this block, or a process it left, still holds the block's lease in "+leaseArea+" on "+hostPhrase(host)+", so this remote phase could not start",
				"wait for the remote worker on "+hostPhrase(host)+" to end, then repeat the command; restarting that host also ends it")}
		}},
		"lease-unsafe": lifecycle.DetailRefusal{Render: func(detail string) error {
			host := hostPhrase(leaseHostOf(detail))
			return cephBoundaryUnproved.Fail("the remote run lease directory "+leaseArea+" or its parent on "+host+" is a symbolic link or is not a directory only root owns and writes, so the remote phase could not start",
				"make /run/bootwright and "+leaseArea+" on "+host+" directories owned and writable by root alone, then repeat the operation")
		}},
	}
}

func leaseHostOf(detail string) string {
	if found := leaseHost.FindStringSubmatch(detail); found != nil {
		return found[1]
	}
	return ""
}

func hostPhrase(host string) string {
	if host == "" {
		return "a Ceph host"
	}
	return "the Ceph host " + host
}

func leaseFootprint(cluster, location string) reconciliation.LocatedEffect {
	return reconciliation.RemovedEffect(reconciliation.EffectConfiguration, location, "the remote run leases of "+cluster+" under "+leaseArea)
}

func inFlight(block reconciliation.Block, host string) func(lifecycle.Observation, error) (lifecycle.Observation, error) {
	return func(observation lifecycle.Observation, err error) (lifecycle.Observation, error) {
		subject := "a remote Ceph worker of " + block.Kind + "/" + block.Object
		var intent nativeOSDIntent
		switch {
		case errors.As(err, &intent):
			subject = "the open native OSD creation intent of " + block.Kind + "/" + block.Object
		case slices.ContainsFunc(diagnostics.Of(err), func(entry diagnostics.Diagnostic) bool { return entry.Code == lifecycle.RemoteRunActive.Code }):
		default:
			return observation, err
		}
		lifecycle.ClearProduced(observation.Produced)
		named := host
		if lease := (heldLease{}); errors.As(err, &lease) && lease.host != "" {
			named = lease.host
		}
		return lifecycle.Observation{Effect: reconciliation.EffectUnknown, Unknown: &lifecycle.UnknownCause{
			Kind: lifecycle.UnknownInFlight, Subject: subject, Host: named,
		}}, nil
	}
}

func frozenHost(block reconciliation.Block) string {
	r, err := DecodeHostRequest(block.Request)
	if err != nil {
		return ""
	}
	return r.Host
}

func (Capability) RemoteLeases(reconciliation.Block) bool { return true }

func (HostCapability) RemoteLeases(reconciliation.Block) bool { return true }

func (ConsumerCapability) RemoteLeases(reconciliation.Block) bool { return true }

func (SMBCapability) RemoteLeases(reconciliation.Block) bool { return true }

func (ReplicationCapability) RemoteLeases(reconciliation.Block) bool { return true }

func (SignOnCapability) RemoteLeases(reconciliation.Block) bool { return true }
