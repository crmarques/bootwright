package firewalllocal

import (
	"context"
	"strings"
	"sync"
	"time"
)

type Reads struct {
	mu      sync.Mutex
	entries map[string]*sharedRead
}

type sharedRead struct {
	gate    chan struct{}
	started time.Time
	data    []byte
	err     error
	held    bool
}

func NewReads() *Reads {
	return &Reads{entries: map[string]*sharedRead{}}
}

func (r *Reads) entry(key string) *sharedRead {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, found := r.entries[key]
	if !found {
		entry = &sharedRead{gate: make(chan struct{}, 1)}
		r.entries[key] = entry
	}
	return entry
}

func (r *Reads) read(ctx context.Context, args []string, notBefore time.Time, read func(context.Context, []string) ([]byte, error)) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	entry := r.entry(strings.Join(args, "\x00"))
	select {
	case entry.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-entry.gate }()
	if entry.held && !entry.started.Before(notBefore) {
		return entry.data, entry.err
	}
	started := time.Now()
	data, err := read(ctx, args)
	if ctx.Err() == nil {
		entry.started, entry.data, entry.err, entry.held = started, data, err, true
	}
	return data, err
}
