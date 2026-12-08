package main

import (
	"context"
	"slices"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/acquisition"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const (
	publicOriginCheck      = "public-origin"
	publicOriginClassed    = "classed public"
	publicOriginUnverified = "warning"
)

var verifiedContent = []acquisition.Verification{acquisition.VerifyDigest, acquisition.VerifyPublisherChecksum, acquisition.VerifyPublisherSignature, acquisition.VerifyPackageSigner}

type publicOriginRow struct{}

func (publicOriginRow) Admit(_ context.Context, request lifecycle.AdmissionRequest) ([]lifecycle.PlanCheck, error) {
	facts, err := acquisitionTools().List(request.Catalog)
	if err != nil {
		return nil, err
	}
	return publicOriginChecks(request.Catalog, facts), nil
}

func publicOriginChecks(catalog api.Catalog, facts []acquisition.Fact) []lifecycle.PlanCheck {
	declared := infrastructureservices.DeclaredOrigins(catalog)
	var rows []lifecycle.PlanCheck
	for _, origin := range infrastructureservices.DeclaredOriginObjects(catalog) {
		if _, named := acquisition.Classify(origin.Host, declared); !named {
			continue
		}
		prefix := origin.Host + ", named by " + origin.Object + ", is a public origin where any account publishes"
		read := false
		for _, fact := range facts {
			if acquisition.LocationHost(fact.Origin) != origin.Host && fact.Registry != origin.Host {
				continue
			}
			read = true
			row := lifecycle.PlanCheck{ID: publicOriginCheck, Status: publicOriginClassed,
				Summary: prefix + "; " + fact.Consumer + " reads " + fact.Kind + " " + fact.Artifact + " from it by the " + string(fact.Route) + " route, verified by " + string(fact.Verification)}
			if !slices.Contains(verifiedContent, fact.Verification) {
				row.Status, row.Remedy = publicOriginUnverified, "pin "+fact.Artifact+" by digest or serve it from a registry only you publish to, since TLS alone does not prove who published it"
			}
			if !slices.Contains(rows, row) {
				rows = append(rows, row)
			}
		}
		if !read {
			rows = append(rows, lifecycle.PlanCheck{ID: publicOriginCheck, Status: publicOriginClassed, Summary: prefix + "; nothing this desired state acquires is read from it"})
		}
	}
	return rows
}
