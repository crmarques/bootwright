package lifecycle

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"slices"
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
	c.Options.Executable = fixtureExecutable(c.Options.Executable)
	if c.Options.AdapterStopped == nil {
		// A test adapter runs in process and is over when its call returns, as
		// the runner's free job lock proves of a real one.
		c.Options.AdapterStopped = adapterReturned
	}
	return New(c.Workspace, c.Compiler, c.Binder, c.Host, c.Automation, c.Guard, c.Capabilities, c.Options)
}

func adapterReturned(string, string) (bool, string) { return true, "" }

func fixtureExecutable(executable Executable) Executable {
	if executable.SHA256 == "" {
		stamp := fmt.Sprintf("%q %q %t", executable.Version, executable.Commit, executable.Modified)
		executable.SHA256 = fmt.Sprintf("%x", sha256.Sum256([]byte(stamp)))
	}
	return executable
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
	before, after := s.options.Executable, &config.Options.Executable
	if *after != before && after.SHA256 == before.SHA256 {
		after.SHA256 = ""
	}
	return NewForTest(config)
}

func (h *harness) reconfigure(edit func(*TestConfig)) {
	h.service = h.service.reconfigured(edit)
}

type testOption func(*TestConfig)

func TestServiceHoldsOnlyTheDependenciesNewFixes(t *testing.T) {
	t.Parallel()
	configured := reflect.ValueOf(TestConfig{}).Type()
	service := reflect.ValueOf(Service{}).Type()
	if service.NumField() != configured.NumField() {
		t.Fatalf("Service holds %d fields and New takes %d: a field beyond its dependencies is per-invocation state, which belongs to the Command", service.NumField(), configured.NumField())
	}
	if set := (Service{}).perInvocation(); len(set) != 0 {
		t.Fatalf("a Service built by New holds per-invocation fields %v", set)
	}
}
