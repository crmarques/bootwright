package v1alpha1

import (
	"slices"
	"testing"
)

func TestToolSourcesNameAnOptionalCatalogArtifactForEachMirroredPublisherTool(t *testing.T) {
	sources, found := artifactMirror().Field("toolSources")
	if !found || sources.Required {
		t.Fatal("toolSources is not an optional field of the artifact mirror")
	}
	var tools []string
	for _, tool := range sources.Shape.Fields {
		tools = append(tools, tool.Name)
		artifact, found := tool.Shape.Field("catalogArtifact")
		if tool.Required || !found || !artifact.Required || artifact.Shape.Rule != LexicalName || len(tool.Shape.Fields) != 1 {
			t.Errorf("%s does not take exactly one required catalogArtifact name: %+v", tool.Name, tool)
		}
	}
	if !slices.Equal(tools, []string{"helm", "govc", "virtctl"}) {
		t.Fatalf("toolSources tools = %v", tools)
	}
}
