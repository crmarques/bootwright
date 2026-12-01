package providedupdate

import (
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	Implementation  = "os-provided-update-v1"
	Version         = "provided-os-update-request-v1"
	EvidenceVersion = "provided-os-update-evidence-v1"
	WorkerRule      = "release-lock-selected-repositories-rhel-transaction-and-reboot-proof-v1"
)

type Identity struct {
	Block   string `json:"block"`
	Context string `json:"context"`
	Object  string `json:"object"`
}

const (
	PolicyWithinRelease = "withinRelease"
	PolicyToRelease     = "toRelease"
)

type Request struct {
	Identity     Identity          `json:"identity"`
	Pin          *ReleasePin       `json:"pin,omitempty"`
	Placement    machine.Placement `json:"placement"`
	Policy       string            `json:"policy"`
	Release      string            `json:"release"`
	Repositories []string          `json:"repositories,omitempty"`
	Version      string            `json:"version"`
}

type ReleasePin struct {
	SubscriptionManager *struct{} `json:"subscriptionManager,omitempty"`
}

func blockID(name string) string {
	return reconciliation.BlockIdentity("os-update-", name)
}

func ContentDigest() string {
	return reconciliation.ContentDigestOf(Implementation, Version, EvidenceVersion, WorkerRule)
}

func decodeRequest(data []byte) (Request, error) {
	request, err := reconciliation.ThawVersion[Request](data, "provided OS update", Version)
	if err != nil {
		return Request{}, err
	}
	identity, placement := request.Identity, request.Placement
	if identity.Context == "" || identity.Object == "" || identity.Block != blockID(identity.Object) ||
		!placement.PinnedSSH() || placement.Machine != identity.Object || !api.ValidLexical(api.LexicalOSRelease, request.Release) ||
		request.Policy != PolicyWithinRelease && request.Policy != PolicyToRelease {
		return Request{}, requestInvalid.Fail("the frozen provided OS update does not name a policy, a release and a pinned SSH target", "")
	}
	if !slices.IsSorted(request.Repositories) {
		return Request{}, requestInvalid.Fail("the frozen update repository selection is not in canonical order", "")
	}
	if request.Pin != nil && request.Pin.SubscriptionManager == nil {
		return Request{}, requestInvalid.Fail("the frozen release pin does not name a supported mechanism", "")
	}
	for i, id := range request.Repositories {
		if !api.ValidLexical(api.LexicalDNFRepositoryID, id) || i > 0 && id == request.Repositories[i-1] {
			return Request{}, requestInvalid.Fail("the frozen update repository selection does not contain distinct DNF repository IDs", "")
		}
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
		return Request{}, requestInvalid.Fail("the provided OS update request names another block or Machine", "")
	}
	return request, nil
}
