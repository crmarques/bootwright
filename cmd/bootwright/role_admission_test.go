//go:build linux && amd64

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/crmarques/bootwright/ansible"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/machine/diskselection"
	"github.com/crmarques/bootwright/internal/machine/hardware"
	"github.com/crmarques/bootwright/internal/machine/power"
	"github.com/crmarques/bootwright/internal/managedos/diskdiscovery"
	"github.com/crmarques/bootwright/internal/managedos/hostfirewall"
	"github.com/crmarques/bootwright/internal/managedos/installation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
)

const roleRoot = "collections/ansible_collections/bootwright/core/roles/"

// roleOption is one option of a role argument specification, reduced to the
// keys the collection's specifications use.
type roleOption struct {
	Type     string                `yaml:"type"`
	Required bool                  `yaml:"required"`
	Choices  []string              `yaml:"choices"`
	Elements string                `yaml:"elements"`
	Options  map[string]roleOption `yaml:"options"`
}

// installPhases is each phase a multi-play install playbook runs, in order.
var installPhases = map[string][]string{
	"containercluster/install_apply.yml":   {"apply", "node_state", "prepare_boot", "node_boot", "waits", "node_release", "after_release", "node_state", "finish"},
	"containercluster/install_observe.yml": {"observe", "node_state", "observed"},
	"containercluster/install_destroy.yml": {"destroy", "node_state", "destroy_eject", "node_eject", "destroy_release", "node_state", "destroy_finish"},
}

type rolePlay struct {
	Tasks          []map[string]any `yaml:"tasks"`
	Hosts          string           `yaml:"hosts"`
	AnyErrorsFatal bool             `yaml:"any_errors_fatal"`
	GatherFacts    bool             `yaml:"gather_facts"`
	Strategy       string           `yaml:"strategy"`
	Serial         any              `yaml:"serial"`
	Throttle       any              `yaml:"throttle"`
	PostTasks      []map[string]any `yaml:"post_tasks"`
}

// roleEntryPoint is the role and entry point the playbook bound to one
// operation imports, with the options that entry point declares. It reads
// tasks_from exactly as written, as ansible-core looks the specification up,
// so an import by file name, which ansible-core runs unvalidated, declares no
// entry point.
func roleEntryPoint(playbook string) (string, map[string]roleOption, error) {
	var plays []rolePlay
	if err := yaml.Unmarshal(ansible.Assets()[playbookRoot+playbook], &plays); err != nil || len(plays) == 0 {
		return "", nil, fmt.Errorf("%s is not one play (%v)", playbook, err)
	}
	if want, ok := installPhases[playbook]; ok {
		if len(plays) != len(want) {
			return "", nil, fmt.Errorf("%s has %d phases, want %d", playbook, len(plays), len(want))
		}
		for index, play := range plays {
			if err := installPhase(playbook, index, want[index], play); err != nil {
				return "", nil, err
			}
		}
	} else if len(plays) != 1 {
		return "", nil, fmt.Errorf("%s is not one play", playbook)
	}
	for _, task := range plays[0].Tasks {
		imported, ok := task["ansible.builtin.import_role"].(map[string]any)
		if !ok {
			continue
		}
		role := strings.TrimPrefix(fmt.Sprint(imported["name"]), "bootwright.core.")
		entry := fmt.Sprint(imported["tasks_from"])
		var document struct {
			ArgumentSpecs map[string]struct {
				Options map[string]roleOption `yaml:"options"`
			} `yaml:"argument_specs"`
		}
		if err := yaml.Unmarshal(ansible.Assets()[roleRoot+role+"/meta/argument_specs.yml"], &document); err != nil {
			return "", nil, fmt.Errorf("%s: %v", role, err)
		}
		declared, ok := document.ArgumentSpecs[entry]
		if !ok {
			return "", nil, fmt.Errorf("%s declares no entry point %s", role, entry)
		}
		return role + "/" + entry, declared.Options, nil
	}
	return "", nil, fmt.Errorf("%s imports no role", playbook)
}

// refusals lists why Ansible's argument validation would refuse value for this
// option: its type, a required option it lacks, a choice it does not admit, a
// key a dict declaring options does not declare, and each element of a list.
// Each check is at least as strict as Ansible's, which converts some values
// between types rather than refusing them.
func (o roleOption) refusals(path string, value any) []string {
	switch o.Type {
	case "raw":
		return nil
	case "dict":
		fields, ok := value.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s is %T, not a dict", path, value)}
		}
		var found []string
		for _, name := range slices.Sorted(maps.Keys(fields)) {
			if o.Options == nil {
				break
			}
			if _, declared := o.Options[name]; !declared {
				found = append(found, path+"."+name+" is not an option the role declares")
			}
		}
		for _, name := range slices.Sorted(maps.Keys(o.Options)) {
			field, present := fields[name]
			if !present {
				if o.Options[name].Required {
					found = append(found, path+"."+name+" is required and absent")
				}
				continue
			}
			found = append(found, o.Options[name].refusals(path+"."+name, field)...)
		}
		return found
	case "list":
		items, ok := value.([]any)
		if !ok {
			return []string{fmt.Sprintf("%s is %T, not a list", path, value)}
		}
		var found []string
		for index, item := range items {
			if o.Elements != "" {
				element := roleOption{Type: o.Elements, Options: o.Options}
				found = append(found, element.refusals(fmt.Sprintf("%s[%d]", path, index), item)...)
			}
		}
		return found
	case "str", "path":
		text, ok := value.(string)
		if !ok {
			return []string{fmt.Sprintf("%s is %T, not a string", path, value)}
		}
		if len(o.Choices) > 0 && !slices.Contains(o.Choices, text) {
			return []string{fmt.Sprintf("%s is %q, and the role admits only %q", path, text, o.Choices)}
		}
		return nil
	case "int":
		if number, ok := value.(json.Number); !ok {
			return []string{fmt.Sprintf("%s is %T, not an integer", path, value)}
		} else if _, err := number.Int64(); err != nil {
			return []string{fmt.Sprintf("%s is %s, not an integer", path, number)}
		}
		return nil
	case "bool":
		if _, ok := value.(bool); !ok {
			return []string{fmt.Sprintf("%s is %T, not a boolean", path, value)}
		}
		return nil
	}
	return []string{path + " declares type " + o.Type + ", which this check does not know"}
}

// decodedRequest reads a frozen request's canonical bytes with every number
// kept as its text, so an integer is told from a fraction.
func decodedRequest(canonical []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(canonical))
	decoder.UseNumber()
	var value any
	return value, decoder.Decode(&value)
}

// roleRefusals lists why the entry point the playbook bound to one run would
// refuse what the runner hands it: the frozen request under the run's own
// variable, and the material mapping beside it, each checked against that
// entry point's argument specification.
func roleRefusals(request lifecycle.RunRequest) []string {
	playbook, bound := operationPlaybook()[request.Implementation+"/"+request.Operation]
	if !bound {
		return []string{request.Implementation + "/" + request.Operation + " is bound to no playbook"}
	}
	entry, options, err := roleEntryPoint(playbook)
	if err != nil {
		return []string{err.Error()}
	}
	declared, ok := options[request.Variable+"_request"]
	if !ok || declared.Type != "dict" || !declared.Required {
		return []string{entry + " does not require the dict " + request.Variable + "_request"}
	}
	material, ok := options[request.Variable+"_material"]
	if !ok || material.Type != "dict" {
		return []string{entry + " does not declare the dict " + request.Variable + "_material"}
	}
	value, err := decodedRequest(request.Canonical)
	if err != nil {
		return []string{"the frozen request is not one JSON document: " + err.Error()}
	}
	var found []string
	for _, problem := range declared.refusals(request.Variable+"_request", value) {
		found = append(found, entry+" refuses it: "+problem)
	}
	for _, problem := range material.refusals(request.Variable+"_material", lentMaterial(request)) {
		found = append(found, entry+" refuses it: "+problem)
	}
	if values, declared := options[request.Variable+"_values"]; declared {
		if values.Type != "dict" {
			found = append(found, entry+" does not declare "+request.Variable+"_values as a dict")
		} else {
			mapping := make(map[string]any, len(request.MaterialValues))
			for name, value := range request.MaterialValues {
				mapping[name] = value
			}
			for _, problem := range values.refusals(request.Variable+"_values", mapping) {
				found = append(found, entry+" refuses it: "+problem)
			}
		}
	}
	return found
}

// lentMaterial maps each bound material file to its path, as the runner
// hands it to the role beside the request and the public values.
func lentMaterial(request lifecycle.RunRequest) map[string]any {
	mapping := map[string]any{}
	for _, file := range request.Materials {
		mapping[file.Variable] = "/job/" + file.Name
	}
	return mapping
}

// A role's argument specification and its version assertion are what refuse a
// request before its first task, so a role left at an earlier request version,
// or a field renamed on one side only, passes every other gate and fails only
// when an adapter runs. The capability contract suite holds every request a
// lifecycle capability sends to its entry point through roleRefusals; these
// are the refusals it reports.
func TestRoleRefusalsNameEachRequestAnEntryPointWouldRefuse(t *testing.T) {
	t.Parallel()
	options := map[string]roleOption{"example_request": {Type: "dict", Required: true, Options: map[string]roleOption{
		"version": {Type: "str", Required: true, Choices: []string{"example-v2"}},
		"budget":  {Type: "int", Required: true},
		"verify":  {Type: "bool", Required: false},
		"nodes":   {Type: "list", Elements: "dict", Required: true, Options: map[string]roleOption{"name": {Type: "str", Required: true}}},
		"native":  {Type: "raw"},
	}}}
	sound := `{"budget":30,"native":[1,"x"],"nodes":[{"name":"a"}],"verify":true,"version":"example-v2"}`
	for canonical, want := range map[string]string{
		sound: "",
		`{"budget":30,"nodes":[],"version":"example-v1"}`:                           `version is "example-v1", and the role admits only ["example-v2"]`,
		`{"budget":30,"nodes":[],"version":"example-v2","extra":1}`:                 "extra is not an option the role declares",
		`{"nodes":[],"version":"example-v2"}`:                                       "budget is required and absent",
		`{"budget":1.5,"nodes":[],"version":"example-v2"}`:                          "budget is 1.5, not an integer",
		`{"budget":"30","nodes":[],"version":"example-v2"}`:                         "budget is string, not an integer",
		`{"budget":30,"nodes":[],"verify":"yes","version":"example-v2"}`:            "verify is string, not a boolean",
		`{"budget":30,"nodes":[{"name":"a","role":"x"}],"version":"example-v2"}`:    "nodes[0].role is not an option the role declares",
		`{"budget":30,"nodes":[{}],"version":"example-v2"}`:                         "nodes[0].name is required and absent",
		`{"budget":30,"nodes":{"name":"a"},"version":"example-v2"}`:                 "nodes is map[string]interface {}, not a list",
		`{"budget":30,"nodes":[],"version":"example-v2","verify":true,"native":{}}`: "",
	} {
		value, err := decodedRequest([]byte(canonical))
		if err != nil {
			t.Fatal(err)
		}
		found := strings.Join(options["example_request"].refusals("example_request", value), "; ")
		if want == "" && found != "" || want != "" && !strings.Contains(found, "example_request."+want) {
			t.Errorf("%s: refusals %q, want %q", canonical, found, want)
		}
	}
	if found := (roleOption{Type: "path"}).refusals("example", 42); len(found) != 1 {
		t.Errorf("a non-string path passed: %v", found)
	}
	if found := (roleOption{Type: "unknown"}).refusals("example", "x"); len(found) != 1 {
		t.Errorf("an option type the check does not know passed: %v", found)
	}
}

// The day-2 power run and the power reading are bound without a lifecycle
// capability, so the contract suite never sends them. Each entry point is
// checked against the request goldens its package pins as the exact bytes this
// build sends, and each version the goldens carry is the one this build names.
func TestThePowerRolesAdmitTheRequestsThisBuildSends(t *testing.T) {
	t.Parallel()
	for _, bound := range []struct {
		implementation, operation, variable, version string
		goldens                                      []string
	}{
		{power.Implementation, "power", power.Variable, power.RequestVersion, []string{"request-power", "request-power-bundle"}},
		{power.ReadImplementation, "read", power.ReadVariable, power.ReadRequestVersion, []string{"survey-read", "survey-read-bundles", "survey-media-status"}},
	} {
		for _, name := range bound.goldens {
			golden, err := os.ReadFile(filepath.Join("..", "..", "internal", "machine", "power", "testdata", name+".golden"))
			if err != nil {
				t.Fatal(err)
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, golden); err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(compact.Bytes(), []byte(`"version":"`+bound.version+`"`)) {
				t.Errorf("%s does not carry the version %s this build names", name, bound.version)
			}
			request := lifecycle.RunRequest{Implementation: bound.implementation, Operation: bound.operation,
				Variable: bound.variable, Canonical: compact.Bytes()}
			for _, problem := range roleRefusals(request) {
				t.Errorf("%s: %s", name, problem)
			}
		}
	}
}

// Discovery preparation has its own request, outside the installed-OS run.
// Check its actual Go encoding against every bound role entry point too.
func TestTheDiscoveryRolesAdmitTheRequestsThisBuildSends(t *testing.T) {
	t.Parallel()
	for _, variant := range []struct {
		name, inventory string
		agent           *diskdiscovery.AgentPreflight
		port            int
	}{
		{name: "automatic", inventory: diskdiscovery.InventoryAutomatic, port: 22},
		{name: "boot", inventory: diskdiscovery.InventoryBoot, port: 2222},
		{name: "agent", inventory: diskdiscovery.InventoryBoot, port: 22, agent: &diskdiscovery.AgentPreflight{
			Cluster: "example", ProofLifetimeSeconds: diskdiscovery.AgentProofLifetimeSeconds, Root: diskselection.DiskIdentity{WWN: "0x5000000000000001", SerialNumber: "EXAMPLE-OS", SizeBytes: 128849018880},
		}},
	} {
		request := diskdiscovery.DiscoveryRequest{
			Version: diskdiscovery.DiscoveryImplementation, Inventory: variant.inventory, Agent: variant.agent,
			Interfaces: []installation.Interface{}, DeadlineSeconds: 1800,
			SSH: diskdiscovery.DiscoverySSH{Port: variant.port},
		}
		wire, err := request.Canonical()
		if err != nil {
			t.Fatal(err)
		}
		for _, operation := range []string{"apply", "observe", "destroy"} {
			run := lifecycle.RunRequest{Implementation: diskdiscovery.DiscoveryImplementation,
				Operation: operation, Variable: "bootwright_disk_discovery", Canonical: wire}
			for _, problem := range roleRefusals(run) {
				t.Errorf("%s, %s: %s", operation, variant.name, problem)
			}
		}
	}
}

// The contract suite's firewall example declares no SSH sources, so a Machine
// that restricts inbound SSH by source sends a field only its own run carries.
func TestTheHostFirewallRoleAdmitsARequestRestrictingSSHSources(t *testing.T) {
	t.Parallel()
	request := hostfirewall.FirewallRequest{
		Address: "192.0.2.7", Budgets: hostfirewall.FirewallBudgets{Inspection: 60, Session: 600}, FleetKeyRef: "fleet",
		Identity:  hostfirewall.FirewallIdentity{Context: "lab", Object: "node", Block: "os-firewall-node"},
		Placement: machine.Placement{Machine: "node", Address: "192.0.2.7", Port: 22, Connection: machine.ConnectionSSH},
		Services:  []hostfirewall.FirewallService{}, SSHSources: []string{"192.0.2.0/24"},
		User: "bootwright", Version: hostfirewall.FirewallImplementation,
	}
	wire, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"apply", "observe", "destroy"} {
		run := lifecycle.RunRequest{Implementation: hostfirewall.FirewallImplementation, Operation: operation,
			Variable: "bootwright_os_firewall", Canonical: wire}
		for _, problem := range roleRefusals(run) {
			t.Errorf("%s: %s", operation, problem)
		}
	}
}

// An enrolled Machine's hardware request carries its bootstrap login. Apply
// and a first observe read the addresses through it without ansible-core, so
// only a destroy, or a later observe, hands that request to the role.
func TestTheMachineHardwareRoleAdmitsAnEnrolledMachinesRequest(t *testing.T) {
	t.Parallel()
	request := hardware.Request{
		Bootstrap: &machine.Bootstrap{Auth: "askPassword", Sudo: true, SudoPrompt: true, User: "operator"},
		Identity:  hardware.Identity{Block: hardware.BlockID("node"), Context: "lab", Object: "node"},
		Placement: machine.Placement{Machine: "node", Address: "192.0.2.7", Port: 22, Connection: machine.ConnectionSSH,
			KnownHostsRef: "node-host-key", PrivateKeyRef: "node-key", User: "bootwright"},
		Version: hardware.Implementation,
	}
	wire, err := request.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	for _, operation := range []string{"apply", "observe", "destroy"} {
		run := lifecycle.RunRequest{Implementation: hardware.Implementation, Operation: operation,
			Variable: "bootwright_machine_hardware", Canonical: wire}
		for _, problem := range roleRefusals(run) {
			t.Errorf("%s: %s", operation, problem)
		}
	}
}

// A block placed on a host reached over SSH is lent that host's identity and
// host key beside its own material, and ansible-core validates the mapping
// carrying them before the entry point's first task. The contract suite places
// every block on the controller, so a material mapping that declares its keys
// and not these would refuse only the runs placed off the controller.
func TestEveryEntryPointAdmitsTheMaterialAnSSHPlacementLends(t *testing.T) {
	t.Parallel()
	lent := lifecycle.Materials(machine.Placement{Connection: machine.ConnectionSSH, KnownHostsRef: "known-hosts", Machine: "host", PrivateKeyRef: "identity"})
	if len(lent) != 2 {
		t.Fatalf("an SSH placement lends %d material files, want its identity and its host key", len(lent))
	}
	bindings := operationPlaybook()
	for _, key := range slices.Sorted(maps.Keys(bindings)) {
		entry, options, err := roleEntryPoint(bindings[key])
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range slices.Sorted(maps.Keys(options)) {
			if !strings.HasSuffix(name, "_material") || options[name].Options == nil {
				continue
			}
			for _, file := range lent {
				declared, ok := options[name].Options[file.Variable]
				if !ok {
					t.Errorf("%s refuses %s.%s, which an SSH placement lends", entry, name, file.Variable)
					continue
				}
				for _, problem := range declared.refusals(name+"."+file.Variable, "/job/"+file.Name) {
					t.Errorf("%s refuses it: %s", entry, problem)
				}
			}
		}
	}
}

// installPhase holds one play of a multi-play install playbook to its shape: a
// node phase runs in bounded rounds of the frozen fan-out, an apply round ends
// at its failure guard, and every other phase is controller-local.
func installPhase(playbook string, index int, phase string, play rolePlay) error {
	if play.GatherFacts || play.Strategy != "ansible.builtin.linear" {
		return fmt.Errorf("%s phase %d changed execution strategy", playbook, index)
	}
	fanOut := "{{ bootwright_cluster_install_request.budgets.fanOut | default(1) }}"
	apply := playbook == "containercluster/install_apply.yml"
	switch {
	case !strings.HasPrefix(phase, "node_"):
		if !play.AnyErrorsFatal || play.Hosts != "bootwright_target" || play.Serial != 1 {
			return fmt.Errorf("%s phase %d is not controller-local", playbook, index)
		}
	case play.Hosts != "bootwright_nodes" || play.Serial != fanOut || play.Throttle != fanOut:
		return fmt.Errorf("%s phase %d lost bounded node rounds", playbook, index)
	case !apply:
		if len(play.PostTasks) != 0 || play.AnyErrorsFatal != (phase == "node_state") {
			return fmt.Errorf("%s phase %d changed how a node failure ends its round", playbook, index)
		}
	case play.AnyErrorsFatal || len(play.PostTasks) != 1:
		return fmt.Errorf("%s phase %d lost bounded node rounds", playbook, index)
	default:
		guard := play.PostTasks[0]
		vars, _ := guard["vars"].(map[string]any)
		imported, ok := guard["ansible.builtin.import_role"].(map[string]any)
		if !ok || vars["containercluster_install_agent_phase_hosts"] != "{{ ansible_play_batch }}" || guard["delegate_to"] != "{{ bootwright_controller_host }}" || imported["name"] != "bootwright.core.containercluster_install_agent" || imported["tasks_from"] != "phase_failures" || guard["any_errors_fatal"] != true || guard["when"] != "inventory_hostname == ansible_play_batch[0]" {
			return fmt.Errorf("%s phase %d lost its end-of-round failure guard", playbook, index)
		}
	}
	if len(play.Tasks) != 1 {
		return fmt.Errorf("%s phase %d is not one role import", playbook, index)
	}
	imported, ok := play.Tasks[0]["ansible.builtin.import_role"].(map[string]any)
	if !ok || imported["name"] != "bootwright.core.containercluster_install_agent" || imported["tasks_from"] != phase {
		return fmt.Errorf("%s phase %d does not import %s", playbook, index, phase)
	}
	return nil
}
