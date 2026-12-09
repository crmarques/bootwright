package lifecycletest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/custody"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

const secretName = "artifact-server-tls"

type binder struct {
	mutex    sync.Mutex
	issued   int
	released []string
}

func boundMaterial(name string) secretstore.BoundMaterial {
	return secretstore.BoundMaterial{
		Version:  secretstore.Version{Declaration: secrets.VersionDeclaration{Name: name}},
		Material: secrets.NewMaterial(nil),
	}
}

func (b *binder) Bind(context.Context, custody.BindRequest) (secretstore.Binding, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.issued++
	return secretstore.Binding{ID: fmt.Sprintf("bind-%d", b.issued)}, nil
}

func (b *binder) Reopen(_ context.Context, request custody.BindingRequest) ([]secretstore.BoundMaterial, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	if slices.Contains(b.released, request.BindingID) {
		return nil, errors.New("secret binding does not exist")
	}
	return []secretstore.BoundMaterial{boundMaterial(secretName)}, nil
}

func (b *binder) ReadCurrent(_ context.Context, request custody.ReadCurrentRequest) ([]secretstore.BoundMaterial, error) {
	out := []secretstore.BoundMaterial{}
	for _, name := range request.Names {
		out = append(out, boundMaterial(name))
	}
	return out, nil
}

func (b *binder) Release(ctx context.Context, request custody.BindingRequest) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	b.mutex.Lock()
	defer b.mutex.Unlock()
	b.released = append(b.released, request.BindingID)
	return true, nil
}

func (b *binder) Bindings(context.Context, custody.BindingsRequest) ([]string, error) {
	b.mutex.Lock()
	defer b.mutex.Unlock()
	held := []string{}
	for issued := 1; issued <= b.issued; issued++ {
		if id := fmt.Sprintf("bind-%d", issued); !slices.Contains(b.released, id) {
			held = append(held, id)
		}
	}
	return held, nil
}

func (b *binder) Produce(context.Context, secretstore.Context, secretstore.Area, custody.ProduceRequest) ([]secretstore.Produced, error) {
	return nil, nil
}

func (b *binder) Holds(context.Context, secretstore.Context, secretstore.Area, string, string) (bool, error) {
	return false, nil
}

func (b *binder) HeldProduced(context.Context, custody.ReadProducedRequest) ([]secretstore.Produced, error) {
	return nil, nil
}

func (b *binder) HeldProducedInArea(context.Context, secretstore.Context, secretstore.Area) ([]secretstore.Produced, error) {
	return nil, nil
}

func (b *binder) WithdrawBlocks(context.Context, secretstore.Context, secretstore.Area, []string) (bool, error) {
	return false, nil
}

func (b *binder) ReadProducedInArea(context.Context, secretstore.Context, secretstore.Area, string, string) (secretstore.ProducedMaterial, bool, error) {
	return secretstore.ProducedMaterial{}, false, nil
}

func (b *binder) Pins(context.Context, custody.PinsRequest) (custody.Pins, error) {
	return custody.Pins{}, nil
}

func (b *binder) PinsInArea(context.Context, secretstore.Context, secretstore.Area) (custody.Pins, error) {
	return custody.Pins{}, nil
}

func (b *binder) ReadProduced(context.Context, custody.ReadProducedRequest) (secretstore.ProducedMaterial, bool, error) {
	return secretstore.ProducedMaterial{}, false, nil
}

func (b *binder) Rebind(context.Context, custody.RebindRequest) (secretstore.Binding, error) {
	return secretstore.Binding{}, errors.New("the lifecycle fixture rebinds nothing")
}
