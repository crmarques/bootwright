package reconciliation

import "strings"

type FootprintRow struct {
	Implementation string
	Item           string
	Verb           string
	Class          string
	Disposition    string
	Reason         string
	Object         string
	Record         string
	Owed           string
}

const (
	ImpactInstallPackage     = "install-package"
	ImpactInstallHostPackage = "install-host-package"
	ImpactEnableService      = "enable-service"
	ImpactSetSysctl          = "set-sysctl"
	ImpactWriteUnit          = "write-unit"
)

var HostImpactVerbs = []string{ImpactInstallPackage, ImpactInstallHostPackage, ImpactEnableService, ImpactSetSysctl, ImpactWriteUnit}

func FootprintOf(rows []FootprintRow, implementation, impact string) (FootprintRow, bool) {
	verb, _, _ := strings.Cut(impact, " ")
	for _, row := range rows {
		if row.Implementation == implementation && row.Verb == verb && row.Verb != "" {
			return row, true
		}
	}
	return FootprintRow{}, false
}

func (row FootprintRow) Disposes(effect LocatedEffect) bool {
	return effect.Class == row.Class && effect.Disposition.Kind == row.Disposition && effect.Disposition.Reason == row.Reason &&
		strings.HasPrefix(effect.Object, row.Object)
}
