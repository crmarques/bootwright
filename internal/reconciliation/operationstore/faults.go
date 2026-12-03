package operationstore

import (
	"context"
	"errors"

	"github.com/crmarques/bootwright/internal/diagnostics"
)

type RecordFault struct{ err error }

func (f *RecordFault) StoreWrite() {}

func (f *RecordFault) Error() string { return f.err.Error() }

func (f *RecordFault) Unwrap() error { return f.err }

func recordFault(err error) error {
	var held *RecordFault
	if err == nil || errors.As(err, &held) || len(diagnostics.Of(err)) != 0 {
		return err
	}
	return &RecordFault{err: err}
}

type faultingArea struct{ Area }

func faulting(area Area) Area {
	switch held := area.(type) {
	case nil:
		return nil
	case faultingArea:
		return held
	case faultingRetention:
		return held
	}
	if retention, retains := area.(LogRetention); retains {
		return faultingRetention{faultingArea: faultingArea{area}, LogRetention: retention}
	}
	return faultingArea{area}
}

type faultingRetention struct {
	faultingArea
	LogRetention
}

func (a faultingArea) EnsureDirectory(ctx context.Context, path string) error {
	return recordFault(a.Area.EnsureDirectory(ctx, path))
}

func (a faultingArea) WriteExclusive(ctx context.Context, path string, data []byte) error {
	return recordFault(a.Area.WriteExclusive(ctx, path, data))
}

func (a faultingArea) Replace(ctx context.Context, path string, data, expected []byte) error {
	return recordFault(a.Area.Replace(ctx, path, data, expected))
}

func (a faultingArea) Append(ctx context.Context, path string, data []byte) error {
	return recordFault(a.Area.Append(ctx, path, data))
}

func (a faultingArea) RemoveDirectory(ctx context.Context, path string) error {
	return recordFault(a.Area.RemoveDirectory(ctx, path))
}

func (a faultingArea) RemoveRecord(ctx context.Context, path string, expected []byte) error {
	return recordFault(a.Area.RemoveRecord(ctx, path, expected))
}

func (a faultingArea) Sync(ctx context.Context, path string) error {
	return recordFault(a.Area.Sync(ctx, path))
}
