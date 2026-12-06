package privilege

import (
	"context"
	"slices"
	"sync"
)

type ProcessAccount struct {
	source   AccountResolver
	mutex    sync.Mutex
	resolved bool
	account  Account
	err      error
}

func NewProcessAccount(source AccountResolver) *ProcessAccount {
	return &ProcessAccount{source: source}
}

func (p *ProcessAccount) Resolve(ctx context.Context) (Account, error) {
	p.mutex.Lock()
	defer p.mutex.Unlock()
	if !p.resolved {
		account, err := p.source.Resolve(ctx)
		if ctx.Err() != nil {
			return Account{}, ctx.Err()
		}
		p.account, p.err, p.resolved = account, err, true
	}
	account := p.account
	account.Groups = slices.Clone(account.Groups)
	return account, p.err
}
