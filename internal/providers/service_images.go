package providers

import (
	"context"
	"net/url"
	"strings"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
)

// Resolve tags before the first preview. Once journaled, the pinned plan
// is sufficient for continuation, offline comparison and retirement.
func ResolveServiceImages(ctx context.Context, p *plan.Plan, drivers map[string]engine.Driver, state *engine.State, observe bool) error {
	return pinServiceImages(ctx, p, drivers, state, observe, runner.RegistryLogin.Digest)
}

type imageLookup func(runner.RegistryLogin, context.Context, string) (string, error)

func pinServiceImages(ctx context.Context, p *plan.Plan, drivers map[string]engine.Driver, state *engine.State, observe bool, lookup imageLookup) error {
	type source struct{ image, proxy string }
	pins := make([]string, len(p.Steps))
	var sources []source
	indices := map[source][]int{}
	for i := range p.Steps {
		step := &p.Steps[i]
		d, ok := drivers[step.ID].(*services.Managed)
		if !ok {
			continue
		}
		image, proxy, bypass := d.ServiceImage()
		pin := image
		if !strings.Contains(image, "@") {
			step.ServiceTag = image
			prior := state.Records[step.ID]
			if !observe && prior.ServiceTag != image {
				continue
			}
			pin = prior.ServiceImage
			if observe {
				endpoint, err := url.Parse("https://" + image)
				tag := strings.LastIndexByte(image, ':')
				if err != nil || endpoint.User != nil || endpoint.Hostname() == "" || tag <= strings.LastIndexByte(image, '/') || image[tag+1:] == "latest" {
					return missingSource
				}
				if directDestination(endpoint.Hostname(), bypass) {
					proxy = ""
				}
				key := source{image, proxy}
				if len(indices[key]) == 0 {
					sources = append(sources, key)
				}
				indices[key] = append(indices[key], i)
				continue
			} else if pin == "" {
				continue
			}
		}
		pins[i] = pin
	}
	err := parallel.Each(ctx, len(sources), func(ctx context.Context, i int) error {
		key := sources[i]
		sum, err := lookup(runner.RegistryLogin{Proxy: key.proxy}, ctx, key.image)
		if err != nil {
			return diagnostics.ErrContentUnavailable.Detail("service image")
		}
		pin := key.image[:strings.LastIndexByte(key.image, ':')] + "@" + sum
		for _, idx := range indices[key] {
			pins[idx] = pin
		}
		return nil
	})
	if err != nil {
		return err
	}
	for i, pin := range pins {
		if pin == "" {
			continue
		}
		step := &p.Steps[i]
		d := drivers[step.ID].(*services.Managed)
		if err := d.PinImage(pin); err != nil {
			if !observe {
				continue
			}
			return err
		}
		digest, err := d.Digest()
		if err != nil {
			return err
		}
		step.ServiceImage = pin
		step.Request = digest
	}
	return nil
}
