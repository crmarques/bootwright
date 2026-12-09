package custody

import (
	"context"

	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/secrets/secretstore"
)

type PinsRequest struct{ ContextName string }

type Pins struct {
	Bindings map[string]map[string]string
	Current  map[string]secretstore.Version
	Versions map[string]secrets.VersionDeclaration
}

func (p Pins) Pinned(binding, name string) (string, bool) {
	version, pinned := p.Bindings[binding][name]
	return version, pinned
}

func (p Pins) Held(name, version string) bool {
	current, exists := p.Current[name]
	return exists && current.Declaration.Type != "caBundle" && p.Versions[version].Source != "produced"
}

func (s Service) Pins(ctx context.Context, request PinsRequest) (Pins, error) {
	if err := ctx.Err(); err != nil {
		return Pins{}, err
	}
	if s.access == nil {
		return Pins{}, secretstore.Failure("store.implementation", "secret service is not configured")
	}
	selected, err := s.access.Context(ctx, request.ContextName)
	if err != nil {
		return Pins{}, err
	}
	var pins Pins
	err = s.access.View(ctx, selected.Context, false, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		pins, err = inspectPins(ctx, session)
		return err
	})
	return pins, err
}

func (s Service) PinsInArea(ctx context.Context, selected secretstore.Context, area secretstore.Area) (Pins, error) {
	if err := ctx.Err(); err != nil {
		return Pins{}, err
	}
	if s.access == nil {
		return Pins{}, secretstore.Failure("store.implementation", "secret service is not configured")
	}
	var pins Pins
	err := s.access.MutateArea(ctx, selected, area, func(session secretstore.StoreSession, _ secretstore.Selection) error {
		var err error
		pins, err = inspectPins(ctx, session)
		return err
	})
	return pins, err
}

func inspectPins(ctx context.Context, session secretstore.StoreSession) (Pins, error) {
	pins := Pins{Bindings: map[string]map[string]string{}, Current: map[string]secretstore.Version{}, Versions: map[string]secrets.VersionDeclaration{}}
	if session == nil {
		return pins, nil
	}
	snapshot, err := session.Inspect(ctx)
	if err != nil {
		return Pins{}, err
	}
	for _, version := range snapshot.Versions {
		pins.Versions[version.ID] = version.Declaration
	}
	for _, current := range snapshot.Current {
		if version, exists := currentVersion(snapshot, current.Name); exists {
			pins.Current[current.Name] = version
		}
	}
	for _, binding := range snapshot.Bindings {
		pinned := map[string]string{}
		for _, version := range binding.Versions {
			if declaration, known := pins.Versions[version]; known {
				pinned[declaration.Name] = version
			}
		}
		pins.Bindings[binding.ID] = pinned
	}
	return pins, nil
}
