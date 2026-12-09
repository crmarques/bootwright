package hostselinux

import (
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	Implementation  = "os-host-selinux-v1"
	Version         = "host-selinux-request-v1"
	EvidenceVersion = "host-selinux-evidence-v1"
	WorkerRule      = "selinux-record-owed-relabel-permissive-boot-kept-kernel-arguments-enforcing-targeted-proof-v1"
	RecordPath      = "/etc/bootwright/host-selinux.json"
)

type Identity struct {
	Block   string `json:"block"`
	Context string `json:"context"`
	Object  string `json:"object"`
}

type Request struct {
	Identity  Identity          `json:"identity"`
	Placement machine.Placement `json:"placement"`
	Version   string            `json:"version"`
}

func BlockID(name string) string {
	return reconciliation.BlockIdentity("os-selinux-", name)
}

func ContentDigest() string {
	return reconciliation.ContentDigestOf(Implementation, Version, EvidenceVersion, WorkerRule)
}

func decodeRequest(data []byte) (Request, error) {
	request, err := reconciliation.ThawVersion[Request](data, "managed SELinux", Version)
	if err != nil {
		return Request{}, err
	}
	identity, placement := request.Identity, request.Placement
	if request.Version != Version || identity.Context == "" || identity.Object == "" || identity.Block != BlockID(identity.Object) ||
		!placement.PinnedSSH() || placement.Machine != identity.Object {
		return Request{}, requestInvalid.Fail("the frozen managed SELinux request does not name its Machine and a pinned SSH target", "")
	}
	return request, nil
}

func decodeBlock(block reconciliation.Block) (Request, error) {
	request, err := decodeRequest(block.Request)
	if err != nil {
		return Request{}, err
	}
	if block.Kind != string(api.Machine) || block.Object != request.Identity.Object ||
		block.ID != request.Identity.Block || block.Implementation != Implementation {
		return Request{}, requestInvalid.Fail("the managed SELinux request names another block or Machine", "")
	}
	return request, nil
}
