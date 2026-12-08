package installation

import (
	"github.com/crmarques/bootwright/internal/managedos/installfixtures"
)

const testContext = installfixtures.TestContext
const testOwnershipID = installfixtures.TestOwnershipID

var (
	field             = installfixtures.Field
	text              = installfixtures.Text
	number            = installfixtures.Number
	environment       = installfixtures.Environment
	controller        = installfixtures.Controller
	provider          = installfixtures.Provider
	labNetwork        = installfixtures.LabNetwork
	artifactServer    = installfixtures.ArtifactServer
	servicesHost      = installfixtures.ServicesHost
	service           = installfixtures.Service
	networkConfig     = installfixtures.NetworkConfig
	bootImage         = installfixtures.BootImage
	installProfile    = installfixtures.InstallProfile
	guest             = installfixtures.Guest
	metalProvider     = installfixtures.MetalProvider
	server            = installfixtures.Server
	catalogOf         = installfixtures.CatalogOf
	labCatalog        = installfixtures.LabCatalog
	sshKeySecret      = installfixtures.SSHKeySecret
	expectRefusal     = installfixtures.ExpectRefusal
	planInput         = installfixtures.PlanInput
	fleetMaterial     = installfixtures.FleetMaterial
	realizing         = installfixtures.Realizing
	eraseMachine      = installfixtures.EraseMachine
	declaredInterface = installfixtures.DeclaredInterface
	hardwareNIC       = installfixtures.HardwareNIC
	metalOn           = installfixtures.MetalOn
	metalNetwork      = installfixtures.MetalNetwork
	metalCatalog      = installfixtures.MetalCatalog
	networkWith       = installfixtures.NetworkWith
)
