package vsphere

import (
	"slices"
	"time"

	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

type Budgets struct {
	CancelSeconds   int64 `json:"cancelSeconds"`
	CreateSeconds   int64 `json:"createSeconds"`
	OverheadSeconds int64 `json:"overheadSeconds"`
	TaskSeconds     int64 `json:"taskSeconds"`
	Tasks           int64 `json:"tasks"`
}

var machineBudgets = Budgets{CancelSeconds: 60, CreateSeconds: 1500, OverheadSeconds: 900, TaskSeconds: 300, Tasks: 12}

const vcenterRequestSeconds = 30

type Identity struct {
	Block       string `json:"block"`
	Context     string `json:"context"`
	Object      string `json:"object"`
	OwnershipID string `json:"ownershipId"`
}

type Interface struct {
	MACAddress  string `json:"macAddress"`
	MTU         int64  `json:"mtu"`
	Name        string `json:"name"`
	Portgroup   string `json:"portgroup"`
	TaggedVLANs []int  `json:"taggedVLANs,omitempty"`
}

type DataDisk struct {
	Name    string `json:"name"`
	SizeGiB int64  `json:"sizeGiB"`
}

type Request struct {
	Budgets          Budgets                `json:"budgets"`
	ComputeCluster   string                 `json:"computeCluster"`
	CPU              int64                  `json:"cpu"`
	CredentialsRef   string                 `json:"credentialsRef"`
	DataDisks        []DataDisk             `json:"dataDisks"`
	Datacenter       string                 `json:"datacenter"`
	Datastore        string                 `json:"datastore"`
	DiskGiB          int64                  `json:"diskGiB"`
	Folder           string                 `json:"folder"`
	Identity         Identity               `json:"identity"`
	Interfaces       []Interface            `json:"interfaces"`
	MemoryMiB        int64                  `json:"memoryMiB"`
	Name             string                 `json:"name"`
	Owner            string                 `json:"owner"`
	Placement        machine.Placement      `json:"placement"`
	Provider         string                 `json:"provider"`
	ResourcePool     string                 `json:"resourcePool"`
	Server           string                 `json:"server"`
	StagingDatastore string                 `json:"stagingDatastore"`
	StagingFolder    string                 `json:"stagingFolder"`
	Template         string                 `json:"template,omitempty"`
	Termination      *lifecycle.Termination `json:"termination"`
	TLSVerify        bool                   `json:"tlsVerify"`
	TPM              bool                   `json:"tpm"`
	TrustBundleRef   string                 `json:"trustBundleRef,omitempty"`
	Version          string                 `json:"version"`
}

func seconds(n int64) time.Duration { return time.Duration(n) * time.Second }

func (r Request) Bound() lifecycle.Bound {
	b := r.Budgets
	return lifecycle.Bound{Work: seconds(b.CreateSeconds + b.Tasks*b.TaskSeconds + b.OverheadSeconds), Grace: r.Termination.Grace(),
		Ceiling: lifecycle.MaxDeadline, Count: int(b.Tasks), Unit: "vCenter tasks", Each: seconds(b.TaskSeconds)}
}

func (b Budgets) valid() bool {
	return b.CancelSeconds > 0 && b.CreateSeconds > 0 && b.OverheadSeconds > 0 && b.TaskSeconds > 0 && b.Tasks > 0 &&
		max(b.CancelSeconds, b.CreateSeconds, b.OverheadSeconds, b.TaskSeconds) <= 21600 && b.Tasks <= 64
}

func (r Request) Canonical() ([]byte, error) { return reconciliation.Freeze(r, "machine") }

func DecodeRequest(data []byte) (Request, error) {
	r, err := reconciliation.ThawVersion[Request](data, "machine", RequestVersion)
	if err != nil {
		return Request{}, err
	}
	if !r.Budgets.valid() || r.Termination == nil || r.Termination.GraceSeconds != int(r.Budgets.CancelSeconds+vcenterRequestSeconds) {
		return Request{}, invalid("the frozen VM request has no valid vCenter task budgets", "report the message as a defect")
	}
	return r, nil
}

func (r Request) Controller() substrate.Controller {
	media := substrate.VSphereMedia{Datacenter: r.Datacenter, Datastore: r.StagingDatastore, Folder: r.StagingFolder, Name: r.Name, Owner: r.Owner}
	return substrate.Controller{Endpoint: r.Server, CredentialsRef: r.CredentialsRef, TrustBundleRef: r.TrustBundleRef, TLSVerify: r.TLSVerify, MediaVolume: media.Volume()}
}

func (r Request) SecretReferences() []string {
	refs := append(r.Placement.SecretReferences(), r.CredentialsRef)
	if r.TrustBundleRef != "" {
		refs = append(refs, r.TrustBundleRef)
	}
	slices.Sort(refs)
	return slices.Compact(refs)
}
