package cli

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/crmarques/bootwright/addons"
	"github.com/crmarques/bootwright/internal/desiredstate"
	"github.com/crmarques/bootwright/internal/workspace/invokerfs"
)

func (c *command) addPackage(ctx context.Context) error {
	if (c.dir == "") == (c.file == "") {
		return invalid("choose --from-dir or --from-file")
	}
	var data []byte
	var err error
	if c.dir != "" {
		src, err := c.Reader.Snapshot(ctx, c.dir)
		if err != nil {
			return err
		}
		files := map[string]addons.File{}
		for _, f := range src.Files {
			files[f.Path()] = addons.File{Data: f.Bytes(), Mode: int64(f.Mode())}
		}
		root, err := filepath.Abs(c.dir)
		if err != nil {
			return err
		}
		data, err = addons.Pack(filepath.Base(root), files)
		if err != nil {
			return err
		}
	} else {
		data, err = c.Reader.ReadFile(ctx, c.file, desiredstate.MaxAllFileBytes)
		if err != nil {
			return err
		}
	}
	pkg, err := c.Store.AddPackage(data, c.sha, true)
	if err != nil {
		return err
	}
	if c.file != "" && filepath.Base(c.file) != pkg.Ref.Name+"-"+pkg.Ref.Version+".tar.gz" {
		return errors.New("package filename must match its name and version")
	}
	if err = c.authorize(pkg); err != nil || c.dry {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	_, err = c.Store.AddPackage(data, pkg.Digest, false)
	return err
}

func (c *command) exportPackage(ctx context.Context) error {
	if c.name == "" || c.version == "" || c.dir == "" {
		return invalid("--name, --version and --output-dir required")
	}
	packages, err := c.Store.Packages()
	if err != nil {
		return err
	}
	for _, pkg := range packages {
		if pkg.Ref.Name != c.name || pkg.Ref.Version != c.version {
			continue
		}
		files := map[string]invokerfs.File{}
		for name, file := range pkg.Tree("") {
			files[name] = invokerfs.File{Data: file.Data, Executable: file.Mode&0100 != 0}
		}
		if err = c.Writer.Package(ctx, c.dir, files); err != nil {
			return outputError(err)
		}
		c.result = pkg
		return nil
	}
	return errors.New("packages.not-in-catalog")
}
