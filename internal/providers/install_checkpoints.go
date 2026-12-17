package providers

import (
	"encoding/json"
	"strings"

	"github.com/crmarques/bootwright/internal/engine"
)

// Live contexts hold these records. Their producer keys, output versions,
// part names and bytes must never move.
type bootIntent struct {
	identity, imageSHA256, imageIdentity string
	machines                             map[string]string
	roots                                map[string][]byte
}

type installProof struct {
	stored                                   bool
	pin, cluster, owner, versionUID, members string
}

func readBootIntent(j replayJournal, step, version string) (bootIntent, error) {
	parts, err := j.Outputs(step+"/boot", version)
	if err != nil {
		return bootIntent{}, err
	}
	b := bootIntent{identity: string(parts["identity"]), imageSHA256: string(parts["imageSHA256"]), imageIdentity: string(parts["imageIdentity"]), machines: map[string]string{}, roots: map[string][]byte{}}
	for name, value := range parts {
		if id, ok := strings.CutPrefix(name, "root/"); ok {
			b.roots[id] = value
		} else if strings.HasPrefix(name, "Machine/") {
			b.machines[name] = string(value)
		}
	}
	return b, nil
}

func saveBootIntent(j replayJournal, step, version string, b bootIntent) error {
	parts := map[string][]byte{"identity": []byte(b.identity), "imageSHA256": []byte(b.imageSHA256), "imageIdentity": []byte(b.imageIdentity)}
	for key, identity := range b.machines {
		parts[key] = []byte(identity)
	}
	for id, root := range b.roots {
		parts["root/"+id] = root
	}
	return j.SaveOutputs(step+"/boot", version, parts)
}

func (b bootIntent) recorded() bool {
	return len(b.identity) == 64
}

// Only a fresh root check can authorize another boot; this reconstructs the
// original request for read-only observation.
func (b bootIntent) root(id string) (inspectedDisk, bool) {
	var root inspectedDisk
	if json.Unmarshal(b.roots[id], &root) != nil || root.Serial == "" && !root.validVolume() || root.Size <= 0 {
		return root, false
	}
	return root, true
}

func readCleanProof(j replayJournal, step, version string) (installProof, error) {
	return readInstallProof(j, step+"/clean", version)
}

func readVerifiedProof(j replayJournal, step, version string) (installProof, error) {
	return readInstallProof(j, step+"/verified", version)
}

func saveCleanProof(j replayJournal, step, version string, p installProof) error {
	return j.SaveOutputs(step+"/clean", version, p.parts())
}

func saveVerifiedProof(j replayJournal, step, version string, p installProof) error {
	return j.SaveOutputs(step+"/verified", version, p.parts())
}

func readInstallProof(j replayJournal, key, version string) (installProof, error) {
	parts, err := j.Outputs(key, version)
	if err != nil {
		return installProof{}, err
	}
	return installProof{stored: len(parts) > 0, pin: string(parts["pin"]), cluster: string(parts["cluster"]), owner: string(parts["owner"]), versionUID: string(parts["versionUID"]), members: string(parts["members"])}, nil
}

func (p installProof) parts() map[string][]byte {
	return map[string][]byte{"pin": []byte(p.pin), "cluster": []byte(p.cluster), "owner": []byte(p.owner), "versionUID": []byte(p.versionUID), "members": []byte(p.members)}
}

func matchesCheckpoint(o engine.Observation, proof installProof, pin string) bool {
	return o.Verified && o.Identity != "" && o.Identity == proof.cluster && pin != "" && proof.pin == pin && stableIdentities(o.Receipts) == proof.members
}
