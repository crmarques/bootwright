package providedledger

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	Directory        = "/etc/bootwright/provided"
	ReleaseOperation = "release"
	InspectOperation = "inspect-release"
	KeptWarning      = "provided.kept"
	MaxEvidence      = 16 << 10
	maxValue         = 256
	maxReport        = 2048
)

const (
	ClassSetting = "setting"
	ClassPackage = "package"
	ClassUnit    = "unit"
	ClassFile    = "file"
	ClassAccess  = "access"
)

type Setting struct {
	Key   string
	Class string
	Shown string
}

type Reported struct {
	Key     string          `json:"key"`
	Class   string          `json:"class"`
	Prior   json.RawMessage `json:"prior"`
	Current json.RawMessage `json:"current"`
}

func Released(ledger, state string, recorded bool) (reconciliation.EffectState, bool) {
	switch {
	case ledger != ReleaseOperation && ledger != InspectOperation:
		return reconciliation.EffectUnknown, false
	case state == "released" || state == "absent" && !recorded:
		return reconciliation.EffectCompleted, true
	case state == "held" && ledger == InspectOperation:
		return reconciliation.EffectNoEffect, true
	}
	return reconciliation.EffectUnknown, true
}

func Recorded[T RecordedEvidence](previous json.RawMessage) bool {
	if len(previous) == 0 {
		return false
	}
	seen, err := reconciliation.DecodeEvidence[T](previous, MaxEvidence, "provided-host apply")
	if err != nil || seen.RecordedFlag() == nil {
		return true
	}
	return *seen.RecordedFlag()
}

func Missing(ledger, state string, recorded bool) bool {
	return ledger == ReleaseOperation && state == "absent" && recorded
}

func MissingRecord(family, machine string, execution lifecycle.Execution, fail func(message, remedy string) error) error {
	record := Directory + "/" + RecordName(execution.ApplyOperation, execution.Block.ID)
	return fail("Machine/"+machine+": destroy found no provided-host "+family+" record "+record+", which its apply wrote, so it can neither report nor release the settings that apply adjusted",
		"restore "+record+" on Machine/"+machine+" if it was removed by mistake and run destroy again, or run destroy again with --authorize abandon="+machine+" to leave the host and its settings as they are")
}

func Values(execution lifecycle.Execution, machine, ledger string, values map[string]string) (map[string]string, error) {
	if !reconciliation.ValidContextOwnershipID(execution.OwnershipID) || !reconciliation.ValidOperationID(execution.ApplyOperation) || !api.ValidLexical("name", execution.Context) {
		return nil, fmt.Errorf("a provided-host record needs the context, its ownership identity and the original apply operation")
	}
	stamped := map[string]string{
		"ledgerContext": execution.Context, "ledgerOwnership": execution.OwnershipID, "ledgerOperation": execution.ApplyOperation,
		"ledgerRollback": "false", "ledgerDestroy": "", "ledgerRelease": "",
	}
	switch ledger {
	case ReleaseOperation:
		stamped["ledgerRelease"] = "release"
	case InspectOperation:
		stamped["ledgerRelease"] = "inspect"
	}
	if lifecycle.RollbackAuthorized(execution, machine) {
		stamped["ledgerRollback"] = "true"
	}
	if ledger == ReleaseOperation {
		if !reconciliation.ValidOperationID(execution.Operation) {
			return nil, fmt.Errorf("a provided-host release needs the destroy operation")
		}
		stamped["ledgerDestroy"] = execution.Operation
	}
	for key, value := range values {
		stamped[key] = value
	}
	return stamped, nil
}

func Effects(machine string, settings []Setting) []reconciliation.LocatedEffect {
	root := reconciliation.RootOf(machine)
	kept := reconciliation.Disposition{Kind: reconciliation.DispositionRetained, Reason: reconciliation.RetainedOperatorHost}
	effects := []reconciliation.LocatedEffect{{Class: reconciliation.EffectConfiguration, Location: root, Object: "its provided-host record under " + Directory + ", marked released", Disposition: kept}}
	for _, setting := range settings {
		class := reconciliation.EffectHostSetting
		switch setting.Class {
		case ClassFile:
			class = reconciliation.EffectConfiguration
		case ClassPackage:
			class = reconciliation.EffectData
		}
		effects = append(effects, reconciliation.LocatedEffect{Class: class, Location: root, Object: setting.Shown, Disposition: kept})
	}
	slices.SortFunc(effects, reconciliation.CompareEffects)
	return effects
}

func ValidReported(reported []Reported, declared []Setting) bool {
	seen := map[string]bool{}
	for _, item := range reported {
		index := slices.IndexFunc(declared, func(setting Setting) bool { return setting.Key == item.Key })
		if index < 0 || declared[index].Class != item.Class || seen[item.Key] || !scalar(item.Prior) || !scalar(item.Current) {
			return false
		}
		seen[item.Key] = true
	}
	return true
}

func scalar(raw json.RawMessage) bool {
	value, err := reconciliation.DecodeEvidence[any](raw, maxValue+2, "provided-host record")
	if err != nil {
		return false
	}
	switch value.(type) {
	case nil, bool, float64, string:
		return true
	}
	return false
}

func Report(ctx context.Context, execution lifecycle.Execution, machine string, reported []Reported) {
	if len(reported) == 0 {
		return
	}
	parts := make([]string, 0, len(reported))
	for _, item := range reported {
		parts = append(parts, item.Key+" "+shown(item.Prior)+" before Bootwright, "+shown(item.Current)+" now")
	}
	message := "destroy kept the settings Bootwright adjusted on Machine/" + machine + " and released their record: " + strings.Join(parts, "; ")
	if len(message) > maxReport {
		message = message[:maxReport] + "..."
	}
	lifecycle.ReportObjectWarning(context.WithoutCancel(ctx), execution, KeptWarning, message, string(api.Machine), machine)
}

func shown(raw json.RawMessage) string {
	value, err := reconciliation.DecodeEvidence[any](raw, MaxEvidence, "provided-host record")
	if err != nil {
		return "unknown"
	}
	switch typed := value.(type) {
	case nil:
		return "absent"
	case bool:
		if typed {
			return "on"
		}
		return "off"
	case string:
		if len(typed) == 64 && strings.Trim(typed, "0123456789abcdef") == "" {
			return "sha256:" + typed[:12]
		}
		return fmt.Sprintf("%q", typed)
	}
	return string(raw)
}

func Refusals(family, machine string, owner func(message, remedy string) error) map[string]error {
	name := "Machine/" + machine + ": "
	adopt := "apply again with --authorize rollback=" + machine
	return map[string]error{
		family + "-record-foreign": lifecycle.DetailRefusal{Render: func(detail string) error {
			return owner(name+"the provided-host "+family+" record belongs to another apply that no destroy released ("+stamp(detail)+"), so nothing changed",
				"finish the destroy of that apply, or "+adopt+" to adopt the record, its recorded before-state kept as this apply's rollback target")
		}},
		family + "-record-busy": lifecycle.DetailRefusal{Render: func(detail string) error {
			return owner(name+"another Bootwright step ("+stamp(detail)+") holds the provided-host "+family+" record lock, so nothing changed",
				"wait for that step to finish, then repeat the operation")
		}},
		family + "-record-unknown": lifecycle.DetailRefusal{Render: func(string) error {
			return owner(name+"a provided-host record under "+Directory+" is unreadable, so nothing changed",
				adopt+" to move it aside under a hidden name, never deleted")
		}},
	}
}

func stamp(detail string) string {
	if detail == "" || len(detail) > maxValue || strings.Trim(detail, "abcdefghijklmnopqrstuvwxyz0123456789-/, ") != "" {
		return "holder unknown"
	}
	return detail
}

func RecordName(operation, block string) string {
	return operation + "-" + block + ".json"
}

func Settled(ledger, state string, postcondition bool) bool {
	return postcondition || ledger == InspectOperation && state == "absent"
}
