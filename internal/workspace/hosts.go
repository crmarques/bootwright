package workspace

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/nativefs"
	"github.com/crmarques/bootwright/internal/trust"
)

func (c Context) Hosts() (trust.Store, error) {
	data, err := nativefs.ReadPrivate(filepath.Join(c.dir, "hosts"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return trust.Store{}, err
	}
	s, err := trust.Decode(data)
	if err != nil {
		return trust.Store{}, err
	}
	return s, validateHosts(s)
}

func validateHosts(s trust.Store) error {
	seen := map[string]bool{}
	for _, h := range s.Hosts {
		if h.HostKey().Validate() != nil || h.Fingerprint != h.HostKey().Fingerprint() {
			return diagnostics.ErrHostKeyNotTrusted
		}
		if seen[h.Fingerprint] {
			return errors.New("trust.host-key-shared")
		}
		seen[h.Fingerprint] = true
	}
	return nil
}

// SaveHosts runs under the context operation lock or before a restored
// context becomes visible.
func (c Context) SaveHosts(s trust.Store) error {
	if err := validateHosts(s); err != nil {
		return err
	}
	data, err := s.Encode()
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(c.dir, "hosts"), data)
}
