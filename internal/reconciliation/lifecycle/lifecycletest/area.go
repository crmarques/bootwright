package lifecycletest

import (
	"context"
	"errors"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/crmarques/bootwright/internal/reconciliation/operationstore"
	"github.com/crmarques/bootwright/internal/reconciliation/operationstore/areadouble"
)

type area struct {
	mutex               sync.Mutex
	files               map[string][]byte
	directories         map[string]bool
	reference, location string
}

func newArea(reference, location string) *area {
	return &area{files: map[string][]byte{}, directories: map[string]bool{}, reference: reference, location: location}
}

func (a *area) Location() string  { return a.location }
func (a *area) Reference() string { return a.reference }

func (a *area) Read(ctx context.Context, target string, maximum int) ([]byte, bool, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := areadouble.Admit(ctx, a.files, a.directories, target, true); err != nil {
		return nil, false, err
	}
	data, ok := a.files[target]
	if ok && maximum > 0 && len(data) > maximum {
		return nil, false, errors.New("record exceeds its maximum")
	}
	return slices.Clone(data), ok, nil
}

func (a *area) Usage(ctx context.Context) (int, int64, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := ctx.Err(); err != nil {
		return 0, 0, err
	}
	entries, bytes := areadouble.Usage(a.files, a.directories)
	return entries, bytes, nil
}

func (a *area) Entries(ctx context.Context, target string) ([]operationstore.Entry, error) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := areadouble.Admit(ctx, a.files, a.directories, target, false); err != nil {
		return nil, err
	}
	return areadouble.Entries[operationstore.Entry](a.files, a.directories, target), nil
}

func (a *area) EnsureDirectory(ctx context.Context, target string) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := areadouble.Admit(ctx, a.files, a.directories, target, false); err != nil {
		return err
	}
	for current := target; current != "." && current != ""; current = path.Dir(current) {
		a.directories[current] = true
	}
	return nil
}

func (a *area) WriteExclusive(ctx context.Context, target string, data []byte) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := areadouble.Admit(ctx, a.files, a.directories, target, true); err != nil {
		return err
	}
	if _, exists := a.files[target]; exists {
		return errors.New("exists")
	}
	a.files[target] = slices.Clone(data)
	return nil
}

func (a *area) Replace(ctx context.Context, target string, data, expected []byte) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := areadouble.Admit(ctx, a.files, a.directories, target, true); err != nil {
		return err
	}
	current, exists := a.files[target]
	if expected == nil && exists {
		return errors.New("exists")
	}
	if expected != nil && (!exists || !slices.Equal(current, expected)) {
		return errors.New("expectation")
	}
	a.files[target] = slices.Clone(data)
	return nil
}

func (a *area) Append(ctx context.Context, target string, data []byte) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := areadouble.Admit(ctx, a.files, a.directories, target, true); err != nil {
		return err
	}
	a.files[target] = append(a.files[target], data...)
	return nil
}

func (a *area) RemoveDirectory(ctx context.Context, target string) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := areadouble.Admit(ctx, a.files, a.directories, target, false); err != nil {
		return err
	}
	if target == "" {
		return errors.New("the area itself is not removable")
	}
	for name := range a.directories {
		if strings.HasPrefix(name, target+"/") {
			return errors.New("directory not empty")
		}
	}
	for name := range a.files {
		if strings.HasPrefix(name, target+"/") {
			return errors.New("directory not empty")
		}
	}
	delete(a.directories, target)
	return nil
}

func (a *area) RemoveRecord(ctx context.Context, target string, expected []byte) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	if err := areadouble.Admit(ctx, a.files, a.directories, target, true); err != nil {
		return err
	}
	current, exists := a.files[target]
	if !exists {
		return nil
	}
	if !slices.Equal(current, expected) {
		return errors.New("the record changed before its removal")
	}
	delete(a.files, target)
	for parent := path.Dir(target); parent != "."; parent = path.Dir(parent) {
		a.directories[parent] = true
	}
	return nil
}

func (a *area) Sync(ctx context.Context, target string) error {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	return areadouble.Admit(ctx, a.files, a.directories, target, false)
}
