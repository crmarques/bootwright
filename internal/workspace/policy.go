package workspace

import (
	"errors"
	"os"
	"path/filepath"

	api "github.com/crmarques/bootwright/api/v1alpha1"
)

var badPolicy = errors.New("access.policy-invalid")

// The controller's private store binds grants to the independently generated
// context identity. This directory is outside all backup and Git trees.
func (s Store) policyPath(c Context) (string, error) {
	if !ownerID.MatchString(c.ID) {
		return "", badPolicy
	}
	return filepath.Join(s.Root, "policies", c.ID+".yaml"), nil
}

func (s Store) Policy(c Context) (api.Object, error) {
	file, err := s.policyPath(c)
	if err != nil {
		return api.Object{}, err
	}
	info, err := os.Lstat(file)
	if os.IsNotExist(err) {
		return api.Object{}, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 1<<20 {
		return api.Object{}, badPolicy
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return api.Object{}, badPolicy
	}
	docs, err := api.Decode(data)
	if err != nil || len(docs) != 1 || docs[0].Kind != api.SessionAccessPolicy {
		return api.Object{}, badPolicy
	}
	return docs[0], nil
}

// The caller holds the context maintenance lock through review and publish.
func (s Store) ReplacePolicy(c Context, doc *api.Object) error {
	file, err := s.policyPath(c)
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if doc == nil {
		if err = os.Remove(file); os.IsNotExist(err) {
			return nil
		} else if err != nil {
			return err
		}
		return syncDir(dir)
	}
	if doc.Kind != api.SessionAccessPolicy {
		return badPolicy
	}
	data, err := doc.YAML()
	if err != nil || len(data) > 1<<20 {
		return badPolicy
	}
	if _, err = api.Decode(data); err != nil {
		return badPolicy
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return writeFile(file, data)
}
