package lifecycle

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

// reconfigured is the Service rebuilt from its config changed by edit.
func (s Service) reconfigured(edit func(*TestConfig)) Service {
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
