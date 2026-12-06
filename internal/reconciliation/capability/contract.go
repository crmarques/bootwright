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
	ProducedIdentity       Face = "produced-identity"
	Carries                Face = "carries"
)

func Faces() []Face {
	return []Face{StartPower, RootReset, Deletion, Release, Relax, ControllerIndependence, RecordProves, ProducedIdentity, Carries}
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

// Convergible names the frozen request fields a replay may reconcile under
// the guard in Reason. It describes replay of the same request.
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
}

func (c Contract) Has(face Face) bool { return slices.Contains(c.Faces, face) }
