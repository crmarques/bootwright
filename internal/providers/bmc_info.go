package providers

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/workspace"
)

// BMCInfo describes an endpoint. It deliberately carries no hardware identity
// or machine claim and cannot be used as evidence for a control operation.
type BMCInfo struct {
	Machine  string       `json:"machine"`
	Identity string       `json:"identity"`
	Power    string       `json:"power"`
	Media    string       `json:"media"`
	System   BMCStatus    `json:"system"`
	Managers []BMCManager `json:"managers"`
	Storage  string       `json:"storage"`
	Drives   []BMCDrive   `json:"drives"`
}
type BMCStatus struct {
	State  string `json:"state"`
	Health string `json:"health"`
	Rollup string `json:"rollup"`
}
type BMCManager struct {
	BMCStatus
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	Firmware     string `json:"firmware"`
}
type BMCDrive struct {
	BMCStatus
	Protocol     string `json:"protocol"`
	Media        string `json:"media"`
	HotspareType string `json:"hotspareType"`
	Identity     string `json:"identity"`
}

func ReadBMCInfo(ctx context.Context, active workspace.Context, pins map[string]string, name string, host *api.BareMetalHostSpec, local runner.LocalRunner) (BMCInfo, error) {
	if host == nil {
		return BMCInfo{}, errors.New("machines.power-refused: BMC information requires a Machine with a declared BareMetalHost")
	}
	if !strings.HasPrefix(host.BMC.Address, "https://") || host.BMC.TLS != nil && host.BMC.TLS.Verification == "unverified" {
		return BMCInfo{}, errors.New("machines.power-refused: BMC information requires verified TLS")
	}
	d := &physical{local: local, read: credentials(active, pins)}
	d.configureBMC(host.BMC)
	return d.endpointInfo(ctx, name)
}

func (d *physical) endpointInfo(ctx context.Context, name string) (BMCInfo, error) {
	paths, release, err := d.lendBMC()
	if err != nil {
		return BMCInfo{}, err
	}
	defer release()
	const prefix = "bootwright_machine_bmc_info_"
	hash := digest([]string{name, d.claim.Endpoint, d.verification()})
	book, err := runner.BookFor("machine/bmc_info.yml")
	if err != nil {
		return BMCInfo{}, err
	}
	raw, err := d.local.Local(ctx, book, object{
		prefix + "digest": hash, prefix + "endpoint": d.claim.Endpoint,
		prefix + "verification": d.verification(), prefix + "material": paths,
	})
	var result struct {
		Evidence struct {
			Request string
			Report  BMCInfo
		}
	}
	if diagnostics.CheckHint(err) != "" {
		return BMCInfo{}, err
	}
	if err != nil || len(raw) > 65536 || json.Unmarshal(raw, &result) != nil || result.Evidence.Request != hash {
		return BMCInfo{}, errors.New("safety.unknown-state: BMC status unavailable. Check the Redfish system URL, TLS trust and login permissions")
	}
	report := result.Evidence.Report
	if report.Power == "" || report.Media == "" || report.System.State == "" || len(report.Drives) > 256 || len(report.Managers) > 4 || report.Storage != "reported" && report.Storage != "incomplete" {
		return BMCInfo{}, unknownPower
	}
	report.Machine, report.Identity = name, "unchecked"
	return report, nil
}
