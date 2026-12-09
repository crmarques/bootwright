package lifecycle

import (
	"maps"
	"slices"

	"github.com/crmarques/bootwright/internal/reconciliation"
)

// Command is what the operator asked of one invocation; the CLI builds it once and nothing changes it.
type Command struct {
	ExpectPlan    string
	KeepGoing     bool
	Parallelism   int
	Floor         string
	FloorClusters []string
	Objects       []string
	Relaxations   map[string]string
	Unregistered  []string
	PoweredOff    []string
	Rollback      []string
}

type command struct {
	expectPlan  string
	keepGoing   bool
	concurrency int
	floor       stagedFloor
	relaxing    eraseRelaxing
	rollback    []string
	preparation explicitPreparation
	// Only the installation phase following this invocation's completed preparation inherits admission.
	completedPreparation string
}

type explicitPreparation struct {
	scope   *reconciliation.PreparationScope
	preview bool
}

// engine serves one command with the Service's dependencies; another command takes a new engine.
type engine struct {
	Service
	command  command
	journal  *invocationJournal
	removals *removalSizes
	// A no-op automatic preparation can hand admission on to installation.
	deferSettledJournal bool
}

func (s Service) serving(c command) engine {
	return engine{Service: s, command: c, removals: &removalSizes{fit: map[string]error{}}}
}

func planCommandOf(verb reconciliation.Verb, asked Command) (command, error) {
	if asked.ExpectPlan != "" && !ValidReviewDigest(asked.ExpectPlan) {
		return command{}, engineInputInvalid.Fail("--expect-plan needs the 64 lowercase hexadecimal digits of the review digest", "")
	}
	fixed, err := parallelismOf(asked.Parallelism)
	if err != nil {
		return command{}, err
	}
	fixed.keepGoing = asked.KeepGoing
	fixed.expectPlan = asked.ExpectPlan
	if (asked.Floor != "" || len(asked.Objects) != 0) && verb != reconciliation.Destroy {
		return command{}, engineInputInvalid.Fail("only a destroy takes a floor", "repeat the preview with --stage selecting what an apply starts")
	}
	if verb != reconciliation.Destroy && (len(asked.FloorClusters) != 0 || len(asked.Relaxations) != 0 || len(asked.Unregistered) != 0 || len(asked.PoweredOff) != 0) {
		return command{}, engineInputInvalid.Fail("only a destroy takes --clusters as a floor, a removal authorization or --unregistered", "repeat the apply without them")
	}
	if fixed.floor, err = floorOfCommand(asked.Floor, asked.FloorClusters, asked.Objects, asked.Relaxations, asked.PoweredOff); err != nil {
		return command{}, err
	}
	if err := refusePoweredOffBeside(asked.Relaxations, asked.PoweredOff); err != nil {
		return command{}, err
	}
	fixed.relaxing = relaxingOf(relaxingPlan, asked.Relaxations, asked.Unregistered, asked.PoweredOff)
	if len(asked.Rollback) != 0 && verb != reconciliation.Apply {
		return command{}, engineInputInvalid.Fail("only an apply takes --authorize rollback=<machine>", "repeat without it")
	}
	if fixed.expectPlan != "" && len(asked.Rollback) != 0 {
		return command{}, engineInputInvalid.Fail("--expect-plan cannot attest an explicit ledger rollback", "")
	}
	fixed.rollback = slices.Sorted(slices.Values(asked.Rollback))
	return fixed, nil
}

func destroyCommandOf(asked Command) (command, error) {
	if asked.ExpectPlan != "" && !ValidReviewDigest(asked.ExpectPlan) {
		return command{}, engineInputInvalid.Fail("--expect-plan needs the 64 lowercase hexadecimal digits of the review digest", "")
	}
	fixed, err := parallelismOf(asked.Parallelism)
	if err != nil {
		return command{}, err
	}
	fixed.relaxing = relaxingOf(relaxingDestroy, asked.Relaxations, asked.Unregistered, asked.PoweredOff)
	if len(asked.Rollback) != 0 {
		return command{}, engineInputInvalid.Fail("only an apply takes --authorize rollback=<machine>", "repeat the destroy without it")
	}
	if fixed.floor, err = floorOfCommand(asked.Floor, asked.FloorClusters, asked.Objects, asked.Relaxations, asked.PoweredOff); err != nil {
		return command{}, err
	}
	if err := refusePoweredOffBeside(asked.Relaxations, asked.PoweredOff); err != nil {
		return command{}, err
	}
	fixed.keepGoing = asked.KeepGoing
	fixed.expectPlan = asked.ExpectPlan
	return fixed, nil
}

func refusePoweredOffBeside(relaxations map[string]string, poweredOff []string) error {
	for _, machine := range slices.Sorted(slices.Values(poweredOff)) {
		if method := relaxations[machine]; method == EraseRetain || method == Abandon {
			return engineInputInvalid.Fail("--authorize "+relaxationToken(machine, PoweredOff)+" and "+relaxationToken(machine, method)+" name one Machine; a Machine counted stopped on its BMC proof is erased, never kept or abandoned",
				"repeat without one of them")
		}
	}
	return nil
}

func parallelismOf(value int) (command, error) {
	if value < 0 {
		return command{}, engineInputInvalid.Fail("parallelism must not be negative", "use zero for the service default or a positive running-step limit")
	}
	return command{concurrency: value}, nil
}

func relaxingOf(verb string, methods map[string]string, unregistered, poweredOff []string) eraseRelaxing {
	relaxing := eraseRelaxing{command: verb, methods: maps.Clone(methods)}
	for _, name := range poweredOff {
		if relaxing.poweredOff == nil {
			relaxing.poweredOff = map[string]bool{}
		}
		relaxing.poweredOff[name] = true
	}
	for _, name := range unregistered {
		if relaxing.unregistered == nil {
			relaxing.unregistered = map[string]bool{}
		}
		relaxing.unregistered[name] = true
	}
	return relaxing
}

func (c command) afterPreparation(operation string) command {
	next := c
	next.completedPreparation = operation
	return next
}

func (e engine) concurrency() int {
	if e.command.concurrency > 0 {
		return e.command.concurrency
	}
	return e.Service.Concurrency()
}

func (c command) askedFloor() stagedFloor {
	return stagedFloor{stage: c.floor.stage, clusters: slices.Clone(c.floor.clusters), objects: slices.Clone(c.floor.objects)}
}

func (r eraseRelaxing) machines() map[string]string { return maps.Clone(r.methods) }

func (r eraseRelaxing) unregisteredMachines() map[string]bool { return maps.Clone(r.unregistered) }

func (r eraseRelaxing) poweredOffMachines() map[string]bool { return maps.Clone(r.poweredOff) }
