package inventory

import "github.com/crmarques/bootwright/internal/diagnostics"

type ListRequest struct {
	ContextName string
	Clusters    []string
	Names       []string
	// Power asks each selected Machine's own management controller what its
	// power is. It is the one thing this command contacts a host for, so it is
	// opt-in: without it the command reads local state alone.
	Power         bool
	InspectAccess bool
}

type ListResult struct {
	Context  string
	Machines []MachineRow
	// PowerRead reports whether any controller was asked at all, so a consumer
	// can tell a reading that was never taken from one that came back with no
	// answer. Both leave MachineRow.Power empty.
	PowerRead bool
	Warnings  []diagnostics.Diagnostic
}

// MachineRow is one Machine as desired state declares it and durable evidence
// proves it. Address is the effective SSH contact, empty when the Machine
// declares none, and IPs is every IP it declares, which is a different fact:
// the contact is often a DNS name, and a Machine may declare several IPs or
// none at all. Lifecycle is what this context's own operations carried the
// Machine through; Power is what its management controller answered, and stays
// empty unless a reading was asked for and a controller was reachable.
type MachineRow struct {
	Name      string
	Declared  bool
	Site      string
	Address   string
	IPs       []string
	OS        string
	Provider  string
	Clusters  []string
	Lifecycle string
	Power     string
	Session   *Access
	Placement *Access
}

type Access struct {
	User, Credential, HostKey, Privilege string
}
