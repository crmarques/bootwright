package ceph

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/canonicaljson"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const maxSMBEvidence = 16384

type SMBDaemon struct {
	Host    string `json:"host"`
	Name    string `json:"name"`
	Service string `json:"service"`
}

type SMBEvidence struct {
	Daemons  []SMBDaemon `json:"daemons"`
	Exists   bool        `json:"exists"`
	FSID     string      `json:"fsid"`
	Owned    bool        `json:"owned"`
	Owner    string      `json:"owner"`
	Partial  bool        `json:"partial"`
	Ready    bool        `json:"ready"`
	Removed  bool        `json:"removed"`
	Request  string      `json:"request"`
	Resource string      `json:"resource"`
	Version  string      `json:"version"`
}

func smbEvidenceFailure() error {
	return cephEvidenceUnproved.Fail("Ceph SMB evidence does not prove the frozen ownership and resource scope", "")
}

func smbEvidenceShape() error {
	return cephEvidenceUnproved.Fail("Ceph SMB evidence is not the closed member set this version publishes", "")
}

func decodeSMBEvidence(data []byte) (SMBEvidence, error) {
	e, err := reconciliation.DecodeEvidence[SMBEvidence](data, maxSMBEvidence, "Ceph SMB")
	if err != nil {
		return SMBEvidence{}, err
	}
	fields, err := reconciliation.DecodeEvidence[map[string]json.RawMessage](data, maxSMBEvidence, "Ceph SMB members")
	if err != nil {
		return SMBEvidence{}, err
	}
	if !closedMembers(fields, "daemons", "exists", "fsid", "owned", "owner", "partial", "ready", "removed", "request", "resource", "version") || canonicaljson.ProveObject(data) != nil {
		return SMBEvidence{}, smbEvidenceShape()
	}
	daemons, err := reconciliation.DecodeEvidence[[]map[string]json.RawMessage](fields["daemons"], maxSMBEvidence, "Ceph SMB daemon members")
	if err != nil {
		return SMBEvidence{}, err
	}
	for _, daemon := range daemons {
		if !closedMembers(daemon, "host", "name", "service") {
			return SMBEvidence{}, smbEvidenceShape()
		}
	}
	return e, nil
}

func smbResourceName(r SMBRequest) string {
	switch r.ResourceType {
	case api.SMBShare:
		if r.Service == nil {
			return ""
		}
		return r.ResourceType + "." + strings.TrimPrefix(r.Service.Name, "smb.") + "." + r.ID
	case api.SMBCluster, api.SMBJoinAuth, api.SMBUsersGroups:
		return r.ResourceType + "." + r.ID
	}
	return ""
}

func smbDaemonRefusal(e SMBEvidence, r SMBRequest) string {
	if r.ResourceType != api.SMBShare || r.Service == nil {
		if len(e.Daemons) != 0 {
			return "it reports daemons for a resource type that runs none"
		}
		return ""
	}
	for _, d := range e.Daemons {
		if !unitDaemonName.MatchString(d.Name) || !strings.HasPrefix(d.Name, "smb.") || d.Service != r.Service.Name || !slices.Contains(r.Service.Hosts, d.Host) {
			return "it reports the daemon " + d.Name + " outside the frozen " + r.Service.Name + " service or its hosts"
		}
	}
	if e.Ready && len(e.Daemons) == 0 {
		return "it lists no daemon of the " + r.Service.Name + " service"
	}
	return ""
}

func EvaluateSMBEvidence(data []byte, r SMBRequest, owner, fsid, digest string, removal bool) (reconciliation.EffectState, error) {
	e, err := decodeSMBEvidence(data)
	if err != nil {
		return reconciliation.EffectUnknown, smbEvidenceFailure()
	}
	effect, refused := readSMBEvidence(e, r, owner, fsid, digest, removal)
	if refused.message != "" {
		return reconciliation.EffectUnknown, smbEvidenceFailure()
	}
	return effect, nil
}

func smbIdentityRefusal(e SMBEvidence, owner, fsid, digest string) evidenceRefusal {
	switch {
	case e.Version != SMBEvidenceVersion:
		return contradictedBy("it is evidence version " + strconv.Quote(e.Version) + " where this build reads " + SMBEvidenceVersion)
	case digest == "" || e.Request != digest:
		return contradictedBy("it names another request than the frozen one")
	case owner == "" || e.Owner != owner:
		return refusedBy("it names another owner than the operation that applied the block")
	case fsid == "" || e.FSID != fsid:
		return refusedBy("it names FSID " + e.FSID + " where the block's owner derives " + fsid)
	}
	return evidenceRefusal{}
}

func readSMBEvidence(e SMBEvidence, r SMBRequest, owner, fsid, digest string, removal bool) (reconciliation.EffectState, evidenceRefusal) {
	unknown := reconciliation.EffectUnknown
	if refused := smbIdentityRefusal(e, owner, fsid, digest); refused.message != "" {
		return unknown, refused
	}
	if e.Ready && (!e.Owned || !e.Exists || e.Partial || e.Removed) || e.Removed && (!e.Owned || e.Exists || e.Ready || e.Partial) || e.Partial && (!e.Owned || !e.Exists || e.Ready || e.Removed) {
		return unknown, contradictedBy("its ready, partial, removed, exists and owned flags contradict one another")
	}
	if !e.Exists && !e.Ready && !e.Partial {
		if e.Resource != "" || len(e.Daemons) != 0 {
			return unknown, contradictedBy("it reports the resource absent yet names a resource or daemons")
		}
		if removal && !e.Removed {
			return unknown, refusedBy("it reports the resource absent without reporting its removal complete")
		}
		if removal {
			return reconciliation.EffectCompleted, evidenceRefusal{}
		}
		return reconciliation.EffectNoEffect, evidenceRefusal{}
	}
	if !e.Owned {
		return unknown, refusedBy("it reports a resource no owner this block recognizes holds")
	}
	if message := smbDaemonRefusal(e, r); message != "" {
		return unknown, refusedBy(message)
	}
	want := smbResourceName(r)
	if e.Ready && e.Resource == want {
		if removal {
			return reconciliation.EffectNoEffect, evidenceRefusal{}
		}
		return reconciliation.EffectCompleted, evidenceRefusal{}
	}
	if e.Partial && (e.Resource == "" || e.Resource == want) {
		return reconciliation.EffectPartial, evidenceRefusal{}
	}
	if e.Ready || e.Partial {
		return unknown, refusedBy("it reports the resource " + strconv.Quote(e.Resource) + " where the request froze " + strconv.Quote(want))
	}
	return unknown, contradictedBy("it reports the resource existing and owned, neither ready nor partial")
}
