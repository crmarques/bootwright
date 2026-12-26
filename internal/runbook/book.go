package runbook

import (
	"context"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/build"
	"github.com/crmarques/bootwright/internal/call"
	"github.com/crmarques/bootwright/internal/fail"
	"github.com/crmarques/bootwright/internal/input"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/store"
	"github.com/crmarques/bootwright/internal/store/keyring"
)

// Input says what a runbook is about.
type Input struct {
	Context, ID string       // of the context
	Repository  string       // the folder of the input repository
	Commit      string       // of it: `context take` reads the input there
	Files       fs.FS        // of this commit
	Model       *input.Model // that passed `validate`
	Calls       *call.Place
	Services    string   // the folder of this context for artifact servers
	Direct      []string // what the controller reaches without its proxy (NETWORKS-44)
}

// book is a runbook while it is written.
type book struct {
	Input
	*names
	place *call.Place // Calls, with a variable for the name of the context
	hands *build.Hands
	specs map[string]in    // by object, with variables
	facts map[string]facts // by object: what the input says
	runs  map[string]in    // by run: its values with variables
	pages map[string]*page // by unit

	required map[string]bool // the parts of a Secret that can be absent, and that somebody needs

	// Pages are written at the same time. All of a flow holds this lock, but not while a module works.
	mu sync.Mutex
}

type facts struct{ real, shown in }

// Make writes the runbook of an input. It contacts nothing and reads no secret (RUNBOOK-4). Its error names each unit
// that a person cannot build (RUNBOOK-6).
func Make(ctx context.Context, i Input) (Book, error) {
	b, pages, err := follow(ctx, i)
	if err != nil {
		return nil, err
	}
	return b.write(pages)
}

// follow goes through the flows of all units. It gives their pages in the order of their numbers.
func follow(ctx context.Context, i Input) (*book, []*page, error) {
	p, err := plan.Make(i.Model, nil, nil)
	if err != nil {
		return nil, nil, err
	}
	b, err := newBook(i, p.Units)
	if err != nil {
		return nil, nil, err
	}
	levels := b.order(ctx, p.Units)
	var problems, unsupported fail.List
	for _, level := range levels { // each page takes what earlier ones make
		err := parallel.Each(ctx, len(level), func(ctx context.Context, n int) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			level[n].ctx = ctx
			level[n].flow()
			return context.Cause(ctx)
		})
		if err != nil {
			return nil, nil, err
		}
		for _, one := range level {
			for _, e := range fail.All(one.failed) {
				if e.Object == "" {
					e.Object = one.unit.ID
				}
				if problems = append(problems, e); e.Code == "runbook.unsupported" {
					unsupported = append(unsupported, e)
				}
			}
		}
	}
	if len(unsupported) > 0 { // the others can come from the outputs that these did not give
		problems = unsupported
	}
	return b, slices.Concat(levels...), problems.Err()
}

func (b *book) write(pages []*page) (Book, error) {
	files := Book{"functions.sh": functions}
	for i, one := range pages {
		var next *page
		if i+1 < len(pages) {
			next = pages[i+1]
		}
		one.dated()
		one.write(files, next)
	}
	last, err := b.take(pages)
	if err != nil {
		return nil, err
	}
	files[proof] = []byte(last.Files[proof])
	files["README.md"] = b.start(pages, last)
	return files, nil
}

func newBook(i Input, units []*plan.Unit) (*book, error) {
	place := *i.Calls
	place.Context = "${CONTEXT}"
	b := &book{Input: i, names: newNames(), place: &place, specs: map[string]in{}, facts: map[string]facts{}, runs: map[string]in{},
		pages: map[string]*page{}, required: map[string]bool{}}
	for _, u := range units { // they get the short names
		b.prefix(u.ID)
	}
	b.add(variable{name: "SERVICES", about: "the folder for the files of artifact servers", value: i.Services})
	b.add(variable{name: "REPOSITORY", about: "the folder of the input repository", value: i.Repository})
	gives := map[string]string{} // by Secret: the unit that gives its value
	for _, u := range units {
		for _, v := range u.Secrets {
			if v.From != "" {
				gives[v.Secret.Name] = v.From
			}
		}
	}
	ring := keyring.Ring{}
	for _, o := range i.Model.Objects() {
		switch {
		case o.Kind.Name == "AddonBinding": // each run of it has its own values
			common := *o
			common.Spec = maps.Clone(o.Spec)
			delete(common.Spec, "inputs")
			delete(common.Spec, "overrides")
			b.specs[o.ID()] = b.object(&common)
		case o.Kind.Name == "Secret" && gives[o.Name] == "":
			value, err := b.secret(o)
			if err != nil {
				return nil, err
			}
			ring[keyring.Name(o.Name)] = value
			fallthrough
		default:
			b.specs[o.ID()] = b.object(o)
		}
	}
	for _, run := range i.Model.Runs {
		values := in{}
		for _, one := range run.Addon.Inputs.Values {
			if value := run.Inputs[one.Name]; value != nil && value.From == nil {
				values[one.Name] = b.mask(run.ID(), one.Schema, one.Name, b.prefix(run.ID())+"_"+upper(one.Name), value.Value)
			}
		}
		b.runs[run.ID()] = values
	}
	b.hands = build.ByHand(&store.Context{Name: "${CONTEXT}", ID: "${OWNER}"}, i.Files, i.Model, ring)
	for _, o := range i.Model.Objects() {
		real := b.hands.Facts(o)
		b.facts[o.ID()] = facts{real, b.names.facts(o, real)}
	}
	return b, nil
}

// order gives the pages in the order of their numbers. Those of one level need nothing of each other. A cluster that
// others run is no unit, and still gets a page: what stands on it needs to know which one it is.
func (b *book) order(ctx context.Context, units []*plan.Unit) [][]*page {
	var others []*plan.Unit
	for _, o := range b.Model.Objects("KubernetesCluster") {
		if !o.Built() && slices.ContainsFunc(units, func(u *plan.Unit) bool { return slices.Contains(u.Needs, o.ID()) }) {
			others = append(others, &plan.Unit{ID: o.ID(), Object: o})
			b.prefix(o.ID())
		}
	}
	var levels [][]*page
	level := map[string]int{}
	for _, u := range append(others, units...) {
		p := &page{book: b, ctx: ctx, unit: u, hand: b.hands.Unit(u)}
		for _, id := range slices.Concat(u.Needs, u.After) {
			if b.pages[id] != nil {
				level[u.ID] = max(level[u.ID], level[id]+1)
			}
		}
		if level[u.ID] == len(levels) {
			levels = append(levels, nil)
		}
		b.pages[u.ID], levels[level[u.ID]] = p, append(levels[level[u.ID]], p)
	}
	number := 0
	for _, level := range levels {
		slices.SortFunc(level, func(a, b *page) int { return strings.Compare(a.unit.ID, b.unit.ID) })
		for _, one := range level {
			number++
			one.number = number
		}
	}
	return levels
}
