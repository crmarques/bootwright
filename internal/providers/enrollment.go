package providers

import (
	"errors"
	"net/url"
	"slices"
	"time"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/addons/gitserver"
	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/delivery"
	"github.com/crmarques/bootwright/internal/desiredstate/blueprint"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/workspace"
)

// A server may defer its first credential only when its trusted adapter
// supports enrollment. Losing an existing credential is a recovery problem.
func firstOwner(b *blueprint.Admission, o api.Object, state *engine.State, ring workspace.Keyring) gitserver.Factory {
	s, ok := o.Spec.(*api.GitServerSpec)
	if !ok || s.Managed == nil {
		return nil
	}
	name := s.Managed.ManagementTokenRef
	if len(ring[name]) != 0 || state.Rotation != nil {
		return nil
	}
	for _, id := range []string{o.Identity(), "Secret/" + name} {
		if _, exists := state.Records[id]; exists || len(state.Retired[id]) != 0 {
			return nil
		}
	}
	for _, rec := range state.Records {
		if rec.Pins[name] != "" {
			return nil
		}
	}
	_, factory := (gitServer{runtime: &runtime{b: b}, spec: s}).adapter()
	if factory != nil {
		if _, ok := factory(gitserver.Config{}).(gitserver.OwnerIssuer); ok {
			return factory
		}
	}
	return nil
}

func PendingOwners(b *blueprint.Admission, state *engine.State, ring workspace.Keyring) []string {
	var names []string
	for _, o := range b.Objects {
		if firstOwner(b, o, state, ring) != nil {
			names = append(names, o.Spec.(*api.GitServerSpec).Managed.ManagementTokenRef)
		}
	}
	return names
}

func InstallationScope(b *blueprint.Admission, state *engine.State, ring workspace.Keyring) (*api.TargetSet, []string) {
	var bindings, names []string
	for _, o := range b.Objects {
		if firstOwner(b, o, state, ring) == nil {
			continue
		}
		m := o.Spec.(*api.GitServerSpec).Managed
		automatic := false
		for _, binding := range b.Bindings {
			if binding.BindingRef == m.AddonBindingRef {
				cfg, _ := addons.AutomaticManagement(b.Runs[binding.ID()])
				automatic = cfg != nil
			}
		}
		if automatic {
			continue
		}
		bindings = append(bindings, m.AddonBindingRef)
		names = append(names, m.ManagementTokenRef)
	}
	if len(names) == 0 {
		return nil, nil
	}
	slices.Sort(names)
	slices.Sort(bindings)
	return &api.TargetSet{Kind: api.AddonBinding, Names: bindings}, names
}

type Enrollment struct {
	Server, URL, Marker, Trust, Expires string
	User                                int64
}

var installFirst = errors.New("git.invalid: install the managed Git service with this blueprint before enrolling its first Owner token")

// Require the exact installation recipe and pinned CA. A blueprint edit
// must never redirect administrator authorization to a different endpoint.
func PrepareEnrollment(active workspace.Context, b *blueprint.Admission, head, name string, user int64) (Enrollment, func(string) gitserver.OwnerIssuer, error) {
	if err := active.RequireActive(); err != nil {
		return Enrollment{}, nil, err
	}
	state, err := active.Records()
	if err != nil {
		return Enrollment{}, nil, err
	}
	if state.Last == nil || !state.Last.Complete {
		return Enrollment{}, nil, installFirst
	}
	ring, err := active.Keyring()
	if err != nil {
		return Enrollment{}, nil, err
	}
	for _, o := range b.Objects {
		s, ok := o.Spec.(*api.GitServerSpec)
		if !ok || s.Managed == nil || s.Managed.ManagementTokenRef != name {
			continue
		}
		factory := firstOwner(b, o, state, ring)
		if factory == nil {
			return Enrollment{}, nil, errors.New("git.invalid: enrollment requires an unused Owner token on a supported managed server")
		}
		m := s.Managed
		for _, binding := range b.Bindings {
			if binding.BindingRef != m.AddonBindingRef {
				continue
			}
			run := b.Runs[binding.ID()]
			if cfg, err := addons.AutomaticManagement(run); err != nil || cfg != nil {
				return Enrollment{}, nil, errors.New("git.invalid: use apply for automatic enrollment")
			}
			flow := run.Package.Flow
			if len(flow) == 0 {
				return Enrollment{}, nil, installFirst
			}
			id := binding.ID() + "/" + flow[len(flow)-1].Name
			rec := state.Records[id]
			if rec.Outcome != "done" || rec.Commit != head || rec.Recipe == nil || rec.Recipe.ID != id || rec.Recipe.PackageDigest != b.Packages[run.Binding.Addon].Digest || rec.Recipe.Request != rec.Request || rec.Request == "" {
				return Enrollment{}, nil, installFirst
			}
			endpoint, err := url.Parse(m.URL)
			if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || m.URL != "https://"+endpoint.Host || endpoint.Port() != "" && endpoint.Port() != "443" {
				return Enrollment{}, nil, grantRefused
			}
			host, _, err := delivery.ResolveInput(b, run, "host")
			if err != nil || host != endpoint.Hostname() {
				return Enrollment{}, nil, grantRefused
			}
			_, trust, err := delivery.ResolveInput(b, run, "trustBundle")
			ca := ring.Current(trust)
			if err != nil || trust == "" || ca.ID == "" || ca.ID != rec.Pins[trust] || ca.Expired(time.Now()) || len(ca.Parts["ca.crt"]) == 0 {
				return Enrollment{}, nil, installFirst
			}
			review := Enrollment{Server: o.Identity(), URL: m.URL, Marker: "bw-owner-" + digest([]string{active.ID, o.Identity()})[:24], Trust: ca.ID, User: user, Expires: time.Now().UTC().AddDate(0, 0, 90).Format(time.DateOnly)}
			return review, func(admin string) gitserver.OwnerIssuer {
				return factory(gitserver.Config{URL: m.URL, CA: ca.Parts["ca.crt"], Marker: review.Marker, Token: admin}).(gitserver.OwnerIssuer)
			}, nil
		}
	}
	return Enrollment{}, nil, installFirst
}
