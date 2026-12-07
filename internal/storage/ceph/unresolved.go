package ceph

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func (Capability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return lifecycle.Unresolved{}, false
	}
	subject, host := coreSubject(r, block.Object), evidenceHost(r)
	if len(data) == 0 {
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownUnanswered, Subject: orchestratorSubject(r), Host: host}.Unresolved(), true
	}
	e, err := decodeEvidence(data)
	if err != nil {
		cause := lifecycle.Undecodable(subject, err)
		cause.Host = host
		return cause.Unresolved(), true
	}
	removal := verb == reconciliation.Destroy
	r.Owner, r.FSID = e.Owner, FSIDFor(e.Owner, r.Cluster)
	effect, refused := readEvidence(e, r, block.RequestDigest, removal)
	if refused.message == "" {
		if effect == reconciliation.EffectCompleted && !removal && bindsMgmtGatewayCertificate(r) {
			return lifecycle.Drifted(verb, subject, host, cephEvidenceUnproved.Fail("the certificate the management gateway endpoint serves is not the one its bound leaf names", ""))
		}
		return lifecycle.Unresolved{}, false
	}
	if cause, held := foreignCause(e, r, subject, host, block.Object); held {
		return cause.Unresolved(), true
	}
	present := e.Exists || e.Partial || e.Ready
	if _, monitors := servicePlacement(r, "mon"); present && monitors > 0 && 2*len(e.Monitors) <= monitors {
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownUnanswered, Subject: "the monitor quorum of Ceph cluster " + r.Cluster, Host: host,
			Detail: strconv.Itoa(len(e.Monitors)) + " of " + strconv.Itoa(monitors) + " frozen monitors answered and the cluster health reads " + strconv.Quote(e.Health)}.Unresolved(), true
	}
	if len(e.Hosts) == 0 && len(hostNames(r)) != 0 {
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownUnanswered, Subject: orchestratorSubject(r), Host: host, Detail: "it listed no hosts of the " + strconv.Itoa(len(hostNames(r))) + " the request froze"}.Unresolved(), true
	}
	if documents := unitDocuments(r); e.Ready && len(e.Daemons) == 0 && len(documents) != 0 {
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownUnanswered, Subject: orchestratorSubject(r), Host: host, Detail: "it listed no daemons of the " + strconv.Itoa(len(documents)) + " service documents the request froze"}.Unresolved(), true
	}
	if refused.contradictory {
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownContradictory, Subject: subject, Host: host, Detail: refused.message}.Unresolved(), true
	}
	return lifecycle.Drifted(verb, subject, host, cephEvidenceUnproved.Fail(refused.message, ""))
}

func foreignCause(e Evidence, r Request, subject, host, object string) (lifecycle.UnknownCause, bool) {
	cluster := "Ceph cluster " + cmp.Or(e.FSID, "with no FSID")
	switch {
	case e.Owner == "":
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownForeign, Subject: cluster, Host: host, Detail: "its evidence names no owner, so Bootwright did not bootstrap it"}, true
	case e.FSID != FSIDFor(e.Owner, r.Cluster):
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownForeign, Subject: cluster, Host: host,
			Detail: "its FSID is not the " + FSIDFor(e.Owner, r.Cluster) + " that the owner " + e.Owner + " derives for Ceph cluster " + r.Cluster}, true
	case (e.Exists || e.Partial || e.Ready) && !e.Owned && r.Action == "cluster":
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownForeign, Subject: cluster, Host: host, Detail: "it exists but no ownership this block recognizes marks it"}, true
	case (e.Exists || e.Partial || e.Ready) && !e.Owned:
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownForeign, Subject: subject, Host: host, Detail: foreignResource(e) + " exists on " + cluster + " but no ownership this block recognizes marks it"}, true
	}
	return lifecycle.UnknownCause{}, false
}

func foreignResource(e Evidence) string {
	switch {
	case e.Client != "":
		return "client " + e.Client
	case e.Resource.ID != "" && e.Resource.Path != "":
		return "resource " + e.Resource.ID + " at " + e.Resource.Path
	case e.Resource.ID != "":
		return "resource " + e.Resource.ID
	case e.Resource.Path != "":
		return "resource at " + e.Resource.Path
	}
	return "the resource"
}

func bindsMgmtGatewayCertificate(r Request) bool {
	return r.Action == "service" && r.Service != nil && slices.ContainsFunc(r.Service.Bindings, mgmtGatewayCertificate)
}

func coreSubject(r Request, object string) string { return "Ceph " + subjectOf(r, object) }

func orchestratorSubject(r Request) string {
	return "the cephadm orchestrator of Ceph cluster " + r.Cluster
}

func evidenceHost(r Request) string {
	at := slices.IndexFunc(r.Hosts, func(h Host) bool { return h.Name == r.Bootstrap })
	if at < 0 && len(r.Hosts) != 0 {
		at = 0
	}
	if at >= 0 {
		return hostLabel(r.Hosts[at])
	}
	return machineLabel(r.Controller)
}

func hostLabel(h Host) string {
	if h.Machine == "" {
		return machineLabel(h.Name)
	}
	if h.Address == "" {
		return "Machine " + h.Machine
	}
	return "Machine " + h.Machine + " at " + h.Address
}

func machineLabel(name string) string {
	if name == "" {
		return "its controller"
	}
	return "Machine " + name
}

func unreadCause(r Request, object string, data json.RawMessage) *lifecycle.UnknownCause {
	if len(data) == 0 {
		return &lifecycle.UnknownCause{Kind: lifecycle.UnknownUnanswered, Subject: orchestratorSubject(r), Host: evidenceHost(r)}
	}
	if _, err := decodeEvidence(data); err != nil {
		cause := lifecycle.Undecodable(coreSubject(r, object), err)
		cause.Host = evidenceHost(r)
		return cause
	}
	return nil
}

func hostSubject(r HostRequest) string { return "Ceph host " + r.Host + " of " + r.Cluster.Cluster }

func hostPlacement(r HostRequest) string {
	target, _ := r.target()
	return hostLabel(target)
}

func hostUnknown(r HostRequest, data json.RawMessage) lifecycle.Observation {
	return lifecycle.Observation{Effect: reconciliation.EffectUnknown, Evidence: data, Unknown: unreadEvidence(hostSubject(r), hostPlacement(r), data, func(b []byte) error {
		_, err := reconciliation.DecodeEvidence[HostEvidence](b, maxHostEvidence, "Ceph host")
		return err
	})}
}

func unreadEvidence(subject, host string, data json.RawMessage, decode func([]byte) error) *lifecycle.UnknownCause {
	if len(data) == 0 {
		return &lifecycle.UnknownCause{Kind: lifecycle.UnknownUnanswered, Subject: subject, Host: host}
	}
	if err := decode(data); err != nil {
		cause := lifecycle.Undecodable(subject, err)
		cause.Host = host
		return cause
	}
	return nil
}

func machinesHost(machines []string, controller string) string {
	if len(machines) != 0 {
		return machineLabel(machines[0])
	}
	return machineLabel(controller)
}

func (HostCapability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	r, err := DecodeHostRequest(block.Request)
	if err != nil {
		return lifecycle.Unresolved{}, false
	}
	subject, host := hostSubject(r), hostPlacement(r)
	if observed := hostUnknown(r, data); observed.Unknown != nil {
		return observed.Unknown.Unresolved(), true
	}
	e, err := decodeHostEvidence(data, block.RequestDigest)
	if err != nil {
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownContradictory, Subject: subject, Host: host, Detail: firstMessage(err)}.Unresolved(), true
	}
	derived := FSIDFor(e.Owner, r.Cluster.Cluster)
	r.Cluster.Owner, r.Cluster.FSID, r.Cluster.Image = e.Owner, derived, e.Image
	switch {
	case e.Owner == "" || e.FSID != derived:
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownForeign, Subject: subject, Host: host,
			Detail: "its FSID " + e.FSID + " is not the " + derived + " that its owner " + strconv.Quote(e.Owner) + " derives for Ceph cluster " + r.Cluster.Cluster}.Unresolved(), true
	case e.Host != r.Host:
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownContradictory, Subject: subject, Host: host, Detail: "its evidence describes host " + e.Host + ", not " + r.Host}.Unresolved(), true
	}
	if verb == reconciliation.Destroy {
		return hostRemovalDrift(e, r, subject, host)
	}
	switch {
	case e.Removed:
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownContradictory, Subject: subject, Host: host, Detail: "its evidence reports the host's preparation released, which no apply observation reads"}.Unresolved(), true
	case hostEffect(e, r) == reconciliation.EffectUnknown:
		return lifecycle.Drifted(verb, subject, host, cephEvidenceUnproved.Fail(e.preparedRefusal(r), ""))
	}
	return lifecycle.Unresolved{}, false
}

func hostRemovalDrift(e HostEvidence, r HostRequest, subject, host string) (lifecycle.Unresolved, bool) {
	switch {
	case e.NativeRemoved && !retained(e, r):
		return lifecycle.Drifted(reconciliation.Destroy, subject, host, cephEvidenceUnproved.Fail("it reports the native cleanup done while the host still reports prepared state", ""))
	case !e.NativeRemoved && (!e.empty() || e.Removed):
		return lifecycle.Drifted(reconciliation.Destroy, subject, host, cephEvidenceUnproved.Fail("native Ceph state of the FSID remains on the host", ""))
	}
	return lifecycle.Unresolved{}, false
}

func firstMessage(err error) string {
	if found := diagnostics.Of(err); len(found) != 0 {
		return found[0].Message
	}
	return err.Error()
}

func (PhysicalRetirementCapability) Unresolved(reconciliation.Verb, reconciliation.Block, json.RawMessage, []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	return lifecycle.Unresolved{}, false
}

func (HostCapability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.CephCluster)
}

func (PhysicalRetirementCapability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.CephCluster)
}
