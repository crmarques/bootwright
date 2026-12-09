//go:build linux && amd64

package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate/compilation"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

const reconciliationSpec = "../../specs/state-reconciliation.md"

// edgeRow is one row of the reference-edge catalog: the requiring block's
// family and kind, the required kind and family, and the field paths on the
// requiring object that name the target, when the row names it by fields.
type edgeRow struct {
	family, kind, target, targetFamily string
	paths                              []string
}

func (r edgeRow) key() string {
	return r.family + " " + r.kind + " -> " + r.target + " " + r.targetFamily
}

func edgeCatalog(t *testing.T) []edgeRow {
	t.Helper()
	edges := declaredReferenceEdges(t)
	rows := make([]edgeRow, 0, len(edges))
	for _, edge := range edges {
		rows = append(rows, edge.edgeRow)
	}
	return rows
}

func declaredEdgeKey(catalog map[string]edgeRow, row edgeRow) string {
	key := row.key()
	if _, found := catalog[key]; found {
		return key
	}
	for _, candidate := range catalog {
		if candidate.family == row.family && candidate.kind == row.kind && candidate.target == row.target &&
			(reconciliation.NeedClass{Provision: candidate.targetFamily}).MatchesProvision(row.targetFamily) {
			return candidate.key()
		}
	}
	return key
}

// edgeTargets reads the names one field path holds on an object: a path
// segment ending in [] walks a list, and a record where a name is expected
// yields its name field.
func edgeTargets(value api.Value, segments []string) []string {
	if len(segments) == 0 {
		switch value.Type() {
		case api.String:
			return []string{value.Text()}
		case api.Mapping:
			return []string{value.Get("name").Text()}
		}
		return nil
	}
	field, list := strings.CutSuffix(segments[0], "[]")
	next := value.Get(field)
	if !list {
		return edgeTargets(next, segments[1:])
	}
	var names []string
	for _, item := range next.Items() {
		names = append(names, edgeTargets(item, segments[1:])...)
	}
	return names
}

type familyBlock struct {
	family     string
	definition reconciliation.BlockDefinition
}

type plannedExample struct {
	name   string
	state  *compilation.State
	blocks []familyBlock
	plan   lifecycle.OfflinePlan
}

func plannedInput(name string, state *compilation.State, plan lifecycle.OfflinePlan) plannedExample {
	blocks := make([]familyBlock, 0, len(plan.Definitions))
	for _, definition := range plan.Definitions {
		blocks = append(blocks, familyBlock{definition.Family, definition})
	}
	return plannedExample{name: name, state: state, blocks: blocks, plan: plan}
}

func referenceEdgeCorpus(t *testing.T) []plannedExample {
	t.Helper()
	corpus := plannedCorpus(t)
	state, name := emulatedBMCGrantInput(t)
	plan, err := planOffline(t, state, name)
	if err != nil {
		t.Fatalf("%s: no emulated BMC grant plan: %+v", name, diagnostics.Of(err))
	}
	corpus = append(corpus, plannedInput(name+" with managed BMC grant", state, plan))
	inputs := preparationInputs(t)
	for _, name := range slices.Sorted(maps.Keys(inputs)) {
		state := inputs[name]
		_, plan, prepares, err := preparationAndFullPlan(t, name, state)
		if err != nil || !prepares {
			t.Fatalf("%s: no completed preparation plan: %v", name, err)
		}
		corpus = append(corpus, plannedInput(name+" with completed discovery", state, plan))
	}
	return corpus
}

// TestEveryRequirementMatchesTheEdgeCatalog plans every planning corpus input
// through this build's composition and holds each capability's requirements to
// the reference-edge catalog (specs/state-reconciliation.md, Reference edges).
func TestEveryRequirementMatchesTheEdgeCatalog(t *testing.T) {
	t.Parallel()
	for _, violation := range catalogViolations(edgeCatalog(t), referenceEdgeCorpus(t)) {
		t.Error(violation)
	}
}

// catalogViolations holds the planned corpus to the catalog rows: a repeated
// row, a requirement no row names, a target a row's field path names on the
// requiring object, realized by some block, that the family's blocks for that
// object neither require nor depend on, and a row no corpus input plans.
func catalogViolations(rows []edgeRow, corpus []plannedExample) []string {
	var violations []string
	catalog := map[string]edgeRow{}
	for _, row := range rows {
		if _, repeated := catalog[row.key()]; repeated {
			violations = append(violations, "the edge catalog repeats "+row.key())
		}
		catalog[row.key()] = row
	}
	used := map[string]bool{}
	for _, planned := range corpus {
		name, state, blocks := planned.name, planned.state, planned.blocks
		definitions := make([]reconciliation.BlockDefinition, 0, len(blocks))
		for _, block := range blocks {
			definitions = append(definitions, block.definition)
		}
		provisions := reconciliation.ProvisionsOf(definitions)
		for _, block := range blocks {
			for _, requirement := range block.definition.Requires {
				row := edgeRow{family: block.family, kind: block.definition.Kind, target: requirement.Kind, targetFamily: requirement.Family}
				key := declaredEdgeKey(catalog, row)
				if _, found := catalog[key]; !found {
					violations = append(violations, fmt.Sprintf("%s: %s %s/%s requires %s/%s, which no edge catalog row names (%s)", name, block.family, block.definition.Kind, block.definition.Object, requirement.Kind, requirement.Object, key))
				}
				used[key] = true
			}
		}
		for _, row := range rows {
			if len(row.paths) == 0 {
				continue
			}
			for _, object := range state.Effective().OfKind(api.Kind(row.kind)) {
				var family []familyBlock
				for _, block := range blocks {
					if block.family == row.family && block.definition.Kind == row.kind && block.definition.Object == object.Name() {
						family = append(family, block)
					}
				}
				if len(family) == 0 {
					continue
				}
				for _, path := range row.paths {
					for _, target := range edgeTargets(object.Spec(), strings.Split(strings.TrimPrefix(path, "spec."), ".")) {
						ids := edgeRealizers(provisions, row.target, target, row.targetFamily)
						if target == "" || len(ids) == 0 {
							continue
						}
						if !edgeSatisfied(catalog, provisions, family, row, path, target, ids) {
							violations = append(violations, fmt.Sprintf("%s: %s %s/%s omits its %s requirement on %s/%s named by %s", name, row.family, row.kind, object.Name(), row.target, row.target, target, path))
						}
					}
				}
			}
		}
	}
	for _, row := range rows {
		if !used[row.key()] {
			violations = append(violations, "no planning corpus input plans the edge catalog row "+row.key()+"; drop it or add a focused input under testdata/planning that plans it")
		}
	}
	return violations
}

// A requirement class no row names fails the catalog, and so does a row that
// no corpus input witnesses.
func TestTheEdgeCatalogFailsOnAnUnlistedClassAndAnUnwitnessedRow(t *testing.T) {
	t.Parallel()
	rows, corpus := edgeCatalog(t), referenceEdgeCorpus(t)
	if violations := catalogViolations(rows, corpus); len(violations) != 0 {
		t.Fatalf("the catalog fails before any plant: %v", violations)
	}
	dropped := slices.DeleteFunc(slices.Clone(rows), func(row edgeRow) bool { return row.key() == "storage-core CephClient -> CephFilesystem storage-core" })
	if len(dropped) != len(rows)-1 {
		t.Fatal("the catalog lists no storage-core CephClient -> CephFilesystem storage-core row")
	}
	violations := catalogViolations(dropped, corpus)
	if len(violations) == 0 || !slices.ContainsFunc(violations, func(violation string) bool {
		return strings.Contains(violation, "which no edge catalog row names (storage-core CephClient -> CephFilesystem storage-core)")
	}) {
		t.Fatalf("an unlisted class fails %v", violations)
	}
	planted := append(slices.Clone(rows), edgeRow{family: "storage-core", kind: "CephClient", target: "CephNFSExport", targetFamily: "storage-core"})
	if violations = catalogViolations(planted, corpus); !slices.Equal(violations, []string{"no planning corpus input plans the edge catalog row storage-core CephClient -> CephNFSExport storage-core; drop it or add a focused input under testdata/planning that plans it"}) {
		t.Fatalf("an unwitnessed row fails %v", violations)
	}
}

// The omission check reaches rows whose provision is every-block or a facet:
// dropping a cluster consumer's needs for whole objects, virtual Machines,
// physical presence or cluster-root facets fails the catalog.
func TestTheEdgeCatalogFailsOnAnOmittedEveryBlockOrFacetNeed(t *testing.T) {
	t.Parallel()
	rows, corpus := edgeCatalog(t), referenceEdgeCorpus(t)
	for _, test := range []struct{ family, target, provision string }{
		{"storage-core", "Machine", reconciliation.EveryBlock},
		{"cluster-install", "Machine", substrate.MachineFamily},
		{"cluster-install", "Machine", machine.HostPresentPrefix + "*"},
		{"storage-signon", "CephCluster", "ceph-root"},
	} {
		planted, dropped := withoutNeed(corpus, test.family, test.target, test.provision)
		if dropped == 0 {
			t.Fatalf("no corpus block of the %s family needs %s from %s", test.family, test.target, test.provision)
		}
		if violations := catalogViolations(rows, planted); !slices.ContainsFunc(violations, func(violation string) bool {
			return strings.Contains(violation, " omits its "+test.target+" requirement on ")
		}) {
			t.Errorf("dropping %d %s needs on %s from %s fails nothing: %v", dropped, test.family, test.target, test.provision, violations)
		}
	}
}

func withoutNeed(corpus []plannedExample, family, target, provision string) ([]plannedExample, int) {
	dropped := 0
	planted := make([]plannedExample, len(corpus))
	for index, example := range corpus {
		example.blocks = slices.Clone(example.blocks)
		for position, block := range example.blocks {
			if block.family != family {
				continue
			}
			kept := slices.DeleteFunc(slices.Clone(block.definition.Requires), func(need reconciliation.ObjectRef) bool {
				return need.Kind == target && (reconciliation.NeedClass{Provision: provision}).MatchesProvision(need.Family)
			})
			dropped += len(block.definition.Requires) - len(kept)
			example.blocks[position].definition.Requires = kept
		}
		planted[index] = example
	}
	return planted, dropped
}

func edgeRealizers(provisions reconciliation.Provisions, kind, object, name string) []string {
	if !strings.HasSuffix(name, "/*") {
		ids, _ := provisions.Providers(reconciliation.ObjectRef{Kind: kind, Object: object, Family: name})
		return ids
	}
	matches := reconciliation.NeedClass{Provision: name}
	var ids []string
	for ref, candidates := range provisions {
		if ref.Kind == kind && ref.Object == object && matches.MatchesProvision(ref.Family) {
			ids = append(ids, candidates...)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func edgeSatisfied(catalog map[string]edgeRow, provisions reconciliation.Provisions, family []familyBlock, row edgeRow, path, target string, realizers []string) bool {
	for _, block := range family {
		if slices.ContainsFunc(block.definition.Requires, func(requirement reconciliation.ObjectRef) bool {
			if requirement.Kind != row.target || requirement.Object != target {
				return false
			}
			if (reconciliation.NeedClass{Provision: row.targetFamily}).MatchesProvision(requirement.Family) {
				return true
			}
			need := edgeRow{family: row.family, kind: row.kind, target: row.target, targetFamily: requirement.Family}
			sibling, found := catalog[declaredEdgeKey(catalog, need)]
			if !found {
				return false
			}
			if row.targetFamily == reconciliation.EveryBlock {
				return true
			}
			other := edgeRealizers(provisions, requirement.Kind, requirement.Object, requirement.Family)
			return slices.Contains(sibling.paths, path) &&
				slices.Equal(slices.Sorted(slices.Values(realizers)), slices.Sorted(slices.Values(other)))
		}) {
			return true
		}
		for _, id := range realizers {
			if id != block.definition.ID && slices.Contains(block.definition.Dependencies, id) {
				return true
			}
		}
	}
	return false
}

// referenceField is one schema field whose name ends in Ref or Refs: the kind
// that declares it, its spec path in the catalog's grammar (a list segment
// ends in []) and its shape.
type referenceField struct {
	kind  api.Kind
	path  string
	shape *api.Shape
}

func referenceFields(kind api.Kind, shape *api.Shape, prefix string, depth int) []referenceField {
	if shape == nil || depth > 16 {
		return nil
	}
	var found []referenceField
	for _, alternative := range shape.Alternatives {
		found = append(found, referenceFields(kind, alternative, prefix, depth+1)...)
	}
	for _, field := range shape.Fields {
		path, inner := prefix+"."+field.Name, field.Shape
		if inner != nil && inner.Type == api.Sequence {
			path, inner = path+"[]", inner.Element
		}
		if strings.HasSuffix(field.Name, "Ref") || strings.HasSuffix(field.Name, "Refs") {
			found = append(found, referenceField{kind, path, inner})
		}
		found = append(found, referenceFields(kind, inner, path, depth+1)...)
	}
	return found
}

// unorderedReferences names each reference field that may name an object
// some block realizes, that no edge catalog row names and that the example
// corpus does not show its family ordering, by "<Kind> <path>", with why it
// orders nothing
// (specs/state-reconciliation.md, Reference edges).
func unorderedReferences() map[string]string {
	return map[string]string{
		"Environment spec.mirror.registry.registryRef":                                       "each consumer that pulls through a managed image mirror requires its Registry, so the Environment's selection orders nothing itself (specs/infrastructure-services.md, Mirror host)",
		"OpenShiftCluster spec.install.registries.mirror.registryRef":                        "a cluster installs through an external registry mirror, which no block realizes, or the managed image mirror, whose release copy its blocks require instead (specs/openshift-clusters.md, Installation features)",
		"Environment spec.lifecycle.rescue.artifactServerEndpoint.serverRef":                 "admission refuses a present rescue until a rescue journey exists (specs/api/environment.md, Lifecycle rescue declaration)",
		"Machine spec.firewall.ssh.allowedSources[].machine.machineRef":                      "only the source Machine's declared numeric address is read, before either Machine exists (specs/api/machines.md, SSH ingress)",
		"Machine spec.network.inline.dns[].serverRef":                                        "the os-install and physical-erase rows order the dns selections of the Machine's network configuration, inline or through spec.network.configRef",
		"Machine spec.proxy.proxyRef":                                                        "a Bootwright-installed Machine may select only an external Proxy, which no block realizes, and an OS-ready Machine has no block (specs/api/machines.md, Machine proxy)",
		"CephCluster spec.packageRepositoryProxy.proxyRef":                                   "Ceph package acquisition admits only an external Proxy, which no block realizes (specs/api/ceph.md, CephCluster)",
		"CephCluster spec.registryProxy.proxyRef":                                            "Ceph host image acquisition admits only an external Proxy, which no block realizes (specs/api/ceph.md, CephCluster)",
		"CephCluster spec.distribution.ibm.callHomeProxy.proxyRef":                           "IBM Call Home reporting admits only an external Proxy, which no block realizes (specs/api/ceph.md, CephCluster)",
		"MachineInstallProfile spec.proxy.proxyRef":                                          "a profile's proxy must be external, which no block realizes (specs/api/machines.md, Installation network services)",
		"MachineInstallProfile spec.ntp[].serverRef":                                         "the package tree needs no time service; each installing Machine inherits the list into spec.os.install.ntp, whose os-install row orders it",
		"OpenShiftCluster spec.install.agent.bootArtifacts.artifactServerEndpoint.serverRef": "only a disconnected cluster selects it, and this executable installs none (specs/openshift-clusters.md, Refusal table)",
		"ClusterAddonBinding spec.afterRefs[]":                                               "the add-on capability orders the instances a binding's afterRefs select among its own blocks (specs/add-ons.md)",
		"CephObjectBucket spec.objectGatewayRef":                                             "admission requires the bucket's owner to use the same gateway, and the bucket requires its owner, which requires that gateway",
		"CephSubvolume spec.poolLayoutRef":                                                   "admission requires a data pool of the subvolume's filesystem, which the subvolume requires and which requires its data pools",
	}
}

// referenceOrdering counts, over the example corpus, the occurrences of each
// reference field that names an object a block realizes, and those where a
// block of the referencing object requires or depends on that target's block.
func referenceOrdering(fields []referenceField, planned []plannedExample) (occurring, ordered map[string]int) {
	occurring, ordered = map[string]int{}, map[string]int{}
	for _, example := range planned {
		for _, field := range fields {
			if field.shape == nil || field.shape.Nested != "" || len(field.shape.Reference) == 0 {
				continue
			}
			key := string(field.kind) + " " + field.path
			for _, object := range example.state.Effective().OfKind(field.kind) {
				var own []familyBlock
				for _, block := range example.blocks {
					if block.definition.Kind == string(field.kind) && block.definition.Object == object.Name() {
						own = append(own, block)
					}
				}
				for _, target := range edgeTargets(object.Spec(), strings.Split(strings.TrimPrefix(field.path, "spec."), ".")) {
					var ids []string
					for _, block := range example.blocks {
						if slices.Contains(field.shape.Reference, api.Kind(block.definition.Kind)) && block.definition.Object == target {
							ids = append(ids, block.definition.ID)
						}
					}
					if target == "" || len(own) == 0 || len(ids) == 0 || target == object.Name() && slices.Contains(field.shape.Reference, field.kind) {
						continue
					}
					occurring[key]++
					if slices.ContainsFunc(own, func(block familyBlock) bool { return orders(block.definition, field.shape.Reference, target, ids) }) {
						ordered[key]++
					}
				}
			}
		}
	}
	return occurring, ordered
}

func orders(definition reconciliation.BlockDefinition, kinds []api.Kind, target string, realizers []string) bool {
	for _, requirement := range definition.Requires {
		if requirement.Object == target && slices.Contains(kinds, api.Kind(requirement.Kind)) {
			return true
		}
	}
	return slices.ContainsFunc(realizers, func(id string) bool { return slices.Contains(definition.Dependencies, id) })
}

// referenceViolations is each reference field that names a kind some block
// realizes and that neither a catalog row, an ordering the corpus shows on
// every occurrence, nor unorderedReferences accounts for; then each field the
// corpus shows ordered on some occurrences but not all; then each
// unorderedReferences entry that excuses nothing.
func referenceViolations(fields []referenceField, rows []edgeRow, realized map[api.Kind]bool, occurring, ordered map[string]int, excused map[string]string) []string {
	listed := map[string]bool{}
	for _, row := range rows {
		for _, path := range row.paths {
			listed[row.kind+" "+path] = true
		}
	}
	var violations []string
	needed := map[string]bool{}
	for _, field := range fields {
		key := string(field.kind) + " " + field.path
		if field.shape == nil || field.shape.Nested != "" || listed[key] || !realized[field.kind] || !slices.ContainsFunc(field.shape.Reference, func(kind api.Kind) bool { return realized[kind] }) {
			continue
		}
		if ordered[key] > 0 && ordered[key] < occurring[key] {
			violations = append(violations, fmt.Sprintf("%s orders %d of its %d occurrences in the examples; give it an edge catalog row", key, ordered[key], occurring[key]))
			continue
		}
		if ordered[key] > 0 {
			continue
		}
		needed[key] = true
		if excused[key] == "" {
			violations = append(violations, fmt.Sprintf("%s names a kind a block realizes, but no edge catalog row names it, none of its %d example occurrences is ordered and unorderedReferences states no reason", key, occurring[key]))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(excused)) {
		if !needed[key] {
			violations = append(violations, "unorderedReferences excuses "+key+", which a row names, the examples show ordered, or which names no realized kind; remove it")
		}
	}
	slices.Sort(violations)
	return slices.Compact(violations)
}

// TestEveryReferenceFieldHasAnEdgeRowOrAReason enumerates every Ref and Refs
// field the API schema registry declares and holds each that can name an
// object some block of the example corpus realizes to an edge catalog row, to
// its family's own ordering on every example occurrence, or to a stated
// reason, so a new reference field is never silently unordered.
func TestEveryReferenceFieldHasAnEdgeRowOrAReason(t *testing.T) {
	t.Parallel()
	var fields []referenceField
	for _, kind := range api.Kinds() {
		fields = append(fields, referenceFields(kind, api.Schema(kind), "spec", 0)...)
	}
	planned := plannedCorpus(t)
	realized := map[api.Kind]bool{}
	for _, example := range planned {
		for _, block := range example.blocks {
			realized[api.Kind(block.definition.Kind)] = true
		}
	}
	if len(fields) == 0 || len(realized) == 0 {
		t.Fatalf("the rule reads %d reference fields and %d realized kinds", len(fields), len(realized))
	}
	occurring, ordered := referenceOrdering(fields, planned)
	for _, violation := range referenceViolations(fields, edgeCatalog(t), realized, occurring, ordered, unorderedReferences()) {
		t.Error(violation)
	}
}

// A new reference to a realized kind fails until a row, a shown ordering or a
// reason accounts for it; a partly ordered one fails; and a reason for a
// field that needs none fails as stale.
func TestTheReferenceFieldRuleRejectsAnUnorderedReference(t *testing.T) {
	t.Parallel()
	shape := func(kind api.Kind) *api.Shape { return &api.Shape{Type: api.String, Reference: []api.Kind{kind}} }
	fields := []referenceField{
		{api.Machine, "spec.example.serverRef", shape(api.NTPServer)},
		{api.Machine, "spec.example.secretRef", shape(api.Secret)},
		{api.Machine, "spec.example.poolRef", shape(api.CephPool)},
		{api.Machine, "spec.example.partialRef", shape(api.CephPool)},
		{api.Machine, "spec.substrate.providerRef", shape(api.InfraProvider)},
	}
	rows := []edgeRow{{family: "substrate-machine", kind: "Machine", target: "InfraProvider", paths: []string{"spec.substrate.providerRef"}}}
	realized := map[api.Kind]bool{api.Machine: true, api.NTPServer: true, api.InfraProvider: true, api.CephPool: true}
	occurring := map[string]int{"Machine spec.example.poolRef": 2, "Machine spec.example.partialRef": 2}
	ordered := map[string]int{"Machine spec.example.poolRef": 2, "Machine spec.example.partialRef": 1}
	if got := referenceViolations(fields, rows, realized, occurring, ordered, nil); !slices.Equal(got, []string{
		"Machine spec.example.partialRef orders 1 of its 2 occurrences in the examples; give it an edge catalog row",
		"Machine spec.example.serverRef names a kind a block realizes, but no edge catalog row names it, none of its 0 example occurrences is ordered and unorderedReferences states no reason",
	}) {
		t.Fatalf("violations = %q", got)
	}
	excused := map[string]string{"Machine spec.example.serverRef": "seeded", "Machine spec.example.secretRef": "seeded"}
	if got := referenceViolations(fields, rows, realized, occurring, ordered, excused); !slices.Equal(got, []string{
		"Machine spec.example.partialRef orders 1 of its 2 occurrences in the examples; give it an edge catalog row",
		"unorderedReferences excuses Machine spec.example.secretRef, which a row names, the examples show ordered, or which names no realized kind; remove it",
	}) {
		t.Fatalf("excused violations = %q", got)
	}
}

// A requirement narrowed to a family satisfies an every-block row only when
// the catalog lists that family's own row.
func TestAFamilyRequirementSatisfiesAnEveryBlockRowOnlyThroughItsOwnRow(t *testing.T) {
	t.Parallel()
	row := edgeRow{family: "storage-core", kind: "CephObjectGateway", target: "CephPool", targetFamily: reconciliation.EveryBlock}
	family := []familyBlock{{family: "storage-core", definition: reconciliation.BlockDefinition{ID: "gateway", Kind: "CephObjectGateway", Object: "objects",
		Requires: []reconciliation.ObjectRef{{Kind: "CephPool", Object: "index", Family: "planted-family"}}}}}
	catalog := map[string]edgeRow{row.key(): row}
	if edgeSatisfied(catalog, nil, family, row, "", "index", []string{"pool-index"}) {
		t.Error("a requirement of an unlisted family satisfies the row")
	}
	sibling := edgeRow{family: row.family, kind: row.kind, target: row.target, targetFamily: "planted-family"}
	catalog[sibling.key()] = sibling
	if !edgeSatisfied(catalog, nil, family, row, "", "index", []string{"pool-index"}) {
		t.Error("a requirement of a listed sibling family does not satisfy the row")
	}
}

// unknownProvisions is each need of the planned corpus whose provision is
// neither a family some binding names, every-block, nor a provision a block of
// the same plan declares, so a misspelt or drifted provision fails here.
func unknownProvisions(families []string, corpus []plannedExample) []string {
	var unknown []string
	for _, planned := range corpus {
		provided := map[string]bool{reconciliation.EveryBlock: true}
		for _, family := range families {
			provided[family] = true
		}
		for _, block := range planned.blocks {
			for _, provision := range block.definition.Provides {
				provided[provision.Name] = true
			}
		}
		for _, block := range planned.blocks {
			for _, need := range block.definition.Requires {
				if !provided[need.Family] {
					unknown = append(unknown, fmt.Sprintf("%s: %s %s/%s needs %s/%s from %s, which no binding names as its family and no block of the plan provides", planned.name, block.family, block.definition.Kind, block.definition.Object, need.Kind, need.Object, need.Family))
				}
			}
		}
	}
	return unknown
}

func boundFamilies(resolver lifecycle.CapabilityResolver) []string {
	var families []string
	for _, binding := range resolver.Bindings() {
		families = append(families, binding.Family)
	}
	return families
}

// TestEveryCorpusNeedNamesABoundFamilyOrAPlannedProvision holds every need of
// the planned corpus to a family some binding names, every-block or a
// provision a block of its plan declares; a planted misspelling fails.
func TestEveryCorpusNeedNamesABoundFamilyOrAPlannedProvision(t *testing.T) {
	t.Parallel()
	corpus := plannedCorpus(t)
	families := boundFamilies(buildCapabilities(systemClock{}, exampleControllerPorts(t), exampleMediaRecords{}))
	for _, violation := range unknownProvisions(families, corpus) {
		t.Error(violation)
	}
	planted, dropped := withRenamedNeed(corpus, "addon-instance", "storage-consumer", "storage-consumers")
	if dropped == 0 {
		t.Fatal("no corpus add-on instance needs a storage consumer")
	}
	if violations := unknownProvisions(families, planted); len(violations) != dropped {
		t.Fatalf("a misspelt provision fails %v", violations)
	}
}

func withRenamedNeed(corpus []plannedExample, family, provision, renamed string) ([]plannedExample, int) {
	renamedCount := 0
	planted := make([]plannedExample, len(corpus))
	for index, example := range corpus {
		example.blocks = slices.Clone(example.blocks)
		for position, block := range example.blocks {
			if block.family != family {
				continue
			}
			needs := slices.Clone(block.definition.Requires)
			for at, need := range needs {
				if need.Family == provision {
					needs[at].Family = renamed
					renamedCount++
				}
			}
			example.blocks[position].definition.Requires = needs
		}
		planted[index] = example
	}
	return planted, renamedCount
}
