package ceph

import (
	"encoding/json"
	"maps"
	"strconv"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type ReplicatedImageEvidence struct {
	Name        string `json:"name"`
	GlobalID    string `json:"globalID"`
	PrimaryID   string `json:"primaryID"`
	SecondaryID string `json:"secondaryID"`
	Synced      bool   `json:"synced"`
}
type ReplicationEvidence struct {
	Version       string                    `json:"version"`
	Request       string                    `json:"request"`
	Owner         string                    `json:"owner"`
	PrimaryFSID   string                    `json:"primaryFSID"`
	SecondaryFSID string                    `json:"secondaryFSID"`
	Object        string                    `json:"object"`
	Owned         bool                      `json:"owned"`
	Exists        bool                      `json:"exists"`
	Ready         bool                      `json:"ready"`
	Images        []ReplicatedImageEvidence `json:"images"`
}

func decodeReplicationEvidence(data []byte) (ReplicationEvidence, error) {
	e, err := reconciliation.DecodeEvidence[ReplicationEvidence](data, 16384, "Ceph replication")
	if err != nil {
		return ReplicationEvidence{}, err
	}
	fields, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](data, 16384, "Ceph replication members")
	if err != nil {
		return ReplicationEvidence{}, err
	}
	if !closedMembers(fields, "version", "request", "owner", "primaryFSID", "secondaryFSID", "object", "owned", "exists", "ready", "images") {
		return ReplicationEvidence{}, cephEvidenceUnproved.Fail("Ceph replication evidence is not the closed member set this version publishes", "")
	}
	entries, err := reconciliation.DecodeEvidence[[]map[string]json.RawMessage](fields["images"], 16384, "replicated image members")
	if err != nil {
		return ReplicationEvidence{}, err
	}
	if len(entries) != len(e.Images) {
		return ReplicationEvidence{}, cephEvidenceUnproved.Fail("Ceph replication evidence lists its images inconsistently", "")
	}
	for _, entry := range entries {
		if !closedMembers(entry, "name", "globalID", "primaryID", "secondaryID", "synced") {
			return ReplicationEvidence{}, cephEvidenceUnproved.Fail("Ceph replication evidence is not the closed image member set this version publishes", "")
		}
	}
	return e, nil
}

func EvaluateReplicationEvidence(data []byte, r ReplicationRequest, owner, digest string) (reconciliation.EffectState, error) {
	e, err := decodeReplicationEvidence(data)
	if err != nil {
		return reconciliation.EffectUnknown, cephEvidenceUnproved.Fail("replication evidence does not prove its two original clusters and image identities", "")
	}
	effect, refused := readReplicationEvidence(e, r, owner, digest)
	if refused.message != "" {
		return reconciliation.EffectUnknown, cephEvidenceUnproved.Fail("replication evidence does not prove its two original clusters and image identities", "")
	}
	return effect, nil
}

func readReplicationEvidence(e ReplicationEvidence, r ReplicationRequest, owner, digest string) (reconciliation.EffectState, evidenceRefusal) {
	unknown := reconciliation.EffectUnknown
	switch {
	case e.Version != ReplicationEvidenceVersion:
		return unknown, contradictedBy("it is evidence version " + strconv.Quote(e.Version) + " where this build reads " + ReplicationEvidenceVersion)
	case digest == "" || e.Request != digest:
		return unknown, contradictedBy("it names another request than the frozen one")
	case owner == "" || e.Owner != owner:
		return unknown, refusedBy("it names another owner than the operation that applied the block")
	case e.Object != r.Object:
		return unknown, contradictedBy("it describes replication " + e.Object + ", not " + r.Object)
	case e.PrimaryFSID != FSIDFor(owner, r.Primary.Cluster):
		return unknown, refusedBy("it names the primary FSID " + e.PrimaryFSID + " where the block's owner derives " + FSIDFor(owner, r.Primary.Cluster))
	case e.SecondaryFSID != FSIDFor(owner, r.Secondary.Cluster):
		return unknown, refusedBy("it names the secondary FSID " + e.SecondaryFSID + " where the block's owner derives " + FSIDFor(owner, r.Secondary.Cluster))
	case len(e.Images) != len(r.Images):
		return unknown, refusedBy("it reports " + strconv.Itoa(len(e.Images)) + " images where the request froze " + strconv.Itoa(len(r.Images)))
	case e.Ready && (!e.Owned || !e.Exists) || e.Exists && !e.Owned:
		return unknown, contradictedBy("its ready, exists and owned flags contradict one another")
	}
	for i, image := range e.Images {
		switch {
		case image.Name != r.Images[i].Name:
			return unknown, refusedBy("it reports the image " + strconv.Quote(image.Name) + " where the request froze " + strconv.Quote(r.Images[i].Name))
		case image.GlobalID != "" && !zoneID.MatchString(image.GlobalID) || image.PrimaryID != "" && !rbdImageID.MatchString(image.PrimaryID) || image.SecondaryID != "" && !rbdImageID.MatchString(image.SecondaryID):
			return unknown, refusedBy("the identities it reports for the image " + image.Name + " are malformed")
		case image.Synced && (image.GlobalID == "" || image.PrimaryID == "" || image.SecondaryID == "") || e.Ready && !image.Synced:
			return unknown, contradictedBy("it reports the image " + image.Name + " synchronized without every identity, or the pair ready while it is not")
		}
	}
	if e.Ready {
		return reconciliation.EffectCompleted, evidenceRefusal{}
	}
	if !e.Exists && !e.Owned {
		return reconciliation.EffectNoEffect, evidenceRefusal{}
	}
	return reconciliation.EffectPartial, evidenceRefusal{}
}
func replicationRefusals() map[string]error {
	out := map[string]error{}
	maps.Copy(out, boundaryRefusals("the Ceph replication adapter", "inspect the retained operation evidence and both clusters; restore peer reachability or the original owned state, then retry the same apply; Bootwright does not adopt foreign pools, images, peers or bootstrap credentials", "foreign-pool", "pool-identity", "foreign-image", "image-identity", "replication-identity", "replication-unavailable", "replication-token"))
	maps.Copy(out, sshPolicyRefusals())
	maps.Copy(out, leaseRefusals())
	return out
}
