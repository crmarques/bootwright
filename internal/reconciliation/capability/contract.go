package capability

import "slices"

type Role string

const (
	RealizesMachine Role = "realizes-machine"
	ClaimsMachine   Role = "claims-machine"
	PreparesHost    Role = "prepares-host"
	RunsOnHost      Role = "runs-on-host"
	Cluster         Role = "cluster"
	Service         Role = "service"
	InputCarrier    Role = "input-carrier"
)

func KnownRole(role Role) bool {
	return slices.Contains([]Role{RealizesMachine, ClaimsMachine, PreparesHost, RunsOnHost, Cluster, Service, InputCarrier}, role)
}

type Face string

const (
	StartPower             Face = "start-power"
	RootReset              Face = "root-reset"
	Deletion               Face = "deletion"
	Release                Face = "release"
	Relax                  Face = "relax"
	ControllerIndependence Face = "controller-independence"
	RecordProves           Face = "record-proves"
	Carries                Face = "carries"
	SecretUpdate           Face = "secret-update"
)

func Faces() []Face {
	return []Face{StartPower, RootReset, Deletion, Release, Relax, ControllerIndependence, RecordProves, Carries, SecretUpdate}
}

type EntryPower string

const (
	EntryOff     EntryPower = "off"
	EntryRunning EntryPower = "running"
)

type Identity struct {
	Implementation string
	ContentDigest  string
}

type IdentityMode string

const (
	IdentityMaterial IdentityMode = "material"
	IdentityEvidence IdentityMode = "evidence"
)

func KnownIdentityMode(mode IdentityMode) bool {
	return mode == IdentityMaterial || mode == IdentityEvidence
}

type Output struct {
	Name       string
	Identity   IdentityMode
	Borrowable bool
	Reveal     string
	RevealFlag string
}

type Convergible struct {
	Fields []string
	Reason string
}

type Contract struct {
	Role                      Role
	Faces                     []Face
	NoRootReset               string
	Carried                   []string
	RetirementNeed            string
	CarriesRemovalPreparation bool
	ProbesQuiescence          bool
	DecidedAtRun              bool
	RetiresOffline            string
	KeptHosts                 Identity
	RootReset                 Identity
	NoMaterialRule            string
	EntryPower                EntryPower
	RecordsNoUnknownEvidence  string
	ServesDependants          bool
	Preparation               string
	Convergible               []Convergible
	Outputs                   []Output
}

func (c Contract) Has(face Face) bool { return slices.Contains(c.Faces, face) }

func (c Contract) Output(name string) (Output, bool) {
	for _, output := range c.Outputs {
		if output.Name == name {
			return output, true
		}
	}
	return Output{}, false
}
