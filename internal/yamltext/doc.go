// Package yamltext reads YAML files of an operator strictly, knows where each value stands, and changes single
// values in the text without touching the rest of the file.
//
// Read a file:
//
//	docs, err := yamltext.Parse("infra/store.yaml", data) // err is a fail.List with the code input.invalid
//	spec := docs[0].Root.Find("spec")
//	spec.Value()                // plain values: map[string]any, []any, string, int64, float64, bool, nil
//	spec.Find("nodes[0]").Line  // where it stands
//
// "Strict" means: no duplicate key, no anchor, alias, merge key or tag, and no number that two YAML versions read
// differently. Nothing is converted: a quoted "3" is a text, and yes is one too.
//
// A path names a value inside a document. It has the same form in messages, records and changes:
//
//	spec.nodes[0].role
//	spec.nodes[name=store-01].role              an entry of a list by its key
//	metadata.labels["example.com/site"]         a key that is no simple word
//
// Change a file, for example with a value that was read from the platform:
//
//	data, err = yamltext.Edit("infra/store.yaml", data, []yamltext.Change{
//		{Path: "spec.mtu", Value: 9000},
//		{Path: "spec.siteRefs[1]", Remove: true},
//	})
//
// Comments, order and layout of everything else stay byte for byte. Edit parses its result again and gives it only
// when exactly the wanted values stand there.
package yamltext
