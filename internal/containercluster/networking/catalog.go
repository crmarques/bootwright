package networking

import (
	"crypto/sha256"
	"encoding/hex"

	co "github.com/crmarques/bootwright/internal/addons/clusterobjects"
	"github.com/crmarques/bootwright/internal/addons/clusterobjects/driver"
	"github.com/crmarques/bootwright/internal/reconciliation"
)

const (
	Kind            = "OpenShiftClusterNetwork"
	Implementation  = "cluster-network-v1"
	Family          = "cluster-network"
	RequestVersion  = "cluster-network-request-v1"
	EvidenceVersion = "cluster-network-evidence-v1"
)

func BlockID(cluster string) string { return reconciliation.BlockIdentity("cluster-network-", cluster) }

const OnlineRemovalImplementation = "cluster-network-online-removal-v1"

func OnlineRemovalContentDigest() string {
	return reconciliation.ContentDigestOf(OnlineRemovalImplementation, RequestVersion, EvidenceVersion, co.Version, driver.UIDPreconditionRule, driver.AbsenceRule, driver.MarkRule, driver.NodeStateRule)
}

func ContentDigest() string {
	sum := sha256.Sum256([]byte(Implementation + "\x00" + RequestVersion + "\x00" + EvidenceVersion + "\x00" + co.Version))
	return hex.EncodeToString(sum[:])
}
