package power

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"sync"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/confirm"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/substrate"
)

// target is one resolved Machine: its frozen request and its pin, if any.
type target struct {
	frozen   Request
	owner    string
	physical bool
	removed  bool
	standing machine.Standing
	pin      machine.HardwareIdentity
	host     HostIdentity
	expected []string
	drives   []lifecycle.Drive
}

// normalized trims, drops empty and repeated names, and sorts them bytewise.
func normalized(names []string) ([]string, error) {
	var members []string
	for _, name := range names {
		if name = strings.TrimSpace(name); name != "" {
			members = append(members, name)
		}
	}
	slices.Sort(members)
	members = slices.Compact(members)
	if len(members) == 0 {
		return nil, &diagnostics.Failure{Usage: true, Diagnostics: []diagnostics.Diagnostic{{
			Severity: "error", Code: "cli.usage", Message: "--name names no machine",
			Remediation: "name each machine to act on with --name, separated by commas",
		}}}
	}
	return members, nil
}

// resolve freezes every member and reads its pin before anything is asked or
// run; any other refusal than an undeclared name is the first Machine's.
func (s Service) resolve(ctx context.Context, catalog api.Catalog, identity substrate.LibvirtIdentity, names []string, request PowerRequest) ([]target, error) {
	contextName := identity.Context
	if err := undeclared(catalog, contextName, names); err != nil {
		return nil, err
	}
	standing := machine.ReadStanding(ctx, s.standings, contextName)
	command := batchCommand(contextName, request.Verb, names, request.Force)
	targets := make([]target, 0, len(names))
	for _, name := range names {
		resolved, err := s.resolveOne(ctx, standing, catalog, identity, name, command, request)
		if err != nil {
			if len(names) > 1 && len(diagnostics.Of(err)) != 0 {
				return nil, attributed(err, name)
			}
			return nil, err
		}
		targets = append(targets, resolved)
	}
	if request.Verb == RestartBMC {
		if err := sharedControllers(targets); err != nil {
			return nil, err
		}
	}
	return targets, nil
}

func sharedControllers(targets []target) error {
	seen := map[string]string{}
	for _, resolved := range targets {
		authority := controllerAuthority(resolved.frozen.Controller.Endpoint)
		if authority == "" || resolved.removed {
			continue
		}
		if first, shared := seen[authority]; shared {
			return refusedOn(resolved.frozen.Identity.Object, "Machine/"+first+" and Machine/"+resolved.frozen.Identity.Object+" are reached through one management controller, "+
				authority+", so restarting it would restart both and its other servers", "name one machine per management controller in each command")
		}
		seen[authority] = resolved.frozen.Identity.Object
	}
	return nil
}

func controllerAuthority(endpoint string) string {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	port := parsed.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[strings.ToLower(parsed.Scheme)]
	}
	host := strings.ToLower(parsed.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return strings.ToLower(parsed.Scheme) + "://" + host + ":" + port
}

func (s Service) resolveOne(ctx context.Context, standing machine.Standing, catalog api.Catalog, identity substrate.LibvirtIdentity, name, command string, request PowerRequest) (target, error) {
	controllerMachine, err := lifecycle.ControllerMachine(catalog)
	if err != nil {
		return target{}, err
	}
	if name == controllerMachine {
		return target{}, refusedOn(name, "Machine/"+name+" is the Environment's controller Machine, the host that runs Bootwright, so no power request may reach it",
			"power the controller host from its own console or management controller, outside Bootwright")
	}
	contextName := identity.Context
	frozen, physical, removed, err := requestFor(standing, catalog, identity, name, request.Verb, request.Force, s.realized(ctx, contextName))
	if err != nil {
		return target{}, err
	}
	if err := refuseTemplateValues(contextName, command, frozen); err != nil {
		return target{}, err
	}
	if removed {
		return target{frozen: frozen, removed: true}, nil
	}
	if frozen.Controller.HostCluster != "" && s.access == nil {
		kind := api.KindPhrase(api.CategoryKinds(api.ContainerClusterCategory), false)
		if host, found := catalog.FindInCategory(api.ContainerClusterCategory, frozen.Controller.HostCluster); found {
			kind = string(host.Kind())
		}
		return target{}, refusedOn(name, "this executable lends no access to "+kind+"/"+frozen.Controller.HostCluster+", which hosts Machine/"+name+", so no power request was sent", "")
	}
	object, _ := catalog.Find(api.Machine, name)
	resolved := target{frozen: frozen, owner: identity.OwnershipID, physical: physical, standing: standing}
	if physical || substrate.PortPinned(frozen.Arm) {
		proved, found, err := s.identities.ProvedIdentity(ctx, contextName, frozen.Identity.Object)
		if err != nil {
			return target{}, err
		}
		if found {
			resolved.pin = proved
		}
	}
	resolved.drives = drives(frozen, physical, resolved.pin, declaredMACs(object))
	if physical {
		if resolved.host, err = s.controllerHost(ctx, name); err != nil {
			return target{}, err
		}
		if !resolved.pin.Present() {
			if resolved.expected = declaredMACs(object); len(resolved.expected) == 0 {
				exit, remedy := machine.NextStep(standing, machine.OwnershipState{}, contextName, object.Identity())
				return target{}, refusedOn(name, object.Identity()+" has no identity the apply this context holds proved and declares no MAC address, so nothing could prove the machine a power request would reach",
					"declare spec.hardware.nics[].macAddress on "+object.Identity()+", or "+remedy, exit)
			}
		}
	}
	return resolved, nil
}

func drives(frozen Request, physical bool, pin machine.HardwareIdentity, macs []string) []lifecycle.Drive {
	endpoint := infrastructureservices.ControllerReservationKey(frozen.Controller.Endpoint).String()
	switch {
	case physical:
		keys := []string{endpoint}
		for _, mac := range macs {
			keys = append(keys, infrastructureservices.MACReservationKey(mac).String())
		}
		if strings.TrimSpace(pin.UUID) != "" {
			keys = append(keys, infrastructureservices.SystemReservationKey(pin.UUID).String())
		}
		return []lifecycle.Drive{{Kind: "substrate-physical", Object: frozen.Identity.Object, Keys: keys}}
	case substrate.EmulatedBMC(frozen.Arm):
		return []lifecycle.Drive{{Kind: "substrate-machine-bmc", Object: frozen.Identity.Object, Keys: []string{endpoint}, Shared: true}}
	}
	return nil
}

func (s Service) controllerHost(ctx context.Context, name string) (HostIdentity, error) {
	host, err := s.identities.ControllerHost(ctx)
	if err == nil && (strings.TrimSpace(host.UUID) != "" || len(host.MACs) != 0) {
		return host, nil
	}
	if ctx.Err() != nil {
		return HostIdentity{}, ctx.Err()
	}
	return HostIdentity{}, refusedOn(name, "this host's own system UUID and MAC addresses could not be read, so a power request to Machine/"+name+" cannot be shown not to reach the host that runs Bootwright",
		"run the power command on the controller host as the account its setup prepared")
}

func declaredMACs(object api.Object) []string {
	var macs []string
	for _, nic := range object.Spec().Get("hardware", "nics").Items() {
		if address := strings.ToLower(strings.TrimSpace(nic.Get("macAddress").Text())); address != "" {
			macs = append(macs, address)
		}
	}
	slices.Sort(macs)
	return slices.Compact(macs)
}

func refusedOn(name, message, remediation string, exits ...diagnostics.Exit) error {
	return &diagnostics.Failure{Diagnostics: []diagnostics.Diagnostic{{
		Severity: "error", Code: "machine.power", Message: message, Remediation: remediation, Exits: exits,
		Object: &diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: name},
	}}}
}

// confirm asks once, for every Machine, before a stop, restart or eject.
func (s Service) confirm(ctx context.Context, contextName string, request PowerRequest, targets []target) error {
	if request.Verb == Start || request.SkipConfirmation {
		return nil
	}
	names := make([]string, 0, len(targets))
	for _, resolved := range targets {
		names = append(names, resolved.frozen.Identity.Object)
	}
	kind := map[Verb]confirm.Kind{Stop: confirm.StopMachine, Restart: confirm.RestartMachine, EjectMedia: confirm.EjectMedia, RestartBMC: confirm.RestartBMC}[request.Verb]
	err := confirm.Required(s.confirmer).Confirm(ctx, confirm.Question{Kind: kind, Context: contextName, Objects: names, Force: request.Force})
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}

// executeAll runs at most maxConcurrentMachines Machines at once inside
// one invocation scope, or one at a time without a scope.
func (s Service) executeAll(ctx context.Context, contextName string, verb Verb, targets []target, hold *lifecycle.RunHold, journal *lifecycle.BoundedJournal) (*Results, error) {
	results, reported := &Results{Context: contextName, Verb: verb}, &warnings{}
	defer func() { results.Warnings = reported.list() }()
	if len(targets) == 1 {
		row, err := s.execute(ctx, contextName, targets[0], 1, 1, reported, hold, journal)
		if row != nil {
			results.Machines = []Result{*row}
		}
		return results, err
	}
	scoped, limit := ctx, 1
	if s.begin != nil {
		var release func()
		scoped, release = s.begin(ctx)
		defer release()
		limit = maxConcurrentMachines
	}
	rows, errs := make([]*Result, len(targets)), make([]error, len(targets))
	slots := make(chan struct{}, limit)
	var workers sync.WaitGroup
	for index, resolved := range targets {
		select {
		case slots <- struct{}{}:
		case <-scoped.Done():
		}
		if scoped.Err() != nil {
			break
		}
		workers.Go(func() {
			defer func() { <-slots }()
			rows[index], errs[index] = s.execute(scoped, contextName, resolved, index+1, len(targets), reported, hold, journal)
		})
	}
	workers.Wait()
	for _, row := range rows {
		if row != nil {
			results.Machines = append(results.Machines, *row)
		}
	}
	if err := ctx.Err(); err != nil {
		return results, err
	}
	return results, aggregate(targets, errs)
}

// aggregate names every failed Machine in one failure, one run's own deadline included.
func aggregate(targets []target, errs []error) error {
	var reported []diagnostics.Diagnostic
	for index, err := range errs {
		if err == nil {
			continue
		}
		reported = append(reported, diagnostics.Of(attributed(err, targets[index].frozen.Identity.Object))...)
	}
	if len(reported) == 0 {
		return nil
	}
	return &diagnostics.Failure{Diagnostics: reported}
}

// attributed names the Machine on each diagnostic that names no object.
func attributed(err error, name string) error {
	identity := diagnostics.ObjectIdentity{APIVersion: api.APIVersion, Kind: string(api.Machine), Name: name}
	reported := diagnostics.Of(err)
	if len(reported) == 0 {
		reported = []diagnostics.Diagnostic{undiagnosed(err)}
	}
	for index := range reported {
		if reported[index].Object == nil {
			object := identity
			reported[index].Object = &object
		}
	}
	return &diagnostics.Failure{Diagnostics: reported, Usage: diagnostics.IsUsage(err)}
}

func undiagnosed(err error) diagnostics.Diagnostic {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return diagnostics.Diagnostic{Severity: "error", Code: "runtime.deadline", Message: "the power run of this Machine exceeded its deadline"}
	case errors.Is(err, context.Canceled):
		return diagnostics.Diagnostic{Severity: "error", Code: "runtime.canceled", Message: "the power run of this Machine was canceled"}
	}
	return diagnostics.Diagnostic{Severity: "error", Code: "runtime.internal", Message: "the power run of this Machine failed without a diagnostic"}
}
