package clusterobjects

import (
	"fmt"
	"regexp"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

var minorVersion = regexp.MustCompile(`^[0-9]+\.[0-9]+$`)

func ValidateEvidence(evidence Evidence) error {
	fail := func() error { return fmt.Errorf("cluster object evidence contains an invalid native value") }
	for _, receipt := range evidence.Receipts {
		if validateRef(receipt.Ref) != nil || !bounded(receipt.UID) || !bounded(receipt.DesiredDigest) ||
			receipt.Basis != Created && receipt.Basis != UIDMatched && receipt.Basis != MarkRecovered {
			return fail()
		}
	}
	for _, object := range evidence.Observations {
		if validateRef(object.Ref) != nil {
			return fail()
		}
	}
	for _, check := range evidence.Checks {
		if !bounded(check.LastObservation) {
			return fail()
		}
	}
	if u := evidence.Unenacted; u != nil && (validateRef(u.Object) != nil || validateRef(u.Enactment) != nil || !revertSubject.MatchString(u.Subject) || !bounded(u.Reason)) {
		return fail()
	}
	if len(evidence.Retriggered) > MaxObjects {
		return fail()
	}
	for _, ref := range evidence.Retriggered {
		if validateRef(ref) != nil {
			return fail()
		}
	}
	for _, olm := range evidence.OLM {
		if len(olm.Plans) > 16 || len(olm.CSVs) > 16 {
			return fail()
		}
		for _, plan := range olm.Plans {
			if !nativeName(plan.Name) || len(plan.CSVs) > 16 {
				return fail()
			}
			for _, csv := range plan.CSVs {
				if !nativeName(csv) {
					return fail()
				}
			}
		}
		for _, csv := range olm.CSVs {
			if !nativeName(csv.Name) || !bounded(csv.Version) || !bounded(csv.Phase) {
				return fail()
			}
		}
		if !nativeName(olm.Namespace) || !nativeName(olm.Subscription) || !nativeName(olm.InstalledCSV) || !bounded(olm.CSVVersion) || !nativeImage(olm.CatalogImage) || !nativeImage(olm.BundleImage) || !validPlan(olm.InstallPlan) || !validChain(olm.Chain) || !validGap(olm.Gap) {
			return fail()
		}
		if olm.MaxOpenShiftVersion != "" && olm.MaxOpenShiftVersion != "invalid" && (!bounded(olm.MaxOpenShiftVersion) || !minorVersion.MatchString(olm.MaxOpenShiftVersion)) {
			return fail()
		}
	}
	for _, dependent := range evidence.Dependents {
		if !nativeName(dependent.Namespace) || !nativeName(dependent.Subscription) || !nativeName(dependent.InstalledCSV) || !bounded(dependent.CSVVersion) || !bounded(dependent.UID) || !validPlan(dependent.InstallPlan) || !validChain(dependent.Chain) || !validGap(dependent.Gap) {
			return fail()
		}
	}
	return nil
}
func bounded(value string) bool    { return value == BoundedObservation(value) }
func nativeName(value string) bool { return value == "" || bounded(value) && validName(value) }
func nativeImage(value string) bool {
	return value == "" || value == "invalid" || bounded(value) && api.ValidLexical(api.LexicalImage, value)
}
func validChain(chain []ChainLink) bool {
	if len(chain) > 16 {
		return false
	}
	for _, link := range chain {
		if link.Plan == "" || link.CSV == "" || link.Plan == "invalid" || link.CSV == "invalid" || !nativeName(link.Plan) || !nativeName(link.CSV) {
			return false
		}
	}
	return true
}
func validGap(gap *ChainGap) bool {
	if gap == nil {
		return true
	}
	if gap.Cause != PlanCollected && gap.Cause != DuplicatePlans && gap.Cause != ChainTooLong || gap.CSV == "invalid" || !nativeName(gap.CSV) || len(gap.Plans) > 16 {
		return false
	}
	for _, plan := range gap.Plans {
		if plan == "" || plan == "invalid" || !nativeName(plan) {
			return false
		}
	}
	return true
}
func validPlan(plan InstallPlan) bool {
	if !nativeName(plan.Name) || !bounded(plan.UID) {
		return false
	}
	for _, csv := range plan.CSVs {
		if !nativeName(csv) {
			return false
		}
	}
	return true
}
