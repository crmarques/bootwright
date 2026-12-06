package prerequisites

import (
	"errors"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

const SetupStateFormat = "bootwright.setup-state-v1"

const PresentBeforeBootwright = "present before bootwright"

const setupStateRemedy = "run bootwright install"

var ErrUnsafeSetupRun = errors.New("unsafe setup run state")

var ErrRuntimeUnavailable = errors.New("the controller runtime is not prepared")

type SetupState struct {
	Format   string        `json:"format"`
	Pending  *PendingSetup `json:"pending,omitempty"`
	Receipt  *HostReceipt  `json:"receipt,omitempty"`
	Runtimes SetupRuntimes `json:"runtimes"`
}

type PendingSetup struct {
	Requested     []string            `json:"requested"`
	ID            string              `json:"id"`
	PlanDigest    string              `json:"planDigest"`
	Actions       []string            `json:"actions"`
	StartedAt     string              `json:"startedAt"`
	Added         []InstalledPackage  `json:"added"`
	Transaction   *PendingTransaction `json:"transaction,omitempty"`
	AddedOverflow bool                `json:"addedOverflow,omitempty"`
}

type HostReceipt struct {
	Platform      ReceiptPlatform    `json:"platform"`
	Lock          string             `json:"lock"`
	Runtime       ReceiptRuntime     `json:"runtime"`
	Closure       string             `json:"closure"`
	Packages      []ReceiptPackage   `json:"packages"`
	Added         []InstalledPackage `json:"added"`
	AddedOverflow bool               `json:"addedOverflow,omitempty"`
}

type ReceiptPlatform struct {
	ID           string   `json:"id"`
	VersionID    string   `json:"versionId"`
	Like         []string `json:"like"`
	Architecture string   `json:"architecture"`
	Glibc        string   `json:"glibc"`
	Tested       bool     `json:"tested"`
}

type ReceiptRuntime struct {
	Digest      string `json:"digest"`
	Interpreter string `json:"interpreter"`
	Python      string `json:"python"`
	ABI         string `json:"abi"`
	AnsibleCore string `json:"ansibleCore"`
}

type ReceiptPackage struct {
	Requirement string   `json:"requirement"`
	RequiredBy  []string `json:"requiredBy"`
	Provider    string   `json:"provider"`
	Repository  string   `json:"repository"`
	InstalledBy string   `json:"installedBy"`
}

type SetupRuntimes struct {
	Current  string `json:"current,omitempty"`
	Previous string `json:"previous,omitempty"`
}

type SetupView struct {
	Exists  bool
	State   SetupState
	Foreign string
}

func SetupLaunchRefusal(v SetupView) error {
	switch {
	case v.Foreign != "":
		return diagnostics.NewFailureWithRemediation("controller.state", "the controller setup record was written by another Bootwright build", "", setupStateRemedy)
	case v.State.Pending != nil:
		return diagnostics.NewFailureWithRemediation("controller.state", "a controller setup ("+v.State.Pending.ID+") was interrupted before it finished", "", interruptedSetupRemedy(v.State.Receipt))
	}
	return nil
}

func interruptedSetupRemedy(receipt *HostReceipt) string {
	remedy := setupStateRemedy
	if receipt == nil || receipt.Lock == "" {
		return remedy
	}
	return remedy + ", or run the install of the Bootwright build whose lock the receipt names (" + receipt.Lock + ") to keep its runtime"
}

func DiscardForeignSetupAction(format string) string {
	return "Discard setup state another Bootwright build wrote (" + format + ")"
}

func InterruptedSetupNotice(id, step string) string {
	return "An earlier setup (" + id + ") was interrupted during " + step + "; this run re-inspects the host and continues"
}
