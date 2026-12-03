package lifecycle

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestConfig is every parameter of New. The tests build a Service from it, so
// no test reaches into a private field of Service: a test that swaps a port
// rebuilds the Service from the changed config.
type TestConfig struct {
	Workspace    Workspace
	Compiler     Compiler
	Binder       SecretBinder
	Host         HostIdentity
	Automation   AutomationIdentity
	Guard        ExecutionGuard
	Capabilities CapabilityResolver
	Options      Options
}

func NewForTest(c TestConfig) Service {
	return New(c.Workspace, c.Compiler, c.Binder, c.Host, c.Automation, c.Guard, c.Capabilities, c.Options)
}

func (s Service) config() TestConfig {
	return TestConfig{
		Workspace: s.workspace, Compiler: s.compiler, Binder: s.binder, Host: s.host, Automation: s.automation,
		Guard: s.guard, Capabilities: s.capabilities, Options: s.options,
	}
}

// perInvocation names the fields of a Service that its config does not carry:
// whatever a launch set on its own copy.
func (s Service) perInvocation() []string {
	configured := []string{"workspace", "compiler", "binder", "host", "automation", "guard", "capabilities", "options"}
	var set []string
	value := reflect.ValueOf(s)
	for index := range value.NumField() {
		if name := value.Type().Field(index).Name; !slices.Contains(configured, name) && !value.Field(index).IsZero() {
			set = append(set, name)
		}
	}
	return set
}

// reconfigured is the Service rebuilt from its config changed by edit. It
// refuses a Service holding per-invocation state, which the rebuild would drop.
func (s Service) reconfigured(edit func(*TestConfig)) Service {
	if set := s.perInvocation(); len(set) != 0 {
		panic(fmt.Sprintf("reconfigured would drop the per-invocation Service fields %v; reconfigure the Service before a launch sets them", set))
	}
	config := s.config()
	edit(&config)
	return NewForTest(config)
}

func (h *harness) reconfigure(edit func(*TestConfig)) {
	h.service = h.service.reconfigured(edit)
}

type testOption func(*TestConfig)

func withCapabilities(capabilities CapabilityResolver) testOption {
	return func(c *TestConfig) { c.Capabilities = capabilities }
}

func withCompiler(compiler Compiler) testOption {
	return func(c *TestConfig) { c.Compiler = compiler }
}

func withBinder(binder SecretBinder) testOption {
	return func(c *TestConfig) { c.Binder = binder }
}

func withAutomation(automation AutomationIdentity) testOption {
	return func(c *TestConfig) { c.Automation = automation }
}

func withGuard(guard ExecutionGuard) testOption {
	return func(c *TestConfig) { c.Guard = guard }
}

func withWorkspace(workspace Workspace) testOption {
	return func(c *TestConfig) { c.Workspace = workspace }
}

func withOptions(edit func(*Options)) testOption {
	return func(c *TestConfig) { edit(&c.Options) }
}

func TestReconfiguredRefusesAServiceHoldingPerInvocationState(t *testing.T) {
	t.Parallel()
	for name, service := range map[string]Service{
		"keepGoing":            {keepGoing: true},
		"completedPreparation": {completedPreparation: "alpha"},
		"relaxing":             {relaxing: eraseRelaxing{command: "destroy"}},
		"floor":                {floor: stagedFloor{clusters: []string{"c1"}}},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recovered := recover(); recovered == nil || !strings.Contains(fmt.Sprint(recovered), name) {
					t.Fatalf("reconfigured of a Service holding %s recovered %v", name, recovered)
				}
			}()
			service.reconfigured(func(*TestConfig) {})
		})
	}
	if set := (Service{}).perInvocation(); len(set) != 0 {
		t.Fatalf("a Service built by New holds per-invocation fields %v", set)
	}
}
