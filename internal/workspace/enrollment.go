package workspace

import (
	"errors"
	"time"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

// TokenEnrollment stages a one-time response under the version reserved
// by apply. Neither the intent nor the response is a readable Secret.
type TokenEnrollment struct {
	Context               Context
	Name, Version, Marker string
}

var enrollmentConflict = errors.New("git.invalid: inspect the previous enrollment attempt before repairing the Owner credential")

func (e TokenEnrollment) key() string { return "outputs/enrollment/" + e.Marker }

func (e TokenEnrollment) Pending(k Keyring) (map[string][]byte, error) {
	v := k.Current(e.key())
	if v.ID == "" {
		return nil, nil
	}
	if v.ID != e.Version || string(v.Parts["name"]) != e.Name || len(v.Parts["token"]) == 0 {
		return nil, enrollmentConflict
	}
	return v.Parts, nil
}

func (e TokenEnrollment) update(change func(Keyring, string) error) error {
	keyringWrites.Lock()
	defer keyringWrites.Unlock()
	unlock, err := e.Context.lock("keyring", false)
	if err != nil {
		return err
	}
	defer unlock()
	k, err := e.Context.Keyring()
	if err != nil {
		return err
	}
	if e.Name == "" || e.Version == "" || e.Marker == "" || len(k[e.Name]) != 0 {
		return enrollmentConflict
	}
	if err = change(k, e.key()); err != nil {
		return err
	}
	return e.Context.save(k)
}

func (e TokenEnrollment) Reserve() error {
	return e.update(func(k Keyring, key string) error {
		if len(k[key]) != 0 {
			return enrollmentConflict
		}
		k[key] = []Version{{ID: e.Version, Type: "opaque", Parts: map[string][]byte{"name": []byte(e.Name)}}}
		return nil
	})
}

func (e TokenEnrollment) Stage(parts map[string][]byte) error {
	return e.update(func(k Keyring, key string) error {
		v := k.Current(key)
		if v.ID != e.Version || string(v.Parts["name"]) != e.Name || len(v.Parts) != 1 || len(parts["token"]) == 0 {
			return enrollmentConflict
		}
		for _, part := range []string{"user", "id", "expires", "token"} {
			if len(parts[part]) == 0 {
				return enrollmentConflict
			}
			v.Parts[part] = parts[part]
		}
		return nil
	})
}

func (e TokenEnrollment) Publish() error {
	return e.update(func(k Keyring, key string) error {
		parts, err := e.Pending(k)
		if err != nil || len(parts) == 0 {
			return enrollmentConflict
		}
		v, err := validatedVersion(&api.SecretSpec{Type: "token"}, map[string][]byte{"token": parts["token"]}, string(parts["expires"]))
		if err != nil || v.Expires.IsZero() || v.Expired(time.Now()) {
			return enrollmentConflict
		}
		v.ID = e.Version
		k[e.Name] = []Version{v}
		// Keep a tombstone even if the resulting credential is later lost.
		k[key][0].Parts = map[string][]byte{"name": []byte(e.Name), "issued": []byte("true")}
		return nil
	})
}
