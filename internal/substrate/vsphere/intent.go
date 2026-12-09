package vsphere

import (
	"encoding/json"
	"regexp"
	"time"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

type Intent struct {
	Block       string     `json:"block"`
	Datacenter  string     `json:"datacenter"`
	EventSince  EventSince `json:"eventSince"`
	Folder      string     `json:"folder"`
	Name        string     `json:"name"`
	Owner       string     `json:"owner"`
	Source      string     `json:"source"`
	VCenterUUID string     `json:"vcenterUUID"`
}

type EventSince struct {
	Key  int64  `json:"key"`
	Time string `json:"time"`
}

const maxIntentBytes = 4096

var (
	datacenterReference = regexp.MustCompile(`^datacenter-[0-9]+$`)
	folderReference     = regexp.MustCompile(`^group-v[0-9]+$`)
	vcenterTime         = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`)
)

func decodeIntent(data []byte, r Request, applyOperation string) (Intent, error) {
	intent, err := reconciliation.DecodeEvidence[Intent](data, maxIntentBytes, "machine")
	if err != nil {
		return Intent{}, err
	}
	_, timed := time.Parse(time.RFC3339, intent.EventSince.Time)
	source := intent.Source == "create" && r.Template == "" || r.Template != "" && vmReference.MatchString(intent.Source)
	if intent.Block != r.Identity.Block || intent.Name != r.Name || intent.Owner != r.Owner+":"+applyOperation || !source ||
		!datacenterReference.MatchString(intent.Datacenter) || !folderReference.MatchString(intent.Folder) || !instanceUUID.MatchString(intent.VCenterUUID) ||
		intent.EventSince.Key < 0 || !vcenterTime.MatchString(intent.EventSince.Time) || timed != nil {
		return Intent{}, unproved.Fail("the creation intent the apply recorded does not name this VM, its owner and a vCenter event position", "")
	}
	return intent, nil
}

func intentPreparation(r Request, applyOperation string) func(json.RawMessage) error {
	return func(data json.RawMessage) error {
		_, err := decodeIntent(data, r, applyOperation)
		return err
	}
}

func recordedIntents(preparations []json.RawMessage, r Request, applyOperation string) ([]Intent, error) {
	var earliest *Intent
	for _, data := range preparations {
		intent, err := decodeIntent(data, r, applyOperation)
		if err != nil {
			return nil, err
		}
		if earliest == nil {
			earliest = &intent
			continue
		}
		same, other := intent, *earliest
		same.EventSince, other.EventSince = EventSince{}, EventSince{}
		if same != other {
			return nil, unproved.Fail("the creation intents the apply recorded name different VMs, folders or vCenters", "")
		}
		if intent.EventSince.Key < earliest.EventSince.Key {
			earliest = &intent
		}
	}
	if earliest == nil {
		return []Intent{}, nil
	}
	return []Intent{*earliest}, nil
}
