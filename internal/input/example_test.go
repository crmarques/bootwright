package input

import (
	"os"
	"testing"

	"github.com/crmarques/bootwright"
	"github.com/crmarques/bootwright/internal/definition"
	"github.com/crmarques/bootwright/internal/fail"
)

// Proves: INPUT-14
func TestExample(t *testing.T) {
	const folder = "../../examples/cloud-platform"
	repository := os.DirFS(folder)
	set, err := definition.Load(bootwright.Files, repository)
	if err != nil {
		t.Fatal("the shipped definitions are wrong, see the test of internal/definition")
	}
	_, err = Load(repository, set)
	for _, e := range fail.All(err) {
		t.Error(e)
	}
}
