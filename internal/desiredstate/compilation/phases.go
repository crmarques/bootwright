package compilation

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/environment"
)

// run is one compilation in flight. The phases below advance it in the order
// [the API contract](../../../specs/api.md) fixes, and none of them mutates a
// representation an earlier phase produced.
type run struct {
	compiler    Compiler
	sources     desiredstate.Sources
	documents   []desiredstate.Document
	parsed      []diagnostics.Diagnostic
	ds          *diagnosticSink
	report      *Report
	environment *objectRecord
	defaults    api.Value
	records     []*objectRecord
}

func (r *run) members() func(api.Object) (environment.Membership, bool) {
	owners := []func(api.Object) (environment.Membership, bool){}
	for _, rules := range r.compiler.rules {
		owners = append(owners, rules.Members)
	}
	return environment.Members(owners...)
}

// selectEnvironment reads the one Environment that selects this compilation,
// validates the kind defaults it declares and inherits them into itself.
func (r *run) selectEnvironment() bool {
	r.environment = selectingEnvironment(r.documents, r.parsed, r.ds, r.compiler.rules...)
	if r.environment == nil {
		return false
	}
	r.defaults = r.environment.object.Spec().Get("defaults")
	validateShape(r.environment, r.defaults, &api.Shape{Type: api.Mapping, KindDefaults: true}, "$.spec.defaults", true, false, api.Catalog{}, r.ds)
	for _, entry := range r.defaults.Fields() {
		partial := api.NewObject(api.Kind(entry.Name), "", api.Value{}, entry.Value)
		for _, rules := range r.compiler.rules {
			if r.ds.stopped() {
				return false
			}
			if rules.ValidatePartial == nil {
				continue
			}
			for _, issue := range rules.ValidatePartial(partial, api.Catalog{}) {
				issue.Field = "$.spec.defaults." + entry.Name + strings.TrimPrefix(issue.Field, "$.spec")
				r.ds.issue(r.environment, issue)
			}
		}
	}
	r.environment.object = r.environment.object.WithSpec(inherit(r.environment.object.Spec(), r.defaults.Get(string(api.Environment)), api.Schema(api.Environment), "$.spec", true, r.environment, r.environment))
	return withinExpansionBudget([]*objectRecord{r.environment}, r.ds)
}

// decodeDocuments reads every discovered document; the Environment selects
// every file of its input.
func (r *run) decodeDocuments() bool {
	for _, d := range r.parsed {
		r.ds.add(d)
	}
	r.records = []*objectRecord{}
	for _, document := range r.documents {
		if r.ds.stopped() {
			break
		}
		record := r.environment
		if document.Path != r.environment.path || document.Index != r.environment.document {
			record = decodeDocument(document, r.ds, r.compiler.rules...)
		}
		if record != nil {
			r.records = append(r.records, record)
			r.report.Counts.ObjectsDecoded++
		} else if object := documentObject(documentBody(document)); object != nil {
			r.ds.undecodable[object.Kind+"/"+object.Name] = true
		}
	}
	return !r.ds.stopped()
}

// inheritDefaults gives every record the kind defaults its Environment
// declares. Inheritance preserves every explicit authored value, so the
// authored intent is checked next, before any normalizer can replace it.
func (r *run) inheritDefaults() bool {
	budget := expansionBudget{}
	for _, record := range r.records {
		if record != r.environment {
			record.object = record.object.WithSpec(inherit(record.object.Spec(), r.defaults.Get(string(record.object.Kind())), api.Schema(record.object.Kind()), "$.spec", true, record, r.environment))
		}
		if !budget.admit(record, r.ds) {
			return false
		}
	}
	return withinExpansionBudget(r.records, r.ds)
}

// validateAuthored checks what the operator actually wrote, then applies the
// schema's own built-in defaults.
func (r *run) validateAuthored() bool {
	intent := catalogOf(r.records)
	budget := expansionBudget{}
	roots := sourceRoots(r.sources)
	for _, record := range r.records {
		for _, rules := range r.compiler.rules {
			if r.ds.stopped() {
				return false
			}
			if rules.ValidateAuthored == nil {
				continue
			}
			for _, issue := range rules.ValidateAuthored(record.object, intent) {
				r.ds.issue(record, issue)
			}
		}
		validateSourcePaths(record, roots, r.ds)
		record.inheritedSpec = record.object.Spec()
		record.object = record.object.WithSpec(builtInDefaults(record.object.Spec(), api.Schema(record.object.Kind())))
		record.builtInSpec = record.object.Spec()
		if !budget.admit(record, r.ds) {
			return false
		}
	}
	return !r.ds.stopped()
}

// closeGraph narrows the records to the closure the Environment selects and
// reports what that selection excluded.
func (r *run) closeGraph() {
	if r.compiler.selectGraph == nil {
		return
	}
	selection := r.compiler.selectGraph(catalogOf(r.records))
	r.report.ExcludedContainerClusters = SortedNames(selection.ExcludedContainerClusters)
	r.report.ExcludedStorageClusters = SortedNames(selection.ExcludedStorageClusters)
	r.ds.excluded = selection.Excluded
	for _, problem := range selection.Problems {
		if r.ds.undecodable[problem.Target] {
			continue
		}
		for _, record := range r.records {
			if record.object.Identity() == problem.Object.Identity() {
				r.ds.issue(record, problem.Issue)
			}
		}
	}
	retained := map[string]bool{}
	for _, o := range selection.Catalog.Objects() {
		retained[o.Identity()] = true
	}
	filtered := r.records[:0]
	for _, record := range r.records {
		if retained[record.object.Identity()] {
			filtered = append(filtered, record)
		}
	}
	r.records = filtered
}

// normalizationOrder is the kind order normalization follows, so a dependency
// provider is normalized before its consumers and the result never depends on
// source order or on a peer's normalized state.
func normalizationOrder() []api.Kind {
	kinds := []api.Kind{
		api.Environment, api.Entitlement, api.TrustedSigner, api.Network, api.NetworkConfig, api.MachineImage,
		api.MachineInstallProfile, api.InfraProvider, api.Machine, api.Proxy, api.DNSServer,
		api.NTPServer, api.ArtifactServer, api.Registry, api.LoadBalancer, api.OIDCProvider, api.LDAPServer, api.Secret,
	}
	tail := []api.Kind{api.ClusterAddon, api.ClusterAddonProfile, api.ClusterAddonBinding, api.CustomPlaybook}
	for _, kind := range api.FamilyKinds() {
		if !slices.Contains(tail, kind) {
			kinds = append(kinds, kind)
		}
	}
	return append(kinds, tail...)
}

// normalize applies each kind's normalizer in dependency order, recording where
// a normalized value came from and what it reordered.
func (r *run) normalize() bool {
	validateIdentities(r.records, r.ds, r.members())
	byIdentity := make(map[string]*objectRecord, len(r.records))
	for _, record := range r.records {
		identity := record.object.Identity()
		if _, exists := byIdentity[identity]; exists {
			byIdentity[identity] = nil
		} else {
			byIdentity[identity] = record
		}
	}
	budget := expansionBudget{}
	for _, record := range r.records {
		if !budget.admit(record, r.ds) {
			return false
		}
	}
	ranks := normalizationOrder()
	ordered := slices.Clone(r.records)
	slices.SortStableFunc(ordered, func(a, b *objectRecord) int {
		return slices.Index(ranks, a.object.Kind()) - slices.Index(ranks, b.object.Kind())
	})
	for _, kind := range ranks {
		catalog := catalogOf(r.records)
		for _, record := range ordered {
			if record.object.Kind() != kind {
				continue
			}
			if r.ds.stopped() {
				break
			}
			if !r.normalizeRecord(record, catalog, byIdentity, &budget) {
				return false
			}
		}
	}
	return withinExpansionBudget(r.records, r.ds)
}

func sameObject(a, b api.Object) bool {
	return a.Kind() == b.Kind() && a.Name() == b.Name() && a.Labels().Equal(b.Labels()) && a.Spec().Equal(b.Spec())
}

func (r *run) normalizeRecord(record *objectRecord, catalog api.Catalog, byIdentity map[string]*objectRecord, budget *expansionBudget) bool {
	admitted := expansionBudget{}
	if !admitted.admit(record, r.ds) {
		return false
	}
	for _, rules := range r.compiler.rules {
		if r.ds.stopped() {
			return false
		}
		if rules.Normalize == nil {
			continue
		}
		before := record.object
		object, issues := rules.Normalize(before, catalog)
		record.object = object
		if !sameObject(before, object) {
			budget.nodes -= admitted.nodes
			counted := budget.nodes
			if !budget.admit(record, r.ds) {
				return false
			}
			admitted.nodes = budget.nodes - counted
			record.recordReordering(before.Spec(), object.Spec(), api.Schema(object.Kind()))
		}
		if rules.NormalizationOrigins != nil {
			record.recordOrigins(rules.NormalizationOrigins(before, object, catalog), byIdentity)
		}
		for _, issue := range issues {
			r.ds.issue(record, issue)
		}
	}
	return true
}

// validateEffective checks the completed model every consumer receives.
func (r *run) validateEffective(catalog api.Catalog) bool {
	for _, record := range r.records {
		if r.ds.stopped() {
			break
		}
		if !api.ValidLexical(api.LexicalName, record.object.Name()) {
			r.ds.issue(record, api.Issue{
				Code: "api.value", Field: "$.metadata.name",
				Message:     string(record.object.Kind()) + " metadata.name must be a lowercase DNS label",
				Remediation: "rename it to a lowercase DNS label of at most 63 characters, letters a-z, digits and '-', starting and ending with a letter or digit, and rename every reference to it",
			})
		}
		start := len(r.ds.items)
		validateShape(record, record.object.Spec(), api.Schema(record.object.Kind()), "$.spec", false, true, catalog, r.ds)
		end := len(r.ds.items)
		refused := map[string]bool{}
		for _, rules := range r.compiler.rules {
			if r.ds.stopped() {
				return false
			}
			if rules.Validate == nil {
				continue
			}
			for _, issue := range rules.Validate(record.object, catalog) {
				if issue.Code == "" || issue.Code == "api.invariant" {
					refused[record.sourceField(issue.Field)] = true
				}
				r.ds.issue(record, issue)
			}
		}
		r.ds.retractNested(start, r.ds.retractReferences(start, end, refused))
		for _, declaration := range api.UnrealizedDeclarations() {
			if declaration.DeclaredBy(record.object) {
				r.ds.issue(record, unrealizedIssue(declaration, record.object))
			}
		}
	}
	return true
}

// unrealizedIssue: specs/api.md, Admitted but unrealized.
func unrealizedIssue(declaration api.Unrealized, object api.Object) api.Issue {
	message := object.Identity() + " declares " + declaration.Declaration() + ", which this build admits but does not realize, so plan refuses it with plan.object-unsupported"
	remediation := "remove " + strings.TrimPrefix(declaration.Path, "$.") + " from " + object.Identity() + " to plan with this build"
	if declaration.Declare != "" {
		remediation = "declare " + declaration.Declare + " in " + object.Identity() + " to plan with this build"
	}
	if declaration.Item != "" {
		message += "; tracked as " + declaration.Item
	}
	return api.Issue{Code: "api.unrealized", Field: declaration.Path, Message: message, Remediation: remediation}
}

// complete builds the immutable model and the report its warnings belong to.
func (r *run) complete(catalog api.Catalog) (*State, *Report) {
	for _, d := range r.ds.sorted() {
		if d.Severity != "warning" {
			continue
		}
		r.report.Diagnostics = append(r.report.Diagnostics, d)
		if d.Code == "api.deferred" || d.Code == "api.unrealized" {
			r.report.Advisories = append(r.report.Advisories, d)
		}
	}
	authored := []api.Object{}
	origins := map[string]diagnostics.SourceLocation{}
	fields := map[string]func() []FieldOrigin{}
	for _, record := range r.records {
		authored = append(authored, record.authored)
		origins[record.object.Identity()] = diagnostics.SourceLocation{Path: record.path, Document: record.document}
		fields[record.object.Identity()] = record.fieldOrigins
	}
	state := NewState(api.NewCatalog(authored), catalog, origins)
	state.fields = fields
	return state, r.report
}
