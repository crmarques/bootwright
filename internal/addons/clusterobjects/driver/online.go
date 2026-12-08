package driver

import (
	"slices"

	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	UIDPreconditionRule = "uid-preconditioned-foreground-delete"
	AbsenceRule         = "positive-absence-by-not-found"
	MarkRule            = "mark-recovered-never-deleted"
	FootprintRule       = "olm-footprint-retained"
	NodeStateRule       = "node-network-state-retained"
)

func Kept(block reconciliation.Block) bool {
	return block.Inverse != nil && len(block.Inverse.KeptHosts) != 0
}

func KeptRefusal(records lifecycle.RemovalRecords, digest, version string) lifecycle.KeptHostAnswer {
	switch records.State {
	case reconciliation.BlockUnknown, reconciliation.BlockRunning:
		return lifecycle.RefusedOnKeptHosts("its last apply did not settle, so its receipts may not name every object it created")
	}
	if len(records.Previous) == 0 {
		return lifecycle.AdmittedOnKeptHosts()
	}
	evidence, err := DecodeEvidence(records.Previous, digest, version)
	if err != nil {
		return lifecycle.RefusedOnKeptHosts("its recorded evidence cannot be read, so no recorded uid proves what it created")
	}
	for _, receipt := range evidence.Receipts {
		if receipt.UID == "" || receipt.Basis != co.Created && receipt.Basis != co.UIDMatched {
			return lifecycle.RefusedOnKeptHosts("no recorded uid proves ownership of " + Label(receipt.Ref))
		}
	}
	return lifecycle.AdmittedOnKeptHosts()
}

func Label(ref co.Ref) string {
	if ref.Namespaced {
		return ref.Kind + " " + ref.Namespace + "/" + ref.Name
	}
	return ref.Kind + " " + ref.Name
}

func OnlineRemoval(program co.Program, location, subject, description string, retains []reconciliation.LocatedEffect) lifecycle.Removal {
	impacts, effects, consumes := []string{}, slices.Clone(retains), []string{}
	for _, ref := range owned(program) {
		switch {
		case ref.Kind == "Namespace" && ref.APIVersion == "v1":
			impacts = append(impacts, "delete namespace "+ref.Name+" and everything in it, by the uid "+subject+" recorded")
			effects = append(effects, reconciliation.RemovedEffect(reconciliation.EffectData, location, "namespace "+ref.Name+" and everything in it"))
			consumes = []string{reconciliation.AuthorizationDataLoss}
		case ref.Kind == "Secret" && ref.APIVersion == "v1":
			impacts = append(impacts, "delete "+Label(ref)+" by the uid "+subject+" recorded")
			effects = append(effects, reconciliation.RemovedEffect(reconciliation.EffectCredential, location, "the Secret "+ref.Namespace+"/"+ref.Name+" "+subject+" placed"))
		default:
			impacts = append(impacts, "delete "+Label(ref)+" by the uid "+subject+" recorded")
			effects = append(effects, reconciliation.RemovedEffect(reconciliation.EffectConfiguration, location, Label(ref)))
		}
	}
	slices.SortFunc(effects, reconciliation.CompareEffects)
	effects = slices.CompactFunc(effects, func(a, b reconciliation.LocatedEffect) bool { return reconciliation.CompareEffects(a, b) == 0 })
	return lifecycle.Removal{Reads: true, Description: description, Impacts: impacts, Consumes: consumes, Effects: effects}
}

func owned(program co.Program) []co.Ref {
	refs := []co.Ref{}
	for _, step := range program.Steps {
		switch {
		case step.Create != nil:
			refs = append(refs, step.Create.Ref)
		case step.Subscribe != nil:
			refs = append(refs, step.Subscribe.Object.Ref)
		case step.Place != nil:
			refs = append(refs, co.Ref{APIVersion: "v1", Kind: "Secret", Namespace: step.Place.Namespace, Name: step.Place.Name, Namespaced: true})
		}
	}
	return refs
}

func OLMRetained(program co.Program, location string) []reconciliation.LocatedEffect {
	effects := []reconciliation.LocatedEffect{}
	for _, step := range program.Steps {
		if subscription := step.Subscribe; subscription != nil {
			effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectConfiguration, location,
				"the ClusterServiceVersion, InstallPlans, CustomResourceDefinitions and cluster roles Subscription "+subscription.Object.Namespace+"/"+subscription.Object.Name+" installed", reconciliation.RetainedUnprovedOwner))
		}
		if approval := step.ApproveDependent; approval != nil {
			effects = append(effects, reconciliation.RetainedEffect(reconciliation.EffectConfiguration, location,
				"the dependent Subscription "+approval.Namespace+"/"+approval.Subscription+" and what it installed", reconciliation.RetainedUnprovedOwner))
		}
	}
	return effects
}
