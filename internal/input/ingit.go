package input

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"

	"github.com/crmarques/bootwright/internal/fail"
	"go.yaml.in/yaml/v3"
)

var (
	privateKey = regexp.MustCompile(`---- ?BEGIN [A-Z0-9 ]*PRIVATE KEY`)
	// For a template, which is no YAML before it is rendered.
	secretLine = regexp.MustCompile(`(?m)^(?:kind:[ \t]*["']?(Secret|SealedSecret|SecretGenerator)["']?|(secretGenerator):)[ \t]*(?:#.*)?\r?$`)
)

// FindSecrets finds what never belongs into Git in the files below a folder (SECRETS-75): a private key block, a
// manifest of a `Secret` or `SealedSecret`, and a `secretGenerator` of Kustomize. A folder that is not there has none.
// What cannot be looked into is a finding too.
func FindSecrets(files fs.FS, folder string) fail.List {
	var found fail.List
	err := fs.WalkDir(files, folder, func(file string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir():
		case !entry.Type().IsRegular():
			e := fail.New(invalid, "only a regular file can stand here, no link")
			e.File = file
			found = append(found, e)
		default:
			found = append(found, secretsIn(files, file)...)
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		e := fail.New(invalid, "the folder cannot be read: %v", errors.Unwrap(err))
		e.File = folder
		found = append(found, e)
	}
	return found
}

// secretsIn looks into one file. No finding holds a part of the content.
func secretsIn(files fs.FS, file string) fail.List {
	data, err := fs.ReadFile(files, file)
	if err != nil {
		e := fail.New(invalid, "the file cannot be read: %v", errors.Unwrap(err))
		e.File = file
		return fail.List{e}
	}
	var found fail.List
	say := func(line int, what string) {
		e := fail.New("secrets.in-git", "the file holds %s, which does not belong into Git", what)
		e.File, e.Line = file, line
		e.Next = "Take it out of the file. When it was committed, it is known: replace the value at its source."
		if !slices.ContainsFunc(found, func(other *fail.Error) bool { return other.Line == line && other.Message == e.Message }) {
			found = append(found, e)
		}
	}
	lineOf := func(at int) int { return 1 + bytes.Count(data[:at], []byte("\n")) }
	for _, at := range privateKey.FindAllIndex(data, -1) {
		say(lineOf(at[0]), "a private key")
	}
	isYAML := slices.Contains([]string{".yaml", ".yml", ".json", ".tpl"}, path.Ext(file)) || path.Base(file) == "Kustomization"
	if !isYAML || !bytes.Contains(data, []byte("ecret")) {
		return found
	}
	for documents := yaml.NewDecoder(bytes.NewReader(data)); ; {
		var root yaml.Node
		err := documents.Decode(&root)
		if errors.Is(err, io.EOF) {
			return found
		}
		if err != nil {
			break
		}
		if len(root.Content) == 1 {
			manifests(root.Content[0], true, say)
		}
	}
	for _, at := range secretLine.FindAllSubmatchIndex(data, -1) {
		if at[2] >= 0 {
			say(lineOf(at[0]), manifest+string(data[at[2]:at[3]])+"`")
		} else {
			say(lineOf(at[0]), generator)
		}
	}
	return found
}

const (
	manifest  = "a manifest of the kind `"
	generator = "a `secretGenerator`"
)

// manifests looks for manifests in a YAML value, at any depth: a `List` or a policy can hold one. An alias needs no
// look, because its anchor gets one.
func manifests(n *yaml.Node, top bool, say func(line int, what string)) {
	fields := map[string]*yaml.Node{}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			fields[n.Content[i].Value] = n.Content[i+1]
		}
	}
	if kind := fields["kind"]; kind != nil && slices.Contains([]string{"Secret", "SealedSecret", "SecretGenerator"}, kind.Value) {
		// Deeper down, `apiVersion`, `kind` and `name` alone are a reference, and `kind` alone is a rule about Secrets.
		values := fields["data"] != nil || fields["stringData"] != nil
		if top || values || fields["apiVersion"] != nil && fields["name"] == nil {
			say(kind.Line, manifest+kind.Value+"`")
		}
	}
	if g := fields["secretGenerator"]; top && g != nil {
		say(g.Line, generator)
	}
	for _, inner := range n.Content {
		manifests(inner, false, say)
	}
}
