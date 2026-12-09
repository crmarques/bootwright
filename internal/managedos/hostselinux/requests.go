package hostselinux

import (
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	Implementation  = "os-host-selinux-v1"
	Version         = "host-selinux-request-v1"
	EvidenceVersion = "host-selinux-evidence-v1"
	WorkerRule      = "selinux-record-owed-relabel-permissive-boot-kept-kernel-arguments-enforcing-targeted-proof-bounded-phases-v1"
	RecordPath      = "/etc/bootwright/host-selinux.json"
)

type Identity struct {
	Block   string `json:"block"`
	Context string `json:"context"`
	Object  string `json:"object"`
}

type Request struct {
	Budgets   Budgets           `json:"budgets"`
	Identity  Identity          `json:"identity"`
	Placement machine.Placement `json:"placement"`
	Version   string            `json:"version"`
}

type Budgets struct {
	MarginSeconds  int `json:"marginSeconds"`
	ObserveSeconds int `json:"observeSeconds"`
	PrepareSeconds int `json:"prepareSeconds"`
	ProveSeconds   int `json:"proveSeconds"`
	RebootSeconds  int `json:"rebootSeconds"`
}

var hostBudgets = Budgets{PrepareSeconds: 600, RebootSeconds: 2400, ProveSeconds: 120, ObserveSeconds: 90, MarginSeconds: 30}

func (b Budgets) valid() bool {
	maximum := int(lifecycle.MaxDeadline / time.Second)
	for _, seconds := range [...]int{b.PrepareSeconds, b.RebootSeconds, b.ProveSeconds, b.ObserveSeconds, b.MarginSeconds} {
		if seconds <= 0 || seconds > maximum {
			return false
		}
	}
	return true
}

func (r Request) bound(operation string) lifecycle.Bound {
	b := r.Budgets
	work := time.Duration(b.ObserveSeconds+b.MarginSeconds) * time.Second
	if operation == "apply" {
		// Ansible's reboot action waits once for a changed boot ID and again
		// for the test command, with the full reboot window for each.
		work = time.Duration(b.PrepareSeconds+2*b.RebootSeconds+b.ProveSeconds+b.MarginSeconds) * time.Second
	}
	return lifecycle.Bound{Work: work, Ceiling: lifecycle.MaxDeadline}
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
	if !request.Budgets.valid() {
		return Request{}, requestInvalid.Fail("the frozen managed SELinux request has no valid phase budgets", "")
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
