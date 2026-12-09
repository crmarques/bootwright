package ceph

import (
	"encoding/json"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

func retiresWithHosts(data []byte) bool {
	members, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](data, 60*1024, "Ceph removal members")
	_, retired := members["retiredWith"]
	return err == nil && retired
}

func validRetirement(data []byte, want Retirement, pendingKnown bool) error {
	got, err := reconciliation.DecodeEvidence[Retirement](data, 60*1024, "Ceph retirement")
	if err != nil {
		return evidenceFailure()
	}
	want.FSID = got.FSID
	if !pendingKnown {
		want.PendingErase = got.PendingErase
	}
	_, err = evaluateRetirement(data, want, true)
	return err
}

func validKeptWith(data []byte, digest string) bool {
	_, err := decodeKeptTeardown(data, Request{}, digest)
	return err == nil
}

func (Capability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	r, err := DecodeRequest(block.Request)
	if err != nil {
		return err
	}
	switch verb {
	case reconciliation.Update:
		return validGatewayUpdate(block, r, evidence)
	case reconciliation.Apply:
		e, err := decodeEvidence(evidence)
		if err != nil || e.Version != EvidenceVersion || block.RequestDigest == "" || e.Request != block.RequestDigest || e.Action != r.Action {
			return evidenceFailure()
		}
		return nil
	case reconciliation.Destroy:
		if !keptBlock(block) {
			if !retiresWithHosts(evidence) {
				return evidenceFailure()
			}
			return validRetirement(evidence, clusterRetirementOf(r, tiebreakerAbandoned(r, ownRelaxations(block))), true)
		}
		got, err := reconciliation.DecodeEvidence[KeptTeardown](evidence, 16*1024, "Ceph kept-host teardown")
		if err != nil || got.Owner == "" || got.FSID == "" {
			return evidenceFailure()
		}
		scope := Request{Owner: got.Owner, FSID: got.FSID}
		if r.Action == "cluster" {
			scope.Hosts = r.Hosts
		}
		teardown, err := decodeKeptTeardown(evidence, scope, block.RequestDigest)
		if err != nil || slices.ContainsFunc(teardown.Hosts, func(host KeptTeardownHost) bool { return !host.Removed }) {
			return evidenceFailure()
		}
		return nil
	}
	return evidenceFailure()
}

func (ConsumerCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	r, err := DecodeConsumerRequest(block.Request)
	if err != nil {
		return err
	}
	mismatch := cephEvidenceMismatch.Fail("Ceph consumer evidence does not match its frozen identity, principals and endpoints", "")
	switch verb {
	case reconciliation.Apply:
		e, err := decodeConsumerEvidence(evidence)
		if err != nil || e.Version != ConsumerEvidenceVersion || block.RequestDigest == "" || e.Request != block.RequestDigest || e.Name != r.Name {
			return mismatch
		}
		return nil
	case reconciliation.Destroy:
		if !keptBlock(block) {
			if retiresWithHosts(evidence) {
				return validRetirement(evidence, Retirement{Action: "export", Cluster: r.Cluster, RetiredWith: r.Machines}, false)
			}
		} else if validKeptWith(evidence, block.RequestDigest) {
			return nil
		}
	}
	return mismatch
}

func (HostCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	r, err := DecodeHostRequest(block.Request)
	if err != nil {
		return err
	}
	mismatch := cephEvidenceMismatch.Fail("Ceph host evidence does not prove the frozen host", "")
	if verb == reconciliation.Destroy && retiresWithHosts(evidence) {
		host, found := r.target()
		if !found || !host.Physical {
			return mismatch
		}
		request := Request{Action: "host-preparation", Cluster: r.Cluster.Cluster, Hosts: r.Cluster.Hosts}
		return validRetirement(evidence, retirementFor(request), true)
	}
	e, err := decodeHostEvidence(evidence, block.RequestDigest)
	switch {
	case err != nil || e.Host != r.Host:
		return mismatch
	case verb == reconciliation.Apply && e.Ready && !e.Removed, verb == reconciliation.Destroy && e.Removed:
		return nil
	}
	return mismatch
}

func (ImageCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	mismatch := cephEvidenceMismatch.Fail("Ceph image evidence does not prove the frozen resolution", "")
	switch verb {
	case reconciliation.Apply:
		e, err := decodeImageEvidence(evidence, block.RequestDigest)
		if err != nil || e.Absent {
			return mismatch
		}
		return nil
	case reconciliation.Destroy:
		if len(evidence) == 0 {
			return nil
		}
	}
	return mismatch
}

func (PhysicalRetirementCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	r, err := DecodePhysicalRetirementRequest(block.Request)
	if err != nil {
		return err
	}
	mismatch := cephEvidenceMismatch.Fail("the physical Ceph retirement evidence does not match its frozen policy", "")
	e, err := reconciliation.DecodeEvidence[PhysicalRetirementEvidence](evidence, 16384, "physical Ceph retirement policy")
	if err != nil || e.Version != PhysicalRetirementImplementation || e.Cluster != r.Cluster || block.RequestDigest == "" || e.Request != block.RequestDigest || !e.Prepared || e.Owner == "" || e.FSID == "" {
		return mismatch
	}
	switch verb {
	case reconciliation.Apply:
		if !e.Retired && len(e.Receipts) == 0 {
			return nil
		}
	case reconciliation.Destroy:
		if !e.Retired || len(e.Receipts) != len(r.Hosts) {
			return mismatch
		}
		for index, receipt := range e.Receipts {
			if receipt.Machine != r.Hosts[index].Machine {
				return mismatch
			}
		}
		return nil
	}
	return mismatch
}

func (ReplicationCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	r, err := DecodeReplicationRequest(block.Request)
	if err != nil {
		return err
	}
	mismatch := cephEvidenceUnproved.Fail("replication evidence does not prove its two original clusters and image identities", "")
	switch verb {
	case reconciliation.Apply:
		e, err := decodeReplicationEvidence(evidence)
		if err != nil || e.Version != ReplicationEvidenceVersion || block.RequestDigest == "" || e.Request != block.RequestDigest || e.Object != r.Object {
			return mismatch
		}
		return nil
	case reconciliation.Destroy:
		if keptBlock(block) {
			if validKeptWith(evidence, block.RequestDigest) {
				return nil
			}
			return mismatch
		}
		if !retiresWithHosts(evidence) {
			return mismatch
		}
		e, err := reconciliation.DecodeEvidence[replicationRetirement](evidence, 16384, "Ceph replication retirement")
		if err != nil || e.Object != r.Object || e.Owner == "" || e.Primary == "" || e.Secondary == "" || !slices.Equal(e.RetiredWith, replicationMachines(r)) ||
			slices.ContainsFunc(e.PendingErase, func(cluster string) bool { return cluster != r.Primary.Cluster && cluster != r.Secondary.Cluster }) {
			return mismatch
		}
		return nil
	}
	return mismatch
}

func (SignOnCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	r, err := DecodeSignOnRequest(block.Request)
	if err != nil {
		return err
	}
	switch verb {
	case reconciliation.Apply:
		if _, err := decodeSuspensionEvidence(evidence, block.RequestDigest, signOnSuspended); err == nil {
			return nil
		}
		e, err := decodeEvidence(evidence)
		if err != nil || e.Version != EvidenceVersion || block.RequestDigest == "" || e.Request != block.RequestDigest || e.Action != "service" {
			return evidenceFailure()
		}
		return nil
	case reconciliation.Destroy:
		if !keptBlock(block) {
			if retiresWithHosts(evidence) {
				return validRetirement(evidence, Retirement{Action: "signon", Cluster: r.Cluster, RetiredWith: r.Machines}, false)
			}
		} else if validKeptWith(evidence, block.RequestDigest) {
			return nil
		}
	}
	return evidenceFailure()
}

func (SMBCapability) ValidateEvidence(block reconciliation.Block, verb reconciliation.Verb, evidence json.RawMessage) error {
	r, err := DecodeSMBRequest(block.Request)
	if err != nil {
		return err
	}
	switch verb {
	case reconciliation.Apply:
		e, err := decodeSMBEvidence(evidence)
		if err != nil || e.Version != SMBEvidenceVersion || block.RequestDigest == "" || e.Request != block.RequestDigest {
			return smbEvidenceFailure()
		}
		return nil
	case reconciliation.Destroy:
		if !keptBlock(block) {
			if retiresWithHosts(evidence) {
				return validRetirement(evidence, Retirement{Action: "smb", Cluster: r.Cluster, RetiredWith: r.Machines}, false)
			}
		} else if validKeptWith(evidence, block.RequestDigest) {
			return nil
		}
	}
	return smbEvidenceFailure()
}
