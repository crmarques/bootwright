package delivery

import (
	"fmt"
	"testing"
)

// Include construction of the index in each batch of folder lookups.
func BenchmarkResolveLayer(b *testing.B) {
	for _, n := range []int{100, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			tree := map[string][]byte{}
			candidates := make([]Candidate, n)
			for i := range n {
				dir := fmt.Sprintf("apps/%d", i)
				candidates[i] = Candidate{Path: dir, Renderer: "directory"}
				for j := range 5 {
					tree[fmt.Sprintf("%s/%d.yaml", dir, j)] = []byte("test")
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				layer := IndexLayer(tree)
				for _, c := range candidates {
					selected, err := c.Resolve(layer, true)
					if err != nil || len(selected.Files) != 5 {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func TestLayerBoundaries(t *testing.T) {
	c := Candidate{Path: "apps/1", Renderer: "directory"}
	tree := map[string][]byte{"apps/10/config.yaml": []byte("other"), "apps/1.yaml": []byte("other")}
	if _, err := c.Resolve(IndexLayer(tree), true); err != missingContent {
		t.Fatalf("matched adjacent folder: %v", err)
	}
	tree["apps/1/config.yaml"] = []byte("selected")
	got, err := c.Resolve(IndexLayer(tree), true)
	if err != nil || len(got.Files) != 1 || string(got.Files["apps/1/config.yaml"]) != "selected" {
		t.Fatal(got, err)
	}
	tree["apps"] = []byte("file")
	if _, err = c.Resolve(IndexLayer(tree), false); err != ambiguousContent {
		t.Fatalf("accepted file as folder: %v", err)
	}
}
