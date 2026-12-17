package workspace

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativefs"
)

type Version struct {
	ID      string
	Type    string
	Expires time.Time
	Parts   map[string][]byte
}

func (v Version) Expired(now time.Time) bool { return !v.Expires.IsZero() && !now.Before(v.Expires) }
func (v Version) ExpiresSoon(now time.Time) bool {
	return now.Before(v.Expires) && !v.Expires.After(now.Add(30*24*time.Hour))
}

type Keyring map[string][]Version

var unreadable = diagnostics.ErrKeyringUnreadable

func newAEAD(key []byte) (cipher.AEAD, error) {
	if len(key) != 32 {
		return nil, unreadable
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// A single rename publishes both the ciphertext and its key selection.
// Install the new key durably first. Readers racing retirement can retry.
func (c Context) keyPath(envelope []byte) string {
	return filepath.Join(c.dir, fmt.Sprintf("key-%x", envelope[:sha256.Size]))
}

func (c Context) sealed() ([]byte, []byte, error) {
	dir, err := nativefs.OpenNoFollow(c.dir, syscall.O_RDONLY|syscall.O_DIRECTORY)
	if err != nil {
		return nil, nil, unreadable
	}
	defer dir.Close()
	for range 2 {
		data, err := nativefs.ReadPrivateAt(dir, "keyring")
		if err != nil || len(data) <= sha256.Size {
			return nil, nil, unreadable
		}
		key, err := nativefs.ReadPrivateAt(dir, filepath.Base(c.keyPath(data)))
		if err == nil {
			return key, data, nil
		}
	}
	return nil, nil, unreadable
}

func decryptRing(id string, key, data []byte) (Keyring, error) {
	a, err := newAEAD(key)
	if err != nil || len(data) <= sha256.Size || sha256.Sum256(key) != [sha256.Size]byte(data[:sha256.Size]) {
		return nil, unreadable
	}
	plain, err := a.Open(nil, nil, data[sha256.Size:], []byte(id))
	defer clear(plain)
	var k Keyring
	if err != nil || json.Unmarshal(plain, &k) != nil || k == nil {
		return nil, unreadable
	}
	return k, nil
}

func (c Context) Keyring() (Keyring, error) {
	key, data, err := c.sealed()
	if err != nil {
		return nil, err
	}
	defer clear(key)
	return decryptRing(c.ID, key, data)
}

func (c Context) Current(name string) (Version, error) {
	k, err := c.Keyring()
	if err != nil {
		return Version{}, err
	}
	return k.Current(name), nil
}

// CurrentPins carries identifiers only, never secret parts.
func (c Context) CurrentPins() (map[string]string, error) {
	k, err := c.Keyring()
	if err != nil {
		return nil, err
	}
	pins := make(map[string]string, len(k))
	for name := range k {
		pins[name] = k.Current(name).ID
	}
	return pins, nil
}

func (c Context) storeRing(k Keyring, key []byte, install bool) error {
	a, err := newAEAD(key)
	if err != nil {
		return err
	}
	data, err := json.Marshal(k)
	if err != nil {
		return err
	}
	defer clear(data)
	hash := sha256.Sum256(key)
	envelope := a.Seal(hash[:], nil, data, []byte(c.ID))
	if install {
		if err = writeFile(c.keyPath(envelope), key); err != nil {
			return err
		}
	}
	return writeFile(filepath.Join(c.dir, "keyring"), envelope)
}

func (c Context) save(k Keyring) error {
	key, _, err := c.sealed()
	if err != nil {
		return err
	}
	defer clear(key)
	return c.storeRing(k, key, false)
}

func (c Context) initKeyring() error { return c.replaceKey(Keyring{}) }

func (c Context) replaceKey(k Keyring) error {
	key := make([]byte, 32)
	defer clear(key)
	rand.Read(key)
	return c.storeRing(k, key, true)
}

func (c Context) RotateKey() error {
	release, err := c.Hold()
	if err != nil {
		return err
	}
	defer release()
	unlock, err := c.lock("keyring", false)
	if err != nil {
		return err
	}
	defer unlock()
	if err = c.CheckReplacement(); err != nil {
		return err
	}
	key, data, err := c.sealed()
	if err != nil {
		return err
	}
	defer clear(key)
	k, err := decryptRing(c.ID, key, data)
	if err != nil {
		return err
	}
	if err = c.replaceKey(k); err != nil {
		return err
	}
	if err = os.Remove(c.keyPath(data)); err != nil {
		return err
	}
	return syncDir(c.dir)
}
