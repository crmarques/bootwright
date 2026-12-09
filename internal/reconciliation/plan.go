package reconciliation

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/crmarques/bootwright/internal/canonicaljson"
)

const (
	MaxBlocks            = 654
	MaxGroups            = 32
	MaxMachines          = 512
	MaxImpacts           = MaxBlocks
	MaxExclusive         = 64
	MaxRequestBytes      = 256 << 10
	MaxPlanRequestBytes  = 8 << 20
	maxDescription       = 200
	maxPublicationImpact = 512
	maxIdentifier        = 63
)

type Verb string

const (
	Apply   Verb = "apply"
	Destroy Verb = "destroy"
	Update  Verb = "update"
)

// Group is one presentation step a capability performs across one or more
// Machines. The plan freezes its identity and order before effects, so an
// adapter can neither invent nor reorder a group.
type Group struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Machines    []string `json:"machines"`
}

// ObjectRef is one need: the provision Family names on a declared API object.
type ObjectRef struct {
	Kind   string
	Object string
	Family string
	Field  string
}

const EveryBlock = "every-block"

type NeedClass struct {
	Kinds     []string
	Target    string
	Provision string
	Fields    []string
	Rule      string
}

func (c NeedClass) Declares(kind string, need ObjectRef) bool {
	return slices.Contains(c.Kinds, kind) && c.Target == need.Kind && c.MatchesProvision(need.Family)
}

func (c NeedClass) MatchesProvision(provision string) bool {
	prefix, patterned := strings.CutSuffix(c.Provision, "/*")
	if !patterned {
		return c.Provision == provision
	}
	name, found := strings.CutPrefix(provision, prefix+"/")
	return prefix != "" && found && name != "" && !strings.ContainsAny(name, "/*")
}

type Provision struct {
	Kind   string
	Object string
	Name   string
	Unique bool
}

type Provisions map[ObjectRef][]string

func ProvisionsOf(definitions []BlockDefinition) Provisions {
	provisions := Provisions{}
	for _, definition := range definitions {
		provisions.add(ObjectRef{Kind: definition.Kind, Object: definition.Object}, definition.ID)
		provisions.add(ObjectRef{Kind: definition.Kind, Object: definition.Object, Family: EveryBlock}, definition.ID)
		if definition.Family != "" {
			provisions.add(ObjectRef{Kind: definition.Kind, Object: definition.Object, Family: definition.Family}, definition.ID)
		}
		for _, provision := range definition.Provides {
			provisions.add(ObjectRef{Kind: provision.Kind, Object: provision.Object, Family: provision.Name}, definition.ID)
		}
	}
	return provisions
}

func (p Provisions) add(reference ObjectRef, id string) {
	if !slices.Contains(p[reference], id) {
		p[reference] = append(p[reference], id)
	}
}

func uniqueProvisions(definitions []BlockDefinition) error {
	providers, unique := map[ObjectRef][]string{}, map[ObjectRef]bool{}
	for _, definition := range definitions {
		for _, provision := range definition.Provides {
			reference := ObjectRef{Kind: provision.Kind, Object: provision.Object, Family: provision.Name}
			if !slices.Contains(providers[reference], definition.ID) {
				providers[reference] = append(providers[reference], definition.ID)
			}
			unique[reference] = unique[reference] || provision.Unique
			if ids := providers[reference]; unique[reference] && len(ids) > 1 {
				return planError("lifecycle blocks " + ids[0] + " and " + ids[1] + " both provide " + provision.Name + " of " + provision.Kind + "/" + provision.Object + ", which only one block may provide")
			}
		}
	}
	return nil
}

func (p Provisions) Providers(need ObjectRef) ([]string, bool) {
	ids, found := p[ObjectRef{Kind: need.Kind, Object: need.Object, Family: need.Family}]
	return ids, found
}

func (r ObjectRef) Names(other ObjectRef) bool {
	return r.Kind == other.Kind && r.Object == other.Object && r.Family == other.Family
}

// BlockDefinition is what a capability contributes. Reconciliation resolves its
// requirements into dependencies, orders the definitions and freezes them as
// blocks; a capability never chooses plan order.
type BlockDefinition struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	Stage       Stage  `json:"stage"`
	// DeclaredStage identifies the capability's stage when prerequisites raise it.
	DeclaredStage Stage `json:"declaredStage,omitempty"`
	// Requires resolves into Dependencies before the plan freezes, so a frozen
	// block carries only the block identities it waits for.
	Requires      []ObjectRef `json:"-"`
	Dependencies  []string    `json:"dependencies"`
	Prerequisites []string    `json:"prerequisites,omitempty"`
	ClusterOwners []string    `json:"clusterOwners,omitempty"`
	Family        string      `json:"-"`
	Provides      []Provision `json:"-"`
	// Exclusive names host resources this block does not share while it runs.
	// Two blocks that name one key never run at the same time, even when the
	// graph would allow it, because the graph orders what one block needs from
	// another and not what two of them would write to at once.
	Exclusive []string `json:"exclusive,omitempty"`
	Throttle  string   `json:"throttle,omitempty"`
	Impacts   []string `json:"impacts"`
	Consumes  []string `json:"consumes"`
	// Applies supplies the effects from which admission derives Consumes.
	Applies        []LocatedEffect `json:"-"`
	Groups         []Group         `json:"groups"`
	Relaxation     string          `json:"relaxation,omitempty"`
	Hosts          *[]ApplyHost    `json:"hosts,omitempty"`
	Inverse        *Inverse        `json:"inverse,omitempty"`
	Kind           string          `json:"kind"`
	Object         string          `json:"object"`
	Implementation string          `json:"implementation"`
	ContentDigest  string          `json:"contentDigest"`
	Request        json.RawMessage `json:"request"`
	ProofWindow    *ProofWindow    `json:"proofWindow,omitempty"`
}

type ProofWindow struct {
	Consumer        ObjectRef `json:"-"`
	Dependent       string    `json:"dependent"`
	LifetimeSeconds int       `json:"lifetimeSeconds"`
}

type Inverse struct {
	LeavesWith []string        `json:"leavesWith,omitempty"`
	KeptHosts  []string        `json:"keptHosts,omitempty"`
	Blanks     []string        `json:"blanks,omitempty"`
	Covers     string          `json:"covers,omitempty"`
	Needs      string          `json:"needs,omitempty"`
	Survivors  []Survivor      `json:"survivors,omitempty"`
	Effects    []LocatedEffect `json:"effects,omitempty"`
	Basis      string          `json:"basis,omitempty"`
	Recorded   *Recorded       `json:"recorded,omitempty"`
	Hosts      []HostNeed      `json:"hosts,omitempty"`
	Influence  []string        `json:"influence,omitempty"`
	Unread     bool            `json:"unread,omitempty"`
	Phase      string          `json:"phase,omitempty"`
	Inverted   *[]string       `json:"inverted,omitempty"`
	ReplaySafe bool            `json:"replaySafe,omitempty"`
	OnKept     string          `json:"onKept,omitempty"`
	OnReleased string          `json:"onReleased,omitempty"`
	KeptReason string          `json:"keptReason,omitempty"`
	Relaxed    []RelaxedLocus  `json:"relaxed,omitempty"`
}

type RelaxedLocus struct {
	Machine string `json:"machine"`
	Method  string `json:"method"`
}

const (
	RelaxAbandon       = "abandon"
	RelaxMetadataClear = "metadataClear"
	RelaxRetain        = "retain"
	RelaxPoweredOff    = "powered-off"
)

func KnownRelaxedMethod(method string) bool {
	return slices.Contains([]string{RelaxAbandon, RelaxMetadataClear, RelaxRetain, RelaxPoweredOff}, method)
}

func CompareRelaxed(a, b RelaxedLocus) int {
	return cmp.Or(strings.Compare(a.Machine, b.Machine), strings.Compare(a.Method, b.Method))
}

type HostNeed struct {
	Machine string `json:"machine"`
	Power   string `json:"power"`
}

const (
	PowerOff  = "off"
	PowerOn   = "on"
	PowerNone = "none"
)

type ApplyHost struct {
	Machine string `json:"machine"`
	Power   string `json:"power"`
	Placed  bool   `json:"placed,omitempty"`
}

type Survivor struct {
	Machine   string `json:"machine"`
	RemovedBy string `json:"removedBy,omitempty"`
}

const (
	CoverageDeleted     = "deleted"
	CoverageRootErased  = "root-erased"
	CoverageRootCleared = "root-cleared"
	CoverageDataDisks   = "data-disks"
	CoverageWaived      = "waived"
)

const (
	NeedRootGone     = "root-gone"
	NeedHostReleased = "host-released"
)

const (
	PhasePreStop      = "pre-stop"
	PhaseOnline       = "online"
	PhaseDeferredStop = "deferred-stop"
)

func KnownPhase(phase string) bool {
	return phase == PhasePreStop || phase == PhaseOnline || phase == PhaseDeferredStop
}

func KnownCoverage(coverage string) bool {
	return slices.Contains([]string{CoverageDeleted, CoverageRootErased, CoverageRootCleared, CoverageDataDisks, CoverageWaived}, coverage)
}

func KnownNeed(need string) bool {
	return need == NeedRootGone || need == NeedHostReleased
}

const (
	OnKeptUntouched   = "untouched"
	OnKeptRecords     = "records"
	OnKeptBlank       = "blank"
	OnKeptOnline      = "online"
	OnKeptWithCluster = "with-cluster"
	OnKeptRefuses     = "refuses"
)

const (
	OnReleasedLeaves  = "leaves"
	OnReleasedErase   = "erase"
	OnReleasedRefuses = "refuses"
)

func KnownOnKept(mode string) bool {
	return slices.Contains([]string{OnKeptUntouched, OnKeptRecords, OnKeptBlank, OnKeptOnline, OnKeptWithCluster, OnKeptRefuses}, mode)
}

func KnownOnReleased(mode string) bool {
	return mode == OnReleasedLeaves || mode == OnReleasedErase || mode == OnReleasedRefuses
}

func SafeKeptReason(reason string) bool { return safeDescription(reason) }

func RootGone(coverage string) bool {
	return coverage == CoverageDeleted || coverage == CoverageRootErased || coverage == CoverageRootCleared
}

func (i *Inverse) Stated() bool {
	return i != nil && (len(i.LeavesWith) != 0 || len(i.KeptHosts) != 0 || i.Covers != "" || i.Needs != "" || len(i.Survivors) != 0 || len(i.Effects) != 0 || i.Basis != "" || i.Recorded != nil || len(i.Hosts) != 0 || len(i.Influence) != 0 || i.Unread || i.Phase != "" || i.Inverted != nil || i.ReplaySafe || i.OnKept != "" || i.OnReleased != "" || i.KeptReason != "" || len(i.Relaxed) != 0)
}

type Block struct {
	BlockDefinition
	RequestDigest string `json:"requestDigest"`
}

const ManagedMachineFamily = "substrate-machine"

const PhysicalEraseFamily = "physical-erase"

type Plan struct {
	Preparation *PreparationScope `json:"preparation,omitempty"`
	Verb        Verb              `json:"verb"`
	Blocks      []Block           `json:"blocks"`
	Withdraws   []string          `json:"withdraws,omitempty"`
}

// NewPlan orders definitions deterministically and freezes canonical requests.
func NewPlan(verb Verb, definitions []BlockDefinition) (Plan, error) {
	return newPlan(verb, definitions, false)
}

// NewApplyPlan freezes the effective stages of a freshly resolved graph.
// Reconstructing a stored plan uses NewPlan and preserves its frozen stages.
func NewApplyPlan(definitions []BlockDefinition) (Plan, error) {
	return newPlan(Apply, definitions, true)
}

func newPlan(verb Verb, definitions []BlockDefinition, effectiveStages bool) (Plan, error) {
	if verb != Apply && verb != Destroy && verb != Update {
		return Plan{}, planError("lifecycle plan verb is not recognized")
	}
	gates := 0
	for _, definition := range definitions {
		if IsStopGate(definition) {
			gates++
		}
	}
	if len(definitions)-gates > MaxBlocks || gates > MaxBlocks {
		return Plan{}, recordsPlanTooLarge.Fail(fmt.Sprintf("lifecycle plan has %d blocks, over its limit of %d; its largest families are %s", len(definitions)-gates, MaxBlocks, largestFamilies(definitions)), "")
	}
	requestBytes := 0
	for _, definition := range definitions {
		if definition.Relaxation != "" && verb != Destroy {
			return Plan{}, planError("lifecycle plan relaxes a block it does not remove")
		}
		if definition.ProofWindow != nil && verb != Apply {
			return Plan{}, planError("lifecycle plan declares a proof window for a block it does not apply")
		}
		if definition.Inverse != nil && verb != Destroy {
			return Plan{}, planError("lifecycle plan states the inverse of a block it does not remove")
		}
		if definition.Hosts != nil && (verb != Apply || !validApplyHosts(*definition.Hosts)) {
			return Plan{}, planError("lifecycle plan states an apply host column only on an apply block, bounded, unique, ordered safe Machine names, each needing power off, on or none")
		}
		if IsStopGate(definition) && verb != Destroy {
			return Plan{}, planError("lifecycle plan stops Machines at a gate of a removal it does not perform")
		}
		if verb == Destroy && !slices.Equal(definition.Consumes, ConsumedBy(definition.Inverse.effects())) {
			return Plan{}, planError("lifecycle removal block " + quoted(definition.ID) + " consumes other authorizations than its effects decide")
		}
		if !IsStopGate(definition) {
			requestBytes += len(definition.Request)
		}
		if requestBytes > MaxPlanRequestBytes {
			return Plan{}, recordsPlanTooLarge.Fail(fmt.Sprintf("lifecycle plan exceeds its %d MiB aggregate request limit", MaxPlanRequestBytes>>20), "")
		}
	}
	resolved, err := ResolveRequirements(definitions)
	if err != nil {
		return Plan{}, err
	}
	if err := checkPrerequisites(verb, resolved); err != nil {
		return Plan{}, err
	}
	ordered, err := order(resolved)
	if err != nil {
		return Plan{}, err
	}
	if effectiveStages {
		raiseApplyStages(ordered)
	}
	blocks := make([]Block, 0, len(ordered))
	for _, definition := range ordered {
		digest, err := RequestDigest(definition)
		if err != nil {
			return Plan{}, err
		}
		blocks = append(blocks, Block{BlockDefinition: deliberate(clone(definition)), RequestDigest: digest})
	}
	return Plan{Verb: verb, Blocks: blocks}, nil
}

func largestFamilies(definitions []BlockDefinition) string {
	counts := map[string]int{}
	for _, definition := range definitions {
		family := definition.Family
		if family == "" {
			family = definition.Kind
		}
		counts[family]++
	}
	families := slices.SortedFunc(maps.Keys(counts), func(a, b string) int {
		if counts[a] != counts[b] {
			return counts[b] - counts[a]
		}
		return strings.Compare(a, b)
	})
	named := make([]string, 0, 3)
	for _, family := range families[:min(3, len(families))] {
		named = append(named, fmt.Sprintf("%s %d", family, counts[family]))
	}
	return strings.Join(named, ", ")
}

// deliberate gives every list a block always carries one encoding when it is
// empty, so a frozen plan reads [] there and never null.
func deliberate(definition BlockDefinition) BlockDefinition {
	if definition.Dependencies == nil {
		definition.Dependencies = []string{}
	}
	if len(definition.Prerequisites) == 0 {
		definition.Prerequisites = nil
	}
	if definition.Impacts == nil {
		definition.Impacts = []string{}
	}
	if definition.Consumes == nil {
		definition.Consumes = []string{}
	}
	if definition.Groups == nil {
		definition.Groups = []Group{}
	}
	return definition
}

// Inverse reverses dependency edges so each provider waits until its consumers
// are gone. NewPlan applies the canonical order to the resulting removal.
func (p Plan) Inverse() (Plan, error) {
	for _, block := range p.Blocks {
		if len(block.Prerequisites) != 0 {
			return Plan{}, planError("lifecycle plan with prerequisites cannot be inverted without the plans that hold them")
		}
	}
	dependents := map[string][]string{}
	for _, block := range p.Blocks {
		for _, dependency := range block.Dependencies {
			dependents[dependency] = append(dependents[dependency], block.ID)
		}
	}
	definitions := make([]BlockDefinition, 0, len(p.Blocks))
	for _, block := range p.Blocks {
		definition := clone(block.BlockDefinition)
		definition.Dependencies, definition.Hosts, definition.ProofWindow = dependents[block.ID], nil, nil
		definition.Consumes = ConsumedBy(definition.Inverse.effects())
		definition.Exclusive = keptOnRemoval(definition.Exclusive)
		definitions = append(definitions, definition)
	}
	return NewPlan(Destroy, definitions)
}

// Retain narrows a plan to the blocks named and drops every edge to a block it
// does not keep, because a block outside the set is not this plan's to wait
// for. What remains is ordered by the same canonical rule, so a narrowed
// removal is still a plan this executable can rebuild from its frozen record.
func (p Plan) Retain(ids []string) (Plan, error) {
	definitions := make([]BlockDefinition, 0, len(p.Blocks))
	for _, block := range p.Blocks {
		if !slices.Contains(ids, block.ID) {
			continue
		}
		definition := clone(block.BlockDefinition)
		definition.Dependencies = slices.DeleteFunc(definition.Dependencies, func(id string) bool {
			return !slices.Contains(ids, id)
		})
		if definition.ProofWindow != nil && !slices.Contains(ids, definition.ProofWindow.Dependent) {
			definition.ProofWindow = nil
		}
		definitions = append(definitions, definition)
	}
	result, err := NewPlan(p.Verb, definitions)
	if err == nil {
		result, err = result.WithWithdraws(p.Withdraws)
	}
	if err != nil {
		return Plan{}, err
	}
	return result.WithPreparation(p.Preparation)
}

func (p Plan) RetainClosed(ids []string) (Plan, error) {
	dependencies := map[string][]string{}
	for _, block := range p.Blocks {
		dependencies[block.ID] = block.Dependencies
	}
	for _, block := range p.Blocks {
		if !slices.Contains(ids, block.ID) {
			continue
		}
		for _, dropped := range block.Dependencies {
			if slices.Contains(ids, dropped) {
				continue
			}
			seen, frontier := map[string]bool{dropped: true}, []string{dropped}
			for len(frontier) != 0 {
				next := frontier[0]
				frontier = frontier[1:]
				for _, dependency := range dependencies[next] {
					if slices.Contains(ids, dependency) {
						return Plan{}, planError("lifecycle narrowing keeps block " + block.ID + " and block " + dependency + " but drops block " + dropped + ", which orders them")
					}
					if !seen[dependency] {
						seen[dependency] = true
						frontier = append(frontier, dependency)
					}
				}
			}
		}
	}
	return p.Retain(ids)
}

func (p Plan) Block(id string) (Block, bool) {
	for _, block := range p.Blocks {
		if block.ID == id {
			return cloneBlock(block), true
		}
	}
	return Block{}, false
}

func (p Plan) Digest() (string, error) {
	if p.Preparation != nil {
		if _, err := p.WithPreparation(p.Preparation); err != nil {
			return "", err
		}
	}
	if _, err := p.WithWithdraws(p.Withdraws); err != nil {
		return "", err
	}
	data, err := json.Marshal(struct {
		Domain      string            `json:"domain"`
		Verb        Verb              `json:"verb"`
		Blocks      []Block           `json:"blocks"`
		Preparation *PreparationScope `json:"preparation,omitempty"`
		Withdraws   []string          `json:"withdraws,omitempty"`
	}{"bootwright.reconciliation.plan-v1", p.Verb, p.Blocks, p.Preparation, p.Withdraws})
	if err != nil {
		return "", planError("lifecycle plan cannot be canonically represented")
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

func RequestDigest(definition BlockDefinition) (string, error) {
	if err := canonicalRequest(definition.Request); err != nil {
		return "", err
	}
	data, err := json.Marshal(struct {
		Domain         string          `json:"domain"`
		Kind           string          `json:"kind"`
		Object         string          `json:"object"`
		Implementation string          `json:"implementation"`
		ContentDigest  string          `json:"contentDigest"`
		Request        json.RawMessage `json:"request"`
	}{"bootwright.reconciliation.request-v1", definition.Kind, definition.Object, definition.Implementation, definition.ContentDigest, definition.Request})
	if err != nil {
		return "", planError("lifecycle block request cannot be canonically represented")
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

// ResolveRequirements converts declared API dependencies into block edges.
func ResolveRequirements(definitions []BlockDefinition) ([]BlockDefinition, error) {
	resolved, _, err := ResolveRequirementsBeside(definitions, nil)
	return resolved, err
}

func ResolveRequirementsBeside(definitions []BlockDefinition, external func(ObjectRef) bool) ([]BlockDefinition, []ObjectRef, error) {
	if err := uniqueProvisions(definitions); err != nil {
		return nil, nil, err
	}
	realized := ProvisionsOf(definitions)
	resolved := make([]BlockDefinition, 0, len(definitions))
	var outside []ObjectRef
	for _, definition := range definitions {
		dependencies := slices.Clone(definition.Dependencies)
		for _, requirement := range definition.Requires {
			blocks, found := realized.Providers(requirement)
			if reference := (ObjectRef{Kind: requirement.Kind, Object: requirement.Object}); !found && external != nil && external(reference) {
				if !slices.Contains(outside, reference) {
					outside = append(outside, reference)
				}
				continue
			}
			if !found {
				subject := requirement.Kind + "/" + requirement.Object
				if requirement.Family != "" && requirement.Family != EveryBlock {
					subject += " from its " + requirement.Family + " family"
				}
				if requirement.Field != "" {
					subject += " through " + requirement.Field
				}
				return nil, nil, planError("lifecycle block " + definition.ID + " of " + definition.Kind + "/" + definition.Object + " requires " + subject + ", which no block in this plan realizes")
			}
			for _, id := range blocks {
				if id != definition.ID && !slices.Contains(dependencies, id) {
					dependencies = append(dependencies, id)
				}
			}
		}
		slices.Sort(dependencies)
		definition.Dependencies = slices.Compact(dependencies)
		definition.Requires, definition.Family, definition.Applies = nil, "", nil
		if window := definition.ProofWindow; window != nil && window.Consumer != (ObjectRef{}) {
			consumers := realized[ObjectRef{Kind: window.Consumer.Kind, Object: window.Consumer.Object, Family: window.Consumer.Family}]
			if len(consumers) != 1 {
				return nil, nil, planError("lifecycle block " + definition.ID + " declares a proof window for " + window.Consumer.Kind + "/" + window.Consumer.Object + ", which no single block in this plan realizes")
			}
			definition.ProofWindow = &ProofWindow{Dependent: consumers[0], LifetimeSeconds: window.LifetimeSeconds}
		}
		resolved = append(resolved, definition)
	}
	slices.SortFunc(outside, func(a, b ObjectRef) int {
		return cmp.Or(strings.Compare(a.Kind, b.Kind), strings.Compare(a.Object, b.Object))
	})
	return resolved, outside, nil
}

func checkPrerequisites(verb Verb, definitions []BlockDefinition) error {
	own := make(map[string]bool, len(definitions))
	for _, definition := range definitions {
		own[definition.ID] = true
	}
	for _, definition := range definitions {
		if len(definition.Prerequisites) != 0 && verb != Apply {
			return planError("only an apply plan carries prerequisites")
		}
		for _, prerequisite := range definition.Prerequisites {
			if own[prerequisite] {
				return planError("lifecycle block prerequisite is a block of its own plan")
			}
		}
	}
	return nil
}

// order writes the plan wave by wave: every block sits after each block it
// waits for, and blocks that wait for nothing more than each other's depth sit
// together in identity order. The result groups work by dependency depth.
// Numbering stays stable even
// when execution prefers a later ready block to advance a longer chain.
func order(definitions []BlockDefinition) ([]BlockDefinition, error) {
	known := make(map[string]BlockDefinition, len(definitions))
	for _, definition := range definitions {
		if !validClusterOwners(definition.ClusterOwners) {
			return nil, planError("lifecycle block cluster owners are invalid")
		}
		if err := validateDefinition(definition); err != nil {
			return nil, err
		}
		if earlier, duplicate := known[definition.ID]; duplicate {
			if earlier.Kind == definition.Kind && earlier.Object == definition.Object {
				return nil, planError("lifecycle plan repeats a block identity")
			}
			return nil, recordsBlockIdentityClash.Fail(fmt.Sprintf("%s %s and %s %s both name the block %s", earlier.Kind, earlier.Object, definition.Kind, definition.Object, definition.ID), "rename one of the two objects so their block identities differ")
		}
		known[definition.ID] = definition
	}
	for _, definition := range definitions {
		if definition.Inverse == nil {
			continue
		}
		for _, id := range definition.Inverse.LeavesWith {
			if _, found := known[id]; !found {
				return nil, planError("lifecycle block leaves with a block the plan does not contain")
			}
		}
		for _, effect := range definition.Inverse.Effects {
			if effect.Disposition.Kind == DispositionTakenBackBy {
				continue
			}
			for _, block := range effect.Disposition.Blocks {
				if _, found := known[block]; !found {
					return nil, planError("lifecycle block effect leaves with a block the plan does not contain")
				}
			}
		}
		for _, id := range definition.Inverse.Takers() {
			if _, found := known[id]; !found {
				return nil, planError("lifecycle block effect is taken back by a block the plan does not contain")
			}
		}
		if inverted := definition.Inverse.Inverted; inverted != nil && slices.ContainsFunc(*inverted, func(id string) bool { _, found := known[id]; return !found }) {
			return nil, planError("lifecycle block was inverted from a block the plan does not contain")
		}
	}
	if err := validateStopGates(known); err != nil {
		return nil, err
	}
	if err := validateProofWindows(known); err != nil {
		return nil, err
	}
	wave, err := waves(known)
	if err != nil {
		return nil, err
	}
	ordered := make([]BlockDefinition, 0, len(definitions))
	for _, definition := range definitions {
		ordered = append(ordered, known[definition.ID])
	}
	slices.SortFunc(ordered, func(x, y BlockDefinition) int {
		if depth := wave[x.ID] - wave[y.ID]; depth != 0 {
			return depth
		}
		return strings.Compare(x.ID, y.ID)
	})
	return ordered, nil
}

// waves computes the longest dependency path for each block.
func waves(known map[string]BlockDefinition) (map[string]int, error) {
	remaining := make(map[string]int, len(known))
	dependents := make(map[string][]string, len(known))
	depth := make(map[string]int, len(known))
	var ready []string
	for id, definition := range known {
		// Every block carries a wave, including one nothing waits for: a reader
		// that only learns the depth of blocks with dependencies counts the
		// first wave as empty.
		depth[id] = 0
		for _, dependency := range definition.Dependencies {
			if _, ok := known[dependency]; !ok {
				return nil, planError("lifecycle block depends on a block the plan does not contain")
			}
			dependents[dependency] = append(dependents[dependency], id)
		}
		remaining[id] = len(definition.Dependencies)
		if remaining[id] == 0 {
			ready = append(ready, id)
		}
	}
	measured := 0
	for len(ready) != 0 {
		id := ready[0]
		ready = ready[1:]
		measured++
		for _, dependent := range dependents[id] {
			depth[dependent] = max(depth[dependent], depth[id]+1)
			remaining[dependent]--
			if remaining[dependent] == 0 {
				ready = append(ready, dependent)
			}
		}
	}
	if measured != len(known) {
		return nil, recordsDependencyCycle.Fail("lifecycle plan dependencies form a cycle: "+strings.Join(cycleOf(known, remaining), " -> "),
			"remove one of the references that order these blocks after one another")
	}
	return depth, nil
}

func cycleOf(known map[string]BlockDefinition, remaining map[string]int) []string {
	ids := slices.Sorted(maps.Keys(remaining))
	id := ids[slices.IndexFunc(ids, func(id string) bool { return remaining[id] > 0 })]
	var path []string
	for !slices.Contains(path, id) {
		path = append(path, id)
		dependencies := slices.Sorted(slices.Values(known[id].Dependencies))
		next := slices.IndexFunc(dependencies, func(dependency string) bool { return remaining[dependency] > 0 })
		if next < 0 {
			return path
		}
		id = dependencies[next]
	}
	return append(path[slices.Index(path, id):], id)
}

// Schedule is what a frozen plan's shape says about running it: the wave each
// block can start in, how many waves there are, and how many blocks share the
// widest one. A wave is the earliest round a block can start, never a barrier:
// a later wave overlaps an earlier one as soon as its own dependencies settle.
type Schedule struct {
	Waves  map[string]int
	Count  int
	Widest int
}

// ScheduleOf measures concurrency over the frozen graph without changing its order.
func ScheduleOf(plan Plan, capacity func(key string) int) Schedule {
	known := make(map[string]BlockDefinition, len(plan.Blocks))
	for _, block := range plan.Blocks {
		known[block.ID] = block.BlockDefinition
	}
	depth, err := waves(known)
	if err != nil {
		return Schedule{Waves: map[string]int{}}
	}
	population := map[int]int{}
	held := map[int]map[string]bool{}
	throttled := map[int]map[string]int{}
	schedule := Schedule{Waves: depth}
	for _, block := range plan.Blocks {
		wave := depth[block.ID]
		schedule.Count = max(schedule.Count, wave+1)
		if held[wave] == nil {
			held[wave], throttled[wave] = map[string]bool{}, map[string]int{}
		}
		if slices.ContainsFunc(block.Exclusive, func(key string) bool { return held[wave][key] }) ||
			block.Throttle != "" && capacity != nil && throttled[wave][block.Throttle] >= capacity(block.Throttle) {
			continue
		}
		for _, key := range block.Exclusive {
			held[wave][key] = true
		}
		if block.Throttle != "" {
			throttled[wave][block.Throttle]++
		}
		population[wave]++
		schedule.Widest = max(schedule.Widest, population[wave])
	}
	return schedule
}

func validClusterOwners(owners []string) bool {
	return len(owners) <= 2 && uniqueSorted(owners) && !slices.ContainsFunc(owners, func(name string) bool { return !ValidSegment(name) })
}

func validateBlockIdentity(definition BlockDefinition) error {
	if !ValidSegment(definition.ID) {
		return planError("lifecycle block identity is not a safe segment")
	}
	if !safeDescription(definition.Description) {
		return planError("lifecycle block requires a safe single-line description")
	}
	if !ValidStage(definition.Stage) {
		return planError("lifecycle block requires a recognized stage")
	}
	if declared := definition.DeclaredStage; declared != "" &&
		(!ValidStage(declared) || declared == StageController || declared.AtOrAbove(definition.Stage)) {
		return planError("lifecycle block's declared stage must precede its effective stage")
	}
	if definition.Kind == "" || definition.Object == "" || definition.Implementation == "" {
		return planError("lifecycle block requires its kind, object and implementation identity")
	}
	if !validDigest(definition.ContentDigest) {
		return planError("lifecycle block requires its implementation content digest")
	}
	return nil
}

func validateDefinition(definition BlockDefinition) error {
	if err := validateBlockIdentity(definition); err != nil {
		return err
	}
	if len(definition.Dependencies) > MaxBlocks {
		return planError("lifecycle block exceeds its dependency limit")
	}
	if len(definition.Impacts) > MaxImpacts {
		return planError("lifecycle block exceeds its impact limit")
	}
	if len(definition.Groups) > MaxGroups {
		return planError("lifecycle block exceeds its group limit")
	}
	if len(definition.Exclusive) > MaxExclusive || !uniqueSorted(definition.Exclusive) {
		return planError("lifecycle block exclusive resources must be bounded, unique and ordered")
	}
	for _, key := range definition.Exclusive {
		if !safeDescription(key) {
			return planError("lifecycle block exclusive resources must be safe single-line text")
		}
	}
	if err := validClaims(definition); err != nil {
		return err
	}
	if definition.Relaxation != "" && !validRelaxation(definition.Relaxation) {
		return planError("lifecycle block relaxation must be a bounded letter-only method")
	}
	if err := validateInverse(definition); err != nil {
		return err
	}
	if definition.Throttle != "" && !safeDescription(definition.Throttle) {
		return planError("lifecycle block throttle must be safe single-line text")
	}
	if slices.Contains(definition.Dependencies, definition.ID) {
		return planError("lifecycle block cannot depend on itself")
	}
	if !uniqueSorted(definition.Dependencies) {
		return planError("lifecycle block dependencies must be unique and ordered")
	}
	if len(definition.Prerequisites) > MaxBlocks || !uniqueSorted(definition.Prerequisites) {
		return planError("lifecycle block prerequisites must be bounded, unique and ordered")
	}
	for _, prerequisite := range definition.Prerequisites {
		if !ValidSegment(prerequisite) {
			return planError("lifecycle block prerequisite is not a safe segment")
		}
	}
	if !uniqueSorted(definition.Consumes) {
		return planError("lifecycle block authorizations must be unique and ordered")
	}
	for _, token := range definition.Consumes {
		if !ValidAuthorization(token) {
			return planError("lifecycle block consumes an unrecognized authorization")
		}
	}
	for _, impact := range definition.Impacts {
		if !safeImpact(impact) {
			return planError("lifecycle block impacts must be safe single-line text")
		}
	}
	groups := make([]string, 0, len(definition.Groups))
	for _, group := range definition.Groups {
		if !ValidSegment(group.ID) || !safeDescription(group.Description) {
			return planError("lifecycle group requires a safe identity and description")
		}
		if len(group.Machines) == 0 || len(group.Machines) > MaxMachines || !uniqueSorted(group.Machines) {
			return planError("lifecycle group requires a bounded unique ordered Machine set")
		}
		groups = append(groups, group.ID)
	}
	if !unique(groups) {
		return planError("lifecycle group identities must be unique within their block")
	}
	return canonicalRequest(definition.Request)
}

const MaxProofLifetimeSeconds = 24 * 60 * 60

func validateProofWindows(known map[string]BlockDefinition) error {
	for _, definition := range known {
		window := definition.ProofWindow
		if window == nil {
			continue
		}
		refuse := func(rule string) error {
			return planError("lifecycle block " + definition.ID + " declares a proof window " + rule)
		}
		dependent, found := known[window.Dependent]
		switch {
		case window.Consumer != (ObjectRef{}) || !ValidSegment(window.Dependent):
			return refuse("whose dependent is not resolved")
		case window.LifetimeSeconds < 1 || window.LifetimeSeconds > MaxProofLifetimeSeconds:
			return refuse("whose lifetime is outside its bound")
		case len(definition.Consumes) != 0 || definition.Inverse != nil || definition.Relaxation != "" || IsStopGate(definition):
			return refuse("but is not a read-only block")
		case !found || !slices.Contains(dependent.Dependencies, definition.ID):
			return refuse("for a block that does not directly depend on it")
		case dependent.ProofWindow != nil:
			return refuse("for a block that declares a proof window itself")
		case len(SpannedClaims(dependent)) == 0:
			return refuse("for a block that holds no claim the window spans")
		}
		for _, other := range known {
			if other.ID != window.Dependent && slices.Contains(other.Dependencies, definition.ID) {
				return refuse("but " + other.ID + " also depends on it")
			}
		}
	}
	return nil
}

func SpannedClaims(dependent BlockDefinition) []string {
	return dependent.Exclusive
}

func validateInverse(definition BlockDefinition) error {
	inverse := definition.Inverse
	if inverse == nil {
		return validWithdrawals(definition)
	}
	if !inverse.Stated() {
		return planError("lifecycle block inverse must state its effects, what it leaves with, the hosts it keeps or its recorded answer")
	}
	if len(inverse.LeavesWith) > MaxImpacts || !uniqueSorted(inverse.LeavesWith) {
		return planError("lifecycle block leaves-with blocks must be bounded, unique and ordered")
	}
	for _, id := range inverse.LeavesWith {
		if !ValidSegment(id) || id == definition.ID {
			return planError("lifecycle block leaves with a block that is not another safe block identity")
		}
	}
	if len(inverse.KeptHosts) > MaxImpacts || !uniqueSorted(inverse.KeptHosts) {
		return planError("lifecycle block kept hosts must be bounded, unique and ordered")
	}
	for _, machine := range inverse.KeptHosts {
		if !ValidSegment(machine) {
			return planError("lifecycle block keeps a host that is not a safe Machine name")
		}
	}
	if len(inverse.KeptHosts) != 0 && len(definition.Impacts) == 0 {
		return planError("lifecycle block keeps hosts for a removal that names no effect it performs")
	}
	if inverse.Covers != "" && !KnownCoverage(inverse.Covers) || inverse.Needs != "" && !KnownNeed(inverse.Needs) {
		return planError("lifecycle block states a coverage or a retirement need outside the closed set")
	}
	if err := validateOrder(definition.ID, inverse); err != nil {
		return err
	}
	if err := validateKeptModes(inverse); err != nil {
		return err
	}
	if !validSurvivors(inverse.Survivors) {
		return planError("lifecycle block survivors must be bounded, unique, ordered safe Machine names, each removed by a safe block identity or left")
	}
	if !validHostNeeds(inverse.Hosts) {
		return planError("lifecycle block host needs must be bounded, unique, ordered safe Machine names, each needing power off or on")
	}
	if len(inverse.Influence) > MaxMachines || !uniqueSorted(inverse.Influence) || slices.ContainsFunc(inverse.Influence, func(machine string) bool { return !ValidSegment(machine) }) {
		return planError("lifecycle block influence must be a bounded unique ordered set of safe Machine names")
	}
	if !uniqueSorted(inverse.Blanks) || slices.ContainsFunc(inverse.Blanks, func(machine string) bool { return !slices.Contains(inverse.KeptHosts, machine) }) {
		return planError("lifecycle block blanks the root disk of a Machine it does not keep, or out of order")
	}
	if slices.ContainsFunc(inverse.Blanks, func(machine string) bool {
		return !slices.ContainsFunc(inverse.Effects, func(effect LocatedEffect) bool { return effect.Equal(BlankedRoot(machine)) })
	}) {
		return planError("lifecycle block blanks a root disk without the overwrite effect that names its loss")
	}
	if inverse.Unread && inverse.Basis != "" {
		return planError("lifecycle block settled by declaration states no check of its own that reads nothing")
	}
	if err := validRelaxed(definition); err != nil {
		return err
	}
	return validEffects(definition)
}

func validateKeptModes(inverse *Inverse) error {
	if inverse.OnKept != "" && !KnownOnKept(inverse.OnKept) || inverse.OnReleased != "" && !KnownOnReleased(inverse.OnReleased) {
		return planError("lifecycle block states a kept or released mode outside the closed set")
	}
	if (inverse.OnKept == OnKeptRefuses) != (inverse.KeptReason != "") || inverse.KeptReason != "" && !safeDescription(inverse.KeptReason) {
		return planError("lifecycle block states a kept reason that is not one safe line beside a refusing kept mode")
	}
	return nil
}

func validateOrder(id string, inverse *Inverse) error {
	if inverse.Phase != "" && !KnownPhase(inverse.Phase) {
		return planError("lifecycle block states a removal phase outside the closed set")
	}
	if inverted := inverse.Inverted; inverted != nil && (len(*inverted) > MaxBlocks || !uniqueSorted(*inverted) || slices.ContainsFunc(*inverted, func(other string) bool { return !ValidSegment(other) || other == id })) {
		return planError("lifecycle block inverted dependencies must be bounded, unique, ordered and other safe block identities")
	}
	return nil
}

// canonicalRequest rejects anything a later reader could decode differently:
// the digest is only an identity if the bytes have exactly one meaning.
func canonicalRequest(request json.RawMessage) error {
	if len(request) == 0 || len(request) > MaxRequestBytes || request[0] != '{' {
		return planError("lifecycle block request must be a bounded JSON object")
	}
	switch err := canonicaljson.ProveObject(request); {
	case err == nil:
		return nil
	case errors.Is(err, canonicaljson.ErrMalformed):
		return planError("lifecycle block request is malformed")
	case errors.Is(err, canonicaljson.ErrTrailing):
		return planError("lifecycle block request contains trailing data")
	default:
		return planError("lifecycle block request is not canonical")
	}
}

func ValidSegment(value string) bool {
	if len(value) == 0 || len(value) > maxIdentifier {
		return false
	}
	for index, c := range value {
		alphanumeric := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if !alphanumeric && !(c == '-' && index != 0 && index != len(value)-1) {
			return false
		}
	}
	return true
}

func validRelaxed(definition BlockDefinition) error {
	relaxed := definition.Inverse.Relaxed
	elsewhere := len(relaxed) == 1 && relaxed[0].Method == definition.Relaxation
	if len(relaxed) > MaxImpacts || !slices.IsSortedFunc(relaxed, CompareRelaxed) || definition.Relaxation != "" && len(relaxed) != 0 && !elsewhere {
		return planError("lifecycle block relaxed parts must be bounded, ordered and only on a block not relaxed whole, unless one part names the Machine whose relaxation holds the whole block")
	}
	for index, locus := range relaxed {
		if !ValidSegment(locus.Machine) || !KnownRelaxedMethod(locus.Method) || index != 0 && CompareRelaxed(relaxed[index-1], locus) == 0 {
			return planError("lifecycle block relaxed part must name a safe Machine and a known method once")
		}
	}
	return nil
}

func validRelaxation(value string) bool {
	return len(value) <= maxIdentifier && !strings.ContainsFunc(value, func(c rune) bool {
		return (c < 'a' || c > 'z') && (c < 'A' || c > 'Z')
	})
}

func FitsDescription(value string) bool { return safeDescription(value) }

func safeDescription(value string) bool {
	return safeDescriptionWithin(value, maxDescription)
}

func safeImpact(value string) bool {
	if safeDescription(value) {
		return true
	}
	// An owned publication path carries its context, Machine and incarnation; only it may exceed maxDescription.
	verb, target, ok := strings.Cut(value, " ")
	return ok && (verb == "publish-content" || verb == "remove-content") &&
		strings.HasPrefix(target, "/var/lib/bootwright-hosted/") && path.Clean(target) == target &&
		safeDescriptionWithin(value, maxPublicationImpact)
}

func safeDescriptionWithin(value string, limit int) bool {
	if value == "" || len(value) > limit || !utf8.ValidString(value) {
		return false
	}
	return !strings.ContainsFunc(value, func(c rune) bool {
		return c < 0x20 || c == 0x7f
	})
}

func validDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	decoded, err := hex.DecodeString(value)
	return err == nil && hex.EncodeToString(decoded) == value
}

func unique(values []string) bool {
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		if seen[value] {
			return false
		}
		seen[value] = true
	}
	return true
}

func uniqueSorted(values []string) bool {
	return slices.IsSorted(values) && unique(values)
}

func clone(definition BlockDefinition) BlockDefinition {
	definition.Requires, definition.Family, definition.Provides, definition.Applies = nil, "", nil, nil
	definition.Dependencies = slices.Clone(definition.Dependencies)
	definition.Prerequisites = slices.Clone(definition.Prerequisites)
	definition.Exclusive = slices.Clone(definition.Exclusive)
	definition.Impacts = slices.Clone(definition.Impacts)
	definition.Consumes = slices.Clone(definition.Consumes)
	definition.ClusterOwners = slices.Clone(definition.ClusterOwners)
	definition.Groups = slices.Clone(definition.Groups)
	for index := range definition.Groups {
		definition.Groups[index].Machines = slices.Clone(definition.Groups[index].Machines)
	}
	definition.Request = slices.Clone(definition.Request)
	if definition.Hosts != nil {
		hosts := slices.Clone(*definition.Hosts)
		if hosts == nil {
			hosts = []ApplyHost{}
		}
		definition.Hosts = &hosts
	}
	if definition.Inverse != nil {
		inverse := *definition.Inverse
		inverse.LeavesWith, inverse.KeptHosts = slices.Clone(inverse.LeavesWith), slices.Clone(inverse.KeptHosts)
		inverse.Blanks, inverse.Survivors, inverse.Effects = slices.Clone(inverse.Blanks), slices.Clone(inverse.Survivors), CloneEffects(inverse.Effects)
		inverse.Recorded = inverse.Recorded.Clone()
		inverse.Hosts, inverse.Influence = slices.Clone(inverse.Hosts), slices.Clone(inverse.Influence)
		if inverse.Inverted != nil {
			inverted := slices.Clone(*inverse.Inverted)
			if inverted == nil {
				inverted = []string{}
			}
			inverse.Inverted = &inverted
		}
		inverse.Relaxed = slices.Clone(inverse.Relaxed)
		definition.Inverse = &inverse
	}
	if definition.ProofWindow != nil {
		window := *definition.ProofWindow
		window.Consumer = ObjectRef{}
		definition.ProofWindow = &window
	}
	return definition
}

func cloneBlock(block Block) Block {
	block.BlockDefinition = clone(block.BlockDefinition)
	return block
}

func validHostNeeds(needs []HostNeed) bool {
	machines := 0
	for index, need := range needs {
		if !ValidSegment(need.Machine) || need.Power != PowerOff && need.Power != PowerOn {
			return false
		}
		if index != 0 && CompareHostNeeds(needs[index-1], need) >= 0 {
			return false
		}
		if index == 0 || needs[index-1].Machine != need.Machine {
			machines++
		}
	}
	return machines <= MaxMachines
}

func validApplyHosts(hosts []ApplyHost) bool {
	if len(hosts) > MaxMachines {
		return false
	}
	for index, host := range hosts {
		if !ValidSegment(host.Machine) || !slices.Contains([]string{PowerOff, PowerOn, PowerNone}, host.Power) {
			return false
		}
		if index != 0 && hosts[index-1].Machine >= host.Machine {
			return false
		}
	}
	return true
}

func (p Plan) WithHosts(columns map[string][]ApplyHost) (Plan, error) {
	if p.Verb != Apply {
		return Plan{}, planError("only an apply plan carries apply host columns")
	}
	frozen := p
	frozen.Blocks = make([]Block, 0, len(p.Blocks))
	for _, block := range p.Blocks {
		block = cloneBlock(block)
		hosts := slices.Clone(columns[block.ID])
		if hosts == nil {
			hosts = []ApplyHost{}
		}
		if !validApplyHosts(hosts) {
			return Plan{}, planError("lifecycle block " + block.ID + " apply host column must be bounded, unique, ordered safe Machine names, each needing power off, on or none")
		}
		block.Hosts = &hosts
		frozen.Blocks = append(frozen.Blocks, block)
	}
	return frozen, nil
}

func CompareHostNeeds(a, b HostNeed) int {
	return cmp.Or(strings.Compare(a.Machine, b.Machine), strings.Compare(a.Power, b.Power))
}

func validSurvivors(survivors []Survivor) bool {
	if len(survivors) > MaxImpacts || !slices.IsSortedFunc(survivors, func(a, b Survivor) int { return strings.Compare(a.Machine, b.Machine) }) {
		return false
	}
	if slices.ContainsFunc(survivors, func(survivor Survivor) bool {
		return !ValidSegment(survivor.Machine) || survivor.RemovedBy != "" && !ValidSegment(survivor.RemovedBy)
	}) {
		return false
	}
	return len(slices.CompactFunc(slices.Clone(survivors), func(a, b Survivor) bool { return a.Machine == b.Machine })) == len(survivors)
}
