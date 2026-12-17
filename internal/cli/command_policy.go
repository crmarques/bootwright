package cli

type controllerEntry int

const (
	// Elevate when not root, then run behind the controller lock.
	entryController controllerEntry = iota
	// Elevate when not root, then run as root without the controller.
	entryRoot
	// Run as the caller; never elevate.
	entryLocal
)

type commandRule struct {
	entry       controllerEntry
	maintenance bool
	audit       bool
	delegate    bool
	// The command checks the controller, releases it while it shows the
	// change and waits for the operator, and holds it only for the write.
	lockAfterConfirm bool
	// A true result runs the command as the caller whatever entry says.
	localWhen func(*command) bool
}

// A path without a row gets the zero rule: elevate, lock, no audit, no
// delegation. TestCommandPolicyCoversEveryLeaf keeps every leaf listed.
var commandPolicy = map[string]commandRule{
	"access check":  {},
	"access delete": {},
	"access set":    {},
	"access show":   {delegate: true},
	"apply":         {audit: true},

	"catalog addon add":       {},
	"catalog addon delete":    {maintenance: true},
	"catalog addon export":    {},
	"catalog addon list":      {},
	"catalog addon show":      {},
	"catalog artifact add":    {},
	"catalog artifact delete": {maintenance: true},
	"catalog artifact list":   {},
	"catalog artifact show":   {},
	"catalog verify":          {},

	"cluster exec":    {delegate: true},
	"cluster kubectl": {},
	"cluster oc":      {},
	"cluster rsh":     {delegate: true},

	"completion": {entry: entryLocal},

	"context current": {},
	"context delete":  {},
	"context init":    {},
	"context list":    {},
	"context show":    {},
	"context use":     {},

	"controller check":     {entry: entryRoot},
	"controller install":   {entry: entryRoot},
	"controller prepare":   {maintenance: true, audit: true},
	"controller status":    {entry: entryRoot},
	"controller uninstall": {entry: entryRoot},

	// CONTROLLER-48: root through sudo, refused while install or uninstall
	// holds the controller.
	"controller trust approve":              {audit: true, lockAfterConfirm: true},
	"controller trust client remove":        {audit: true, lockAfterConfirm: true},
	"controller trust client set":           {audit: true, lockAfterConfirm: true},
	"controller trust release-image remove": {audit: true, lockAfterConfirm: true},
	"controller trust release-image set":    {audit: true, lockAfterConfirm: true},
	"controller trust revoke":               {audit: true, lockAfterConfirm: true},
	"controller trust show":                 {},
	"controller trust signer add":           {audit: true, lockAfterConfirm: true},
	"controller trust signer remove":        {audit: true, lockAfterConfirm: true},

	"destroy": {audit: true},
	"diff":    {},
	"explain": {entry: entryLocal},
	"forget":  {audit: true},
	"get":     {},

	"git check":         {},
	"git clone":         {},
	"git delete":        {},
	"git import":        {},
	"git list":          {},
	"git log":           {},
	"git publish":       {},
	"git repair-access": {},
	"git sync":          {},
	"git update":        {},

	"help": {entry: entryLocal},
	"logs": {},

	"machine bmc info":      {},
	"machine bmc restart":   {audit: true},
	"machine check":         {},
	"machine cp":            {audit: true},
	"machine discover":      {audit: true},
	"machine enroll":        {audit: true},
	"machine exec":          {audit: true, delegate: true},
	"machine media eject":   {audit: true},
	"machine power restart": {audit: true},
	"machine power start":   {audit: true},
	"machine power stop":    {audit: true},
	"machine rsh":           {audit: true, delegate: true},
	"machine trust":         {audit: true},

	"maintenance cancel":         {audit: true},
	"maintenance recover":        {audit: true},
	"maintenance replace disk":   {audit: true},
	"maintenance replace member": {audit: true},
	"maintenance resume":         {audit: true},
	"maintenance status":         {},

	"operation list":   {},
	"operation replan": {audit: true},
	"operation resume": {audit: true},
	"operation show":   {},

	"preflight": {},

	"recovery activate":    {audit: true},
	"recovery backup":      {},
	"recovery export-git":  {},
	"recovery inspect":     {},
	"recovery reconstruct": {maintenance: true},
	"recovery restore":     {},
	"recovery status":      {},
	"recovery verify":      {},

	"schema": {entry: entryLocal},

	"secret delete":   {},
	"secret describe": {},
	"secret enroll":   {},
	"secret generate": {},
	"secret list":     {},
	"secret rekey":    {},
	"secret reveal":   {},
	"secret rotate":   {audit: true},
	"secret set":      {},

	"status": {},

	"validate": {localWhen: func(c *command) bool { return c.dir != "" && c.context == "" }},

	"version": {entry: entryLocal},
}

func policyFor(path string) commandRule { return commandPolicy[path] }

func auditOperation(path string) bool { return policyFor(path).audit }

func canDelegate(path string) bool { return policyFor(path).delegate }

func (r commandRule) local(c *command) bool {
	return r.entry == entryLocal || r.localWhen != nil && r.localWhen(c)
}
