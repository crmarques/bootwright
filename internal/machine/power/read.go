package power

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/machine"
	"github.com/crmarques/bootwright/internal/reconciliation"
	"github.com/crmarques/bootwright/internal/reconciliation/lifecycle"
	"github.com/crmarques/bootwright/internal/secrets"
	"github.com/crmarques/bootwright/internal/substrate"
)

// A reading names one machine per entry, so its bound is the fleet an
// inspection may cover rather than the single result a power verb returns.
const maxReadingBytes = 64 << 10

// ReadTarget names one Machine, the controller its reading comes from, and the
// operation-scoped files that controller's account and trust bundle are written
// to. Each target carries its own variable names because one run reads many
// controllers and no two may resolve to the same material. The port names a CA
// variable only when there is a bundle; a pin variable unpinned reads empty.
type ReadTarget struct {
	Arm         substrate.Arm         `json:"arm"`
	Controller  Access                `json:"controller"`
	MachinePort substrate.MachinePort `json:"machinePort"`
	Object      string                `json:"object"`

	pin machine.HardwareIdentity
}

// ReadSurvey is the complete frozen intent for one bounded reading: every
// Machine one placement host reaches a management controller for. It carries
// no secret value and asks for no effect, so repeating it changes nothing.
type ReadSurvey struct {
	Context   api.ContextName   `json:"context"`
	Media     bool              `json:"media,omitempty"`
	Placement machine.Placement `json:"placement"`
	Targets   []ReadTarget      `json:"targets"`
	// Version is the survey shape the adapter validates before it reads, so
	// automation never answers a survey it does not understand.
	Version string `json:"version"`
}

// Canonical encodes the survey exactly as the adapter consumes it.
func (s ReadSurvey) Canonical() ([]byte, error) {
	return reconciliation.Freeze(s, "power reading")
}

// ReadContentDigest binds a reading to the exact behavior this build
// implements, so evidence returned for one survey shape can never satisfy
// another.
func ReadContentDigest() string {
	return reconciliation.ContentDigestOf(
		"bootwright.machine.power-read-v1", ReadImplementation, ReadRequestVersion, ReadOperation, ReadVariable,
	)
}

// readSurveysFor groups the selected Machines by the host that reaches their
// management controllers, and hosted ones by host namespace, so one run
// answers for every Machine behind the same host. A Machine with no reachable
// controller is left out rather than refused, never denying the rest; a
// realization or pin that cannot be read refuses.
func readSurveysFor(catalog api.Catalog, identity substrate.LibvirtIdentity, names []string, realized realizations,
	pinned func(string) (machine.HardwareIdentity, error)) ([]ReadSurvey, error) {
	context, valid := api.ParseContextName(identity.Context)
	if !valid {
		return nil, powerRequestInvalid.Fail("the context name is not a lowercase DNS label", "")
	}
	controllerMachine, err := lifecycle.ControllerMachine(catalog)
	if err != nil {
		return nil, err
	}
	grouped := map[string]ReadSurvey{}
	for _, name := range names {
		object, ok := catalog.Find(api.Machine, name)
		if !ok {
			continue
		}
		managed, err := managedTarget(catalog, object, identity, controllerMachine)
		if err != nil {
			continue
		}
		if !managed.Physical {
			_, admitted, _, err := reachable(realized, object.Name())
			if err != nil {
				return nil, err
			}
			if !admitted {
				continue
			}
		}
		controller, placement, _, err := endpointFor(managed, controllerMachine)
		if err != nil {
			continue
		}
		key := placement.Machine
		if controller.HostCluster != "" {
			key += "\x00" + controller.HostCluster + "\x00" + hostedNamespace(controller)
		}
		survey := grouped[key]
		survey.Context, survey.Placement, survey.Version = context, placement, ReadRequestVersion
		index := strconv.Itoa(len(survey.Targets))
		target := ReadTarget{Arm: managed.Port, Controller: controller, MachinePort: managed.MachinePort(index), Object: object.Name()}
		if substrate.PortPinned(managed.Port) && pinned != nil {
			if target.pin, err = pinned(object.Name()); err != nil {
				return nil, err
			}
		}
		if target.pin.UUID == "" {
			target.MachinePort.PinnedUUIDVariable = ""
		}
		if target.pin.Serial == "" {
			target.MachinePort.PinnedSerialVariable = ""
		}
		survey.Targets = append(survey.Targets, target)
		grouped[key] = survey
	}
	surveys := make([]ReadSurvey, 0, len(grouped))
	for _, survey := range grouped {
		surveys = append(surveys, survey)
	}
	slices.SortFunc(surveys, func(x, y ReadSurvey) int {
		return cmp.Or(strings.Compare(x.Placement.Machine, y.Placement.Machine),
			strings.Compare(x.Targets[0].Controller.HostCluster, y.Targets[0].Controller.HostCluster),
			strings.Compare(hostedNamespace(x.Targets[0].Controller), hostedNamespace(y.Targets[0].Controller)))
	})
	return surveys, nil
}

// readMaterials names the operation-scoped file each target's controller
// account and trust bundle are written to. The file name is the target's own,
// so two Machines answered by one credential or one bundle still read their
// own copy.
func readMaterials(survey ReadSurvey) []lifecycle.MaterialFile {
	files := make([]lifecycle.MaterialFile, 0, 3*len(survey.Targets))
	for index, target := range survey.Targets {
		position := strconv.Itoa(index)
		user, password := substrate.ControllerCredential(target.Arm)
		port := target.MachinePort
		files = append(files, lifecycle.MaterialFile{Name: "bmc-user-" + position, Part: user, Secret: credentialSecret(target.Controller), Variable: port.UserVariable})
		if password != "" {
			files = append(files, lifecycle.MaterialFile{Name: "bmc-password-" + position, Part: password, Secret: target.Controller.CredentialsRef, Variable: port.PasswordVariable})
		}
		if port.CAVariable != "" {
			files = append(files,
				lifecycle.MaterialFile{Name: "bmc-ca-" + position, Part: secrets.CertificatePart, Secret: target.Controller.TrustBundleRef, Variable: port.CAVariable})
		}
	}
	return files
}

func readValues(survey ReadSurvey) map[string]string {
	values := map[string]string{}
	for index, target := range survey.Targets {
		maps.Copy(values, target.pin.PinValues(strconv.Itoa(index)))
	}
	if len(values) == 0 {
		return nil
	}
	return values
}

func unanswered(survey ReadSurvey) map[string]string {
	state := machine.PowerUnknown
	if survey.Media {
		state = MediaUnknown
	}
	readings := make(map[string]string, len(survey.Targets))
	for _, target := range survey.Targets {
		readings[target.Object] = state
	}
	return readings
}

func readCommand(contextName string, media bool, names []string) string {
	if media {
		return "bootwright machine media status --context " + contextName + " --name " + strings.Join(names, ",")
	}
	return "bootwright machine list --context " + contextName + " --power-status"
}

// readReferences names every declaration one survey needs bound: each
// controller's account and trust bundle, and the placement host's own access.
func readReferences(survey ReadSurvey) []string {
	references := survey.Placement.SecretReferences()
	for _, target := range survey.Targets {
		for _, reference := range credentialReferences(target.Controller) {
			if !slices.Contains(references, reference) {
				references = append(references, reference)
			}
		}
	}
	return references
}
