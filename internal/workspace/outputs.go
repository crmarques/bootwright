package workspace

import (
	"bytes"
	"errors"
	"maps"
	"strings"
	"sync"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/engine"
	"github.com/crmarques/bootwright/internal/trust"
)

// SaveOutputs publishes every file from a producer in a single encrypted
// update. The version identifies an attempt, never a hash of secret bytes.
func (c Context) SaveOutputs(producer, attempt string, parts map[string][]byte) error {
	if producer == "" || attempt == "" || len(parts) == 0 {
		return invalidValue
	}
	for name, value := range parts {
		if name == "" || len(value) == 0 {
			return invalidValue
		}
	}
	keyringWrites.Lock()
	defer keyringWrites.Unlock()
	unlock, err := c.lock("keyring", false)
	if err != nil {
		return err
	}
	defer unlock()
	ring, err := c.Keyring()
	if err != nil {
		return err
	}
	key := "outputs/" + producer
	for _, v := range ring[key] {
		if v.ID == attempt {
			if !maps.EqualFunc(v.Parts, parts, bytes.Equal) {
				return errors.New("conflicting output for the same attempt")
			}
			return nil
		}
	}
	ring[key] = append(ring[key], Version{ID: attempt, Type: "opaque", Parts: parts})
	return c.save(ring)
}

var keyringWrites sync.Mutex

func (c Context) Outputs(producer, attempt string) (map[string][]byte, error) {
	if attempt == "" {
		return nil, nil
	}
	k, err := c.Keyring()
	if err != nil {
		return nil, err
	}
	key := "outputs/" + producer
	return k.Pinned(map[string]string{key: attempt}, key).Parts, nil
}

func retiredOutput(state *engine.State, producer, key, id string) bool {
	if state == nil || id == "" {
		return false
	}
	history := state.Retired[producer]
	if len(history) == 0 {
		return false
	}
	prior := history[len(history)-1]
	return prior.Outcome == "removed" && prior.RetirementID != "" && prior.Object == producer && prior.Pins[key] == id
}

// AdoptUnproduced lets a removal present the identity that its step
// reserved for a part it never produced: no value exists under either
// identity, so nothing is rebound (SECRETS-74).
func (c Context) AdoptUnproduced(object string, recorded, current map[string]string) error {
	ring, err := c.Keyring()
	if err != nil {
		return err
	}
	var state *engine.State
	for key, id := range current {
		part, ok := strings.CutPrefix(key, object+"/")
		if !ok || part == "" || strings.Contains(part, "/") || recorded[key] == "" || recorded[key] == id || ring.Pinned(recorded, key).ID != "" {
			continue
		}
		if have := ring.Current(key).ID; have != "" {
			if state == nil {
				if state, err = c.Records(); err != nil {
					return err
				}
			}
			if !retiredOutput(state, object, key, have) {
				continue
			}
		}
		current[key] = recorded[key]
	}
	return nil
}

// SaveProduced commits newly created parts under their reserved identities.
// No attempt can silently replace an operator-supplied value.
func (c Context) SaveProduced(producer string, pins map[string]string, parts map[string][]byte) error {
	keyringWrites.Lock()
	defer keyringWrites.Unlock()
	unlock, err := c.lock("keyring", false)
	if err != nil {
		return err
	}
	defer unlock()
	ring, err := c.Keyring()
	if err != nil {
		return err
	}
	for part, value := range parts {
		key := producer + "/" + part
		if pins[key] == "" || len(value) == 0 {
			return invalidValue
		}
		if have := ring.Current(key); have.ID != "" {
			if have.ID == pins[key] {
				if !bytes.Equal(have.Parts[part], value) {
					return invalidValue
				}
				continue
			}
			state, e := c.Records()
			if e != nil || !retiredOutput(state, producer, key, have.ID) || state.Records[producer].Pins[key] != pins[key] || state.Records[producer].Outcome != "unknown" || ring.Pinned(pins, key).ID != "" {
				return invalidValue
			}
		}
		ring[key] = append(ring[key], Version{ID: pins[key], Type: "opaque", Parts: map[string][]byte{part: value}})
	}
	return c.save(ring)
}

// NewHostKey produces the key delivered privately to one RHEL installation.
func NewHostKey() (map[string][]byte, error) {
	algorithm := "ecdsaP256"
	return sshPair(&api.SecretGeneration{KeyType: &algorithm})
}

// PinInstalledHost runs under the context operation lock. Serialize the
// read/modify/write across concurrently finishing installation workers.
var hostWrites sync.Mutex

func (c Context) PinInstalledHost(name, address string, key trust.HostKey) error {
	hostWrites.Lock()
	defer hostWrites.Unlock()
	store, err := c.Hosts()
	if err != nil {
		return err
	}
	if prior, ok := store.Find(name); ok {
		if prior.Address != address || prior.Port != 22 || prior.HostKey() != key {
			return diagnostics.ErrIdentityMismatch
		}
		return nil
	}
	store.Upsert(trust.Record{Machine: name, Address: address, Port: 22, KeyType: key.Type, PublicKey: key.PublicKey, Fingerprint: key.Fingerprint(), Source: "installation", Recorded: time.Now().UTC().Format(time.RFC3339Nano)})
	return c.SaveHosts(store)
}
