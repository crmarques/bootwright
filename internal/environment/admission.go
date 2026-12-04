package environment

import (
	"maps"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/infrastructureservices"
)

func Normalize(object api.Object, _ api.Catalog) (api.Object, []api.Issue) {
	if object.Kind() != api.Environment {
		return object, nil
	}
	spec := object.Spec()
	domains := spec.Get("domains")
	if domains.Has("base") {
		domains = domains.Default("machines", domains.Get("base")).Default("clusters", domains.Get("base"))
		domains = domains.Default("containerClusters", domains.Get("clusters")).Default("storageClusters", domains.Get("clusters"))
		spec = spec.With("domains", domains)
	}
	return object.WithSpec(spec), nil
}

func Validate(object api.Object, catalog api.Catalog, members func(api.Object) (Membership, bool)) []api.Issue {
	if object.Kind() != api.Environment {
		return nil
	}
	spec := object.Spec()
	issues := fleetKeyIssues(spec.Get("remoteMachinesAccessKey", "keyRef"), catalog)
	issues = append(issues, validateController(object, catalog, Members(members))...)
	issues = append(issues, validateNodeOwners(catalog, Members(members))...)
	issues = append(issues, validateArtifactMirror(object, catalog)...)
	issues = append(issues, validateImageMirror(object, catalog)...)
	if rescue := spec.Get("lifecycle", "rescue"); rescue.Present() {
		// The schema keeps the declaration for a later journey; until one
		// exists, no lifecycle could act on it.
		if len(issues) < api.MaxIssues {
			issues = append(issues, api.Issue{Code: "api.invariant", Field: "$.spec.lifecycle.rescue",
				Message:     "no rescue journey exists yet, so no lifecycle can use a rescue declaration",
				Remediation: "remove spec.lifecycle.rescue from " + object.Identity()})
		}
		for _, problem := range validateRescueArtifactEndpoint(rescue.Get("artifactServerEndpoint"), catalog) {
			problem.Field = "$.spec.lifecycle.rescue.artifactServerEndpoint" + strings.TrimPrefix(problem.Field, "$")
			issues = append(issues, problem)
		}
	}
	return issues
}

func fleetKeyIssues(fleetKey api.Value, catalog api.Catalog) []api.Issue {
	const field = "$.spec.remoteMachinesAccessKey.keyRef"
	issues := []api.Issue{}
	installing, names := 0, []string{}
	for _, machine := range catalog.OfKind(api.Machine) {
		named, subject := api.ValidLexical(api.LexicalName, machine.Name()), "a Machine"
		if named {
			subject = machine.Identity()
		}
		installs := api.MachineInstalled(machine)
		if installs && !fleetKey.Present() {
			installing++
			if named {
				names = append(names, machine.Name())
			}
		}
		if fleetKey.Present() && !installs && len(issues) < api.MaxIssues && sharesRoleKey(api.FleetKeyRole, fleetKey, machineAccessKeys(machine)) {
			issues = append(issues, api.Issue{Code: "api.invariant", Field: field,
				Message: subject + " uses the fleet install key as its access key; the fleet key must differ from authored Machine access keys",
				Remediation: "give " + subject + " its own sshKeyPair Secret or an operator identity, or choose another fleet key; if Bootwright dials it with the fleet key, " +
					"as a Ceph stretch tiebreaker, it never names that key: authorize the public half of Secret " + fleetKey.Text() + " on that host instead"})
		}
	}
	if installing == 0 {
		return issues
	}
	subject := "a Machine"
	if len(names) > 0 {
		subject = string(api.Machine) + "/" + slices.Min(names)
	}
	message := subject + " installs a managed OS and needs the fleet SSH key"
	switch others := installing - 1; {
	case others == 1:
		message += " (and 1 other Machine)"
	case others > 1:
		message += " (and " + strconv.Itoa(others) + " other Machines)"
	}
	return append(issues, api.Issue{Code: "api.required", Field: field, Message: message, Remediation: "set spec.remoteMachinesAccessKey.keyRef to an sshKeyPair Secret"})
}

func machineAccessKeys(machine api.Object) map[api.KeyRole][]api.Value {
	access := machine.Spec().Get("access")
	return map[api.KeyRole][]api.Value{api.MachineAccessKeyRole: {access.Get("ssh", "auth", "privateKeyRef"), access.Get("lifecycle", "privateKeyRef")}}
}

func sharesRoleKey(role api.KeyRole, key api.Value, others map[api.KeyRole][]api.Value) bool {
	for other, references := range others {
		for _, reference := range references {
			if api.KeyRolesDiffer(role, other) && reference.Equal(key) {
				return true
			}
		}
	}
	return false
}

const MaxNodeOwners = 2

func validateNodeOwners(catalog api.Catalog, members func(api.Object) (Membership, bool)) []api.Issue {
	owners := map[string][]string{}
	for _, cluster := range catalog.Objects() {
		membership, bound := members(cluster)
		if !bound || !api.ValidLexical(api.LexicalName, cluster.Name()) {
			continue
		}
		for _, node := range membership.Nodes {
			if node.Machine != "" && !slices.Contains(owners[node.Machine], cluster.Identity()) {
				owners[node.Machine] = append(owners[node.Machine], cluster.Identity())
			}
		}
	}
	issues := []api.Issue{}
	for _, machine := range slices.Sorted(maps.Keys(owners)) {
		if clusters := owners[machine]; len(clusters) > MaxNodeOwners && len(issues) < api.MaxIssues {
			slices.Sort(clusters)
			issues = append(issues, api.Issue{Code: "api.invariant", Field: "$.spec",
				Message:     "Machine/" + machine + " is a node of more than " + strconv.Itoa(MaxNodeOwners) + " clusters: " + strings.Join(clusters, ", "),
				Remediation: "make Machine/" + machine + " a node of at most " + strconv.Itoa(MaxNodeOwners) + " clusters"})
		}
	}
	return issues
}

func validateController(environment api.Object, catalog api.Catalog, members func(api.Object) (Membership, bool)) []api.Issue {
	name := environment.Spec().Get("controller", "machineRef").Text()
	controller, found := catalog.Find(api.Machine, name)
	if !found || !api.ValidLexical(api.LexicalName, name) {
		return nil // Required-field and typed-reference checks own absence.
	}
	issues := []api.Issue{}
	add := func(message, remediation string) {
		if len(issues) < api.MaxIssues {
			issues = append(issues, api.Issue{Code: "api.invariant", Field: "$.spec.controller.machineRef", Message: message, Remediation: remediation})
		}
	}
	if !api.MachineProvided(controller) {
		add("controller must reference an OS-ready Machine with os.provided: {}", "set spec.os.provided: {} on "+controller.Identity()+", or set spec.controller.machineRef to an OS-ready Machine")
	}
	if !controller.Spec().Has("access", "local") || controller.Spec().Has("access", "ssh") {
		add("controller must reference the local Machine with access.local: {} and no SSH access", "give "+controller.Identity()+" access.local: {} and no spec.access.ssh")
	}
	for _, machine := range catalog.OfKind(api.Machine) {
		if machine.Name() != name && api.ValidLexical(api.LexicalName, machine.Name()) && machine.Spec().Has("access", "local") {
			add("only the controller Machine may declare local access; Machine/"+machine.Name()+" also declares access.local: {}", "remove spec.access.local from "+machine.Identity())
		}
	}
	for _, cluster := range catalog.Objects() {
		membership, bound := members(cluster)
		if !bound || !api.ValidLexical(api.LexicalName, cluster.Name()) {
			continue
		}
		for _, node := range membership.Nodes {
			if node.Machine == name {
				add("controller must remain outside cluster node membership; it is a node of "+cluster.Identity(), "remove "+controller.Identity()+" from the nodes of "+cluster.Identity()+", or set spec.controller.machineRef to a Machine outside cluster membership")
				break
			}
		}
	}
	return issues
}

func validateArtifactMirror(environment api.Object, catalog api.Catalog) []api.Issue {
	const field = "$.spec.mirror.artifacts"
	artifacts := environment.Spec().Get("mirror", "artifacts")
	if !artifacts.Has("serverRef") {
		if artifacts.Has("toolSources") {
			return []api.Issue{{Code: "api.invariant", Field: field + ".toolSources", Message: "catalog tool sources require a managed artifact mirror",
				Remediation: "select a managed ArtifactServer with serverRef and endpointRef on " + environment.Identity()}}
		}
		if artifacts.Has("endpointRef") {
			return []api.Issue{{Code: "api.invariant", Field: field + ".endpointRef", Message: "endpointRef selects an endpoint of a managed artifact mirror's serverRef, and spec.mirror.artifacts names the operator's url",
				Remediation: "remove spec.mirror.artifacts.endpointRef from " + environment.Identity()}}
		}
		return nil
	}
	if issues := infrastructureservices.ValidateArtifactEndpoint(artifacts, catalog, field, false); len(issues) != 0 {
		return issues
	}
	server, found := catalog.Find(api.ArtifactServer, artifacts.Get("serverRef").Text())
	if !found {
		return nil
	}
	if location := infrastructureservices.EndpointURL(catalog, server, artifacts.Get("endpointRef").Text()); location != "" && !strings.HasPrefix(location, "https://") {
		return []api.Issue{{Code: "api.invariant", Field: field + ".endpointRef", Message: "the artifact mirror serves HTTPS alone, and endpoint " + artifacts.Get("endpointRef").Text() + " of " + server.Identity() + " serves HTTP",
			Remediation: "select an endpoint of " + server.Identity() + " whose listener uses protocol https"}}
	}
	certificate := server.Spec().Get("tls", "secretRef").Text()
	if !artifacts.Has("trustBundleRef") && infrastructureservices.IssuingAuthority(catalog, certificate) == "" {
		return []api.Issue{{Code: "api.invariant", Field: field + ".serverRef", Message: "every consumer of the managed artifact mirror trusts the authority that issues its certificate, and Secret/" + certificate + " of " + server.Identity() + " names no generated caBundle issuer",
			Remediation: "declare a generated caBundle Secret and set spec.source.generated.issuerRef of Secret/" + certificate + " to it, or set spec.mirror.artifacts.trustBundleRef on " + environment.Identity()}}
	}
	return nil
}

func validateImageMirror(environment api.Object, catalog api.Catalog) []api.Issue {
	const field = "$.spec.mirror.registry"
	selection := environment.Spec().Get("mirror", "registry")
	if issues := infrastructureservices.ValidateRegistrySelection(selection, catalog, field); len(issues) != 0 {
		return issues
	}
	registry, found := catalog.Find(api.Registry, selection.Get("registryRef").Text())
	if !found || registry.Spec().Get("management").Text() != "managed" {
		return nil
	}
	certificate := registry.Spec().Get("tls", "secretRef").Text()
	if !registry.Spec().Has("trustBundleRef") && certificate != "" && infrastructureservices.IssuingAuthority(catalog, certificate) == "" {
		return []api.Issue{{Code: "api.invariant", Field: field + ".registryRef", Message: "every consumer of the managed image mirror trusts the authority that issues its certificate, and Secret/" + certificate + " of " + registry.Identity() + " names no generated caBundle issuer",
			Remediation: "declare a generated caBundle Secret and set spec.source.generated.issuerRef of Secret/" + certificate + " to it, or set spec.trustBundleRef on " + registry.Identity()}}
	}
	return nil
}

func validateRescueArtifactEndpoint(selection api.Value, catalog api.Catalog) []api.Issue {
	if !selection.Present() {
		return nil
	}
	issues := infrastructureservices.ValidateArtifactEndpoint(selection, catalog, "$", false)
	component, ok := catalog.Find(api.ArtifactServer, selection.Get("serverRef").Text())
	if !ok || len(issues) != 0 {
		return issues
	}
	issue := func(message, remediation string) []api.Issue {
		return []api.Issue{{Code: "api.invariant", Field: "$.serverRef", Message: message, Remediation: remediation}}
	}
	spec := component.Spec()
	machine, found := catalog.Find(api.Machine, spec.Get("machineRef").Text())
	if found && !api.MachineProvided(machine) {
		return issue("rescue artifact server requires an OS-ready Machine", "set spec.machineRef on "+component.Identity()+" to a Machine with os.provided: {}")
	}
	return issues
}

func CanonicalCatalog(objects []api.Object) api.Catalog {
	objects = slices.Clone(objects)
	slices.SortStableFunc(objects, func(a, b api.Object) int {
		if rank := api.KindIndex(a.Kind()) - api.KindIndex(b.Kind()); rank != 0 {
			return rank
		}
		return strings.Compare(a.Name(), b.Name())
	})
	return api.NewCatalog(objects)
}
