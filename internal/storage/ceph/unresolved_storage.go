package ceph

import (
	"cmp"
	"encoding/json"
	"strconv"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

func foreignClusterCause(fsid, owner, derived, host, what string) lifecycle.UnknownCause {
	cluster := "Ceph cluster " + cmp.Or(fsid, "with no FSID")
	if owner == "" {
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownForeign, Subject: cluster, Host: host, Detail: "its evidence names no owner, so Bootwright did not bootstrap it"}
	}
	return lifecycle.UnknownCause{Kind: lifecycle.UnknownForeign, Subject: cluster, Host: host,
		Detail: "its " + what + "FSID " + strconv.Quote(fsid) + " is not the " + derived + " that its owner " + owner + " derives"}
}

func refusalCause(verb reconciliation.Verb, refused evidenceRefusal, subject, host string) (lifecycle.Unresolved, bool) {
	if refused.contradictory {
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownContradictory, Subject: subject, Host: host, Detail: refused.message}.Unresolved(), true
	}
	return lifecycle.Drifted(verb, subject, host, cephEvidenceUnproved.Fail(refused.message, ""))
}

func replicationSubject(r ReplicationRequest) string { return "Ceph replication " + r.Object }

func replicationUnread(r ReplicationRequest, data json.RawMessage) *lifecycle.UnknownCause {
	return unreadEvidence(replicationSubject(r), machinesHost(r.Primary.Machines, r.Controller), data, func(b []byte) error {
		_, err := decodeReplicationEvidence(b)
		return err
	})
}

func (ReplicationCapability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	r, err := DecodeReplicationRequest(block.Request)
	if err != nil || verb != reconciliation.Apply {
		return lifecycle.Unresolved{}, false
	}
	if cause := replicationUnread(r, data); cause != nil {
		return cause.Unresolved(), true
	}
	e, _ := decodeReplicationEvidence(data)
	subject, host := replicationSubject(r), machinesHost(r.Primary.Machines, r.Controller)
	switch primary, secondary := FSIDFor(e.Owner, r.Primary.Cluster), FSIDFor(e.Owner, r.Secondary.Cluster); {
	case e.Owner == "" || e.PrimaryFSID != primary:
		return foreignClusterCause(e.PrimaryFSID, e.Owner, primary, host, "primary ").Unresolved(), true
	case e.SecondaryFSID != secondary:
		return foreignClusterCause(e.SecondaryFSID, e.Owner, secondary, host, "secondary ").Unresolved(), true
	case e.Exists && !e.Owned:
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownForeign, Subject: subject, Host: host, Detail: "the replicated pool pair exists but no ownership this block recognizes marks it"}.Unresolved(), true
	}
	if _, refused := readReplicationEvidence(e, r, e.Owner, block.RequestDigest); refused.message != "" {
		return refusalCause(verb, refused, subject, host)
	}
	return lifecycle.Unresolved{}, false
}

func smbResourceSubject(r SMBRequest) string {
	return "Ceph SMB resource " + cmp.Or(smbResourceName(r), r.Object)
}

func smbUnread(r SMBRequest, data json.RawMessage) *lifecycle.UnknownCause {
	return unreadEvidence(smbResourceSubject(r), machinesHost(r.Machines, r.Controller), data, func(b []byte) error {
		_, err := decodeSMBEvidence(b)
		return err
	})
}

func (SMBCapability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	r, err := DecodeSMBRequest(block.Request)
	if err != nil || verb != reconciliation.Apply {
		return lifecycle.Unresolved{}, false
	}
	if cause := smbUnread(r, data); cause != nil {
		return cause.Unresolved(), true
	}
	e, _ := decodeSMBEvidence(data)
	subject, host := smbResourceSubject(r), machinesHost(r.Machines, r.Controller)
	derived := FSIDFor(e.Owner, r.Cluster)
	_, refused := readSMBEvidence(e, r, e.Owner, derived, block.RequestDigest, false)
	if refused.message == "" {
		return lifecycle.Unresolved{}, false
	}
	switch {
	case e.Owner == "" || e.FSID != derived:
		return foreignClusterCause(e.FSID, e.Owner, derived, host, "").Unresolved(), true
	case (e.Exists || e.Partial || e.Ready) && !e.Owned:
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownForeign, Subject: subject, Host: host, Detail: "it exists but no ownership this block recognizes marks it"}.Unresolved(), true
	case e.Ready && e.Owned && len(e.Daemons) == 0 && r.Service != nil && smbDaemonRefusal(e, r) != "":
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownUnanswered, Subject: "the SMB daemons of " + subject, Host: host, Detail: "it listed no daemons of the " + r.Service.Name + " service"}.Unresolved(), true
	}
	return refusalCause(verb, refused, subject, host)
}

func consumerSubject(r ConsumerRequest) string { return "Ceph consumer " + r.Name }

func consumerUnread(r ConsumerRequest, data json.RawMessage) *lifecycle.UnknownCause {
	return unreadEvidence(consumerSubject(r), machinesHost(r.Machines, r.Controller), data, func(b []byte) error {
		_, err := decodeConsumerEvidence(b)
		return err
	})
}

func (ConsumerCapability) Unresolved(verb reconciliation.Verb, block reconciliation.Block, data json.RawMessage, _ []lifecycle.OwnedBlock) (lifecycle.Unresolved, bool) {
	r, err := DecodeConsumerRequest(block.Request)
	if err != nil || verb != reconciliation.Apply {
		return lifecycle.Unresolved{}, false
	}
	if cause := consumerUnread(r, data); cause != nil {
		return cause.Unresolved(), true
	}
	e, _ := decodeConsumerEvidence(data)
	subject, host := consumerSubject(r), machinesHost(r.Machines, r.Controller)
	derived := FSIDFor(e.Owner, r.Cluster)
	if e.Owner == "" || e.FSID != derived {
		return foreignClusterCause(e.FSID, e.Owner, derived, host, "").Unresolved(), true
	}
	effect, refused := readExportEvidence(e, r, e.Owner, block.RequestDigest)
	switch {
	case refused.message != "":
		return refusalCause(verb, refused, subject, host)
	case effect == reconciliation.EffectCompleted:
		return lifecycle.Drifted(verb, "the external details of "+subject, host, cephEvidenceMismatch.Fail("the details the observation returned are incomplete or inconsistent", ""))
	}
	return lifecycle.Unresolved{}, false
}

func signOnSubject(r SignOnRequest) string { return "Ceph sign-on " + r.Object + " of " + r.Cluster }

func signOnUnread(r SignOnRequest, data json.RawMessage) *lifecycle.UnknownCause {
	return unreadEvidence(signOnSubject(r), machinesHost(r.Machines, r.Controller), data, func(b []byte) error {
		if suspensionRecorded(b) {
			_, err := reconciliation.DecodeEvidence[SignOnSuspensionEvidence](b, maxSuspensionEvidence, "Ceph sign-on suspension")
			return err
		}
		_, err := decodeEvidence(b)
		return err
	})
}

func suspensionRecorded(data []byte) bool {
	fields, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](data, maxSuspensionEvidence, "Ceph sign-on members")
	return err == nil && string(fields["version"]) == strconv.Quote(SignOnSuspensionVersion)
}

func signOnRecorded(r SignOnRequest, block reconciliation.Block, data json.RawMessage) (lifecycle.Unresolved, bool) {
	subject, host := signOnSubject(r), machinesHost(r.Machines, r.Controller)
	if cause := signOnUnread(r, data); cause != nil {
		return cause.Unresolved(), true
	}
	if suspensionRecorded(data) {
		return signOnSuspendedReading(subject, host, block, data)
	}
	e, _ := decodeEvidence(data)
	derived := FSIDFor(e.Owner, r.Cluster)
	switch {
	case e.Owner == "" || e.FSID != derived:
		return foreignClusterCause(e.FSID, e.Owner, derived, host, "").Unresolved(), true
	case (e.Exists || e.Partial || e.Ready) && !e.Owned:
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownForeign, Subject: subject, Host: host, Detail: "its oauth2-proxy service exists but no ownership this block recognizes marks it"}.Unresolved(), true
	case e.Ready && (!e.Exists || e.Partial || e.Removed) || e.Removed && (e.Exists || e.Partial) || e.Partial && (!e.Exists || e.Removed):
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownContradictory, Subject: subject, Host: host, Detail: "its ready, partial, removed and exists flags contradict one another"}.Unresolved(), true
	case e.Version != EvidenceVersion || e.Request != block.RequestDigest || e.Action != "service":
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownContradictory, Subject: subject, Host: host, Detail: "its evidence names another request than the frozen one"}.Unresolved(), true
	case !e.Ready:
		return lifecycle.Unresolved{}, false
	}
	unit := Request{Action: "service", Service: &ServiceUnit{Documents: []json.RawMessage{r.Document}, Type: SignOnUnitType}}
	switch {
	case !everyDocumentRuns(e, unit):
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownUnanswered, Subject: "the oauth2-proxy daemons of " + subject, Host: host, Detail: "it listed no daemons of the frozen oauth2-proxy service"}.Unresolved(), true
	case !e.Endpoint.Reachable:
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownUnanswered, Subject: "the gateway endpoint of " + subject, Host: host, Detail: "the endpoint did not answer with the certificate the gateway serves"}.Unresolved(), true
	case e.SSO != "oauth2":
		return lifecycle.Drifted(reconciliation.Apply, subject, host, cephEvidenceUnproved.Fail("the dashboard's single sign-on reads "+strconv.Quote(e.SSO)+", not oauth2", ""))
	}
	if refused := gateRefusal(e, Request{Action: "service"}); refused != "" {
		return lifecycle.Drifted(reconciliation.Apply, subject, host, cephEvidenceUnproved.Fail(refused, ""))
	}
	return lifecycle.Unresolved{}, false
}

func signOnSuspendedReading(subject, host string, block reconciliation.Block, data json.RawMessage) (lifecycle.Unresolved, bool) {
	recorded, _ := reconciliation.DecodeEvidence[SignOnSuspensionEvidence](data, maxSuspensionEvidence, "Ceph sign-on suspension")
	if _, err := decodeSuspensionEvidence(data, block.RequestDigest, signOnSuspended); err == nil {
		return lifecycle.Unresolved{}, false
	}
	switch {
	case recorded.Request != block.RequestDigest:
		return lifecycle.UnknownCause{Kind: lifecycle.UnknownContradictory, Subject: subject, Host: host, Detail: "its suspension record names another request than the frozen one"}.Unresolved(), true
	case recorded.State != signOnSuspended:
		return lifecycle.Drifted(reconciliation.Apply, subject, host, cephEvidenceUnproved.Fail("it reads the sign-on as "+strconv.Quote(recorded.State)+", not suspended", ""))
	}
	return lifecycle.UnknownCause{Kind: lifecycle.UnknownContradictory, Subject: subject, Host: host, Detail: "its suspension record is inconsistent"}.Unresolved(), true
}

func (ReplicationCapability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.CephReplication)
}

func (SMBCapability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.CephSMBResource)
}

func (ConsumerCapability) FieldCoverage() []lifecycle.FieldCoverage {
	return lifecycle.AuthoredFieldCoverage(api.CephConsumer)
}
