package inventory

import (
	"slices"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
)

// Rows derives one row per selected Machine in canonical name order. A cluster
// selection filters presentation alone: it never changes the graph, the
// evidence, or what a Machine's lifecycle position means.
func Rows(catalog api.Catalog, clusters []string, held map[string][]machine.HeldBlock) ([]MachineRow, error) {
	selection, filtered, err := selectClusters(catalog, clusters)
	if err != nil {
		return nil, err
	}
	memberships := machine.Memberships(catalog)
	rows := []MachineRow{}
	for _, position := range machine.ProgressRows(&catalog, held) {
		members := memberships[position.Name]
		if filtered && !slices.ContainsFunc(members, func(name string) bool { return slices.Contains(selection, name) }) {
			continue
		}
		object, declared := catalog.Find(api.Machine, position.Name)
		if declared {
			rows = append(rows, row(object, members, position))
			continue
		}
		rows = append(rows, MachineRow{
			Name: position.Name, OS: "undeclared", Lifecycle: position.Lifecycle,
			IPs: []string{}, Clusters: []string{},
		})
	}
	return rows, nil
}

// Names is the sorted machine-name projection a silent invocation prints.
func Names(rows []MachineRow) []string {
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.Name)
	}
	return names
}

func row(object api.Object, members []string, position machine.ProgressRow) MachineRow {
	current := MachineRow{
		Name: object.Name(), Site: position.Site, Declared: true, OS: "provided", Lifecycle: position.Lifecycle,
		IPs:      machine.IPAddresses(object),
		Provider: api.MachineProviderRef(object),
		Clusters: slices.Clone(members),
	}
	if machine.Installed(object) {
		current.OS = "installed"
	}
	if target, ok := machine.SSH(object); ok {
		current.Address = target.Address
	}
	if current.Clusters == nil {
		current.Clusters = []string{}
	}
	return current
}

func accessFor(catalog api.Catalog, object api.Object, account string) (*Access, *Access) {
	var session, automation *Access
	switch ssh, ok := machine.SSH(object); {
	case ok:
		session = &Access{User: ssh.User, Credential: "invoking account's default keys", HostKey: "context trust"}
		if session.User == "" {
			session.User = account
		}
		switch {
		case ssh.PrivateKeyRef != "":
			session.Credential = "private key Secret " + ssh.PrivateKeyRef
		case ssh.PasswordRef != "":
			session.Credential = "password prompt (Secret " + ssh.PasswordRef + ")"
		}
		switch {
		case ssh.KnownHostsRef != "":
			session.HostKey = "Secret " + ssh.KnownHostsRef
		case machine.Installed(object):
			session.HostKey = "installation evidence"
		}
	case machine.ReachedLocally(object):
		session = &Access{Credential: "local execution"}
	}
	if place, ok := machine.LifecyclePlacement(object, catalog); ok {
		automation = &Access{User: place.User, Credential: "private key Secret " + place.PrivateKeyRef,
			HostKey: "Secret " + place.KnownHostsRef, Privilege: "direct root"}
		switch {
		case place.Local():
			automation = &Access{Credential: "local execution"}
		case place.Installed():
			automation.HostKey, automation.Privilege = "installation evidence", "passwordless sudo"
		case place.Sudo():
			automation.Privilege = "passwordless sudo"
		}
	}
	return session, automation
}

// selectClusters refuses a member that names no cluster the context selects,
// since an empty listing would read as a cluster with no Machines, and names
// the clusters an operator can select instead.
func selectClusters(catalog api.Catalog, clusters []string) ([]string, bool, error) {
	selection, filtered := normalize(clusters)
	selectable := []string{}
	for _, kind := range api.ClusterKinds() {
		for _, cluster := range catalog.OfKind(kind) {
			selectable = append(selectable, cluster.Name())
		}
	}
	slices.Sort(selectable)
	selectable = slices.Compact(selectable)
	unknown := []string{}
	for _, name := range selection {
		if !slices.Contains(selectable, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return selection, filtered, nil
	}
	slices.Sort(unknown)
	remedy := "the selected context declares no cluster; omit --clusters"
	if len(selectable) != 0 {
		remedy = "select one of " + strings.Join(selectable, ", ") + " with --clusters, or omit --clusters"
	}
	return nil, false, failure("access.target",
		"the selected context declares no "+api.KindPhrase(api.ClusterKinds(), false)+" named "+strings.Join(unknown, ", "), remedy)
}

// normalize applies the list rules a cluster selector follows: an omitted
// value selects every Machine, and a value whose members are all empty
// selects none rather than silently selecting all. Every other member must
// name a selected cluster, which selectClusters proves.
func normalize(clusters []string) ([]string, bool) {
	if clusters == nil {
		return nil, false
	}
	selection := []string{}
	for _, name := range clusters {
		trimmed := strings.TrimSpace(name)
		if trimmed != "" && !slices.Contains(selection, trimmed) {
			selection = append(selection, trimmed)
		}
	}
	return selection, true
}
