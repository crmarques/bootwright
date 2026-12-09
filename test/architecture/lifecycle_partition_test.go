package architecture_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const lifecycleDirectory = "../../internal/reconciliation/lifecycle"

func lifecycleFileClasses() map[string]string {
	return map[string]string{
		"admin_credential_run.go": "executor", "admin_credentials.go": "executor", "sign_on.go": "executor", "day_two.go": "executor", "admin_password.go": "reader",
		"additive.go": "planner", "admit_change.go": "planner", "apply_scope.go": "planner", "authorization.go": "planner", "authorization_grammar.go": "planner", "erase_relaxation.go": "planner", "erase_relaxation_grammar.go": "planner", "rollback.go": "shared", "claims.go": "planner", "commands.go": "planner", "next.go": "planner", "compile_cache.go": "planner", "plan_sites.go": "planner",
		"contradictions.go": "planner", "decision.go": "planner", "graph.go": "planner", "lineage.go": "planner", "lineage_removal.go": "planner", "remains.go": "reader",
		"apply_column.go": "planner", "deadline.go": "planner", "operation_plan.go": "planner", "other_build.go": "planner", "planning.go": "planner", "presentation.go": "planner",
		"block_facts.go": "planner", "custody_effects.go": "planner", "custody_outputs.go": "planner", "refusals_template.go": "planner", "removal_inverse.go": "planner", "removal_dispositions.go": "planner", "removal_order.go": "planner", "removal_phases.go": "planner", "consumer_edges.go": "planner", "kept_modes.go": "planner", "host_needs.go": "planner", "removal_plan.go": "planner", "removal_recorded.go": "planner", "reservations.go": "planner", "reservations_plan.go": "planner", "secret_references.go": "planner",
		"stage_tails.go": "planner", "host_readiness.go": "planner", "tool_needs.go": "shared", "edge_origins.go": "planner", "preparation_closure.go": "planner", "pending_closure.go": "planner", "kept_contracts.go": "planner", "restore.go": "planner", "staged.go": "planner", "staged_floor.go": "planner", "host_links.go": "shared", "exit_search.go": "planner", "staged_completion.go": "executor", "target_owners.go": "planner", "transitions.go": "planner",
		"access_tool.go": "reader", "admissions.go": "shared", "apply_start.go": "executor", "borrowed_readiness.go": "executor", "destroy_start.go": "executor", "attempts.go": "executor", "declared_attempt.go": "executor", "evidence.go": "executor", "executor.go": "executor", "frozenbinding.go": "executor", "presenting.go": "executor", "lend.go": "executor", "machine_host_keys.go": "executor", "binding_ledger.go": "executor", "admission_stages.go": "shared",
		"installed_placement.go": "executor", "invocation.go": "executor", "bound_material.go": "executor", "invocations.go": "executor", "journal.go": "executor", "logging.go": "executor", "mutation.go": "executor", "stop_gates.go": "executor", "produced.go": "executor",
		"rebind.go": "executor", "key_roles.go": "executor", "register_run.go": "executor", "registration.go": "executor", "compaction.go": "executor", "power_session.go": "executor",
		"registered_power.go": "executor", "removal_evidence.go": "executor", "removal_gates.go": "executor", "removal_machine_power.go": "executor", "root_reset.go": "executor", "start_power.go": "orchestrator", "runtime.go": "executor",
		"scheduler.go": "executor", "scheduler_window.go": "executor", "scheduler_priority.go": "executor", "stops.go": "shared", "scheduler_readiness.go": "executor", "settle.go": "executor",
		"automatic_preparation.go": "orchestrator", "preparation.go": "orchestrator", "execution.go": "orchestrator", "finalization.go": "orchestrator",
		"diff.go": "reader", "diff_verdict.go": "reader", "diff_attribution.go": "reader", "diff_compare.go": "reader", "diff_overlay.go": "reader", "diff_observe.go": "reader", "shared_readings.go": "reader", "handoff.go": "reader",
		"outdated_clients.go": "reader", "field_projection.go": "reader", "status.go": "reader", "status_addon_objects.go": "reader", "status_live.go": "reader", "status_readiness.go": "reader",
		"history.go": "reader", "resolution_proof.go": "reader", "update_policy.go": "reader", "capacity.go": "reader",
		"diff_coverage.go": "reader", "machine_progress.go": "reader", "standing.go": "reader", "field_coverage.go": "shared", "detail_refusal.go": "shared",
		"secret_holds.go": "reader", "update_member.go": "reader", "update_pending.go": "planner", "update_plan.go": "planner", "update_run.go": "executor", "status_resources.go": "reader", "unresolved.go": "reader",
		"binding_proof.go": "shared", "byte_progress.go": "shared", "command.go": "shared", "contract_guard.go": "shared", "contracts.go": "shared", "derivations.go": "shared", "execution_contracts.go": "shared", "produced_inputs.go": "shared", "remedies.go": "shared",
		"reproof.go": "shared", "requests.go": "shared", "review.go": "shared", "service.go": "shared", "support.go": "shared",
	}
}

func lifecyclePlannerEntries() []string {
	return []string{
		"decider.decide", "decider.decideFrom", "decider.decideOver", "decider.decideBy", "decider.freshApply",
		"engine.freshDestroy", "decider.supersede", "engine.planFrom", "Service.removalOf", "decider.additive",
		"Service.computePhases", "engine.presentation", "planPreview", "authorize",
	}
}

func lifecycleEffectSinks() []string {
	return []string{
		"engine.execute", "engine.protect", "engine.bind", "engine.run", "engine.register", "engine.resume",
		"engine.converge", "scheduler.converge", "engine.newScheduler", "engine.attempt", "engine.resolveUnknown",
		"engine.invoke", "engine.finish", "engine.finalize", "engine.finalizeFirst", "engine.releaseUnclaimed",
		"engine.completeRemoval", "Service.collect", "engine.proveRemovable", "engine.proveQuiescent",
	}
}

func lifecycleForbiddenCalls() []string {
	return []string{
		"MutateLifecycle", "RunLifecycle", "OpenRun", "Bind", "Release", "Produce", "Withdraw", "Reopen", "ReadCurrent",
		"ReadProduced", "ReadProducedInArea", "Rebind", "Rebuild", "WithPython",
		"ClaimAdding", "Reclaim", "Register", "UpdateOperation", "AdmitAttempt", "StartAttempt", "RecordPreparation",
		"CompleteAttempt", "StartResolution", "CompleteResolution", "OpenLog", "OpenAdapterOutput",
		"Apply", "Destroy", "Observe", "ObserveRemoval", "Quiescent", "Keep",
		"PublishEvidence", "Reserve", "Claim", "ReleaseReservations", "ReproveReservations", "ClientArea",
		"SealClientArea", "RetireToolAreas", "RetainDependencies", "Secrets",
		// Contracts and Readiness supply planner inputs without making changes.
		"Options.DriveMachine", "Options.BeginInvocation", "Options.BeginPrompts", "Options.Pause",
		"Options.ProveUpdateScalar", // Retain the guard if the scalar proof option is introduced.
	}
}

func lifecycleExecutorEntries() []string {
	return []string{
		"engine.execute", "engine.run", "engine.register", "engine.resume", "engine.converge", "scheduler.converge",
		"engine.attempt", "engine.resolveUnknown", "engine.finish", "engine.finalize",
	}
}

func lifecycleReplanningTargets() []string {
	return []string{
		"engine.planFrom", "decider.freshApply", "engine.freshDestroy", "Service.removalOf", "Service.computePhases",
		"decider.additive", "decider.decide", "decider.decideFrom", "decider.decideOver", "decider.decideBy",
	}
}

func lifecyclePlannerEdgeExemptions() []string {
	return []string{}
}

func lifecyclePlannerCallExemptions() []string {
	return []string{"Service.producedInContext:ReadProduced"}
}

type lifecycleFunc struct {
	key, name, receiver, file string
	declaration               *ast.FuncDecl
	imports                   map[string]bool
	typeParams                map[string]bool
}

type lifecycleGraph struct {
	funcs   map[string]*lifecycleFunc
	order   []string
	edges   map[string][]string
	ports   map[string]map[string]bool
	handles map[string]bool
}

type lifecycleTypes struct {
	fields     map[string]map[string]string
	embedded   map[string][]string
	named      map[string]bool
	functions  map[string]string
	interfaces map[string]bool
	results    map[string][]string
}

type lifecycleScope struct {
	parent *lifecycleScope
	kinds  map[string]string
}

func newLifecycleScope(parent *lifecycleScope) *lifecycleScope {
	return &lifecycleScope{parent: parent, kinds: map[string]string{}}
}

func (scope *lifecycleScope) lookup(name string) (string, bool) {
	for current := scope; current != nil; current = current.parent {
		if kind, ok := current.kinds[name]; ok {
			return kind, true
		}
	}
	return "", false
}

func (scope *lifecycleScope) bind(name, kind string) {
	if name == "_" {
		return
	}
	if previous, seen := scope.kinds[name]; seen && previous != kind {
		kind = "?"
	}
	scope.kinds[name] = kind
}

func loadLifecycleGraph(t *testing.T) *lifecycleGraph {
	t.Helper()
	entries, err := os.ReadDir(lifecycleDirectory)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]*ast.File{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		syntax, err := parser.ParseFile(token.NewFileSet(), filepath.Join(lifecycleDirectory, name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = syntax
	}
	return lifecycleGraphOf(files)
}

// lifecycleGraphOf links the functions the files declare, by file name.
func lifecycleGraphOf(files map[string]*ast.File) *lifecycleGraph {
	types := lifecycleTypes{
		fields: map[string]map[string]string{}, embedded: map[string][]string{}, named: map[string]bool{},
		functions: map[string]string{}, interfaces: map[string]bool{}, results: map[string][]string{},
	}
	graph := &lifecycleGraph{funcs: map[string]*lifecycleFunc{}, edges: map[string][]string{}, ports: map[string]map[string]bool{}, handles: map[string]bool{}}
	for _, name := range sortedKeys(files) {
		syntax := files[name]
		imports := map[string]bool{}
		for _, imported := range syntax.Imports {
			alias := strings.Trim(imported.Path.Value, `"`)
			alias = alias[strings.LastIndex(alias, "/")+1:]
			if imported.Name != nil {
				alias = imported.Name.Name
			}
			imports[alias] = true
		}
		for _, declaration := range syntax.Decls {
			switch declared := declaration.(type) {
			case *ast.GenDecl:
				types.collect(declared)
			case *ast.FuncDecl:
				graph.declare(declared, name, imports, types)
			}
		}
	}
	sort.Strings(graph.order)
	for _, key := range graph.order {
		graph.link(key, types)
	}
	return graph
}

func (graph *lifecycleGraph) declare(declared *ast.FuncDecl, file string, imports map[string]bool, types lifecycleTypes) {
	function := &lifecycleFunc{name: declared.Name.Name, file: file, declaration: declared, imports: imports, typeParams: lifecycleParamNames(declared.Type.TypeParams)}
	function.key = function.name
	switch {
	case declared.Recv != nil && len(declared.Recv.List) == 1:
		function.receiver = lifecycleTypeName(declared.Recv.List[0].Type)
		function.key = function.receiver + "." + function.name
		maps.Copy(function.typeParams, lifecycleReceiverParams(declared.Recv.List[0].Type))
	case function.name == "init":
		function.key = "init#" + file + "#" + strconv.Itoa(len(graph.order))
	}
	graph.funcs[function.key] = function
	graph.order = append(graph.order, function.key)
	types.results[function.key] = lifecycleResults(declared.Type.Results, function.typeParams)
}

func lifecycleParamNames(list *ast.FieldList) map[string]bool {
	names := map[string]bool{}
	if list != nil {
		for _, field := range list.List {
			for _, name := range field.Names {
				names[name.Name] = true
			}
		}
	}
	return names
}

func lifecycleReceiverParams(expression ast.Expr) map[string]bool {
	names := map[string]bool{}
	var indices []ast.Expr
	switch typed := lifecycleUnparen(expression).(type) {
	case *ast.IndexExpr:
		indices = []ast.Expr{typed.Index}
	case *ast.IndexListExpr:
		indices = typed.Indices
	}
	for _, index := range indices {
		if name, ok := index.(*ast.Ident); ok {
			names[name.Name] = true
		}
	}
	return names
}

func lifecycleUnparen(expression ast.Expr) ast.Expr {
	for {
		switch typed := expression.(type) {
		case *ast.StarExpr:
			expression = typed.X
		case *ast.ParenExpr:
			expression = typed.X
		default:
			return expression
		}
	}
}

func (types lifecycleTypes) collect(declared *ast.GenDecl) {
	for _, spec := range declared.Specs {
		typed, ok := spec.(*ast.TypeSpec)
		if !ok {
			continue
		}
		name := typed.Name.Name
		types.named[name] = true
		params := lifecycleParamNames(typed.TypeParams)
		switch body := ast.Unparen(typed.Type).(type) {
		case *ast.FuncType, *ast.Ident:
			types.functions[name] = lifecycleTypeName(typed.Type)
		case *ast.InterfaceType:
			types.interfaces[name] = true
			for _, method := range body.Methods.List {
				if signature, ok := method.Type.(*ast.FuncType); ok {
					for _, declared := range method.Names {
						types.results[name+"."+declared.Name] = lifecycleResults(signature.Results, params)
					}
				} else if len(method.Names) == 0 {
					types.embedded[name] = append(types.embedded[name], lifecycleTypeName(method.Type))
				}
			}
		case *ast.StructType:
			fields := map[string]string{}
			for _, field := range body.Fields.List {
				kind := lifecycleKind(field.Type, params)
				for _, declared := range field.Names {
					fields[declared.Name] = kind
				}
				if len(field.Names) == 0 {
					fields[kind[strings.LastIndex(kind, ".")+1:]] = kind
					types.embedded[name] = append(types.embedded[name], kind)
				}
			}
			types.fields[name] = fields
		}
	}
}

func lifecycleKind(expression ast.Expr, params map[string]bool) string {
	kind := lifecycleTypeName(expression)
	if params[kind] {
		return "?"
	}
	return kind
}

func lifecycleResults(list *ast.FieldList, params map[string]bool) []string {
	var kinds []string
	if list == nil {
		return kinds
	}
	for _, field := range list.List {
		for range max(len(field.Names), 1) {
			kinds = append(kinds, lifecycleKind(field.Type, params))
		}
	}
	return kinds
}

func lifecycleTypeName(expression ast.Expr) string {
	switch typed := expression.(type) {
	case *ast.FuncType:
		return "func"
	case *ast.Ident:
		return typed.Name
	case *ast.StarExpr:
		return lifecycleTypeName(typed.X)
	case *ast.ParenExpr:
		return lifecycleTypeName(typed.X)
	case *ast.IndexExpr:
		return lifecycleTypeName(typed.X)
	case *ast.IndexListExpr:
		return lifecycleTypeName(typed.X)
	case *ast.SelectorExpr:
		return lifecycleTypeName(typed.X) + "." + typed.Sel.Name
	default:
		return "."
	}
}

func (types lifecycleTypes) owner(kind, name string) (string, bool) {
	owner, _, method := types.selector(kind, name)
	return owner, method
}

func (types lifecycleTypes) interfaceMethods(contract string, seen map[string]bool) []string {
	if seen[contract] {
		return nil
	}
	seen[contract] = true
	var methods []string
	for key := range types.results {
		if method, ok := strings.CutPrefix(key, contract+"."); ok && !strings.Contains(method, ".") {
			methods = append(methods, method)
		}
	}
	for _, embedded := range types.embedded[contract] {
		methods = append(methods, types.interfaceMethods(embedded, seen)...)
	}
	return methods
}

// selector finds a field or method at the shallowest embedding depth. In
// compiled code, an ambiguous selector cannot refer to either declaration.
func (types lifecycleTypes) selector(kind, name string) (owner, fieldKind string, method bool) {
	seen := map[string]bool{}
	for level := []string{kind}; len(level) != 0; {
		var next []string
		for _, candidate := range level {
			if seen[candidate] {
				continue
			}
			seen[candidate] = true
			if field, found := types.fields[candidate][name]; found {
				return candidate, field, false
			}
			if _, found := types.results[candidate+"."+name]; found {
				return candidate, "", true
			}
			next = append(next, types.embedded[candidate]...)
		}
		level = next
	}
	return "", "", false
}

func (types lifecycleTypes) isFunction(kind string) bool {
	// A function signature is represented by the reserved word func.
	// Package declarations can name that signature through other types.
	for range len(types.functions) + 1 {
		if kind == "func" {
			return true
		}
		base, declared := types.functions[kind]
		if !declared {
			return false
		}
		kind = base
	}
	return false
}

func (types lifecycleTypes) holdsTransaction(kind string, seen map[string]bool) bool {
	if kind == "Transaction" {
		return true
	}
	if seen[kind] {
		return false
	}
	seen[kind] = true
	for _, field := range types.fields[kind] {
		if types.holdsTransaction(field, seen) {
			return true
		}
	}
	return slices.ContainsFunc(types.embedded[kind], func(embedded string) bool { return types.holdsTransaction(embedded, seen) })
}

func (types lifecycleTypes) assign(scope *lifecycleScope, left, right []ast.Expr) {
	var kinds []string
	switch {
	case len(left) == len(right):
		for _, value := range right {
			kind, ok := types.valueType(value, scope)
			if !ok {
				kind = "?"
			}
			kinds = append(kinds, kind)
		}
	case len(right) == 1:
		if call, ok := right[0].(*ast.CallExpr); ok {
			kinds = types.callResults(call, scope)
		}
	}
	for index, side := range left {
		name, ok := side.(*ast.Ident)
		if !ok {
			continue
		}
		kind := "?"
		if index < len(kinds) {
			kind = kinds[index]
		}
		scope.bind(name.Name, kind)
	}
}

func (types lifecycleTypes) callResults(call *ast.CallExpr, scope *lifecycleScope) []string {
	switch callee := call.Fun.(type) {
	case *ast.Ident:
		if _, bound := scope.lookup(callee.Name); bound {
			return nil
		}
		if types.named[callee.Name] {
			return []string{callee.Name}
		}
		return types.results[callee.Name]
	case *ast.SelectorExpr:
		if kind, ok := types.typeOf(callee.X, scope); ok {
			if owner, found := types.owner(kind, callee.Sel.Name); found {
				return types.results[owner+"."+callee.Sel.Name]
			}
		}
	}
	return nil
}

func (types lifecycleTypes) valueType(value ast.Expr, scope *lifecycleScope) (string, bool) {
	switch typed := value.(type) {
	case *ast.CompositeLit:
		if typed.Type == nil {
			return "", false
		}
		return lifecycleTypeName(typed.Type), true
	case *ast.UnaryExpr:
		if typed.Op == token.AND {
			return types.valueType(typed.X, scope)
		}
	case *ast.TypeAssertExpr:
		if typed.Type != nil {
			return lifecycleTypeName(typed.Type), true
		}
	case *ast.CallExpr:
		if kinds := types.callResults(typed, scope); len(kinds) == 1 {
			return kinds[0], kinds[0] != "?"
		}
	case *ast.BasicLit:
		return ".", true
	default:
		return types.typeOf(value, scope)
	}
	return "", false
}

func (types lifecycleTypes) typeOf(expression ast.Expr, scope *lifecycleScope) (string, bool) {
	switch typed := expression.(type) {
	case *ast.Ident:
		kind, ok := scope.lookup(typed.Name)
		return kind, ok && kind != "?"
	case *ast.ParenExpr:
		return types.typeOf(typed.X, scope)
	case *ast.StarExpr:
		return types.typeOf(typed.X, scope)
	case *ast.SelectorExpr:
		owner, ok := types.typeOf(typed.X, scope)
		if !ok {
			return "", false
		}
		if _, declared := types.fields[owner]; !declared {
			return ".", true
		}
		_, kind, method := types.selector(owner, typed.Sel.Name)
		return kind, !method && kind != "" && kind != "?"
	case *ast.CallExpr:
		if kinds := types.callResults(typed, scope); len(kinds) == 1 && kinds[0] != "?" {
			return kinds[0], true
		}
	}
	return "", false
}

func (graph *lifecycleGraph) checkHandles(key string, list *ast.FieldList, types lifecycleTypes) {
	if list == nil {
		return
	}
	for _, field := range list.List {
		if types.holdsTransaction(lifecycleTypeName(field.Type), map[string]bool{}) {
			graph.handles[key] = true
		}
	}
}

func (graph *lifecycleGraph) every(name string) []string {
	var every []string
	for _, key := range graph.order {
		if function := graph.funcs[key]; function.receiver != "" && function.name == name {
			every = append(every, key)
		}
	}
	return every
}

func (graph *lifecycleGraph) method(receiver, name string) []string {
	if _, ok := graph.funcs[receiver+"."+name]; ok {
		return []string{receiver + "." + name}
	}
	return nil
}

type lifecycleLinker struct {
	graph    *lifecycleGraph
	types    lifecycleTypes
	key      string
	function *lifecycleFunc
	callees  map[string]bool
}

func (graph *lifecycleGraph) link(key string, types lifecycleTypes) {
	function := graph.funcs[key]
	if function.declaration.Body == nil {
		return
	}
	linker := &lifecycleLinker{graph: graph, types: types, key: key, function: function, callees: map[string]bool{}}
	scope := newLifecycleScope(nil)
	graph.checkHandles(key, function.declaration.Recv, types)
	graph.checkHandles(key, function.declaration.Type.Params, types)
	for _, list := range []*ast.FieldList{function.declaration.Recv, function.declaration.Type.Params, function.declaration.Type.Results} {
		linker.declare(scope, list)
	}
	graph.ports[key] = map[string]bool{}
	linker.walk(function.declaration.Body, scope)
	for callee := range linker.callees {
		graph.edges[key] = append(graph.edges[key], callee)
	}
	sort.Strings(graph.edges[key])
}

func (linker *lifecycleLinker) declare(scope *lifecycleScope, list *ast.FieldList) {
	if list == nil {
		return
	}
	for _, field := range list.List {
		for _, name := range field.Names {
			scope.bind(name.Name, lifecycleKind(field.Type, linker.function.typeParams))
		}
	}
}

// resolve returns the declared functions a selector may call and the name of
// any port it calls through. Ports include receivers of unknown type,
// package-declared interfaces and function-typed fields.
// A receiver whose declared struct type is evident resolves to that type's
// method alone, found through embedded fields; an interface or unknown
// receiver over-approximates to every declared method with that name.
func (linker *lifecycleLinker) resolve(selector *ast.SelectorExpr, scope *lifecycleScope) ([]string, string) {
	name := selector.Sel.Name
	types, graph := linker.types, linker.graph
	if identifier, ok := selector.X.(*ast.Ident); ok {
		if _, bound := scope.lookup(identifier.Name); !bound {
			if linker.function.imports[identifier.Name] {
				return nil, ""
			}
			if types.named[identifier.Name] {
				if types.interfaces[identifier.Name] {
					return linker.implementing(identifier.Name, name), name
				}
				return linker.promoted(identifier.Name, name)
			}
		}
	}
	kind, known := types.typeOf(selector.X, scope)
	switch {
	case !known:
		return graph.every(name), name
	case types.interfaces[kind]:
		return linker.implementing(kind, name), name
	}
	return linker.promoted(kind, name)
}

func (linker *lifecycleLinker) promoted(kind, name string) ([]string, string) {
	owner, fieldKind, method := linker.types.selector(kind, name)
	switch {
	case owner == "":
		return nil, ""
	case !method:
		if linker.types.isFunction(fieldKind) {
			return nil, owner + "." + name
		}
		return nil, ""
	case linker.types.interfaces[owner]:
		return linker.implementing(owner, name), name
	}
	return linker.graph.method(owner, name), ""
}

func (linker *lifecycleLinker) implementing(contract, name string) []string {
	methods := linker.types.interfaceMethods(contract, map[string]bool{})
	var keys []string
	for _, key := range linker.graph.every(name) {
		implements := true
		for _, method := range methods {
			owner, found := linker.types.owner(linker.graph.funcs[key].receiver, method)
			implements = implements && found && !linker.types.interfaces[owner]
		}
		if implements {
			keys = append(keys, key)
		}
	}
	return keys
}

func (linker *lifecycleLinker) walkAll(scope *lifecycleScope, nodes ...ast.Node) {
	for _, node := range nodes {
		if node != nil && !reflect.ValueOf(node).IsNil() {
			linker.walk(node, scope)
		}
	}
}

func (linker *lifecycleLinker) walk(node ast.Node, scope *lifecycleScope) {
	ast.Inspect(node, func(visited ast.Node) bool {
		switch typed := visited.(type) {
		case *ast.FuncLit:
			inner := newLifecycleScope(scope)
			linker.graph.checkHandles(linker.key, typed.Type.Params, linker.types)
			linker.declare(inner, typed.Type.Params)
			linker.declare(inner, typed.Type.Results)
			linker.walk(typed.Body, inner)
		case *ast.BlockStmt:
			inner := newLifecycleScope(scope)
			for _, statement := range typed.List {
				linker.walk(statement, inner)
			}
		case *ast.IfStmt:
			linker.walkAll(newLifecycleScope(scope), typed.Init, typed.Cond, typed.Body, typed.Else)
		case *ast.ForStmt:
			linker.walkAll(newLifecycleScope(scope), typed.Init, typed.Cond, typed.Post, typed.Body)
		case *ast.SwitchStmt:
			linker.walkAll(newLifecycleScope(scope), typed.Init, typed.Tag, typed.Body)
		case *ast.TypeSwitchStmt:
			linker.walkAll(newLifecycleScope(scope), typed.Init, typed.Assign, typed.Body)
		case *ast.RangeStmt:
			inner := newLifecycleScope(scope)
			linker.walk(typed.X, inner)
			for _, side := range []ast.Expr{typed.Key, typed.Value} {
				if name, ok := side.(*ast.Ident); ok && typed.Tok == token.DEFINE {
					inner.bind(name.Name, "?")
				} else if side != nil && typed.Tok != token.DEFINE {
					linker.walk(side, inner)
				}
			}
			linker.walk(typed.Body, inner)
		case *ast.CaseClause:
			inner := newLifecycleScope(scope)
			for _, expression := range typed.List {
				linker.walk(expression, inner)
			}
			for _, statement := range typed.Body {
				linker.walk(statement, inner)
			}
		case *ast.CommClause:
			inner := newLifecycleScope(scope)
			linker.walkAll(inner, typed.Comm)
			for _, statement := range typed.Body {
				linker.walk(statement, inner)
			}
		default:
			return linker.visit(visited, scope)
		}
		return false
	})
}

func (linker *lifecycleLinker) visit(visited ast.Node, scope *lifecycleScope) bool {
	switch typed := visited.(type) {
	case *ast.AssignStmt:
		if typed.Tok == token.DEFINE {
			for _, value := range typed.Rhs {
				linker.walk(value, scope)
			}
			linker.types.assign(scope, typed.Lhs, typed.Rhs)
			return false
		}
	case *ast.ValueSpec:
		for _, value := range typed.Values {
			linker.walk(value, scope)
		}
		for index, name := range typed.Names {
			switch {
			case typed.Type != nil:
				scope.bind(name.Name, lifecycleKind(typed.Type, linker.function.typeParams))
			case len(typed.Values) == len(typed.Names):
				linker.types.assign(scope, []ast.Expr{name}, []ast.Expr{typed.Values[index]})
			default:
				scope.bind(name.Name, "?")
			}
		}
		return false
	case *ast.CompositeLit:
		for _, element := range typed.Elts {
			if pair, ok := element.(*ast.KeyValueExpr); ok && linker.structKeyed(typed) {
				if _, bare := pair.Key.(*ast.Ident); bare {
					linker.walk(pair.Value, scope)
					continue
				}
			}
			linker.walk(element, scope)
		}
		return false
	case *ast.Ident:
		if bare, ok := linker.graph.funcs[typed.Name]; ok && bare.receiver == "" {
			if _, shadowed := scope.lookup(typed.Name); !shadowed {
				linker.callees[bare.key] = true
			}
		}
	case *ast.SelectorExpr:
		callees, port := linker.resolve(typed, scope)
		if port != "" {
			linker.graph.ports[linker.key][port] = true
		}
		for _, callee := range callees {
			linker.callees[callee] = true
		}
		linker.walk(typed.X, scope)
		return false
	}
	return true
}

func (linker *lifecycleLinker) structKeyed(literal *ast.CompositeLit) bool {
	switch literal.Type.(type) {
	case nil, *ast.StructType:
		return true
	case *ast.MapType, *ast.ArrayType:
		return false
	}
	name := lifecycleTypeName(literal.Type)
	if linker.types.named[name] {
		_, structure := linker.types.fields[name]
		return structure
	}
	return true
}

func (graph *lifecycleGraph) match(spec string) []string {
	if _, ok := graph.funcs[spec]; ok {
		return []string{spec}
	}
	return nil
}

func (graph *lifecycleGraph) matchAll(t *testing.T, kind string, specs []string) map[string]bool {
	t.Helper()
	keys := map[string]bool{}
	for _, spec := range specs {
		found := graph.match(spec)
		if len(found) == 0 {
			t.Errorf("%s %q no longer names a lifecycle function; update the list in lifecycle_partition_test.go", kind, spec)
		}
		for _, key := range found {
			keys[key] = true
		}
	}
	return keys
}

type lifecycleWalk struct {
	parent map[string]string
	edges  map[string]bool
}

func (graph *lifecycleGraph) reach(entries map[string]bool, skip []string) lifecycleWalk {
	walk := lifecycleWalk{parent: map[string]string{}, edges: map[string]bool{}}
	var queue []string
	for key := range entries {
		walk.parent[key] = ""
		queue = append(queue, key)
	}
	sort.Strings(queue)
	for len(queue) > 0 {
		key := queue[0]
		queue = queue[1:]
		for _, callee := range graph.edges[key] {
			edge := key + ">" + callee
			if slices.Contains(skip, edge) {
				walk.edges[edge] = true
				continue
			}
			if _, seen := walk.parent[callee]; !seen {
				walk.parent[callee] = key
				queue = append(queue, callee)
			}
		}
	}
	return walk
}

func (walk lifecycleWalk) path(key string) string {
	var chain []string
	for current := key; current != ""; current = walk.parent[current] {
		chain = append(chain, current)
	}
	slices.Reverse(chain)
	return strings.Join(chain, " -> ")
}

func (walk lifecycleWalk) reached() []string {
	keys := make([]string, 0, len(walk.parent))
	for key := range walk.parent {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func TestLifecyclePlannerReachesNoEffect(t *testing.T) {
	graph := loadLifecycleGraph(t)
	entries := graph.matchAll(t, "planner entry point", lifecyclePlannerEntries())
	sinks := graph.matchAll(t, "effect sink", lifecycleEffectSinks())
	for _, violation := range plannerViolations(graph, entries, sinks, lifecycleForbiddenCalls(), lifecyclePlannerEdgeExemptions(), lifecyclePlannerCallExemptions()) {
		t.Error(violation)
	}
}

// plannerViolations reports each effect sink, Transaction holder and forbidden
// port call the planner entries reach, and each exemption nothing uses.
func plannerViolations(graph *lifecycleGraph, entries, sinks map[string]bool, forbidden, edgeExemptions, callExemptions []string) []string {
	var violations []string
	walk := graph.reach(entries, edgeExemptions)
	for _, edge := range edgeExemptions {
		if !walk.edges[edge] {
			violations = append(violations, fmt.Sprintf("planner edge exemption %q no longer occurs; remove it", edge))
		}
	}
	usedCalls := map[string]bool{}
	for _, key := range walk.reached() {
		if sinks[key] {
			violations = append(violations, fmt.Sprintf("planner reaches effect %s: %s", key, walk.path(key)))
		}
		if graph.handles[key] {
			violations = append(violations, fmt.Sprintf("planner reaches %s, which takes a Transaction: %s", key, walk.path(key)))
		}
		for _, name := range forbidden {
			if !graph.ports[key][name] {
				continue
			}
			exemption := key + ":" + name
			if slices.Contains(callExemptions, exemption) {
				usedCalls[exemption] = true
				continue
			}
			violations = append(violations, fmt.Sprintf("planner reaches %s, which calls %s: %s", key, name, walk.path(key)))
		}
	}
	for _, exemption := range callExemptions {
		if !usedCalls[exemption] {
			violations = append(violations, fmt.Sprintf("planner call exemption %q no longer occurs; remove it", exemption))
		}
	}
	return violations
}

func TestLifecycleExecutorNeverReplans(t *testing.T) {
	graph := loadLifecycleGraph(t)
	entries := graph.matchAll(t, "executor entry point", lifecycleExecutorEntries())
	targets := graph.matchAll(t, "replanning target", lifecycleReplanningTargets())
	for _, violation := range replanViolations(graph, entries, targets) {
		t.Error(violation)
	}
}

// replanViolations reports each replanning target the executor entries reach.
func replanViolations(graph *lifecycleGraph, entries, targets map[string]bool) []string {
	var violations []string
	walk := graph.reach(entries, nil)
	for _, key := range walk.reached() {
		if targets[key] {
			violations = append(violations, fmt.Sprintf("executor re-plans through %s: %s", key, walk.path(key)))
		}
	}
	return violations
}

// lifecycleFixture is a planted lifecycle package: one effect sink, one
// replanning target and one forbidden port, reached from a planner function
// per way the resolver links a call, and one planner that reaches none.
const lifecycleFixture = `package lifecycle

type Transaction struct{ id string }

type store interface{ MutateLifecycle() error }

type executes interface{ execute() }

type Service struct {
	store store
	options Options
}

type Options struct {
	DriveMachine func()
	BeginInvocation InvocationStarter
}

type InvocationStarter = (BeginInvocation)

type BeginInvocation func()

type hooks struct{ drive func(*Service) }

type worker struct{ hooks }

type wrapper struct{ *Service }

type holder struct{ tx Transaction }

func (s *Service) execute() {}

func (s *Service) planFrom() {}

func (s *Service) clean() { s.planFrom() }

func (s *Service) direct() { s.execute() }

func (s *Service) throughInterface() {
	var target executes = s
	target.execute()
}

func (s *Service) throughEmbedding() {
	held := wrapper{s}
	held.execute()
}

func (s *Service) throughUnknown(targets map[string]executes) { targets["x"].execute() }

func (s *Service) throughClosure() { run := func() { s.execute() }; run() }

func (s *Service) throughHelper() { helper(s) }

func helper(s *Service) { s.direct() }

func (s *Service) throughPort() { _ = s.store.MutateLifecycle() }

func (s *Service) throughFunctionField() { s.options.DriveMachine() }

func (s *Service) throughNamedFunctionField() { s.options.BeginInvocation() }

func (s *Service) throughShadowingMethod(w worker) { w.drive(s) }

func (w worker) drive(s *Service) { s.execute() }

func (s *Service) holding(state holder) {}

func (s *Service) run() { s.planFrom() }

func (s *Service) runClean() { s.execute() }
`

// TestLifecyclePartitionRefusesWhatItGuards proves the partition rules on a
// planted package: each planner entry reaches the effect through the call
// form its name says (directly, through an interface, an embedded field, a
// receiver of unknown type, a closure or a package function), through an
// interface method or function-typed field, or takes a Transaction. An
// exempted call and edge pass and a stale exemption
// fails; and an executor entry that re-plans fails where one that executes
// passes.
func TestLifecyclePartitionRefusesWhatItGuards(t *testing.T) {
	syntax, err := parser.ParseFile(token.NewFileSet(), "fixture.go", lifecycleFixture, 0)
	if err != nil {
		t.Fatal(err)
	}
	graph := lifecycleGraphOf(map[string]*ast.File{"fixture.go": syntax})
	sinks := map[string]bool{"Service.execute": true}
	forbidden := lifecycleForbiddenCalls()
	effect := func(chain ...string) []string {
		return []string{"planner reaches effect Service.execute: " + strings.Join(append(chain, "Service.execute"), " -> ")}
	}
	for _, row := range []struct {
		entry                 string
		edgeExemptions, calls []string
		want                  []string
	}{
		{"Service.clean", nil, nil, nil},
		{"Service.direct", nil, nil, effect("Service.direct")},
		{"Service.throughInterface", nil, nil, effect("Service.throughInterface")},
		{"Service.throughEmbedding", nil, nil, effect("Service.throughEmbedding")},
		{"Service.throughUnknown", nil, nil, effect("Service.throughUnknown")},
		{"Service.throughClosure", nil, nil, effect("Service.throughClosure")},
		{"Service.throughHelper", nil, nil, effect("Service.throughHelper", "helper", "Service.direct")},
		{"Service.throughPort", nil, nil, []string{"planner reaches Service.throughPort, which calls MutateLifecycle: Service.throughPort"}},
		{"Service.throughFunctionField", nil, nil, []string{"planner reaches Service.throughFunctionField, which calls Options.DriveMachine: Service.throughFunctionField"}},
		{"Service.throughNamedFunctionField", nil, nil, []string{"planner reaches Service.throughNamedFunctionField, which calls Options.BeginInvocation: Service.throughNamedFunctionField"}},
		{"Service.throughShadowingMethod", nil, nil, effect("Service.throughShadowingMethod", "worker.drive")},
		{"Service.holding", nil, nil, []string{"planner reaches Service.holding, which takes a Transaction: Service.holding"}},
		{"Service.throughPort", nil, []string{"Service.throughPort:MutateLifecycle"}, nil},
		{"Service.direct", []string{"Service.direct>Service.execute"}, nil, nil},
		{"Service.clean", []string{"Service.clean>Service.execute"}, []string{"Service.clean:MutateLifecycle"}, []string{
			`planner edge exemption "Service.clean>Service.execute" no longer occurs; remove it`,
			`planner call exemption "Service.clean:MutateLifecycle" no longer occurs; remove it`,
		}},
	} {
		t.Run(row.entry, func(t *testing.T) {
			got := plannerViolations(graph, map[string]bool{row.entry: true}, sinks, forbidden, row.edgeExemptions, row.calls)
			if !slices.Equal(got, row.want) {
				t.Fatalf("violations:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(row.want, "\n"))
			}
		})
	}
	targets := map[string]bool{"Service.planFrom": true}
	if got, want := replanViolations(graph, map[string]bool{"Service.run": true}, targets), []string{"executor re-plans through Service.planFrom: Service.run -> Service.planFrom"}; !slices.Equal(got, want) {
		t.Errorf("executor violations = %q, want %q", got, want)
	}
	if got := replanViolations(graph, map[string]bool{"Service.runClean": true}, targets); len(got) != 0 {
		t.Errorf("an executor that only executes was refused: %q", got)
	}
}

func TestLifecycleFilesAreClassified(t *testing.T) {
	classes := lifecycleFileClasses()
	entries, err := os.ReadDir(lifecycleDirectory)
	if err != nil {
		t.Fatal(err)
	}
	present := map[string]bool{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		present[name] = true
		class, listed := classes[name]
		switch {
		case !listed:
			t.Errorf("%s has no class; add it to lifecycleFileClasses as planner, executor, orchestrator, reader or shared", name)
		case !slices.Contains([]string{"planner", "executor", "orchestrator", "reader", "shared"}, class):
			t.Errorf("%s has unknown class %q", name, class)
		}
	}
	for name := range classes {
		if !present[name] {
			t.Errorf("lifecycleFileClasses lists %s, which no longer exists; remove it", name)
		}
	}
}
