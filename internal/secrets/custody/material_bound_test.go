package custody

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/crmarques/bootwright/internal/diagnostics"
	"github.com/crmarques/bootwright/internal/secrets"
)

// B394: a bind and a bounded read select through one reader, so both hold the
// one material byte limit: a selection that fills it exactly reads, one byte
// past it refuses with the same diagnostic and returns no material.
func TestABindAndABoundedReadHoldTheSameMaterialByteLimit(t *testing.T) {
	const share = secrets.MaxMaterialBytes / secrets.MaxVersionBytes
	var declarations strings.Builder
	names := make([]string, 0, share+1)
	for index := range share + 1 {
		name := fmt.Sprintf("bulk-%02d", index)
		names = append(names, name)
		declarations.WriteString(declarationYAML(name, ""))
	}
	service, access, _, _ := serviceFixture(t, declarations.String())
	ctx := context.Background()
	for _, name := range names {
		if _, err := service.Set(ctx, SetRequest{Name: name, Input: secrets.Input{ValueFile: "value"}}); err != nil {
			t.Fatalf("storing %s: %v", name, diagnostics.Of(err))
		}
	}
	half := make([]byte, secrets.MaxVersionBytes/2)
	whole := secrets.NewMaterial(map[secrets.Part][]byte{secrets.ValuePart: half, secrets.PasswordPart: half})
	session := access.session
	for _, name := range names {
		version, _ := currentVersion(session.snapshot, name)
		session.materials[version.ID] = whole.Lend(secrets.ValuePart, secrets.PasswordPart)
	}
	for name, run := range map[string]func(names []string) error{
		"a bind": func(names []string) error {
			_, err := service.Bind(ctx, BindRequest{Names: names})
			return err
		},
		"a bounded read": func(names []string) error {
			read, err := service.ReadCurrent(ctx, ReadCurrentRequest{ContextName: "fixture", Names: names})
			clearBound(read)
			if err == nil && len(read) != len(names) {
				return fmt.Errorf("read %d of %d", len(read), len(names))
			}
			return err
		},
	} {
		if err := run(slices.Clone(names[:share])); err != nil {
			t.Fatalf("%s of a selection that fills the limit exactly refused: %v", name, diagnostics.Of(err))
		}
		err := run(slices.Clone(names))
		reported := diagnostics.Of(err)
		if len(reported) != 1 || reported[0].Code != "secret.store.limit" || !strings.HasSuffix(reported[0].Message, "selection exceeds the material byte limit") {
			t.Fatalf("%s of a selection one version past the limit reported %+v (%v)", name, reported, err)
		}
	}
}
