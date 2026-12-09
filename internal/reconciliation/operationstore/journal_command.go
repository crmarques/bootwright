package operationstore

import (
	"context"
	"sync"
)

// CommandJournal admits a command without a lifecycle admission at its first context step.
type CommandJournal struct {
	admit     func(context.Context, Area) (JournalTicket, error)
	mu        sync.Mutex
	attempted bool
	ticket    JournalTicket
	closer    func(context.Context, func(Area) error) error
}

type commandJournalKey struct{}

func NewCommandJournal(admit func(context.Context, Area) (JournalTicket, error)) *CommandJournal {
	return &CommandJournal{admit: admit}
}

func WithCommandJournal(ctx context.Context, journal *CommandJournal) context.Context {
	return context.WithValue(ctx, commandJournalKey{}, journal)
}

func CommandJournalOf(ctx context.Context) *CommandJournal {
	journal, _ := ctx.Value(commandJournalKey{}).(*CommandJournal)
	return journal
}

func (j *CommandJournal) Admit(ctx context.Context, lend func(func(Area) error) error, closer func(context.Context, func(Area) error) error) {
	if j == nil || j.admit == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.attempted {
		return
	}
	j.attempted, j.closer = true, closer
	_ = lend(func(area Area) error {
		var err error
		j.ticket, err = j.admit(ctx, area)
		return err
	})
}

func (j *CommandJournal) Finish(ctx context.Context, finish func(context.Context, Area, JournalTicket) error) {
	if j == nil {
		return
	}
	j.mu.Lock()
	closer, ticket := j.closer, j.ticket
	j.attempted, j.closer, j.ticket = true, nil, JournalTicket{}
	j.mu.Unlock()
	defer ticket.Release()
	if closer == nil || ticket.Sequence() == 0 {
		return
	}
	_ = closer(ctx, func(area Area) error { return finish(ctx, area, ticket) })
}
