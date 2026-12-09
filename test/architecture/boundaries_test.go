package architecture_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type packageRole string

const (
	domainRole      packageRole = "domain"
	applicationRole packageRole = "application"
	adapterRole     packageRole = "adapter"
	cliRole         packageRole = "CLI"
	technicalRole   packageRole = "technical"
	compositionRole packageRole = "composition"
	embeddedRole    packageRole = "embedded assets"
)

func packageRoles() map[string]packageRole {
	roles := map[string]packageRole{
		"ansible":                                  embeddedRole,
		"api/v1alpha1":                             domainRole,
		"internal/substrate":                       domainRole,
		"internal/reconciliation":                  domainRole,
		"internal/reconciliation/capability":       domainRole,
		"internal/infrastructureservices":          domainRole,
		"internal/diagnostics":                     technicalRole,
		"internal/confirm":                         technicalRole,
		"internal/adapterprotocol":                 technicalRole,
		"internal/nativeexec":                      technicalRole,
		"internal/nativefs":                        technicalRole,
		"internal/canonicaljson":                   technicalRole,
		"internal/fanout":                          technicalRole,
		"internal/desiredstate/customplaybooks":    domainRole,
		"internal/desiredstate/addressclaims":      domainRole,
		"internal/desiredstate/inputfs":            adapterRole,
		"internal/desiredstate/yamlstream":         adapterRole,
		"internal/desiredstate/encoding":           adapterRole,
		"internal/workspace/contextfs":             adapterRole,
		"internal/workspace/contextfs/kernel":      adapterRole,
		"internal/workspace/selectionfs":           adapterRole,
		"internal/workspace/invokerfs":             adapterRole,
		"internal/controller/privilege":            adapterRole,
		"internal/controller/hostlinux":            adapterRole,
		"internal/controller/firewalllocal":        adapterRole,
		"internal/controller/bundlelocal":          adapterRole,
		"internal/acquisition":                     technicalRole,
		"internal/acquisition/listing":             applicationRole,
		"internal/vulnerabilityexceptions":         domainRole,
		"internal/controller/ansiblelocal":         adapterRole,
		"internal/controller/runtimelock":          domainRole,
		"internal/controller/hostdnf":              adapterRole,
		"internal/controller/hostowned":            adapterRole,
		"internal/controller/venvlocal":            adapterRole,
		"internal/controller/stagelocal":           adapterRole,
		"internal/reconciliation/ansiblerunner":    adapterRole,
		"internal/managedos/medialocal":            adapterRole,
		"internal/nativeartifacts/renderlocal":     adapterRole,
		"internal/nativeartifacts/comparisonlocal": adapterRole,
		"internal/machine/sshlocal":                adapterRole,
		"internal/machine/disklocal":               adapterRole,
		"internal/storage/preflightlocal":          adapterRole,
		"internal/containercluster/preflightlocal": adapterRole,
		"internal/containercluster/vipprobe":       domainRole,
		"internal/containercluster/vipprobelocal":  adapterRole,
		"internal/secrets/secretstore":             applicationRole,
		"internal/secrets/localkeyring":            adapterRole,
		"internal/secrets/material":                adapterRole,
		"internal/reconciliation/contextguard":     applicationRole,
		"internal/reconciliation/operationstore":   applicationRole,
		"internal/reconciliation/logview":          applicationRole,
		"cmd/bootwright":                           compositionRole,
		"internal/cli":                             cliRole,
		"internal/availability":                    technicalRole,
		"internal/addons":                          domainRole,
		"internal/addons/packages":                 domainRole,
		"internal/containercluster/networking":     applicationRole,
		"internal/addons/clusterobjects":           domainRole,
		"internal/addons/clusterobjects/driver":    applicationRole,
		"internal/addons/instance":                 applicationRole,
		"internal/containercluster":                domainRole,
		"internal/containercluster/openshift":      domainRole,
		"internal/controller":                      domainRole,
		"internal/controller/evidence":             domainRole,
		"internal/controller/tooltable":            domainRole,
		"internal/desiredstate":                    domainRole,
		"internal/environment":                     domainRole,
		"internal/machine":                         domainRole,
		"internal/machine/diskselection":           domainRole,
		"internal/network":                         domainRole,
		"internal/managedos":                       domainRole,
		"internal/secrets":                         domainRole,
		"internal/storage":                         domainRole,
		"internal/storage/cephcluster":             domainRole,
		"internal/substrate/capacity":              applicationRole,
		"internal/substrate/registeredpower":       applicationRole,
		"internal/trust":                           domainRole,
		// A port's shared contract suite, imported only by tests.
		"internal/reconciliation/operationstore/areacontract": applicationRole,
		"internal/secrets/secretstore/areacontract":           applicationRole,
		"internal/reconciliation/lifecycle/workspacecontract": applicationRole,
		"internal/managedos/media/storecontract":              applicationRole,
		// The catalog and golden fixtures the managed OS capability packages' tests share,
		// imported only by tests.
		"internal/managedos/installfixtures":  applicationRole,
		"internal/managedos/installationtest": applicationRole,
		// What every in-memory operation area double refuses, imported only by
		// tests.
		"internal/reconciliation/operationstore/areadouble": applicationRole,
		// The test composition of the lifecycle Service over in-memory ports,
		// imported only by tests.
		"internal/reconciliation/lifecycle/lifecycletest": compositionRole,
	}
	roles["internal/infrastructureservices/artifactcatalog"] = domainRole
	for _, capability := range []string{
		"addons/catalog",
		"infrastructureservices/artifactserver", "infrastructureservices/managedservice", "infrastructureservices/mirrorfill",
		"infrastructureservices/dnsserver", "infrastructureservices/ntpserver", "infrastructureservices/proxy", "infrastructureservices/registry",
		"containercluster/access", "containercluster/agentinstall",
		"containercluster/installation", "containercluster/preflight",
		"controller/clients", "controller/prerequisites", "controller/firewall", "desiredstate/compilation",
		"environment/access", "environment/clusterpreflight", "environment/inspection", "environment/preflight",
		"machine/access", "machine/sessionpolicy", "machine/account", "machine/hardware", "machine/inventory", "machine/power", "managedos/media", "managedos/installation", "managedos/hostfirewall", "managedos/hostselinux", "managedos/physicalerase", "managedos/diskdiscovery", "managedos/providedupdate", "managedos/providedledger", "managedos/providedhostname", "managedos/providedregistration", "managedos/providedtime",
		"nativeartifacts/rendering", "reconciliation/lifecycle",
		"secrets/custody", "secrets/encryption", "storage/preflight", "storage/rendering", "storage/ceph",
		"substrate/baremetal", "substrate/vsphere", "substrate/kubevirt", "substrate/libvirt", "trust/enrollment", "workspace/catalogpurge", "workspace/contexts",
	} {
		roles["internal/"+capability] = applicationRole
	}
	return roles
}

// applicationDependencies is the complete set of application packages one
// application package may consume, each because its consumer calls that
// context's published capability rather than reproducing its rules. A new
// entry is a new cross-context coupling and needs its reason stated here.
func applicationDependencies() map[string][]string {
	return map[string][]string{
		// Secondary networks and package instances share the cluster-object execution protocol.
		"internal/containercluster/networking":  {"internal/reconciliation/lifecycle", "internal/desiredstate/compilation", "internal/addons/clusterobjects/driver"},
		"internal/addons/instance":              {"internal/reconciliation/lifecycle", "internal/desiredstate/compilation", "internal/addons/clusterobjects/driver"},
		"internal/addons/clusterobjects/driver": {"internal/reconciliation/lifecycle"},
		// The log reader presents the operation records and logs the store
		// publishes, through the store's own readers.
		"internal/reconciliation/logview": {"internal/reconciliation/operationstore"},
		// The engine coordinates crossed contexts, projects Workspace selection receipts
		// and names retained output by the reader's command.
		"internal/reconciliation/lifecycle": {
			"internal/controller/prerequisites", "internal/desiredstate/compilation",
			"internal/reconciliation/operationstore", "internal/reconciliation/logview", "internal/secrets/custody",
			"internal/secrets/secretstore", "internal/workspace/contexts",
		},
		// A lifecycle capability consumes the engine's own port vocabulary and
		// the controller evidence its host was prepared with, and most also the
		// compiler that produced their input.
		"internal/controller/clients": {"internal/controller/prerequisites", "internal/desiredstate/compilation", "internal/reconciliation/lifecycle"},
		// The emulated BMC's image acquisition uses the host Machine's egress
		// exactly as a managed service's does; the arm projects its Machines
		// into the capacity budget's allocations.
		"internal/substrate/libvirt": append(capabilityDependencies(), "internal/infrastructureservices/managedservice", "internal/substrate/capacity", "internal/substrate/registeredpower"),
		// Destroy records the retained VM home through the lifecycle attempt log.
		"internal/substrate/vsphere":         {"internal/reconciliation/lifecycle", "internal/reconciliation/operationstore", "internal/substrate/registeredpower"},
		"internal/substrate/baremetal":       {"internal/reconciliation/lifecycle", "internal/substrate/registeredpower"},
		"internal/substrate/kubevirt":        append(capabilityDependencies(), "internal/substrate/registeredpower"),
		"internal/substrate/registeredpower": {"internal/reconciliation/lifecycle"},
		// Storage derives its DVD package endpoint through ArtifactServer's
		// published selection/path rules rather than reconstructing publication,
		// and resolves images through the frozen controller egress that controller
		// setup publishes.
		"internal/storage/ceph": {"internal/desiredstate/compilation", "internal/reconciliation/lifecycle", "internal/infrastructureservices/artifactserver", "internal/controller/prerequisites"},
		// Installation publishes through ArtifactServer's selection and path rules,
		// and projects the bytes its publications write into the capacity budget.
		"internal/managedos/installation": append(capabilityDependencies(), "internal/infrastructureservices/artifactserver", "internal/substrate/capacity"),
		// The host firewall, physical erase and disk discovery plan from the installation requests
		// this package derives and decode its frozen request, so each consumes installation; disk
		// discovery also refuses what physical erase owns.
		// A provided update pinned to a hosted DVD lends that tree to its host
		// through ArtifactServer's published selection and endpoint rules, as
		// Ceph's package sources do.
		"internal/managedos/providedupdate":              {"internal/reconciliation/lifecycle", "internal/infrastructureservices/artifactserver", "internal/managedos/providedledger"},
		"internal/managedos/providedledger":              {"internal/reconciliation/lifecycle"},
		"internal/managedos/providedhostname":            {"internal/reconciliation/lifecycle", "internal/managedos/providedledger"},
		"internal/managedos/providedregistration":        {"internal/reconciliation/lifecycle", "internal/managedos/providedledger"},
		"internal/managedos/providedtime":                {"internal/reconciliation/lifecycle", "internal/managedos/providedledger"},
		"internal/managedos/hostfirewall":                {"internal/reconciliation/lifecycle", "internal/managedos/installation", "internal/managedos/providedledger"},
		"internal/managedos/hostselinux":                 {"internal/reconciliation/lifecycle"},
		"internal/managedos/physicalerase":               {"internal/reconciliation/lifecycle", "internal/managedos/installation"},
		"internal/managedos/diskdiscovery":               {"internal/reconciliation/lifecycle", "internal/managedos/installation", "internal/managedos/physicalerase"},
		"internal/managedos/installfixtures":             {"internal/desiredstate/compilation", "internal/reconciliation/lifecycle"},
		"internal/managedos/installationtest":            {"internal/managedos/installation", "internal/managedos/installfixtures", "internal/reconciliation/lifecycle"},
		"internal/containercluster/agentinstall":         append(capabilityDependencies(), "internal/infrastructureservices/artifactserver", "internal/infrastructureservices/managedservice"),
		"internal/infrastructureservices/artifactserver": append(capabilityDependencies(), "internal/infrastructureservices/managedservice"),
		"internal/infrastructureservices/managedservice": {"internal/desiredstate/compilation", "internal/reconciliation/lifecycle"},
		"internal/infrastructureservices/mirrorfill":     {"internal/reconciliation/lifecycle", "internal/infrastructureservices/artifactserver", "internal/infrastructureservices/managedservice"},
		"internal/machine/access":                        {"internal/desiredstate/compilation", "internal/reconciliation/lifecycle"},
		// A power batch states its own journal admission in the store's terms.
		"internal/machine/power":            {"internal/desiredstate/compilation", "internal/reconciliation/lifecycle", "internal/reconciliation/operationstore", "internal/substrate/registeredpower"},
		"internal/machine/inventory":        {"internal/desiredstate/compilation"},
		"internal/machine/hardware":         {"internal/reconciliation/lifecycle"},
		"internal/machine/account":          {"internal/reconciliation/lifecycle"},
		"internal/trust/enrollment":         {"internal/desiredstate/compilation"},
		"internal/managedos/media":          {},
		"internal/controller/prerequisites": {"internal/desiredstate/compilation"},
		"internal/controller/firewall":      {},
		"internal/secrets/custody":          {"internal/desiredstate/compilation", "internal/secrets/secretstore"},
		"internal/secrets/encryption":       {"internal/secrets/secretstore"},
		"internal/secrets/secretstore":      {},
		"internal/workspace/contexts":       {"internal/desiredstate/compilation", "internal/secrets/secretstore"},
		"internal/desiredstate/compilation": {},
		// The guard implements a Workspace-owned interface, so it consumes that
		// package's vocabulary and nothing else.
		"internal/reconciliation/contextguard": {"internal/workspace/contexts"},
		// Each port's contract suite exercises that port and consumes nothing
		// else; the workspace's also reads the operation areas and the
		// controller evidence its views carry and the secret context a
		// transaction lends.
		"internal/reconciliation/operationstore/areacontract": {"internal/reconciliation/operationstore"},
		"internal/secrets/secretstore/areacontract":           {"internal/secrets/secretstore"},
		"internal/managedos/media/storecontract":              {"internal/managedos/media"},
		"internal/reconciliation/lifecycle/workspacecontract": {
			"internal/controller/prerequisites", "internal/reconciliation/lifecycle", "internal/reconciliation/operationstore",
			"internal/secrets/secretstore",
		},
		// The listing reads the catalog through each owner's published selection:
		// the controller's client request, the cluster and storage kinds' image and
		// package choices, the managed services' compiled images, the emulated
		// BMC's image and the mirror fill sets' value types.
		"internal/acquisition/listing": {
			"internal/containercluster/agentinstall", "internal/controller/clients", "internal/infrastructureservices/artifactserver",
			"internal/infrastructureservices/dnsserver", "internal/infrastructureservices/managedservice", "internal/infrastructureservices/mirrorfill",
			"internal/infrastructureservices/ntpserver", "internal/infrastructureservices/proxy", "internal/infrastructureservices/registry",
			"internal/storage/ceph", "internal/substrate/libvirt",
		},
		// Each named service is one managed-service definition and consumes only
		// the package whose capability runs it.
		"internal/infrastructureservices/dnsserver": {"internal/infrastructureservices/managedservice"},
		"internal/infrastructureservices/ntpserver": {"internal/infrastructureservices/managedservice"},
		"internal/infrastructureservices/proxy":     {"internal/infrastructureservices/managedservice"},
		// The registry also proves its serving certificate with the artifact
		// server's own validation, so both HTTPS services refuse alike.
		"internal/infrastructureservices/registry": {"internal/infrastructureservices/managedservice", "internal/infrastructureservices/artifactserver"},
		// Each family's preflight shares the capacity port's report, graph,
		// ownership and projector types, never the other family's preflight.
		"internal/containercluster/preflight": {"internal/substrate/capacity"},
		"internal/storage/preflight":          {"internal/substrate/capacity"},
		// Cluster preflight is the union of the container and storage checks.
		"internal/environment/clusterpreflight": {"internal/containercluster/preflight", "internal/storage/preflight", "internal/substrate/capacity"},
		// Infrastructure and whole-environment preflight add the controller's
		// checks to the cluster union and share its merge rules.
		"internal/environment/preflight": {"internal/controller/prerequisites", "internal/environment/clusterpreflight", "internal/substrate/capacity"},
		// Rendering compiles the effective state it writes.
		"internal/nativeartifacts/rendering": {"internal/desiredstate/compilation"},
		// Cluster access resolves a name in the compiled graph before it reads
		// the custody the install block filled.
		"internal/containercluster/access": {"internal/desiredstate/compilation"},
	}
}

func capabilityDependencies() []string {
	return []string{
		"internal/desiredstate/compilation", "internal/reconciliation/lifecycle",
	}
}

func permitsDependency(consumer, provider packageRole) bool {
	switch consumer {
	case domainRole:
		return provider == domainRole || provider == technicalRole
	case applicationRole:
		return provider == domainRole || provider == applicationRole || provider == technicalRole
	case cliRole:
		return provider != adapterRole && provider != compositionRole && provider != embeddedRole
	case embeddedRole:
		return provider == technicalRole
	case technicalRole:
		return provider == technicalRole
	case adapterRole:
		return provider != cliRole && provider != compositionRole && provider != adapterRole
	case compositionRole:
		return true
	default:
		return false
	}
}

// ownKernel is the one adapter-to-adapter edge: an adapter imports the kernel
// it keeps beneath its own path, which no other adapter may import.
func ownKernel(consumerPath, providerPath string, consumer, provider packageRole) bool {
	return consumer == adapterRole && provider == adapterRole && strings.HasPrefix(providerPath, consumerPath+"/")
}

type sourceFile struct {
	path    string
	owner   string
	syntax  *ast.File
	fileSet *token.FileSet
	imports []packageImport
}

type packageImport struct {
	alias string
	path  string
}

// parsedProductionSources lists and parses the production source once per
// process: the tree does not change while the suite runs, and every check
// reads the same files. The checks only read the syntax trees they share.
var parsedProductionSources = sync.OnceValues(loadProductionSources)

func productionSources(t *testing.T) []sourceFile {
	t.Helper()
	sources, err := parsedProductionSources()
	if err != nil {
		t.Fatal(err)
	}
	return slices.Clone(sources)
}

func loadProductionSources() ([]sourceFile, error) {
	var sources []sourceFile
	root := filepath.Join("..", "..")
	fileSet := token.NewFileSet()
	for _, directory := range []string{"api", "internal", "ansible", filepath.Join("cmd", "bootwright")} {
		err := walkSource(root, directory, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			syntax, err := parser.ParseFile(fileSet, path, nil, 0)
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			source := sourceFile{path: filepath.ToSlash(relative), owner: filepath.ToSlash(filepath.Dir(relative)), syntax: syntax, fileSet: fileSet}
			for _, imp := range syntax.Imports {
				name, err := strconv.Unquote(imp.Path.Value)
				if err != nil {
					return err
				}
				alias := filepath.Base(name)
				if imp.Name != nil {
					alias = imp.Name.Name
				}
				source.imports = append(source.imports, packageImport{alias: alias, path: name})
			}
			sources = append(sources, source)
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return sources, nil
}

func TestPackageDependencyDirection(t *testing.T) {
	for _, violation := range dependencyViolations(productionSources(t), packageRoles(), applicationDependencies()) {
		t.Error(violation)
	}
}

// dependencyViolations reports each import the role matrix or the declared
// application dependencies refuse, and each role or dependency entry no
// source needs.
func dependencyViolations(sources []sourceFile, roles map[string]packageRole, dependencies map[string][]string) []string {
	var violations []string
	owners, consumed := map[string]bool{}, map[string]bool{}
	for _, source := range sources {
		owners[source.owner] = true
		consumer, ok := roles[source.owner]
		if !ok {
			violations = append(violations, fmt.Sprintf("%s has no declared package role", source.owner))
			continue
		}
		for _, imported := range source.imports {
			providerPath, local := strings.CutPrefix(imported.path, "github.com/crmarques/bootwright/")
			if !local {
				continue
			}
			provider, ok := roles[providerPath]
			if !ok {
				violations = append(violations, fmt.Sprintf("%s imports unclassified package %s", source.path, providerPath))
				continue
			}
			if !permitsDependency(consumer, provider) && !ownKernel(source.owner, providerPath, consumer, provider) {
				violations = append(violations, fmt.Sprintf("%s (%s) depends on %s (%s)", source.path, consumer, providerPath, provider))
				continue
			}
			if consumer == applicationRole && provider == applicationRole && source.owner != providerPath {
				allowed, declared := dependencies[source.owner]
				if !declared {
					violations = append(violations, fmt.Sprintf("%s consumes another application package but declares no dependency set", source.owner))
					continue
				}
				if !slices.Contains(allowed, providerPath) {
					violations = append(violations, fmt.Sprintf("%s consumes %s without declaring why in applicationDependencies", source.path, providerPath))
				}
				consumed[source.owner+" "+providerPath] = true
			}
		}
	}
	for _, owner := range sortedKeys(roles) {
		if !owners[owner] {
			violations = append(violations, fmt.Sprintf("packageRoles classifies %s, which has no production source; remove it", owner))
		}
	}
	for _, consumer := range sortedKeys(dependencies) {
		if roles[consumer] != applicationRole || !owners[consumer] {
			violations = append(violations, fmt.Sprintf("applicationDependencies declares %s, which is not an application package with production source; remove it", consumer))
			continue
		}
		for _, provider := range dependencies[consumer] {
			if !consumed[consumer+" "+provider] {
				violations = append(violations, fmt.Sprintf("applicationDependencies lets %s consume %s, which it no longer imports; remove the edge", consumer, provider))
			}
		}
	}
	return violations
}

// TestDependencyDirectionRefusesWhatItGuards proves the dependency rule on a
// planted module: one forbidden edge of every role, an undeclared and an
// unlisted application dependency, an unclassified package on each side, and
// a stale role, consumer and edge. The permitted edges beside them, the
// composition root's among them, pass.
func TestDependencyDirectionRefusesWhatItGuards(t *testing.T) {
	const module = "github.com/crmarques/bootwright/"
	roles := map[string]packageRole{
		"internal/domain": domainRole, "internal/stale": domainRole, "internal/application": applicationRole,
		"internal/other": applicationRole, "internal/third": applicationRole, "internal/adapter": adapterRole,
		"internal/adapter2": adapterRole, "internal/cli": cliRole, "internal/technical": technicalRole,
		"internal/adapter/kernel": adapterRole, "ansible": embeddedRole, "cmd/bootwright": compositionRole,
	}
	imports := map[string][]string{
		"internal/domain":         {"internal/technical", "internal/application"},
		"internal/application":    {"internal/domain", "internal/other", "internal/third", "internal/adapter"},
		"internal/other":          {"internal/application"},
		"internal/third":          {"internal/technical"},
		"internal/adapter":        {"internal/domain", "internal/application", "internal/adapter2", "internal/adapter/kernel"},
		"internal/adapter/kernel": {"internal/technical"},
		"internal/adapter2":       {"internal/cli", "internal/adapter/kernel"},
		"internal/cli":            {"internal/application", "internal/adapter"},
		"internal/technical":      {"internal/domain", "internal/unknown"},
		"ansible":                 {"internal/domain"},
		"cmd/bootwright":          {"internal/adapter", "internal/cli", "ansible"},
		"internal/unclassified":   {"internal/domain"},
	}
	var sources []sourceFile
	for _, owner := range sortedKeys(imports) {
		content := "package " + path.Base(owner) + "\nimport (\n"
		for _, provider := range imports[owner] {
			content += "\t_ " + strconv.Quote(module+provider) + "\n"
		}
		sources = append(sources, compositionSource(t, owner, content+")\n"))
	}
	dependencies := map[string][]string{
		"internal/application": {"internal/other", "internal/gone"},
		"internal/domain":      {},
	}
	got := dependencyViolations(sources, roles, dependencies)
	slices.Sort(got)
	want := []string{
		"ansible/fixture.go (embedded assets) depends on internal/domain (domain)",
		"internal/adapter/fixture.go (adapter) depends on internal/adapter2 (adapter)",
		"internal/adapter2/fixture.go (adapter) depends on internal/adapter/kernel (adapter)",
		"internal/adapter2/fixture.go (adapter) depends on internal/cli (CLI)",
		"internal/application/fixture.go (application) depends on internal/adapter (adapter)",
		"internal/application/fixture.go consumes internal/third without declaring why in applicationDependencies",
		"internal/cli/fixture.go (CLI) depends on internal/adapter (adapter)",
		"internal/domain/fixture.go (domain) depends on internal/application (application)",
		"internal/other consumes another application package but declares no dependency set",
		"internal/technical/fixture.go (technical) depends on internal/domain (domain)",
		"internal/technical/fixture.go imports unclassified package internal/unknown",
		"internal/unclassified has no declared package role",
		"applicationDependencies declares internal/domain, which is not an application package with production source; remove it",
		"applicationDependencies lets internal/application consume internal/gone, which it no longer imports; remove the edge",
		"packageRoles classifies internal/stale, which has no production source; remove it",
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("violations:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// A package no production package imports, other than the executable, is one
// only tests import: a port's contract suite or a shared double. No
// dependency rule shows where one lives, so the Port test support row of the
// specs/architecture.md package table names each, and names nothing else.
func TestDocsPackageTableNamesEveryTestOnlyPackage(t *testing.T) {
	unwired := unwiredPackages()
	data, err := os.ReadFile(filepath.Join("..", "..", "specs", "architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, table, found := strings.Cut(string(data), "\n| Kind | Path | Owns | Role |\n")
	table, _, _ = strings.Cut(table, "\n\n")
	var cells []string
	for _, line := range strings.Split(table, "\n") {
		if strings.HasPrefix(line, "| Port test support | ") {
			cells = strings.Split(line, " | ")
		}
	}
	if !found || len(cells) < 2 {
		t.Fatal("the specs/architecture.md package table has no Port test support row")
	}
	named := map[string]bool{}
	for index, part := range strings.Split(cells[1], "`") {
		if index%2 == 1 {
			named["internal/"+part] = true
		}
	}
	owners, imported := map[string]bool{}, map[string]bool{}
	for _, source := range productionSources(t) {
		owners[source.owner] = true
		for _, dependency := range source.imports {
			provider := strings.TrimPrefix(dependency.path, modulePath)
			if !named[source.owner] || !named[provider] {
				imported[provider] = true
			}
		}
	}
	for _, owner := range sortedKeys(owners) {
		if owner != "cmd/bootwright" && !imported[owner] && !named[owner] && !slices.Contains(unwired, owner) {
			t.Errorf("only tests import %s, which the Port test support row of the specs/architecture.md package table does not name", owner)
		}
	}
	for _, name := range unwired {
		if !owners[name] || imported[name] {
			t.Errorf("unwiredPackages lists %s, which is no package only tests import; remove it", name)
		}
	}
	for _, name := range sortedKeys(named) {
		if !owners[name] || imported[name] {
			t.Errorf("the Port test support row of the specs/architecture.md package table names %s, which is no package only tests import", name)
		}
	}
}

// Every technical package is one the dependency rules treat apart from the
// templated rows of the specs/architecture.md package table, so the table
// names each by its path.
func TestDocsPackageTableNamesEveryTechnicalPackage(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "specs", "architecture.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, table, found := strings.Cut(string(data), "\n| Kind | Path | Owns | Role |\n")
	table, _, _ = strings.Cut(table, "\n\n")
	if !found {
		t.Fatal("the specs/architecture.md package table is missing")
	}
	named := map[string]bool{}
	for index, part := range strings.Split(table, "`") {
		if index%2 == 1 {
			named[part] = true
		}
	}
	for path, role := range packageRoles() {
		if role == technicalRole && !named[path] && !named[strings.TrimPrefix(path, "internal/")] {
			t.Errorf("the specs/architecture.md package table does not name the technical package %s", path)
		}
	}
}

// unwiredPackages are packages a slice lands before the one that imports them;
// each leaves this list in the change that wires it.
func unwiredPackages() []string { return []string{} }

func TestAdmissionEffectBoundary(t *testing.T) {
	grants := effectGrants()
	sources := productionSources(t)
	owners := map[string]bool{}
	for _, source := range sources {
		owners[source.owner] = true
	}
	violations, needed := effectBoundary(sources, grants)
	for _, violation := range violations {
		t.Error(violation)
	}
	for _, owner := range readOnlyAdapters() {
		if !owners[owner] {
			t.Errorf("the effect boundary restricts %s, which has no production source; remove the restriction", owner)
		}
	}
	for _, owner := range sortedKeys(grants) {
		if owner != everyPackage && !owners[owner] {
			t.Errorf("the effect boundary grants %s exceptions, but it has no production source; remove its grants", owner)
			continue
		}
		for _, capability := range grants[owner] {
			if !needed[owner+" "+capability] {
				holder := owner
				if owner == everyPackage {
					holder = "every package"
				}
				t.Errorf("the effect boundary grants %s %s, which it no longer needs; remove the grant", holder, capability)
			}
		}
	}
}

// effectBoundary reports what every source uses beyond the capabilities its
// package holds, the composition root's included, and each grant a source
// needs, keyed by its holder and capability.
func effectBoundary(sources []sourceFile, grants map[string][]string) ([]string, map[string]bool) {
	var found []string
	needed := map[string]bool{}
	for _, source := range sources {
		held := append(slices.Clone(grants[everyPackage]), grants[source.owner]...)
		violations := effectViolations(source, held)
		found = append(found, violations...)
		for index, capability := range held {
			revoked := slices.Delete(slices.Clone(held), index, index+1)
			for _, violation := range effectViolations(source, revoked) {
				if !slices.Contains(violations, violation) {
					owner := source.owner
					if index < len(grants[everyPackage]) {
						owner = everyPackage
					}
					needed[owner+" "+capability] = true
				}
			}
		}
	}
	return found, needed
}

// TestTheEffectBoundaryHoldsTheCompositionRoot proves the composition root is
// held to its own grants like every package: privilege.Begin is the one signal
// subscription, so a subscription of its own is refused.
func TestTheEffectBoundaryHoldsTheCompositionRoot(t *testing.T) {
	source := compositionSource(t, "cmd/bootwright", "package main\nimport \"os/signal\"\nvar _ = signal.Notify\n")
	got, _ := effectBoundary([]sourceFile{source}, effectGrants())
	want := []string{"cmd/bootwright/fixture.go imports unauthorized effect capability os/signal"}
	if !slices.Equal(got, want) {
		t.Fatalf("violations:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// everyPackage holds the exceptions every production package has: parsing an
// address or a MAC address reaches no network.
const everyPackage = ""

// readOnlyInput holds syscall only to read the operator's input: it never
// opens a file for writing or mutates one.
const readOnlyInput = "internal/desiredstate/inputfs"

// invokerFiles holds syscall only to open operator-named paths under the
// invoking account and pass their descriptors on; like the input adapter, it
// never opens a file for writing or mutates one.
const invokerFiles = "internal/workspace/invokerfs"

// nativeFiles is the descriptor-relative file kit; a read-only adapter may
// open and read through it but names none of its mutating members.
const nativeFiles = "internal/nativefs"

// readOnlyAdapters are the packages the input-mutation clause holds.
func readOnlyAdapters() []string {
	return []string{readOnlyInput, invokerFiles, "internal/storage/preflightlocal"}
}

// effectGrants is every exception to the effect boundary, keyed by the package
// that holds it. A capability is an import path, which grants the whole
// package, or an import path and one member, such as net.IP, which grants
// that member alone. Each one fails once its package no longer needs it, so a
// package lists exactly the capabilities it uses.
func effectGrants() map[string][]string {
	return map[string][]string{
		everyPackage:           {"net.ParseMAC", "net/netip", "net/url"},
		"internal/nativeexec":  {"io", "os", "os/exec", "syscall"},
		"internal/nativefs":    {"crypto/rand", "golang.org/x/sys/unix", "io", "os", "syscall"},
		"internal/acquisition": {"net/http", "net.Conn", "net.DefaultResolver", "net.DNSError", "net.JoinHostPort", "net.SplitHostPort"},
		// Listener hostnames resolve in the native inspector, under its deadline;
		// this grants the resolver member, not arbitrary networking.
		"internal/controller/firewalllocal": {"net.Interfaces", "net.DefaultResolver"},
		"internal/cli":                      {"fmt.Fprintf", "fmt.Fprintln", "github.com/spf13/cobra", "github.com/spf13/pflag", "io"},
		// The input adapter reads through the handles it holds and names no
		// other os member.
		readOnlyInput:                      {"os.File", "syscall"},
		"internal/desiredstate/yamlstream": {"io"},
		// The context store reads a held directory's birth time or inode
		// generation, which tell a recreated context from the one it replaced.
		"internal/workspace/contextfs": {"crypto/rand", "golang.org/x/sys/unix.AT_EMPTY_PATH",
			"golang.org/x/sys/unix.IoctlGetInt", "golang.org/x/sys/unix.STATX_BTIME", "golang.org/x/sys/unix.Statx", "golang.org/x/sys/unix.Statx_t",
			"io", "os", "syscall"},
		"internal/workspace/contextfs/kernel":   {"io", "os", "syscall"},
		"internal/workspace/selectionfs":        {"crypto/rand", "io", "os", "syscall"},
		"internal/workspace/contexts":           {"io"},
		"internal/secrets/material":             {"crypto/rand", "io", "net.IP", "os", "syscall"},
		"internal/secrets/localkeyring":         {"crypto/rand", "io"},
		"internal/machine/account":              {"io"},
		"internal/reconciliation/ansiblerunner": {"io", "os", "os/exec", "syscall"},
		// The engine names a host fault an untyped failure carries by its errno
		// alone; these are constants and the errno type, no effect.
		"internal/reconciliation/lifecycle": {"syscall.Errno", "syscall.ENOSPC", "syscall.EDQUOT", "syscall.EFBIG",
			"syscall.EROFS", "syscall.EACCES", "syscall.EPERM", "syscall.EIO"},
		"internal/adapterprotocol":      {"golang.org/x/sys/unix", "io", "os", "os/exec", "syscall"},
		"internal/controller/privilege": {"io", "os", "os/exec", "os/signal", "syscall"},
		"internal/controller/hostlinux": {"golang.org/x/sys/unix", "io", "os"},
		"internal/storage/preflightlocal": {
			"golang.org/x/sys/unix.CPUSet", "golang.org/x/sys/unix.Fstat", "golang.org/x/sys/unix.Fstatfs",
			"golang.org/x/sys/unix.O_NONBLOCK", "golang.org/x/sys/unix.O_PATH", "golang.org/x/sys/unix.O_RDONLY",
			"golang.org/x/sys/unix.SchedGetaffinity", "golang.org/x/sys/unix.S_IFLNK", "golang.org/x/sys/unix.S_IFMT", "golang.org/x/sys/unix.S_IFREG",
			"golang.org/x/sys/unix.Statfs_t", "golang.org/x/sys/unix.Stat_t", "io", "os.File", "os.IsNotExist",
		},
		"internal/controller/bundlelocal":  {"io", "net.Dialer", "net/http", "os"},
		"internal/controller/ansiblelocal": {"io", "os", "os/exec", "syscall"},
		"internal/controller/hostdnf":      {"io", "syscall"},
		"internal/controller/hostowned":    {"io", "os"},
		"internal/controller/venvlocal":    {"io", "os", "syscall"},
		"internal/controller/stagelocal":   {"golang.org/x/sys/unix", "io", "os", "syscall"},
		// The SSH session adapter runs the one pinned client as a child and
		// hands it the operator's streams and its material descriptors. An
		// offered key arrives as a descriptor from the invoking account's
		// opener, proved on that descriptor and copied, never opened here.
		"internal/machine/sshlocal":  {"io", "os", "syscall"},
		"internal/machine/disklocal": {"io", "os", "golang.org/x/sys/unix"},
		// Machine access names those streams to hand them on; it opens nothing.
		"internal/machine/access": {"io"},
		// A session policy decoder compares its second decode with io.EOF.
		"internal/machine/sessionpolicy": {"io"},
		// The invoking account's opener opens only through the descriptors it
		// issues, names no other os member, and starts at most one helper,
		// this running binary under that account, whose descriptors it passes
		// on.
		invokerFiles: {"os.ErrClosed", "os.File", "os.Geteuid", "os.NewFile", "syscall"},
		// Media acquisition receives an operator-named file as a descriptor
		// from the invoking account's opener and opens no path itself, or
		// downloads from one authorized endpoint; it runs no process and holds
		// no state.
		"internal/managedos/medialocal":      {"net.DNSError", "net.Dialer", "net/http", "os"},
		"internal/containercluster/vipprobe": {"net.HardwareAddr"},
		// TCP dials and kernel route/neighbour lookups have independent deadlines.
		"internal/containercluster/vipprobelocal": {
			"net.Conn", "net.Dialer", "net.HardwareAddr", "net.TCPAddr", "golang.org/x/sys/unix",
			"syscall.ECONNREFUSED", "syscall.ECONNRESET", "syscall.EHOSTUNREACH", "syscall.ENETUNREACH",
			"syscall.ENOENT", "syscall.ESRCH", "syscall.Conn", "syscall.Errno", "syscall.ParseNetlinkMessage",
		},
		// The composition root is the process boundary: it reads the process's
		// arguments, environment and terminal and lists completion's paths. It
		// only binds entropy and the media proxy selector, and holds no
		// os/signal, since privilege.Begin is the one signal subscription.
		// The render adapter publishes one file into the output directory the
		// operator names, through a held handle on that directory and a
		// temporary file beside it, and replaces only a regular file. It
		// writes a comparison tree through directory descriptors opened
		// without following a link, and removes only the entries it made.
		"internal/nativeartifacts/renderlocal":     {"golang.org/x/sys/unix", "os"},
		"internal/nativeartifacts/comparisonlocal": {"io", "os", "os/exec", "syscall"},
		"cmd/bootwright":                           {"crypto/rand.Read", "io", modulePath + "internal/cli", "net/http.Request", "os", "syscall", "unsafe"},
	}
}

// effectViolations reports the effect capabilities one file uses beyond the
// capabilities its package holds.
func effectViolations(source sourceFile, held []string) []string {
	holds := func(capability string) bool { return slices.Contains(held, capability) }
	// A package holding members of an import may import it and name only them.
	holdsMembers := func(path string) bool {
		return slices.ContainsFunc(held, func(capability string) bool { return strings.HasPrefix(capability, path+".") })
	}
	var violations []string
	paths := map[string]string{}
	for _, imported := range source.imports {
		name := imported.path
		paths[imported.alias] = name
		if strings.HasPrefix(name, "math/rand") || effectImport(name) && !holds(name) && !holdsMembers(name) {
			violations = append(violations, fmt.Sprintf("%s imports unauthorized effect capability %s", source.path, name))
		}
		if (strings.Contains(name, "/internal/cli") || strings.HasPrefix(name, "github.com/spf13/") || name == "io") && !holds(name) {
			violations = append(violations, fmt.Sprintf("%s depends on presentation or unrestricted I/O %s", source.path, name))
		}
	}
	ast.Inspect(source.syntax, func(node ast.Node) bool {
		selector, ok := node.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		qualifier, ok := selector.X.(*ast.Ident)
		if !ok || qualifier.Obj != nil {
			return true
		}
		name, imported := paths[qualifier.Name]
		if !imported {
			return true
		}
		member := selector.Sel.Name
		if slices.Contains(readOnlyAdapters(), source.owner) && mutatingMember(name, member) {
			violations = append(violations, fmt.Sprintf("%s grants input mutation through %s.%s", source.path, path.Base(name), member))
		}
		if holds(name) || holds(name+"."+member) {
			return true
		}
		switch {
		case name == "net":
			violations = append(violations, fmt.Sprintf("%s accesses networking through net.%s", source.path, member))
		case name == "fmt" && (strings.HasPrefix(member, "Print") || strings.HasPrefix(member, "Fprint") || strings.HasPrefix(member, "Scan") || strings.HasPrefix(member, "Fscan")):
			violations = append(violations, fmt.Sprintf("%s performs presentation outside the CLI through fmt.%s", source.path, member))
		case effectImport(name) && holdsMembers(name):
			violations = append(violations, fmt.Sprintf("%s names %s.%s beyond the members its package holds", source.path, name, member))
		}
		return true
	})
	return violations
}

// mutatingMember reports whether member of the kernel interface name opens a
// file for writing or mutates one.
func mutatingMember(name, member string) bool {
	switch name {
	case "syscall":
		return slices.Contains([]string{"O_WRONLY", "O_RDWR", "O_CREAT", "O_TRUNC", "Write", "Unlink", "Rename"}, member)
	case "golang.org/x/sys/unix":
		return slices.Contains([]string{"O_WRONLY", "O_RDWR", "O_CREAT", "O_TRUNC", "Write", "Unlink", "Unlinkat", "Rename", "Renameat"}, member)
	case modulePath + nativeFiles:
		return slices.Contains([]string{"Publish", "RemoveTree", "RenameNoReplace", "Unlink", "Symlink"}, member)
	}
	return false
}

// effectImport reports whether importing name reaches the filesystem, a
// process, the network, the kernel, randomness or unchecked memory.
func effectImport(name string) bool {
	return strings.HasPrefix(name, "os/") || strings.HasPrefix(name, "net/") || strings.HasPrefix(name, "golang.org/x/sys") || name == "os" || name == "syscall" || name == "crypto/rand" || name == "unsafe"
}

// TestEveryEffectClauseRefusesWhatItGuards proves each clause of
// effectViolations by a fixture it refuses: (a) math/rand, (b) an effect
// import, (c) a presentation or unrestricted I/O import, (d) mutation by a
// read-only adapter through syscall or golang.org/x/sys/unix, (e) networking,
// (f) presentation outside the CLI and (g) a member beyond those held. A
// whole-import grant exempts its import under (b) or (c) and every member; a member grant exempts only that member under (e), (f) or (g)
// and admits its import under (b), never (c). Nothing exempts (a) or (d).
func TestEveryEffectClauseRefusesWhatItGuards(t *testing.T) {
	const (
		fixture        = "internal/fixture"
		preflightLocal = "internal/storage/preflightlocal"
		cli            = "github.com/crmarques/bootwright/internal/cli"
		random         = "package fixture\nimport (\n\t\"math/rand\"\n\trandv2 \"math/rand/v2\"\n)\nvar _, _ = rand.Intn, randv2.IntN\n"
		effects        = "package fixture\nimport (\n\t_ \"crypto/rand\"\n\t_ \"golang.org/x/sys/unix\"\n\t_ \"net/http\"\n\t_ \"os\"\n\t_ \"os/exec\"\n\t_ \"syscall\"\n\t_ \"unsafe\"\n)\n"
		oneEffect      = "package fixture\nimport (\n\t\"os\"\n\t\"os/exec\"\n)\nvar _, _ = os.Getpid, exec.Command\n"
		presentation   = "package fixture\nimport (\n\t_ \"io\"\n\t_ \"github.com/spf13/cobra\"\n\t_ \"" + cli + "\"\n)\n"
		mutation       = "package inputfs\nimport \"syscall\"\nvar _ = []any{syscall.O_RDONLY, syscall.O_WRONLY, syscall.O_RDWR, syscall.O_CREAT, syscall.O_TRUNC, syscall.Write, syscall.Unlink, syscall.Rename}\n"
		unixMutation   = "package preflightlocal\nimport \"golang.org/x/sys/unix\"\nvar _ = []any{unix.O_RDONLY, unix.O_WRONLY, unix.O_RDWR, unix.O_CREAT, unix.O_TRUNC, unix.Write, unix.Unlink, unix.Unlinkat, unix.Rename, unix.Renameat}\n"
		kitMutation    = "package preflightlocal\nimport \"github.com/crmarques/bootwright/internal/nativefs\"\nvar _ = []any{nativefs.OpenNoFollow, nativefs.Publish, nativefs.RemoveTree, nativefs.RenameNoReplace, nativefs.Unlink, nativefs.Symlink}\n"
		storageWrite   = "package preflightlocal\nimport \"os\"\nvar _ = []any{os.IsNotExist, os.WriteFile}\n"
		networking     = "package fixture\nimport \"net\"\nvar _ = []any{net.Dial, net.ParseIP}\n"
		printing       = "package fixture\nimport \"fmt\"\nvar _ = []any{fmt.Println, fmt.Fprintln, fmt.Scanln, fmt.Fscanf, fmt.Sprintf, fmt.Sscan, fmt.Errorf}\n"
		members        = "package fixture\nimport \"os\"\nvar _ = []any{os.Getpid, os.Remove}\n"
	)
	source := fixture + "/fixture.go"
	mutating := []string{"O_WRONLY", "O_RDWR", "O_CREAT", "O_TRUNC", "Write", "Unlink", "Rename"}
	var mutationGrants []string
	for _, member := range mutating {
		mutationGrants = append(mutationGrants, "syscall."+member)
	}
	mutations := func(owner string) []string {
		var found []string
		for _, member := range mutating {
			found = append(found, owner+"/fixture.go grants input mutation through syscall."+member)
		}
		return found
	}
	unixMutating := []string{"O_WRONLY", "O_RDWR", "O_CREAT", "O_TRUNC", "Write", "Unlink", "Unlinkat", "Rename", "Renameat"}
	var unixGrants, unixFound []string
	for _, member := range unixMutating {
		unixGrants = append(unixGrants, "golang.org/x/sys/unix."+member)
		unixFound = append(unixFound, preflightLocal+"/fixture.go grants input mutation through unix."+member)
	}
	var kitFound []string
	for _, member := range []string{"Publish", "RemoveTree", "RenameNoReplace", "Unlink", "Symlink"} {
		kitFound = append(kitFound, preflightLocal+"/fixture.go grants input mutation through nativefs."+member)
	}
	unauthorized := func(path string, imports ...string) []string {
		var found []string
		for _, name := range imports {
			found = append(found, path+" imports unauthorized effect capability "+name)
		}
		return found
	}
	presentationImports := []string{
		source + " depends on presentation or unrestricted I/O io",
		source + " depends on presentation or unrestricted I/O github.com/spf13/cobra",
		source + " depends on presentation or unrestricted I/O " + cli,
	}
	printed := func(names ...string) []string {
		var found []string
		for _, name := range names {
			found = append(found, source+" performs presentation outside the CLI through fmt."+name)
		}
		return found
	}
	for _, row := range []struct {
		name, owner, source string
		held                []string
		want                []string
	}{
		{"(a) math/rand", fixture, random, nil, unauthorized(source, "math/rand", "math/rand/v2")},
		{"(a) exempt by no grant", fixture, random, []string{"math/rand", "math/rand.Intn", "math/rand/v2", "math/rand/v2.IntN"}, unauthorized(source, "math/rand", "math/rand/v2")},
		{"(b) an effect import", fixture, effects, nil, unauthorized(source, "crypto/rand", "golang.org/x/sys/unix", "net/http", "os", "os/exec", "syscall", "unsafe")},
		{"(b) exempt by its whole import", fixture, effects, []string{"crypto/rand", "golang.org/x/sys/unix", "net/http", "os", "os/exec", "syscall", "unsafe"}, nil},
		{"(b) exempt by a member of that import alone", fixture, oneEffect, []string{"os.Getpid"}, unauthorized(source, "os/exec")},
		{"(c) presentation or unrestricted I/O", fixture, presentation, nil, presentationImports},
		{"(c) exempt by its whole import", fixture, presentation, []string{"io", "github.com/spf13/cobra", cli}, nil},
		{"(c) exempt by no member", fixture, presentation, []string{"io.Reader", "github.com/spf13/cobra.Command", cli + ".Output"}, presentationImports},
		{"(d) input mutation", readOnlyInput, mutation, append([]string{"syscall"}, mutationGrants...), mutations(readOnlyInput)},
		{"(d) mutation by the invoking account's opener", invokerFiles, mutation, append([]string{"syscall"}, mutationGrants...), mutations(invokerFiles)},
		{"(d) mutation through golang.org/x/sys/unix by the storage preflight", preflightLocal, unixMutation, append([]string{"golang.org/x/sys/unix.O_RDONLY"}, unixGrants...), unixFound},
		{"(d) mutation through the file kit by the storage preflight", preflightLocal, kitMutation, nil, kitFound},
		{"(d) guards the read-only adapters alone", fixture, mutation, []string{"syscall"}, nil},
		{"(e) networking", fixture, networking, nil, []string{source + " accesses networking through net.Dial", source + " accesses networking through net.ParseIP"}},
		{"(e) exempt by its member alone", fixture, networking, []string{"net.ParseIP"}, []string{source + " accesses networking through net.Dial"}},
		{"(f) presentation outside the CLI", fixture, printing, nil, printed("Println", "Fprintln", "Scanln", "Fscanf")},
		{"(f) exempt by its member alone", fixture, printing, []string{"fmt.Fprintln"}, printed("Println", "Scanln", "Fscanf")},
		{"(g) a member beyond those held", fixture, members, []string{"os.Getpid"}, []string{source + " names os.Remove beyond the members its package holds"}},
		{"(g) the storage preflight names no os member beyond its own", preflightLocal, storageWrite, effectGrants()[preflightLocal], []string{preflightLocal + "/fixture.go names os.WriteFile beyond the members its package holds"}},
		{"(g) exempt by its member", fixture, members, []string{"os.Getpid", "os.Remove"}, nil},
		{"(g) exempt by its whole import", fixture, members, []string{"os"}, nil},
	} {
		t.Run(row.name, func(t *testing.T) {
			got := effectViolations(compositionSource(t, row.owner, row.source), row.held)
			slices.Sort(got)
			want := slices.Sorted(slices.Values(row.want))
			if !slices.Equal(got, want) {
				t.Fatalf("violations:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}

func TestSecretImplementationsRemainBehindPorts(t *testing.T) {
	qualified, hashed := false, false
	neutral := map[string]bool{"internal/secrets/secretstore": false, "internal/secrets/custody": false, "internal/secrets/encryption": false}
	for _, source := range productionSources(t) {
		for _, imported := range source.imports {
			if source.owner == "internal/secrets/material" && imported.path == "golang.org/x/crypto/ssh" {
				qualified = true
			} else if source.owner == "internal/secrets/material" && imported.path == "golang.org/x/crypto/bcrypt" {
				hashed = true
			} else if source.owner == "internal/trust" && imported.path == "golang.org/x/crypto/ssh" {
				// Trust uses the qualified SSH decoder to validate complete host public keys.
			} else if strings.HasPrefix(imported.path, "golang.org/x/crypto/") {
				t.Errorf("%s imports an unqualified cryptographic dependency %s", source.path, imported.path)
			}
			concrete := strings.HasSuffix(imported.path, "/internal/secrets/localkeyring") || strings.HasSuffix(imported.path, "/internal/secrets/material")
			if concrete && source.owner != "cmd/bootwright" {
				t.Errorf("%s imports a concrete secret implementation", source.path)
			}
		}
		if _, checked := neutral[source.owner]; checked {
			neutral[source.owner] = true
			ast.Inspect(source.syntax, func(node ast.Node) bool {
				if literal, ok := node.(*ast.BasicLit); ok && literal.Kind == token.STRING {
					value, _ := strconv.Unquote(literal.Value)
					if value == "local-keyring" || value == "local-v1" || value == "local-keyfile-v1" {
						t.Errorf("%s embeds a concrete secret implementation identity", source.path)
					}
				}
				return true
			})
		}
	}
	if !qualified {
		t.Error("internal/secrets/material no longer imports golang.org/x/crypto/ssh; remove its qualification")
	}
	if !hashed {
		t.Error("internal/secrets/material no longer imports golang.org/x/crypto/bcrypt; remove its qualification")
	}
	for _, owner := range sortedKeys(neutral) {
		if !neutral[owner] {
			t.Errorf("%s has no production source; remove it from the implementation-neutral packages", owner)
		}
	}
}
