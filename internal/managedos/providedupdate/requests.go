package providedupdate

import (
	"path"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices/artifactserver"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/managedos"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	Implementation  = "os-provided-update-v1"
	Version         = "provided-os-update-request-v1"
	EvidenceVersion = "provided-os-update-evidence-v1"
	WorkerRule      = "release-lock-or-dvd-package-policy-selected-repositories-newest-release-rhel-transaction-and-reboot-proof-v1"
)

type Identity struct {
	Block   string `json:"block"`
	Context string `json:"context"`
	Object  string `json:"object"`
}

const (
	PolicyWithinRelease = "withinRelease"
	PolicyToRelease     = "toRelease"
	PolicyToLatest      = "toLatest"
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
	PackageTree         *PackageTreePin `json:"packageTree,omitempty"`
	SubscriptionManager *struct{}       `json:"subscriptionManager,omitempty"`
}

type PackageTreePin struct {
	CertificateRef  string `json:"certificateRef"`
	Media           string `json:"media"`
	Profile         string `json:"profile"`
	PublicationPath string `json:"publicationPath"`
	URL             string `json:"url"`
}

func validRelease(request Request) bool {
	switch request.Policy {
	case PolicyWithinRelease, PolicyToRelease:
		return api.ValidLexical(api.LexicalOSRelease, request.Release)
	case PolicyToLatest:
		return api.ValidLexical(api.LexicalOSVersion, request.Release) && !api.ValidLexical(api.LexicalOSRelease, request.Release) &&
			(request.Pin == nil || request.Pin.PackageTree == nil)
	}
	return false
}

func validPin(pin *ReleasePin) bool {
	if pin == nil {
		return true
	}
	tree := pin.PackageTree
	if tree == nil {
		return pin.SubscriptionManager != nil
	}
	ownershipID := path.Base(path.Dir(tree.PublicationPath))
	consumer, object, err := artifactserver.TreePublication(tree.Profile, ownershipID)
	tail := "/" + consumer + "/" + object + "/tree"
	return pin.SubscriptionManager == nil && tree.CertificateRef != "" && managedos.ValidMediaName(tree.Media) &&
		err == nil && strings.HasSuffix(tree.PublicationPath, "/public"+tail) &&
		strings.HasPrefix(tree.URL, "https://") && strings.HasSuffix(tree.URL, tail) && len(tree.URL) <= 2048
}

func blockID(name string) string {
	return reconciliation.BlockIdentity("os-update-", name)
}

func ContentDigest() string {
	return reconciliation.ContentDigestOf(Implementation, Version, EvidenceVersion, WorkerRule, "owned-tree-publication")
}

func decodeRequest(data []byte) (Request, error) {
	request, err := reconciliation.ThawVersion[Request](data, "provided OS update", Version)
	if err != nil {
		return Request{}, err
	}
	identity, placement := request.Identity, request.Placement
	if identity.Context == "" || identity.Object == "" || identity.Block != blockID(identity.Object) ||
		!placement.PinnedSSH() || placement.Machine != identity.Object || !validRelease(request) {
		return Request{}, requestInvalid.Fail("the frozen provided OS update does not name a policy, a release and a pinned SSH target", "")
	}
	if !slices.IsSorted(request.Repositories) {
		return Request{}, requestInvalid.Fail("the frozen update repository selection is not in canonical order", "")
	}
	if !validPin(request.Pin) {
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
