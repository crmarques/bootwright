package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/crmarques/bootwright/internal/runner"
)

const maxChainLinks = 16

type chainLink struct{ csv, plan string }

type chainEntry struct {
	plan, replaces string
	generation     float64
}

// OLM writes `replaces` for every upgrade, whether the catalog reached the
// CSV by replaces, skips or a skip range, so surviving plans prove each hop.
// The chain approves nothing and a gap or doubt is a mismatch.
func (c cluster) replacementChain(ctx context.Context, t approvalTarget, sub object, installed string) ([]chainLink, error) {
	ref := t.subscription
	ref.Kind, ref.Name = "ClusterServiceVersion", installed
	head, err := c.get(ctx, ref)
	if err != nil {
		return nil, err
	}
	if head == nil || textField(head, "status.phase") != "Succeeded" {
		return nil, approvalMismatch
	}
	raw, err := c.Command(ctx, nil, "get", "installplan.operators.coreos.com", "--namespace="+ref.Namespace, "-o", "json")
	if err != nil {
		return nil, err
	}
	var list struct{ Items []object }
	if json.Unmarshal(raw, &list) != nil {
		return nil, runner.InvalidAccess
	}
	links := map[string][]chainEntry{}
	for _, p := range list.Items {
		spec, _ := p["spec"].(object)
		generation, ok := spec["generation"].(float64)
		lookups, _ := pathValue(p, "status.bundleLookups").([]any)
		if textField(p, "kind") != "InstallPlan" || textField(p, "metadata.namespace") != ref.Namespace || uid(p) == "" || metadata(p)["deletionTimestamp"] != nil ||
			textField(spec, "approval") != "Manual" || spec["approved"] != true || !ok || len(lookups) == 0 || !ownedBy(p, "Subscription", uid(sub)) {
			continue
		}
		names, _ := spec["clusterServiceVersionNames"].([]any)
		fromSource := true
		for _, l := range lookups {
			fromSource = fromSource && asText(pathValue(l, "catalogSourceRef.name")) == t.catalog.Name &&
				asText(pathValue(l, "catalogSourceRef.namespace")) == t.catalog.Namespace
		}
		if !fromSource {
			continue
		}
		for _, l := range lookups {
			id := asText(pathValue(l, "identifier"))
			if id != "" && slices.Contains(names, any(id)) {
				links[id] = append(links[id], chainEntry{plan: textField(p, "metadata.name"), replaces: asText(pathValue(l, "replaces")), generation: generation})
			}
		}
	}
	var chain []chainLink
	current, generation := installed, 0.0
	for current != t.csv {
		found := links[current]
		if len(chain) >= maxChainLinks || len(found) != 1 || found[0].replaces == "" {
			return nil, approvalMismatch
		}
		e := found[0]
		if len(chain) == 0 && textField(head, "spec.replaces") != e.replaces || len(chain) > 0 && e.generation >= generation {
			return nil, approvalMismatch
		}
		chain = append([]chainLink{{csv: current, plan: e.plan}}, chain...)
		current, generation = e.replaces, e.generation
	}
	return chain, nil
}

func ownedBy(o object, kind, id string) bool {
	owners, _ := pathValue(o, "metadata.ownerReferences").([]any)
	for _, owner := range owners {
		if asText(pathValue(owner, "kind")) == kind && asText(pathValue(owner, "uid")) == id {
			return true
		}
	}
	return false
}

func chainNote(t approvalTarget, chain []chainLink) string {
	var parts []string
	for _, l := range chain {
		parts = append(parts, fmt.Sprintf("%s (%s)", l.csv, l.plan))
	}
	return fmt.Sprintf("%s/%s moved past %s through %s", t.subscription.Namespace, t.subscription.Name, t.csv, strings.Join(parts, " -> "))
}

func asText(v any) string { s, _ := v.(string); return s }
