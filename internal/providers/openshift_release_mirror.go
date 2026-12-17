package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/parallel"
	"github.com/crmarques/bootwright/internal/plan"
	"github.com/crmarques/bootwright/internal/runner"
	"github.com/crmarques/bootwright/internal/services"
)

var (
	mirrorIncomplete = errors.New("services.mirror-incomplete")
	mirrorMismatch   = errors.New("services.mirror-digest-mismatch")
	mirrorUncovered  = errors.New("services.mirror-uncovered")
)

const imageReferences = "release-manifests/image-references"

type mirrorReader interface {
	Digest(context.Context, string) (string, error)
	Files(context.Context, string, func(string) bool) (map[string][]byte, error)
}

type registryWriter interface {
	Fill(context.Context, plan.Step, engine.Record, func(services.Writer) error) error
}

type mirrorHooks struct {
	tool     func(version string) (string, error)
	run      func(context.Context, runner.ReleaseMirror) ([]runner.MirrorSource, error)
	reader   func(runner.RegistryLogin) mirrorReader
	registry func(ref string) (registryWriter, plan.Step, engine.Record, error)
}

func (d clusterInstall) hooks() mirrorHooks {
	h := d.mirror
	if h.tool == nil {
		h.tool = func(version string) (string, error) { return d.tool(ocMirror, version) }
	}
	if h.run == nil {
		h.run = runner.MirrorRelease
	}
	if h.reader == nil {
		h.reader = func(l runner.RegistryLogin) mirrorReader { return l }
	}
	if h.registry == nil {
		h.registry = d.registryDriver
	}
	return h
}

func (d clusterInstall) registryDriver(ref string) (registryWriter, plan.Step, engine.Record, error) {
	id := "Registry/" + ref
	writer, ok := d.drivers[id].(*services.Managed)
	if !ok || !writer.Writable() {
		return nil, plan.Step{}, engine.Record{}, missingSource
	}
	state, err := d.active.Records()
	if err != nil {
		return nil, plan.Step{}, engine.Record{}, err
	}
	rec := state.Records[id]
	if rec.Outcome != "done" {
		return nil, plan.Step{}, engine.Record{}, engine.AwaitingInput
	}
	return writer, d.steps[id], rec, nil
}

func (d clusterInstall) copyReleases(ctx context.Context) error {
	object := "OpenShiftCluster/" + d.name
	releases := d.mirroredReleases(object, d.name, d.spec)
	if len(releases) == 0 {
		return nil
	}
	registries := d.managedMirrors(object)
	for _, ref := range slices.Sorted(maps.Keys(registries)) {
		if err := d.fillRegistry(ctx, ref, registries[ref], releases); err != nil {
			return err
		}
	}
	return nil
}

// One window at a time per Registry: a cluster must not close it under another copy.
var fillWindows sync.Map

func (d clusterInstall) fillRegistry(ctx context.Context, ref string, sites mirrorSites, releases map[string]string) error {
	lock, _ := fillWindows.LoadOrStore(d.active.ID+"/"+ref, new(sync.Mutex))
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()
	h := d.hooks()
	pull, err := d.registry(sites[0].where)
	if err != nil {
		return err
	}
	reader := h.reader(pull)
	var missing []string
	for _, version := range slices.Sorted(maps.Keys(releases)) {
		if err = proveRelease(ctx, reader, sites, version, releases[version]); errors.Is(err, mirrorUncovered) {
			return err
		} else if err != nil {
			missing = append(missing, version)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	writer, step, rec, err := h.registry(ref)
	if err != nil {
		return err
	}
	if err = writer.Fill(ctx, step, rec, func(w services.Writer) error {
		for _, version := range missing {
			if err := d.copyRelease(ctx, h, sites, version, w); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	for _, version := range missing {
		if err = proveRelease(ctx, reader, sites, version, releases[version]); err != nil {
			return err
		}
	}
	return nil
}

func (d clusterInstall) copyRelease(ctx context.Context, h mirrorHooks, sites mirrorSites, version string, w services.Writer) error {
	release := sites[0]
	for _, s := range sites {
		if _, ok := s.path(api.ReleaseRepository); ok {
			release = s
			break
		}
	}
	destination, ok := release.destination()
	if !ok {
		return fmt.Errorf("%w: the location %s does not end with the origin path of %s", mirrorUncovered, release.where.Repository, release.origin)
	}
	tool, err := h.tool(version)
	if err != nil {
		return err
	}
	pullSecret, err := d.secret(d.spec.Install.PullSecretRef)
	if err != nil {
		return err
	}
	origin, _, _ := strings.Cut(release.origin, "/")
	m := runner.ReleaseMirror{
		Tool: tool, Version: version, Channel: d.mirrorChannel(version), Origin: origin, Destination: destination,
		Pull: pullSecret[".dockerconfigjson"], Username: w.Username, Password: w.Password,
	}
	if m.CA, err = d.mirrorTrust(release.where, &m); err != nil {
		return err
	}
	sources, err := h.run(ctx, m)
	if err != nil {
		return fmt.Errorf("apply.step-failed: copy release %s: %w", version, err)
	}
	return coveredBy(sources, sites)
}

func (d clusterInstall) mirrorChannel(version string) string {
	prefix := "stable"
	if channel := d.spec.Release.Channel; channel != "" {
		prefix, _, _ = strings.Cut(channel, "-")
	}
	minor := patchVersion.FindStringSubmatch(version)
	if minor == nil {
		return prefix
	}
	return prefix + "-" + minor[1]
}

func (d clusterInstall) mirrorTrust(where api.PullLocation, m *runner.ReleaseMirror) ([]byte, error) {
	var roots []byte
	if where.TrustBundleRef != "" {
		parts, err := d.secret(where.TrustBundleRef)
		if err != nil {
			return nil, err
		}
		roots = append(roots, parts["ca.crt"]...)
		roots = append(roots, '\n')
	}
	if profile := d.spec.Install.EgressProfileRef; profile != "" {
		_, build, ca, err := d.proxy(profile)
		if err != nil {
			return nil, err
		}
		m.Proxy, m.NoProxy = textField(build, "HTTPS_PROXY"), textField(build, "NO_PROXY")
		if ca != "" {
			parts, err := d.secret(ca)
			if err != nil {
				return nil, err
			}
			roots = append(roots, parts["ca.crt"]...)
		}
	}
	return roots, nil
}

func coveredBy(sources []runner.MirrorSource, sites mirrorSites) error {
	for _, repository := range []string{api.ReleaseRepository, api.ReleaseComponentRepository} {
		want, ok := sites.path(repository)
		if !ok {
			return fmt.Errorf("%w: no route maps %s into the Registry", mirrorUncovered, repository)
		}
		found := slices.ContainsFunc(sources, func(s runner.MirrorSource) bool {
			return s.Source == repository && slices.Contains(s.Mirrors, want)
		})
		if !found {
			return fmt.Errorf("%w: the copy did not report %s at %s", mirrorUncovered, repository, want)
		}
	}
	return nil
}

func proveRelease(ctx context.Context, reader mirrorReader, sites mirrorSites, version, pin string) error {
	release, ok := sites.path(api.ReleaseRepository)
	if !ok {
		return mirrorUncovered
	}
	digest, err := reader.Digest(ctx, release+":"+version+"-x86_64")
	if err != nil {
		return fmt.Errorf("%w: release %s is not served", mirrorIncomplete, version)
	}
	if pin != "" && pin != digest {
		return fmt.Errorf("%w: release %s is served as %s, release planning pins %s", mirrorMismatch, version, digest, pin)
	}
	files, err := reader.Files(ctx, release+"@"+digest, func(name string) bool { return name == imageReferences })
	if err != nil || len(files[imageReferences]) == 0 {
		return fmt.Errorf("%w: release %s names no components", mirrorIncomplete, version)
	}
	var stream struct {
		Spec struct {
			Tags []struct {
				Name string
				From struct{ Name string }
			}
		}
	}
	if json.Unmarshal(files[imageReferences], &stream) != nil || len(stream.Spec.Tags) == 0 {
		return fmt.Errorf("%w: release %s names no components", mirrorIncomplete, version)
	}
	var refs []string
	for _, tag := range stream.Spec.Tags {
		repository, sum, pinned := strings.Cut(tag.From.Name, "@")
		if !pinned {
			return fmt.Errorf("%w: release %s names component %s without a digest", mirrorIncomplete, version, tag.Name)
		}
		where, covered := sites.path(repository)
		if !covered {
			return fmt.Errorf("%w: no route maps %s into the Registry", mirrorUncovered, repository)
		}
		refs = append(refs, where+"@"+sum)
	}
	slices.Sort(refs)
	refs = slices.Compact(refs)
	var mu sync.Mutex
	var absent []string
	_ = parallel.Each(ctx, len(refs), func(ctx context.Context, i int) error {
		if _, err := reader.Digest(ctx, refs[i]); err != nil {
			mu.Lock()
			absent = append(absent, refs[i])
			mu.Unlock()
		}
		return nil
	})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if len(absent) > 0 {
		slices.Sort(absent)
		return fmt.Errorf("%w: release %s lacks %d of %d components, first %s", mirrorIncomplete, version, len(absent), len(refs), absent[0])
	}
	return nil
}
