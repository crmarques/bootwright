package diagnostics

import "strings"

const (
	usageCode          = "cli.usage"
	ContextPlaceholder = "<context>"
)

var defaultRemediations = map[string]string{
	"vsphere.machine-unproved": "restore access to the original vCenter and Machine and repeat the operation",
	"input.not-found":          "correct the input path and repeat the command",
	"input.not-directory":      "pass a directory as the input and repeat the command",
	"input.symlink":            "replace the symbolic link with the regular file or directory it names and repeat the command",
	"input.read":               "make the input readable by the invoking user and repeat the command",
	"input.limit":              "reduce the input to within the documented limit and repeat the command",
	"yaml.syntax":              "correct the YAML at the reported source location and repeat the command",
	"yaml.duplicate-key":       "remove the repeated key at the reported source location",
	"yaml.alias":               "write the value out instead of using an anchor, alias or merge key",
	"yaml.tag":                 "remove the YAML tag at the reported source location",
	"yaml.shape":               "write each document as a mapping with string keys",
	"api.version":              "set apiVersion to a version this build supports",
	"api.kind":                 "set kind to a kind this build supports",
	"api.field":                "remove the unknown field or correct its spelling",
	"api.type":                 "write the field with the type its schema documents",
	"api.required":             "add the required field",
	"api.value":                "write a value the field's schema permits",
	"api.duplicate":            "remove or rename the duplicated object or value",
	"api.reference":            "declare the referenced object or correct the reference",
	"api.invariant":            "change one of the fields the message names so the rule holds",
	"api.selection":            "select the Environment that includes the object, or remove the object",

	"cli.not-implemented": "run bootwright help <command> to see which forms this build runs",
	"render.publish":      "choose an --output-dir this account can write that holds no link or other non-regular file at the artifact's name",
	"runtime.encode":      "repeat the command; a repeated failure is a Bootwright defect to report",
	"runtime.tool":        "pass --tool a program on PATH, or a path to an executable this account can run",
	"runtime.interrupted": "repeat the command",
	"runtime.canceled":    "repeat the command",
	"runtime.deadline":    "repeat the command",
	"runtime.privilege":   "run bootwright as root, or as a user whose sudo rule permits it, and repeat the command",
	"runtime.internal":    "repeat the command; a repeated failure is a Bootwright defect to report",

	"context.configuration": "correct the context setup the message names and repeat the command",
	"context.input":         "import a desired-state revision with bootwright git update --name <context> --input-dir <dir>",
	"context.state":         "run bootwright context list to see the contexts",
	"context.unsafe-delete": "resolve the evidence the message names and repeat the deletion",
	"context.orphaned":      "review the abandoned objects the message names",

	"secret.store":                 "run bootwright secret check --context <context> to see which Secrets are usable",
	"secret.declaration":           "correct the Secret name or declaration in the desired state",
	"secret.source":                "correct the Secret's declared source or parameters",
	"secret.part":                  "supply the Secret part the message names, or correct its value",
	"secret.input":                 "supply valid Secret input or material and repeat the command",
	"secret.key-shared":            "give one of the two Secrets the message names a key of its own, then repeat the command",
	"secret.output":                "run the reveal in a root login session sudo did not start, or under a sudo policy that logs no output",
	"secret.store.uninitialized":   "initialize the Secret store with bootwright secret encryption init --context <context>",
	"secret.store.implementation":  "configure the Secret store implementation the message names",
	"secret.store.key-unavailable": "make the Secret store key or unlock session available and repeat the command",
	"secret.held":                  "take the context back with bootwright destroy --context <context> to release the binding, then repeat the command",
	"secret.store.conflict":        "repeat the command once the concurrent change has finished",
	"secret.store.corrupt":         "if a newer Bootwright build used this store, run that build, because the store is then intact; otherwise abandon what the context owns with bootwright context delete --name <context> --purge --allow-orphans and create the context again, because Bootwright supports no restore of a keyring",
	"secret.store.crypto":          "repeat the command; if it fails again the host's randomness or key material is unusable",
	"secret.store.limit":           "reduce the Secret material, input or metadata to within the bound the message names",

	"artifact.catalog":  "run bootwright catalog artifact list to see registered files and their pins",
	"media.store":       "run bootwright catalog media list to see the stored media",
	"preflight.failed":  "resolve the failed checks and repeat the preflight",
	"preflight.unknown": "resolve the unknown and pending checks and repeat the preflight",

	"controller.unsupported": "run bootwright controller install on a qualified host, or choose a supported dependency combination or route",
	"controller.identity":    "run bootwright controller install to record the controller binding and host evidence",
	"controller.state":       "run bootwright controller install to replace the retained setup evidence",
	"controller.conflict":    "wait for the other setup or context to finish and repeat the command",
	"controller.install":     "resolve the failed action the message names and repeat bootwright controller install",
	"controller.uninstall":   "resolve what the message names and repeat bootwright controller uninstall",
	"controller.unknown":     "repeat bootwright controller install to resolve the unknown action",

	"logs.not-found": "run bootwright status --context <context> to see the operation records that remain",

	"trust.identity":     "review the SSH identity the message names and enroll it with bootwright machine trust --context <context>",
	"access.denied":      "review grants with bootwright access show or contact the context administrator",
	"access.policy":      "correct the policy and run bootwright access set again, or check it with --dry-run",
	"access.unavailable": "provide the access metadata or credential the message names and repeat the command",
	"access.copy":        "inspect the named destination, correct the paths and receiving-account permissions, then retry; completed files remain",
	"access.target":      "name exactly one authorized target and repeat the command",
	"access.handoff":     "correct the access descriptor the message names and repeat the command",
	"access.credential":  "reveal the Machine's password credential and repeat the command",

	"cluster.not-applicable": "run this command against a cluster of a kind it applies to",
	"machine.power":          "resolve the refusal the message names and repeat the power command",
}

func DefaultRemediation(code string) string { return defaultRemediations[code] }

func DefaultRemediationFor(code, contextName string) string {
	remediation := defaultRemediations[code]
	if contextName == "" {
		return remediation
	}
	return strings.ReplaceAll(remediation, ContextPlaceholder, contextName)
}

func WithRemediation(d Diagnostic) Diagnostic { return WithRemediationFor(d, "") }

func WithRemediationFor(d Diagnostic, contextName string) Diagnostic {
	if d.Remediation != "" && contextName != "" {
		d.Remediation = strings.ReplaceAll(d.Remediation, "--context "+ContextPlaceholder, "--context "+contextName)
	}
	if d.Severity == "error" && d.Code != usageCode && d.Remediation == "" {
		d.Remediation = DefaultRemediationFor(d.Code, contextName)
	}
	return d
}

func DefaultRemediationCodes() []string {
	codes := make([]string, 0, len(defaultRemediations))
	for code := range defaultRemediations {
		codes = append(codes, code)
	}
	return codes
}
